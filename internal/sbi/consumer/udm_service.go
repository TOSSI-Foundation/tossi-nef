// SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
// SPDX-FileCopyrightText: 2026 TOSSI Foundation
// SPDX-License-Identifier: Apache-2.0

package consumer

import (
	"io"
	"net/http"
	"net/url"
	"sync"

	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi/models"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi/nrf/NFDiscovery"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi/udm/ParameterProvision"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi/udm/SubscriberDataManagement"
	sbi_metrics "github.com/TOSSI-Foundation/tossi-nef/internal/lib/util/metrics/sbi"

	"github.com/TOSSI-Foundation/tossi-nef/internal/logger"
)

type nudmService struct {
	consumer *Consumer

	mu      sync.RWMutex
	clients map[string]*SubscriberDataManagement.APIClient

	ppMu      sync.RWMutex
	ppConfigs map[string]*ParameterProvision.Configuration
}

// Nudm_ParameterProvision Update is an HTTP PATCH whose body is a JSON Patch
// document - an array of PatchItem - not the PpData resource itself
// (3GPP TS 29.503 clause 6.6.3.2, and TS 29.504 clause 5.2.11 for the UDR hop
// the UDM forwards it to).
//
// The generated ParameterProvision client in internal/lib/openapi sends the
// PpData object with Content-Type application/merge-patch+json instead, so a UDM
// that implements the specified JSON Patch variant rejects it with
// 400 "cannot unmarshal object into Go value of type []models.PatchItem".
// That is why the request below is assembled here rather than through
// SubscriptionDataUpdateApi.Update: it is the same PrepareRequest/CallAPI path
// the generated code uses - so TLS, the OAuth2 token in ctx and the SBI metrics
// hook all still apply - with the body the spec asks for.
const (
	contentTypeJSONPatch = "application/json-patch+json"

	// ppDataEubPath is the JSON pointer of the provisioned behaviour inside PpData.
	// Note the member is "expectedUeBehaviourParameters", not "expectedUeBehaviour".
	ppDataEubPath = "/expectedUeBehaviourParameters"
)

// getParameterProvisionConfig returns a cached client Configuration for uri.
//
// Only the Configuration is kept, not an APIClient: the requests below are built
// with openapi.PrepareRequest, which takes the Configuration directly.
func (s *nudmService) getParameterProvisionConfig(uri string) *ParameterProvision.Configuration {
	if uri == "" {
		return nil
	}

	s.ppMu.RLock()
	cfg, ok := s.ppConfigs[uri]
	if ok {
		defer s.ppMu.RUnlock()
		return cfg
	}
	s.ppMu.RUnlock()

	cfg = ParameterProvision.NewConfiguration()
	cfg.SetBasePath(uri)
	cfg.SetMetrics(sbi_metrics.SbiMetricHook)
	cfg.SetHTTPClient(http.DefaultClient)

	s.ppMu.Lock()
	defer s.ppMu.Unlock()
	if existing, dup := s.ppConfigs[uri]; dup {
		return existing
	}
	s.ppConfigs[uri] = cfg
	return cfg
}

// getUdmPpUri returns the Nudm_ParameterProvision URI, discovered through the NRF
// on first use and cached in the NEF context.
func (s *nudmService) getUdmPpUri() (string, error) {
	uri := s.consumer.Context().UdmPpUri()
	if uri == "" {
		localVarOptionals := NFDiscovery.SearchNFInstancesRequest{
			ServiceNames: []models.ServiceName{
				models.ServiceName_NUDM_PP,
			},
		}
		_, sUri, err := s.consumer.SearchNFInstances(s.consumer.Config().NrfUri(),
			models.ServiceName_NUDM_PP, models.NrfNfManagementNfType_UDM,
			models.NrfNfManagementNfType_NEF, &localVarOptionals)
		if err == nil {
			s.consumer.Context().SetUdmPpUri(sUri)
		}
		return sUri, err
	}
	return uri, nil
}

// patchPpData sends one JSON Patch document to the UDM's pp-data resource for a UE.
//
// A successful Update carries no body (204), so nothing is returned but the
// outcome: a *ProblemDetails when the UDM refused the patch, an error when the
// exchange itself failed.
func (s *nudmService) patchPpData(
	gpsi string, suppFeat string, patch []models.PatchItem,
) (*models.ProblemDetails, error) {
	if gpsi == "" {
		return nil, openapi.ReportError("empty gpsi")
	}
	if len(patch) == 0 {
		return nil, openapi.ReportError("empty patch document")
	}

	uri, err := s.getUdmPpUri()
	if err != nil {
		return nil, err
	}
	cfg := s.getParameterProvisionConfig(uri)
	if cfg == nil {
		return nil, openapi.ReportError("could not initialize the ParameterProvision configuration")
	}

	ctx, _, err := s.consumer.Context().GetTokenCtx(models.ServiceName_NUDM_PP,
		models.NrfNfManagementNfType_UDM)
	if err != nil {
		return nil, err
	}

	path := cfg.BasePath() + "/" + url.PathEscape(gpsi) + "/pp-data"

	headers := map[string]string{
		"Content-Type": contentTypeJSONPatch,
		"Accept":       "application/json, application/problem+json",
	}
	query := url.Values{}
	if suppFeat != "" {
		// TS 29.503: supported features travel as a query parameter on the
		// Update operation, not inside the patched resource.
		query.Add("supported-features", suppFeat)
	}

	req, err := openapi.PrepareRequest(ctx, cfg, path, http.MethodPatch, patch,
		headers, query, url.Values{}, "", "", nil)
	if err != nil {
		return nil, err
	}

	rsp, err := openapi.CallAPI(cfg, req)
	if err != nil {
		return nil, err
	}
	if rsp == nil {
		return nil, openapi.ReportError("no response from UDM")
	}
	defer func() {
		if closeErr := rsp.Body.Close(); closeErr != nil {
			logger.ConsumerLog.Warnw("UDM parameter provisioning response body could not be closed", "error", closeErr)
		}
	}()

	body, err := io.ReadAll(rsp.Body)
	if err != nil {
		return nil, err
	}

	if rsp.StatusCode >= http.StatusOK && rsp.StatusCode < http.StatusMultipleChoices {
		return nil, nil
	}

	// Anything else is a refusal. Prefer the UDM's own ProblemDetails; fall back
	// to the status line when the body is not one (some errors are bare text).
	//
	// The raw body is logged because TOSSI Core's UDM can return a ProblemDetails
	// whose detail is a Go formatting artefact ("403 Forbidden %!s(*string=...)"),
	// which tells an operator nothing on its own.
	logger.ConsumerLog.Warnw("UDM refused the parameter provisioning update", "gpsi", gpsi, "status", rsp.StatusCode, "body", string(body))

	pd := &models.ProblemDetails{}
	if len(body) > 0 && openapi.Deserialize(pd, body, "application/json") == nil && pd.Status != 0 {
		return pd, nil
	}
	return &models.ProblemDetails{
		Status: int32(rsp.StatusCode),
		Title:  http.StatusText(rsp.StatusCode),
		Detail: string(body),
	}, nil
}

// ProvisionUeParameters writes provisioned-parameter data for one UE, addressed by
// GPSI, through Nudm_ParameterProvision.
//
// This is how an AF tells the network how a device will behave - "wakes hourly,
// sends 200 bytes, stationary" - so the network can optimise paging and
// reachability for it. The UDM forwards the patch to the UDR, which stores it as
// subscriber data.
//
// Unlike the PCF-backed services, nothing here touches a PDU session or a policy
// decision, so this path does not depend on the SMF accepting a policy update.
//
// The patch uses "add": RFC 6902 makes add on an object member create it when it
// is absent and replace it when it is present, which is the create-or-update
// behaviour provisioning needs. "replace" would fail on the first call for a UE,
// because the member does not exist yet.
//
// 3GPP TS 29.503 clause 6.6.3.2 (Nudm_ParameterProvision Update).
func (s *nudmService) ProvisionUeParameters(
	gpsi string, ppData *models.PpData,
) (*models.ProblemDetails, error) {
	if ppData == nil {
		return nil, openapi.ReportError("nil ppData")
	}
	if ppData.ExpectedUeBehaviourParameters == nil {
		return nil, openapi.ReportError("ppData carries nothing to provision")
	}

	patch := []models.PatchItem{{
		Op:    models.PatchOperation_ADD,
		Path:  ppDataEubPath,
		Value: ppData.ExpectedUeBehaviourParameters,
	}}
	return s.patchPpData(gpsi, ppData.SupportedFeatures, patch)
}

// ClearUeParameters withdraws the provisioned behaviour for one UE by emptying it.
//
// The obvious patch here is RFC 6902 "remove", and that is what a spec-compliant
// UDR would take. It cannot be used against TOSSI Core: its UDR applies the patch in
// memory and then writes the result with a Mongo UpdateOne($set: doc), and $set
// can only add or overwrite fields - it never deletes one. A "remove" therefore
// comes back 204 while the old values stay in the database, which is the worst
// possible outcome: the AF is told its provisioning was withdrawn and the network
// keeps acting on it. (Verified: PATCH .../pp-data returns 204 and
// subscriptionData.ppData still holds the previous expectedUeBehaviourParameters.)
//
// So the member is overwritten with an empty object instead. That survives $set,
// and an empty ExpectedUeBehaviour says exactly what withdrawal means - nothing is
// expected of this UE any more - rather than leaving stale hints in place.
//
// The proper fix belongs in the Tossi-libs util package, whose
// mongoapi.RestfulAPIJSONPatch should write the patched document with ReplaceOne
// rather than UpdateOne($set:). Every UDR JSON Patch route has this bug, not just
// pp-data.
func (s *nudmService) ClearUeParameters(gpsi string) (*models.ProblemDetails, error) {
	patch := []models.PatchItem{{
		Op:   models.PatchOperation_ADD,
		Path: ppDataEubPath,
		// An empty object, not a zero-valued ExpectedUeBehaviour: the struct has
		// fields without omitempty, so marshalling it would store defaults that
		// read as provisioned values.
		Value: map[string]any{},
	}}

	pd, err := s.patchPpData(gpsi, "", patch)
	if err != nil {
		return nil, err
	}
	// DELETE has to be idempotent. A refusal that means "there is nothing here"
	// - no pp-data document for this UE at all - is the state a second DELETE
	// finds, so it is reported as done rather than as a failure.
	if pd != nil && ppDataAlreadyAbsent(pd.Status) {
		logger.ConsumerLog.Infow("UDM has no provisioned data to clear", "gpsi", gpsi, "status", pd.Status)
		return nil, nil
	}
	return pd, nil
}

// ppDataAlreadyAbsent reports whether a UDM refusal means "there was nothing
// there", which a delete should treat as success.
func ppDataAlreadyAbsent(status int32) bool {
	switch status {
	case http.StatusNotFound, http.StatusForbidden, http.StatusUnprocessableEntity:
		return true
	}
	return false
}

func (s *nudmService) getSubscriberDataManagementClient(uri string) *SubscriberDataManagement.APIClient {
	if uri == "" {
		return nil
	}

	s.mu.RLock()

	client, ok := s.clients[uri]

	if ok {
		defer s.mu.RUnlock()
		return client
	}

	configuration := SubscriberDataManagement.NewConfiguration()
	configuration.SetBasePath(uri)
	configuration.SetMetrics(sbi_metrics.SbiMetricHook)
	configuration.SetHTTPClient(http.DefaultClient)
	client = SubscriberDataManagement.NewAPIClient(configuration)

	s.mu.RUnlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clients[uri] = client
	return client
}

// getUdmSdmUri returns the Nudm_SubscriberDataManagement URI, discovering it
// through the NRF on first use and caching it in the NEF context afterwards.
func (s *nudmService) getUdmSdmUri() (string, error) {
	uri := s.consumer.Context().UdmSdmUri()
	if uri == "" {
		localVarOptionals := NFDiscovery.SearchNFInstancesRequest{
			ServiceNames: []models.ServiceName{
				models.ServiceName_NUDM_SDM,
			},
		}
		_, sUri, err := s.consumer.SearchNFInstances(s.consumer.Config().NrfUri(),
			models.ServiceName_NUDM_SDM, models.NrfNfManagementNfType_UDM,
			models.NrfNfManagementNfType_NEF, &localVarOptionals)
		if err == nil {
			s.consumer.Context().SetUdmSdmUri(sUri)
		}
		return sUri, err
	}
	return uri, nil
}

// GpsiToSupi resolves an external identifier (GPSI - an MSISDN or External Id)
// to the internal SUPI, via Nudm_SDM GET /{ueId}/id-translation-result.
//
// This is what lets an AF address a UE the way TS 29.522 intends - by external
// identifier - instead of having to know the UE's assigned IP address, which no
// real application function can know. It is also the NEF's own job: TS 23.501
// 6.2.5 makes identifier translation a NEF responsibility precisely so that
// external parties never see internal identities.
//
// 3GPP TS 29.503 clause 5.2.2.6 (Nudm_SDM, ID translation).
func (s *nudmService) GpsiToSupi(gpsi string) (string, *models.ProblemDetails, error) {
	if gpsi == "" {
		return "", nil, openapi.ReportError("empty gpsi")
	}

	uri, err := s.getUdmSdmUri()
	if err != nil {
		return "", nil, err
	}
	client := s.getSubscriberDataManagementClient(uri)
	if client == nil {
		return "", nil, openapi.ReportError("could not initialize the SubscriberDataManagement client")
	}

	ctx, _, err := s.consumer.Context().GetTokenCtx(models.ServiceName_NUDM_SDM,
		models.NrfNfManagementNfType_UDM)
	if err != nil {
		return "", nil, err
	}

	req := SubscriberDataManagement.GetSupiOrGpsiRequest{
		UeId: &gpsi,
	}

	rsp, errRsp := client.GPSIToSUPITranslationOrSUPIToGPSITranslationApi.GetSupiOrGpsi(ctx, &req)
	if errRsp != nil {
		switch apiErr := errRsp.(type) {
		case openapi.GenericOpenAPIError:
			switch errorModel := apiErr.Model().(type) {
			case SubscriberDataManagement.GetSupiOrGpsiError:
				return "", &errorModel.ProblemDetails, nil
			case error:
				return "", openapi.ProblemDetailsSystemFailure(errorModel.Error()), nil
			default:
				return "", nil, openapi.ReportError("openapi error")
			}
		case error:
			return "", openapi.ProblemDetailsSystemFailure(apiErr.Error()), nil
		default:
			return "", nil, openapi.ReportError("server no response")
		}
	}

	if rsp == nil || rsp.IdTranslationResult.Supi == "" {
		return "", openapi.ProblemDetailsDataNotFound("no SUPI for the given GPSI"), nil
	}
	return rsp.IdTranslationResult.Supi, nil, nil
}
