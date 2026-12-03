// SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
// SPDX-FileCopyrightText: 2026 TOSSI Foundation
// SPDX-License-Identifier: Apache-2.0

package consumer

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/TOSSI-Foundation/tossi-nef/internal/logger"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi/models"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi/nrf/NFDiscovery"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi/pcf/BDTPolicyControl"
	sbi_metrics "github.com/TOSSI-Foundation/tossi-nef/internal/lib/util/metrics/sbi"
)

// Npcf_BDTPolicyControl consumer - 3GPP TS 29.554.
//
// The PCF is the network function that decides *when* a background transfer should
// happen: given how much data, for how many UEs, and inside which time window the
// application would like it, it answers with candidate transfer policies (a time
// window, a rating group and bit-rate caps). The AF then picks one.

// bdtPolicyDataPatch is the flat TS 29.554 Update body TOSSI Core's PCF decodes.
//
// It is declared here because internal/lib/openapi's models.BdtPolicyDataPatch is the
// *UDR* shape - it carries bdtRefId and no selTransPolicyId - and the PCF-facing
// wrapper it does have (models.PatchBdtPolicy) is the form this PCF cannot read.
type bdtPolicyDataPatch struct {
	SelTransPolicyId int32 `json:"selTransPolicyId"`
}

type npcfBdtService struct {
	consumer *Consumer

	mu      sync.RWMutex
	clients map[string]*BDTPolicyControl.APIClient

	cfgMu   sync.RWMutex
	configs map[string]*BDTPolicyControl.Configuration
}

func (s *npcfBdtService) newConfiguration(uri string) *BDTPolicyControl.Configuration {
	cfg := BDTPolicyControl.NewConfiguration()
	cfg.SetBasePath(uri)
	cfg.SetMetrics(sbi_metrics.SbiMetricHook)
	cfg.SetHTTPClient(http.DefaultClient)
	return cfg
}

func (s *npcfBdtService) getBdtClient(uri string) *BDTPolicyControl.APIClient {
	if uri == "" {
		return nil
	}

	s.mu.RLock()
	if client, ok := s.clients[uri]; ok {
		defer s.mu.RUnlock()
		return client
	}
	s.mu.RUnlock()

	client := BDTPolicyControl.NewAPIClient(s.newConfiguration(uri))

	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, dup := s.clients[uri]; dup {
		return existing
	}
	s.clients[uri] = client
	return client
}

// getBdtConfig caches a bare Configuration for the hand-built PATCH below.
func (s *npcfBdtService) getBdtConfig(uri string) *BDTPolicyControl.Configuration {
	if uri == "" {
		return nil
	}

	s.cfgMu.RLock()
	if cfg, ok := s.configs[uri]; ok {
		defer s.cfgMu.RUnlock()
		return cfg
	}
	s.cfgMu.RUnlock()

	cfg := s.newConfiguration(uri)

	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	if existing, dup := s.configs[uri]; dup {
		return existing
	}
	s.configs[uri] = cfg
	return cfg
}

// getPcfBdtUri returns the Npcf_BDTPolicyControl URI, discovered through the NRF on
// first use and cached in the NEF context.
func (s *npcfBdtService) getPcfBdtUri() (string, error) {
	uri := s.consumer.Context().PcfBdtUri()
	if uri == "" {
		localVarOptionals := NFDiscovery.SearchNFInstancesRequest{
			ServiceNames: []models.ServiceName{
				models.ServiceName_NPCF_BDTPOLICYCONTROL,
			},
		}
		_, sUri, err := s.consumer.SearchNFInstances(s.consumer.Config().NrfUri(),
			models.ServiceName_NPCF_BDTPOLICYCONTROL, models.NrfNfManagementNfType_PCF,
			models.NrfNfManagementNfType_NEF, &localVarOptionals)
		if err == nil {
			s.consumer.Context().SetPcfBdtUri(sUri)
		}
		return sUri, err
	}
	return uri, nil
}

// CreateBdtPolicy asks the PCF for candidate transfer policies.
//
// The returned bdtPolicyId is the PCF's own resource id, taken from the Location
// header, and is what a later selection has to be addressed to.
//
// 3GPP TS 29.554 clause 4.2.2 (Npcf_BDTPolicyControl Create).
func (s *npcfBdtService) CreateBdtPolicy(
	req *models.BdtReqData,
) (*models.BdtPolicy, string, *models.ProblemDetails, error) {
	if req == nil {
		return nil, "", nil, openapi.ReportError("nil BdtReqData")
	}

	uri, err := s.getPcfBdtUri()
	if err != nil {
		return nil, "", nil, err
	}
	client := s.getBdtClient(uri)
	if client == nil {
		return nil, "", nil, openapi.ReportError("could not initialize the BDTPolicyControl client")
	}

	ctx, _, err := s.consumer.Context().GetTokenCtx(models.ServiceName_NPCF_BDTPOLICYCONTROL,
		models.NrfNfManagementNfType_PCF)
	if err != nil {
		return nil, "", nil, err
	}

	rsp, errRsp := client.BDTPoliciesCollectionApi.CreateBDTPolicy(ctx,
		&BDTPolicyControl.CreateBDTPolicyRequest{BdtReqData: req})
	if errRsp != nil {
		switch apiErr := errRsp.(type) {
		case openapi.GenericOpenAPIError:
			switch errorModel := apiErr.Model().(type) {
			case BDTPolicyControl.CreateBDTPolicyError:
				return nil, "", &errorModel.ProblemDetails, nil
			case error:
				return nil, "", openapi.ProblemDetailsSystemFailure(errorModel.Error()), nil
			default:
				return nil, "", nil, openapi.ReportError("openapi error")
			}
		case error:
			return nil, "", openapi.ProblemDetailsSystemFailure(apiErr.Error()), nil
		default:
			return nil, "", nil, openapi.ReportError("server no response")
		}
	}
	if rsp == nil {
		return nil, "", nil, openapi.ReportError("empty response from PCF")
	}

	// The PCF's resource id is the last segment of the Location header.
	bdtPolicyID := rsp.Location
	if idx := strings.LastIndex(bdtPolicyID, "/"); idx >= 0 {
		bdtPolicyID = bdtPolicyID[idx+1:]
	}
	return &rsp.BdtPolicy, bdtPolicyID, nil, nil
}

// GetBdtPolicy reads a BDT policy back from the PCF.
//
// 3GPP TS 29.554 clause 4.2.3 (Npcf_BDTPolicyControl Get).
func (s *npcfBdtService) GetBdtPolicy(bdtPolicyID string) (
	*models.BdtPolicy, *models.ProblemDetails, error,
) {
	if bdtPolicyID == "" {
		return nil, nil, openapi.ReportError("empty bdtPolicyId")
	}

	uri, err := s.getPcfBdtUri()
	if err != nil {
		return nil, nil, err
	}
	client := s.getBdtClient(uri)
	if client == nil {
		return nil, nil, openapi.ReportError("could not initialize the BDTPolicyControl client")
	}

	ctx, _, err := s.consumer.Context().GetTokenCtx(models.ServiceName_NPCF_BDTPOLICYCONTROL,
		models.NrfNfManagementNfType_PCF)
	if err != nil {
		return nil, nil, err
	}

	rsp, errRsp := client.IndividualBDTPolicyDocumentApi.GetBDTPolicy(ctx,
		&BDTPolicyControl.GetBDTPolicyRequest{BdtPolicyId: &bdtPolicyID})
	if errRsp != nil {
		switch apiErr := errRsp.(type) {
		case openapi.GenericOpenAPIError:
			switch errorModel := apiErr.Model().(type) {
			case BDTPolicyControl.GetBDTPolicyError:
				return nil, &errorModel.ProblemDetails, nil
			case error:
				return nil, openapi.ProblemDetailsSystemFailure(errorModel.Error()), nil
			default:
				return nil, nil, openapi.ReportError("openapi error")
			}
		case error:
			return nil, openapi.ProblemDetailsSystemFailure(apiErr.Error()), nil
		default:
			return nil, nil, openapi.ReportError("server no response")
		}
	}
	if rsp == nil {
		return nil, nil, openapi.ReportError("empty response from PCF")
	}
	return &rsp.BdtPolicy, nil, nil
}

// SelectTransferPolicy tells the PCF which candidate transfer policy the AF chose,
// which is what makes the PCF write the decision to the UDR.
//
// The generated UpdateBDTPolicy client cannot be used. TS 29.554 has had two shapes
// for this body: the flat BdtPolicyDataPatch, {"selTransPolicyId": N}, and the newer
// PatchBdtPolicy wrapper, {"bdtPolData": {"selTransPolicyId": N}}. internal/lib/openapi
// v1.2.4 sends the wrapper; TOSSI Core's PCF decodes the flat form
// (bdtpolicy/api_individual_bdt_policy_document_routers.go). The failure is silent
// rather than loud: unmarshalling the wrapper into the flat struct succeeds and
// leaves selTransPolicyId at 0, so the PCF looks for transfer policy 0, never finds
// it, and answers 404 "Cannot find TransPolicyId[0]" - an error that points at the
// AF's choice instead of at the encoding.
//
// So the flat body is sent directly, over the same PrepareRequest/CallAPI path the
// generated code uses, which keeps TLS, the OAuth2 token in ctx and the metrics hook.
//
// 3GPP TS 29.554 clause 4.2.4 (Npcf_BDTPolicyControl Update).
func (s *npcfBdtService) SelectTransferPolicy(
	bdtPolicyID string, selTransPolicyID int32,
) (*models.BdtPolicy, *models.ProblemDetails, error) {
	if bdtPolicyID == "" {
		return nil, nil, openapi.ReportError("empty bdtPolicyId")
	}

	uri, err := s.getPcfBdtUri()
	if err != nil {
		return nil, nil, err
	}
	cfg := s.getBdtConfig(uri)
	if cfg == nil {
		return nil, nil, openapi.ReportError("could not initialize the BDTPolicyControl configuration")
	}

	ctx, _, err := s.consumer.Context().GetTokenCtx(models.ServiceName_NPCF_BDTPOLICYCONTROL,
		models.NrfNfManagementNfType_PCF)
	if err != nil {
		return nil, nil, err
	}

	path := cfg.BasePath() + "/bdtpolicies/" + url.PathEscape(bdtPolicyID)
	headers := map[string]string{
		"Content-Type": "application/merge-patch+json",
		"Accept":       "application/json, application/problem+json",
	}
	body := bdtPolicyDataPatch{SelTransPolicyId: selTransPolicyID}

	httpReq, err := openapi.PrepareRequest(ctx, cfg, path, http.MethodPatch, body,
		headers, url.Values{}, url.Values{}, "", "", nil)
	if err != nil {
		return nil, nil, err
	}

	rsp, err := openapi.CallAPI(cfg, httpReq)
	if err != nil {
		return nil, nil, err
	}
	if rsp == nil {
		return nil, nil, openapi.ReportError("no response from PCF")
	}
	defer func() {
		if closeErr := rsp.Body.Close(); closeErr != nil {
			logger.ConsumerLog.Warnw("PCF BDT policy response body could not be closed", "error", closeErr)
		}
	}()

	respBody, err := io.ReadAll(rsp.Body)
	if err != nil {
		return nil, nil, err
	}

	if rsp.StatusCode >= http.StatusOK && rsp.StatusCode < http.StatusMultipleChoices {
		policy := &models.BdtPolicy{}
		if len(respBody) > 0 {
			if err := openapi.Deserialize(policy, respBody, "application/json"); err != nil {
				return nil, nil, err
			}
		}
		return policy, nil, nil
	}

	logger.ConsumerLog.Warnw("PCF refused the transfer policy selection", "bdt_policy_id", bdtPolicyID, "status", rsp.StatusCode, "body", string(respBody))

	pd := &models.ProblemDetails{}
	if len(respBody) > 0 && openapi.Deserialize(pd, respBody, "application/json") == nil && pd.Status != 0 {
		return nil, pd, nil
	}
	return nil, &models.ProblemDetails{
		Status: int32(rsp.StatusCode),
		Title:  http.StatusText(rsp.StatusCode),
		Detail: string(respBody),
	}, nil
}
