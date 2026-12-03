// SPDX-FileCopyrightText: 2019 Communication Service/Software Laboratory, National Chiao Tung University (free5GC)
// SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
// SPDX-FileCopyrightText: 2026 TOSSI Foundation
// SPDX-License-Identifier: Apache-2.0

package consumer

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	nef_context "github.com/TOSSI-Foundation/tossi-nef/internal/context"
	"github.com/TOSSI-Foundation/tossi-nef/internal/logger"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi/models"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi/nrf/NFDiscovery"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi/nrf/NFManagement"
	sbi_metrics "github.com/TOSSI-Foundation/tossi-nef/internal/lib/util/metrics/sbi"
)

const (
	RetryRegisterNrfDuration = 2 * time.Second
)

var serviceNfType map[models.ServiceName]models.NrfNfManagementNfType

func init() {
	serviceNfType = make(map[models.ServiceName]models.NrfNfManagementNfType)
	serviceNfType[models.ServiceName_NNRF_NFM] = models.NrfNfManagementNfType_NRF
	serviceNfType[models.ServiceName_NNRF_DISC] = models.NrfNfManagementNfType_NRF
	serviceNfType[models.ServiceName_NUDM_SDM] = models.NrfNfManagementNfType_UDM
	serviceNfType[models.ServiceName_NUDM_UECM] = models.NrfNfManagementNfType_UDM
	serviceNfType[models.ServiceName_NUDM_UEAU] = models.NrfNfManagementNfType_UDM
	serviceNfType[models.ServiceName_NUDM_EE] = models.NrfNfManagementNfType_UDM
	serviceNfType[models.ServiceName_NUDM_PP] = models.NrfNfManagementNfType_UDM
	serviceNfType[models.ServiceName_NAMF_COMM] = models.NrfNfManagementNfType_AMF
	serviceNfType[models.ServiceName_NAMF_EVTS] = models.NrfNfManagementNfType_AMF
	serviceNfType[models.ServiceName_NAMF_MT] = models.NrfNfManagementNfType_AMF
	serviceNfType[models.ServiceName_NAMF_LOC] = models.NrfNfManagementNfType_AMF
	serviceNfType[models.ServiceName_NSMF_PDUSESSION] = models.NrfNfManagementNfType_SMF
	serviceNfType[models.ServiceName_NSMF_EVENT_EXPOSURE] = models.NrfNfManagementNfType_SMF
	serviceNfType[models.ServiceName_NAUSF_AUTH] = models.NrfNfManagementNfType_AUSF
	serviceNfType[models.ServiceName_NAUSF_SORPROTECTION] = models.NrfNfManagementNfType_AUSF
	serviceNfType[models.ServiceName_NAUSF_UPUPROTECTION] = models.NrfNfManagementNfType_AUSF
	serviceNfType[models.ServiceName_NNEF_PFDMANAGEMENT] = models.NrfNfManagementNfType_NEF
	serviceNfType[models.ServiceName_NPCF_AM_POLICY_CONTROL] = models.NrfNfManagementNfType_PCF
	serviceNfType[models.ServiceName_NPCF_SMPOLICYCONTROL] = models.NrfNfManagementNfType_PCF
	serviceNfType[models.ServiceName_NPCF_POLICYAUTHORIZATION] = models.NrfNfManagementNfType_PCF
	serviceNfType[models.ServiceName_NPCF_BDTPOLICYCONTROL] = models.NrfNfManagementNfType_PCF
	serviceNfType[models.ServiceName_NPCF_EVENTEXPOSURE] = models.NrfNfManagementNfType_PCF
	serviceNfType[models.ServiceName_NPCF_UE_POLICY_CONTROL] = models.NrfNfManagementNfType_PCF
	serviceNfType[models.ServiceName_NSMSF_SMS] = models.NrfNfManagementNfType_SMSF
	serviceNfType[models.ServiceName_NNSSF_NSSELECTION] = models.NrfNfManagementNfType_NSSF
	serviceNfType[models.ServiceName_NNSSF_NSSAIAVAILABILITY] = models.NrfNfManagementNfType_NSSF
	serviceNfType[models.ServiceName_NUDR_DR] = models.NrfNfManagementNfType_UDR
	serviceNfType[models.ServiceName_NLMF_LOC] = models.NrfNfManagementNfType_LMF
	serviceNfType[models.ServiceName_N5G_EIR_EIC] = models.NrfNfManagementNfType__5_G_EIR
	serviceNfType[models.ServiceName_NBSF_MANAGEMENT] = models.NrfNfManagementNfType_BSF
	serviceNfType[models.ServiceName_NCHF_SPENDINGLIMITCONTROL] = models.NrfNfManagementNfType_CHF
	serviceNfType[models.ServiceName_NCHF_CONVERGEDCHARGING] = models.NrfNfManagementNfType_CHF
	serviceNfType[models.ServiceName_NNWDAF_EVENTSSUBSCRIPTION] = models.NrfNfManagementNfType_NWDAF
	serviceNfType[models.ServiceName_NNWDAF_ANALYTICSINFO] = models.NrfNfManagementNfType_NWDAF
}

type nnrfService struct {
	consumer *Consumer

	nfDiscMu      sync.RWMutex
	nfDiscClients map[string]*NFDiscovery.APIClient

	nfMngmntMu      sync.RWMutex
	nfMngmntClients map[string]*NFManagement.APIClient
}

func (s *nnrfService) getNFDiscoveryClient(uri string) *NFDiscovery.APIClient {
	s.nfDiscMu.RLock()
	if client, ok := s.nfDiscClients[uri]; ok {
		defer s.nfDiscMu.RUnlock()
		return client
	} else {
		configuration := NFDiscovery.NewConfiguration()
		configuration.SetBasePath(uri)
		configuration.SetMetrics(sbi_metrics.SbiMetricHook)
		configuration.SetHTTPClient(http.DefaultClient)
		cli := NFDiscovery.NewAPIClient(configuration)

		s.nfDiscMu.RUnlock()
		s.nfDiscMu.Lock()
		defer s.nfDiscMu.Unlock()
		s.nfDiscClients[uri] = cli
		return cli
	}
}

func (s *nnrfService) getNFManagementClient(uri string) *NFManagement.APIClient {
	s.nfMngmntMu.RLock()
	if client, ok := s.nfMngmntClients[uri]; ok {
		defer s.nfMngmntMu.RUnlock()
		return client
	} else {
		configuration := NFManagement.NewConfiguration()
		configuration.SetBasePath(uri)
		configuration.SetMetrics(sbi_metrics.SbiMetricHook)
		cli := NFManagement.NewAPIClient(configuration)

		s.nfMngmntMu.RUnlock()
		s.nfMngmntMu.Lock()
		defer s.nfMngmntMu.Unlock()
		s.nfMngmntClients[uri] = cli
		return cli
	}
}

func (s *nnrfService) RegisterNFInstance(ctx context.Context, nefCtx *nef_context.NefContext) (
	resourceNrfUri string, retrieveNfInstanceId string, err error,
) {
	nfInstID := s.consumer.Context().NfInstID()
	nfProfile, err := s.buildNfProfile()
	if err != nil {
		return "", "", fmt.Errorf("failed to build NRF profile: %+v", err)
	}
	client := s.getNFManagementClient(s.consumer.Config().NrfUri())

	var nf models.NrfNfManagementNfProfile
	var res *NFManagement.RegisterNFInstanceResponse
	finish := false
	for !finish {
		select {
		case <-ctx.Done():
			return "", "", fmt.Errorf("registration cancelled due to context cancellation")
		default:
			req := &NFManagement.RegisterNFInstanceRequest{
				NfInstanceID:             &nfInstID,
				NrfNfManagementNfProfile: nfProfile,
			}

			res, err = client.NFInstanceIDDocumentApi.RegisterNFInstance(ctx, req)
			if err != nil || res == nil {
				logger.ConsumerLog.Warnw("NRF registration failed", "error", err.Error())
				time.Sleep(RetryRegisterNrfDuration)
				continue
			}

			resourceUri := res.Location
			resourceNrfUri, _, _ = strings.Cut(resourceUri, "/nnrf-nfm/")
			retrieveNfInstanceId = resourceUri[strings.LastIndex(resourceUri, "/")+1:]
			nf = res.NrfNfManagementNfProfile

			oauth2 := false
			if nf.CustomInfo != nil {
				v, ok := nf.CustomInfo["oauth2"].(bool)
				if ok {
					oauth2 = v
					logger.MainLog.Infow("OAuth2 setting received from the NRF", "oauth2", oauth2)
				}
			}
			s.consumer.Context().OAuth2Required = oauth2
			if oauth2 && s.consumer.Context().Config().NrfCertPem() == "" {
				logger.CfgLog.Errorw("OAuth2 is on but no nrfCertPem is configured")
			}
			finish = true
		}
	}
	return resourceNrfUri, retrieveNfInstanceId, err
}

// DefaultNfHeartbeatInterval is how often the NEF renews its NF profile when the
// NRF does not say. It is deliberately well under the shortest expiry observed in
// the field: TOSSI Core's NRF prunes a non-heartbeating profile after about 240 s, so
// 30 s leaves room for several retries before the profile is lost.
const DefaultNfHeartbeatInterval = 30 * time.Second

// UpdateNFInstance renews the NEF's NF profile in the NRF - an NF heartbeat.
//
// Without this the NEF registers once and then silently disappears: an NRF that
// implements profile expiry (TOSSI Core sets nfProfileExpiryEnable) prunes any profile
// whose NF stops checking in. Nothing the NEF *initiates* breaks when that happens,
// because it caches the URIs it discovered, which is exactly why the problem is easy
// to miss - what breaks is every other NF's ability to discover the NEF. An SMF then
// cannot find nnef-pfdmanagement to deliver a PFD change notification.
//
// The returned profile is the NRF's answer; its heartBeatTimer, when non-zero, is the
// interval the NRF wants and overrides the default above.
//
// 3GPP TS 29.510 clause 5.2.2.3 (NFUpdate, "NF heartbeat" in clause 6.1.6.2.6).
func (s *nnrfService) UpdateNFInstance() (*models.NrfNfManagementNfProfile, *models.ProblemDetails, error) {
	nfInstID := s.consumer.Context().NfInstID()
	if nfInstID == "" {
		return nil, nil, openapi.ReportError("no NF instance id to heartbeat with")
	}

	client := s.getNFManagementClient(s.consumer.Config().NrfUri())
	if client == nil {
		return nil, nil, openapi.ReportError("could not initialize the NFManagement client")
	}

	ctx, _, err := s.consumer.Context().GetTokenCtx(models.ServiceName_NNRF_NFM,
		models.NrfNfManagementNfType_NRF)
	if err != nil {
		return nil, nil, err
	}

	req := &NFManagement.UpdateNFInstanceRequest{
		NfInstanceID: &nfInstID,
		PatchItem: []models.PatchItem{
			{
				Op:    models.PatchOperation_REPLACE,
				Path:  "/nfStatus",
				Value: models.NrfNfManagementNfStatus_REGISTERED,
			},
		},
	}

	rsp, errRsp := client.NFInstanceIDDocumentApi.UpdateNFInstance(ctx, req)
	if errRsp != nil {
		switch apiErr := errRsp.(type) {
		case openapi.GenericOpenAPIError:
			switch errorModel := apiErr.Model().(type) {
			case NFManagement.UpdateNFInstanceError:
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
		return nil, nil, openapi.ReportError("empty response from NRF")
	}
	return &rsp.NrfNfManagementNfProfile, nil, nil
}

func (s *nnrfService) buildNfProfile() (
	profile *models.NrfNfManagementNfProfile, err error,
) {
	profile = &models.NrfNfManagementNfProfile{}

	profile.NfInstanceId = s.consumer.Context().NfInstID()
	profile.NfType = models.NrfNfManagementNfType_NEF
	profile.NfStatus = models.NrfNfManagementNfStatus_REGISTERED

	cfg := s.consumer.Config()
	profile.Ipv4Addresses = append(profile.Ipv4Addresses, cfg.SbiRegisterIP())
	nfServices := cfg.NFServices()
	if len(nfServices) == 0 {
		return nil, fmt.Errorf("buildNfProfile err: NFServices is Empty")
	}
	profile.NfServices = nfServices
	return profile, nil
}

func (s *nnrfService) DeregisterNFInstance() (problemDetails *models.ProblemDetails, err error) {
	logger.ConsumerLog.Infow("Deregistering from the NRF")

	ctx, pd, err := s.consumer.Context().GetTokenCtx(models.ServiceName_NNRF_NFM, models.NrfNfManagementNfType_NEF)
	if err != nil {
		return pd, err
	}

	client := s.getNFManagementClient(s.consumer.Config().NrfUri())

	nfInstanceId := s.consumer.Context().NfInstID()
	req := &NFManagement.DeregisterNFInstanceRequest{
		NfInstanceID: &nfInstanceId,
	}

	_, err = client.NFInstanceIDDocumentApi.DeregisterNFInstance(ctx, req)
	if err != nil {
		switch apiErr := err.(type) {
		// API error
		case openapi.GenericOpenAPIError:
			switch errModel := apiErr.Model().(type) {
			case NFManagement.DeregisterNFInstanceError:
				problemDetails = &errModel.ProblemDetails
			case error:
				problemDetails = openapi.ProblemDetailsSystemFailure(errModel.Error())
			default:
				err = openapi.ReportError("openapi error")
			}
		case error:
			problemDetails = openapi.ProblemDetailsSystemFailure(apiErr.Error())
		default:
			err = openapi.ReportError("server no response")
		}
	}
	return problemDetails, err
}

func (s *nnrfService) SearchNFInstances(nrfUri string, srvName models.ServiceName, targetNfType,
	requestNfType models.NrfNfManagementNfType, param *NFDiscovery.SearchNFInstancesRequest,
) (*models.NrfNfDiscoveryNfProfile, string, error) {
	client := s.getNFDiscoveryClient(nrfUri)

	if client == nil {
		return nil, "", openapi.ReportError("nrf not found")
	}

	ctx, _, err := s.consumer.Context().GetTokenCtx(models.ServiceName_NNRF_DISC, models.NrfNfManagementNfType_NRF)
	if err != nil {
		return nil, "", err
	}

	param.TargetNfType = &targetNfType
	param.RequesterNfType = &requestNfType
	res, err := client.NFInstancesStoreApi.SearchNFInstances(ctx, param)
	var result *models.SearchResult
	if err != nil {
		logger.ConsumerLog.Errorw("NF discovery at the NRF failed", "error", err)
		return nil, "", err
	}
	if res != nil {
		result = &res.SearchResult
	}

	nfProf, uri, err := getProfileAndUri(result, srvName)
	if err != nil {
		logger.ConsumerLog.Errorw("NF discovery result has no usable profile", "error", err)
		return nil, "", err
	}
	return nfProf, uri, nil
}

func getProfileAndUri(resp *models.SearchResult, srvName models.ServiceName) (
	*models.NrfNfDiscoveryNfProfile, string, error,
) {
	// select the first ServiceName
	// TODO: select base on other info
	var profile *models.NrfNfDiscoveryNfProfile
	var uri string
	for _, nfProfile := range resp.NfInstances {
		profile = &nfProfile
		uri = searchNFServiceUri(nfProfile, srvName, models.NfServiceStatus_REGISTERED)
		if uri != "" {
			break
		}
	}
	if uri == "" {
		return nil, "", fmt.Errorf("no uri for %s found", srvName)
	}
	return profile, uri, nil
}

// searchNFServiceUri returns NF Uri derived from NfProfile with corresponding service
func searchNFServiceUri(nfProfile models.NrfNfDiscoveryNfProfile, serviceName models.ServiceName,
	nfServiceStatus models.NfServiceStatus,
) string {
	if nfProfile.NfServices == nil {
		return ""
	}

	nfUri := ""
	for _, service := range nfProfile.NfServices {
		if service.ServiceName == serviceName && service.NfServiceStatus == nfServiceStatus {
			// An FQDN identifies the host but not the port, and TS 29.510 keeps the
			// port in the service's ipEndPoints whichever way the host is given. So
			// the port has to be carried over here rather than dropped: without it
			// every discovery of an FQDN-registered NF resolves to the scheme
			// default, and an SBI on 29518 is dialled on 443.
			//
			// This is easy to miss because most NFs register an ipv4Address
			// and no fqdn, so they take the ipEndPoints branch below - which does
			// append the port - and appear to work. TOSSI Core's AMF registers
			// "fqdn": "amf" with "ipEndPoints": [{"port": 29518}], and only then
			// does the omission show.
			port := serviceEndPointPort(service)
			if service.Fqdn != "" {
				nfUri = uriFromHost(service.Scheme, service.Fqdn, port)
			} else if nfProfile.Fqdn != "" {
				nfUri = uriFromHost(service.Scheme, nfProfile.Fqdn, port)
			} else if service.ApiPrefix != "" {
				u, err := url.Parse(service.ApiPrefix)
				if err != nil {
					return nfUri
				}
				nfUri = u.Scheme + "://" + u.Host
			} else if service.IpEndPoints != nil {
				point := (service.IpEndPoints)[0]
				if point.Ipv4Address != "" {
					nfUri = getUriFromIpEndPoint(service.Scheme, point.Ipv4Address, point.Port)
				} else if len(nfProfile.Ipv4Addresses) != 0 {
					nfUri = getUriFromIpEndPoint(service.Scheme, nfProfile.Ipv4Addresses[0], point.Port)
				}
			}
		}
		if nfUri != "" {
			break
		}
	}

	return nfUri
}

// serviceEndPointPort returns the port an NF service listens on, or 0 when the
// profile does not say.
func serviceEndPointPort(service models.NrfNfDiscoveryNfService) int32 {
	for _, point := range service.IpEndPoints {
		if point.Port != 0 {
			return point.Port
		}
	}
	return 0
}

// uriFromHost joins a scheme, a host and a port. A zero port is left off, so the
// scheme's default applies - which is what an NF profile carrying no port means.
func uriFromHost(scheme models.UriScheme, host string, port int32) string {
	if port == 0 {
		return string(scheme) + "://" + host
	}
	return string(scheme) + "://" + host + ":" + strconv.Itoa(int(port))
}

func getUriFromIpEndPoint(scheme models.UriScheme, ipv4Address string, port int32) string {
	uri := ""
	if port != 0 {
		uri = string(scheme) + "://" + ipv4Address + ":" + strconv.Itoa(int(port))
	} else {
		switch scheme {
		case models.UriScheme_HTTP:
			uri = string(scheme) + "://" + ipv4Address + ":80"
		case models.UriScheme_HTTPS:
			uri = string(scheme) + "://" + ipv4Address + ":443"
		}
	}
	return uri
}
