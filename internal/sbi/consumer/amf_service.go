// SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
// SPDX-FileCopyrightText: 2026 TOSSI Foundation
// SPDX-License-Identifier: Apache-2.0

package consumer

import (
	"net/http"
	"sync"

	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi/amf/EventExposure"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi/models"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi/nrf/NFDiscovery"
	sbi_metrics "github.com/TOSSI-Foundation/tossi-nef/internal/lib/util/metrics/sbi"

	"github.com/TOSSI-Foundation/tossi-nef/internal/logger"
)

type namfService struct {
	consumer *Consumer

	mu      sync.RWMutex
	clients map[string]*EventExposure.APIClient
}

func (s *namfService) getEventExposureClient(uri string) *EventExposure.APIClient {
	if uri == "" {
		return nil
	}

	s.mu.RLock()

	client, ok := s.clients[uri]

	if ok {
		defer s.mu.RUnlock()
		return client
	}

	configuration := EventExposure.NewConfiguration()
	configuration.SetBasePath(uri)
	configuration.SetMetrics(sbi_metrics.SbiMetricHook)
	configuration.SetHTTPClient(http.DefaultClient)
	client = EventExposure.NewAPIClient(configuration)

	s.mu.RUnlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clients[uri] = client
	return client
}

// getAmfEvtsUri returns the Namf_EventExposure URI, discovering it through the
// NRF on first use and caching it in the NEF context.
func (s *namfService) getAmfEvtsUri() (string, error) {
	uri := s.consumer.Context().AmfEvtsUri()
	if uri == "" {
		localVarOptionals := NFDiscovery.SearchNFInstancesRequest{
			ServiceNames: []models.ServiceName{
				models.ServiceName_NAMF_EVTS,
			},
		}
		_, sUri, err := s.consumer.SearchNFInstances(s.consumer.Config().NrfUri(),
			models.ServiceName_NAMF_EVTS, models.NrfNfManagementNfType_AMF,
			models.NrfNfManagementNfType_NEF, &localVarOptionals)
		if err == nil {
			s.consumer.Context().SetAmfEvtsUri(sUri)
		}
		return sUri, err
	}
	return uri, nil
}

// CreateAmfEventSubscription subscribes to AMF events for one UE and returns the
// AMF's subscription id together with any reports it produced immediately.
//
// Note on what "immediately" buys us: the AMF evaluates events flagged
// ImmediateFlag at subscription time and returns those reports in the create
// response. That is the path this NEF relies on, because TOSSI Core's AMF has no
// outbound notification sender - it stores eventNotifyUri but never posts to it -
// so a subscription left open would never fire. The northbound MonitoringEvent
// API is therefore scoped to one-shot queries; see processor/monitoring.go.
//
// 3GPP TS 29.518 clause 5.3.2 (Namf_EventExposure Subscribe).
func (s *namfService) CreateAmfEventSubscription(
	sub *models.AmfEventSubscription,
) (*models.AmfCreatedEventSubscription, *models.ProblemDetails, error) {
	if sub == nil {
		return nil, nil, openapi.ReportError("nil subscription")
	}

	uri, err := s.getAmfEvtsUri()
	if err != nil {
		return nil, nil, err
	}
	client := s.getEventExposureClient(uri)
	if client == nil {
		return nil, nil, openapi.ReportError("could not initialize the EventExposure client")
	}

	ctx, _, err := s.consumer.Context().GetTokenCtx(models.ServiceName_NAMF_EVTS,
		models.NrfNfManagementNfType_AMF)
	if err != nil {
		return nil, nil, err
	}

	req := EventExposure.CreateSubscriptionRequest{
		AmfCreateEventSubscription: &models.AmfCreateEventSubscription{
			Subscription: sub,
		},
	}

	rsp, errRsp := client.SubscriptionsCollectionCollectionApi.CreateSubscription(ctx, &req)
	if errRsp != nil {
		switch apiErr := errRsp.(type) {
		case openapi.GenericOpenAPIError:
			switch errorModel := apiErr.Model().(type) {
			case EventExposure.CreateSubscriptionError:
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
		return nil, nil, openapi.ReportError("empty response from AMF")
	}
	return &rsp.AmfCreatedEventSubscription, nil, nil
}

// DeleteAmfEventSubscription removes an AMF event subscription.
//
// 3GPP TS 29.518 clause 5.3.2 (Namf_EventExposure Unsubscribe).
func (s *namfService) DeleteAmfEventSubscription(subscriptionID string) (*models.ProblemDetails, error) {
	if subscriptionID == "" {
		return nil, openapi.ReportError("empty subscriptionId")
	}

	uri, err := s.getAmfEvtsUri()
	if err != nil {
		return nil, err
	}
	client := s.getEventExposureClient(uri)
	if client == nil {
		return nil, openapi.ReportError("could not initialize the EventExposure client")
	}

	ctx, _, err := s.consumer.Context().GetTokenCtx(models.ServiceName_NAMF_EVTS,
		models.NrfNfManagementNfType_AMF)
	if err != nil {
		return nil, err
	}

	req := EventExposure.DeleteSubscriptionRequest{
		SubscriptionId: &subscriptionID,
	}

	if _, errRsp := client.IndividualSubscriptionDocumentApi.DeleteSubscription(ctx, &req); errRsp != nil {
		switch apiErr := errRsp.(type) {
		case openapi.GenericOpenAPIError:
			// TS 29.518 clause 5.3.2.3 answers Unsubscribe with 204, and the
			// generated client accepts only that - every other status, 2xx
			// included, falls through to an error with no model, which surfaces as
			// a bare "openapi error". TOSSI Core's AMF answers 200: the subscription
			// really is deleted (its handler logs "Handle Delete AMF Event
			// Subscription" and returns 200), so reporting a failure here would be
			// wrong and would leave the caller believing it had leaked state.
			//
			// Any 2xx on a DELETE means the resource is gone, so that is what is
			// acted on rather than the one status code the generator allowed.
			if apiErr.ErrorStatus >= http.StatusOK &&
				apiErr.ErrorStatus < http.StatusMultipleChoices {
				logger.ConsumerLog.Debugw("AMF answered DELETE subscription with, not the 204 TS 29.518 specifies; treating it as deleted", "subscription", subscriptionID, "error_status", apiErr.ErrorStatus)
				return nil, nil
			}
			switch errorModel := apiErr.Model().(type) {
			case EventExposure.DeleteSubscriptionError:
				return &errorModel.ProblemDetails, nil
			case error:
				return openapi.ProblemDetailsSystemFailure(errorModel.Error()), nil
			default:
				return nil, openapi.ReportError("openapi error")
			}
		case error:
			return openapi.ProblemDetailsSystemFailure(apiErr.Error()), nil
		default:
			return nil, openapi.ReportError("server no response")
		}
	}
	return nil, nil
}
