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

// Background Data Transfer - 3GPP TS 29.122 clause 5.9
//
// {apiRoot}/3gpp-bdt/v1/{scsAsId}/subscriptions[/{subscriptionId}]
func (s *Server) getBdtRoutes() []Route {
	return []Route{
		{
			Method:  http.MethodGet,
			Pattern: "/:scsAsID/subscriptions",
			APIFunc: s.apiGetBdtSubscriptions,
		},
		{
			Method:  http.MethodPost,
			Pattern: "/:scsAsID/subscriptions",
			APIFunc: s.apiPostBdtSubscription,
		},
		{
			Method:  http.MethodGet,
			Pattern: "/:scsAsID/subscriptions/:subID",
			APIFunc: s.apiGetIndividualBdtSubscription,
		},
		{
			Method:  http.MethodPut,
			Pattern: "/:scsAsID/subscriptions/:subID",
			APIFunc: s.apiPutIndividualBdtSubscription,
		},
		{
			Method:  http.MethodPatch,
			Pattern: "/:scsAsID/subscriptions/:subID",
			APIFunc: s.apiPatchIndividualBdtSubscription,
		},
		{
			Method:  http.MethodDelete,
			Pattern: "/:scsAsID/subscriptions/:subID",
			APIFunc: s.apiDeleteIndividualBdtSubscription,
		},
	}
}

// decodeBdtBody reads and deserialises a JSON body into out, writing the error
// response itself and returning ok=false on failure.
func decodeBdtBody(gc *gin.Context, out any) bool {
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

func (s *Server) apiGetBdtSubscriptions(gc *gin.Context) {
	s.Processor().GetBdtSubscriptions(gc, gc.Param("scsAsID"))
}

func (s *Server) apiPostBdtSubscription(gc *gin.Context) {
	var bdt processor.Bdt
	if !decodeBdtBody(gc, &bdt) {
		return
	}
	s.Processor().PostBdtSubscription(gc, gc.Param("scsAsID"), &bdt)
}

func (s *Server) apiGetIndividualBdtSubscription(gc *gin.Context) {
	s.Processor().GetIndividualBdtSubscription(gc, gc.Param("scsAsID"), gc.Param("subID"))
}

func (s *Server) apiPutIndividualBdtSubscription(gc *gin.Context) {
	var bdt processor.Bdt
	if !decodeBdtBody(gc, &bdt) {
		return
	}
	s.Processor().PutIndividualBdtSubscription(gc, gc.Param("scsAsID"), gc.Param("subID"), &bdt)
}

func (s *Server) apiPatchIndividualBdtSubscription(gc *gin.Context) {
	var patch processor.BdtPatch
	if !decodeBdtBody(gc, &patch) {
		return
	}
	s.Processor().PatchIndividualBdtSubscription(gc, gc.Param("scsAsID"), gc.Param("subID"), &patch)
}

func (s *Server) apiDeleteIndividualBdtSubscription(gc *gin.Context) {
	s.Processor().DeleteIndividualBdtSubscription(gc, gc.Param("scsAsID"), gc.Param("subID"))
}
