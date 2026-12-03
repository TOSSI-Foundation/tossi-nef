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

// Sensing service - 3GPP TS 29.522 clause 5.49
//
// {apiRoot}/3gpp-sensing/v1/{afId}/subscriptions[/{subscriptionId}]
func (s *Server) getSensingRoutes() []Route {
	return []Route{
		{Method: http.MethodGet, Pattern: "/:afID/subscriptions", APIFunc: s.apiGetSensingSubscriptions},
		{Method: http.MethodPost, Pattern: "/:afID/subscriptions", APIFunc: s.apiPostSensingSubscription},
		{Method: http.MethodGet, Pattern: "/:afID/subscriptions/:subID", APIFunc: s.apiGetIndividualSensingSubscription},
		{Method: http.MethodPut, Pattern: "/:afID/subscriptions/:subID", APIFunc: s.apiPutIndividualSensingSubscription},
		{Method: http.MethodPatch, Pattern: "/:afID/subscriptions/:subID", APIFunc: s.apiPatchIndividualSensingSubscription},
		{
			Method: http.MethodDelete, Pattern: "/:afID/subscriptions/:subID",
			APIFunc: s.apiDeleteIndividualSensingSubscription,
		},
	}
}

// decodeSensingBody reads a JSON body (application/json or, for PATCH,
// application/merge-patch+json as TS 29.122 5.2.1.2.3 uses), writing the
// error itself.
func decodeSensingBody(gc *gin.Context, out any) bool {
	reqBody, err := gc.GetRawData()
	if err != nil {
		logger.SBILog.Errorw("Request body could not be read", "error", err)
		pd := openapi.ProblemDetailsSystemFailure(err.Error())
		gc.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		gc.JSON(http.StatusInternalServerError, pd)
		return false
	}
	if err = openapi.Deserialize(out, reqBody, "application/json"); err != nil {
		logger.SBILog.Errorw("Request body could not be decoded", "error", err)
		pd := openapi.ProblemDetailsMalformedReqSyntax(err.Error())
		gc.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		gc.JSON(http.StatusBadRequest, pd)
		return false
	}
	return true
}

func (s *Server) apiGetSensingSubscriptions(gc *gin.Context) {
	s.Processor().GetSensingSubscriptions(gc, gc.Param("afID"))
}

func (s *Server) apiPostSensingSubscription(gc *gin.Context) {
	var sub processor.SensingSrvSubs
	if !decodeSensingBody(gc, &sub) {
		return
	}
	s.Processor().PostSensingSubscription(gc, gc.Param("afID"), &sub)
}

func (s *Server) apiGetIndividualSensingSubscription(gc *gin.Context) {
	s.Processor().GetIndividualSensingSubscription(gc, gc.Param("afID"), gc.Param("subID"))
}

func (s *Server) apiPutIndividualSensingSubscription(gc *gin.Context) {
	var sub processor.SensingSrvSubs
	if !decodeSensingBody(gc, &sub) {
		return
	}
	s.Processor().PutIndividualSensingSubscription(gc, gc.Param("afID"), gc.Param("subID"), &sub)
}

func (s *Server) apiPatchIndividualSensingSubscription(gc *gin.Context) {
	var patch processor.SensingSrvSubsPatch
	if !decodeSensingBody(gc, &patch) {
		return
	}
	s.Processor().PatchIndividualSensingSubscription(gc, gc.Param("afID"), gc.Param("subID"), &patch)
}

func (s *Server) apiDeleteIndividualSensingSubscription(gc *gin.Context) {
	s.Processor().DeleteIndividualSensingSubscription(gc, gc.Param("afID"), gc.Param("subID"))
}

func (s *Server) apiPostSensingNotification(gc *gin.Context) {
	var notif processor.SensingNotificationBody
	if !decodeSensingBody(gc, &notif) {
		return
	}
	s.Processor().SensingNotification(gc, gc.Param("nefSubID"), &notif)
}
