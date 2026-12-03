// SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
// SPDX-FileCopyrightText: 2026 TOSSI Foundation
// SPDX-License-Identifier: Apache-2.0

package sbi

import (
	"net/http"

	"github.com/TOSSI-Foundation/tossi-nef/internal/logger"
	"github.com/TOSSI-Foundation/tossi-nef/internal/sbi/processor"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/util/metrics/sbi"
	"github.com/gin-gonic/gin"
)

// Monitoring Event - 3GPP TS 29.122 clause 5.3
//
// {apiRoot}/3gpp-monitoring-event/v1/{scsAsId}/subscriptions[/{subscriptionId}]
func (s *Server) getMonitoringEventRoutes() []Route {
	return []Route{
		{
			Method:  http.MethodGet,
			Pattern: "/:scsAsID/subscriptions",
			APIFunc: s.apiGetMonitoringEventSubscriptions,
		},
		{
			Method:  http.MethodPost,
			Pattern: "/:scsAsID/subscriptions",
			APIFunc: s.apiPostMonitoringEventSubscription,
		},
		{
			Method:  http.MethodGet,
			Pattern: "/:scsAsID/subscriptions/:subID",
			APIFunc: s.apiGetIndividualMonitoringEventSubscription,
		},
		{
			Method:  http.MethodPut,
			Pattern: "/:scsAsID/subscriptions/:subID",
			APIFunc: s.apiPutIndividualMonitoringEventSubscription,
		},
		{
			Method:  http.MethodDelete,
			Pattern: "/:scsAsID/subscriptions/:subID",
			APIFunc: s.apiDeleteIndividualMonitoringEventSubscription,
		},
	}
}

// decodeMonSub reads and deserialises a MonitoringEventSubscription body, writing
// the error response itself and returning ok=false on failure.
func decodeMonSub(gc *gin.Context) (*processor.MonitoringEventSubscription, bool) {
	var monSub processor.MonitoringEventSubscription

	reqBody, err := gc.GetRawData()
	if err != nil {
		logger.SBILog.Errorw("Request body could not be read", "error", err)
		pd := openapi.ProblemDetailsSystemFailure(err.Error())
		gc.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		gc.JSON(http.StatusInternalServerError, pd)
		return nil, false
	}

	if err = openapi.Deserialize(&monSub, reqBody, "application/json"); err != nil {
		logger.SBILog.Errorw("Request body could not be decoded", "error", err)
		pd := openapi.ProblemDetailsMalformedReqSyntax(err.Error())
		gc.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		gc.JSON(http.StatusBadRequest, pd)
		return nil, false
	}
	return &monSub, true
}

func (s *Server) apiGetMonitoringEventSubscriptions(gc *gin.Context) {
	s.Processor().GetMonitoringEventSubscriptions(gc, gc.Param("scsAsID"))
}

func (s *Server) apiPostMonitoringEventSubscription(gc *gin.Context) {
	monSub, ok := decodeMonSub(gc)
	if !ok {
		return
	}
	s.Processor().PostMonitoringEventSubscription(gc, gc.Param("scsAsID"), monSub)
}

func (s *Server) apiGetIndividualMonitoringEventSubscription(gc *gin.Context) {
	s.Processor().GetIndividualMonitoringEventSubscription(
		gc, gc.Param("scsAsID"), gc.Param("subID"))
}

func (s *Server) apiPutIndividualMonitoringEventSubscription(gc *gin.Context) {
	monSub, ok := decodeMonSub(gc)
	if !ok {
		return
	}
	s.Processor().PutIndividualMonitoringEventSubscription(
		gc, gc.Param("scsAsID"), gc.Param("subID"), monSub)
}

func (s *Server) apiDeleteIndividualMonitoringEventSubscription(gc *gin.Context) {
	s.Processor().DeleteIndividualMonitoringEventSubscription(
		gc, gc.Param("scsAsID"), gc.Param("subID"))
}
