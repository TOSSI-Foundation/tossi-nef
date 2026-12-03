// SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
// SPDX-FileCopyrightText: 2026 TOSSI Foundation
// SPDX-License-Identifier: Apache-2.0

package sbi

import (
	"net/http"

	"github.com/TOSSI-Foundation/tossi-nef/internal/logger"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi/models"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/util/metrics/sbi"
	"github.com/gin-gonic/gin"
)

// AsSessionWithQoS - 3GPP TS 29.122 clause 4.4
//
// Resource structure: {apiRoot}/3gpp-as-session-with-qos/v1/{scsAsId}/subscriptions[/{subscriptionId}]
func (s *Server) getAsSessionWithQoSRoutes() []Route {
	return []Route{
		{
			Method:  http.MethodGet,
			Pattern: "/:scsAsID/subscriptions",
			APIFunc: s.apiGetAsSessionWithQoSSubscriptions,
		},
		{
			Method:  http.MethodPost,
			Pattern: "/:scsAsID/subscriptions",
			APIFunc: s.apiPostAsSessionWithQoSSubscription,
		},
		{
			Method:  http.MethodGet,
			Pattern: "/:scsAsID/subscriptions/:subID",
			APIFunc: s.apiGetIndividualAsSessionWithQoSSubscription,
		},
		{
			Method:  http.MethodPut,
			Pattern: "/:scsAsID/subscriptions/:subID",
			APIFunc: s.apiPutIndividualAsSessionWithQoSSubscription,
		},
		{
			Method:  http.MethodDelete,
			Pattern: "/:scsAsID/subscriptions/:subID",
			APIFunc: s.apiDeleteIndividualAsSessionWithQoSSubscription,
		},
	}
}

// decodeQosSub reads and deserialises an AsSessionWithQoSSubscription request
// body, writing the error response itself and returning ok=false on failure.
func decodeQosSub(gc *gin.Context) (*models.AsSessionWithQoSSubscription, bool) {
	var qosSub models.AsSessionWithQoSSubscription

	reqBody, err := gc.GetRawData()
	if err != nil {
		logger.SBILog.Errorw("Request body could not be read", "error", err)
		pd := openapi.ProblemDetailsSystemFailure(err.Error())
		gc.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		gc.JSON(http.StatusInternalServerError, pd)
		return nil, false
	}

	if err = openapi.Deserialize(&qosSub, reqBody, "application/json"); err != nil {
		logger.SBILog.Errorw("Request body could not be decoded", "error", err)
		pd := openapi.ProblemDetailsMalformedReqSyntax(err.Error())
		gc.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		gc.JSON(http.StatusBadRequest, pd)
		return nil, false
	}
	return &qosSub, true
}

func (s *Server) apiGetAsSessionWithQoSSubscriptions(gc *gin.Context) {
	s.Processor().GetAsSessionWithQoSSubscriptions(gc, gc.Param("scsAsID"))
}

func (s *Server) apiPostAsSessionWithQoSSubscription(gc *gin.Context) {
	qosSub, ok := decodeQosSub(gc)
	if !ok {
		return
	}
	s.Processor().PostAsSessionWithQoSSubscription(gc, gc.Param("scsAsID"), qosSub)
}

func (s *Server) apiGetIndividualAsSessionWithQoSSubscription(gc *gin.Context) {
	s.Processor().GetIndividualAsSessionWithQoSSubscription(
		gc, gc.Param("scsAsID"), gc.Param("subID"))
}

func (s *Server) apiPutIndividualAsSessionWithQoSSubscription(gc *gin.Context) {
	qosSub, ok := decodeQosSub(gc)
	if !ok {
		return
	}
	s.Processor().PutIndividualAsSessionWithQoSSubscription(
		gc, gc.Param("scsAsID"), gc.Param("subID"), qosSub)
}

func (s *Server) apiDeleteIndividualAsSessionWithQoSSubscription(gc *gin.Context) {
	s.Processor().DeleteIndividualAsSessionWithQoSSubscription(
		gc, gc.Param("scsAsID"), gc.Param("subID"))
}
