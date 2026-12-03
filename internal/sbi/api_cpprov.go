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

// CP Parameter Provisioning - 3GPP TS 29.122 clause 5.10
//
// {apiRoot}/3gpp-cp-parameter-provisioning/v1/{scsAsId}/subscriptions[/{subscriptionId}]
func (s *Server) getCpProvisioningRoutes() []Route {
	return []Route{
		{
			Method:  http.MethodGet,
			Pattern: "/:scsAsID/subscriptions",
			APIFunc: s.apiGetCpProvisioningSubscriptions,
		},
		{
			Method:  http.MethodPost,
			Pattern: "/:scsAsID/subscriptions",
			APIFunc: s.apiPostCpProvisioningSubscription,
		},
		{
			Method:  http.MethodGet,
			Pattern: "/:scsAsID/subscriptions/:subID",
			APIFunc: s.apiGetIndividualCpProvisioningSubscription,
		},
		{
			Method:  http.MethodPut,
			Pattern: "/:scsAsID/subscriptions/:subID",
			APIFunc: s.apiPutIndividualCpProvisioningSubscription,
		},
		{
			Method:  http.MethodDelete,
			Pattern: "/:scsAsID/subscriptions/:subID",
			APIFunc: s.apiDeleteIndividualCpProvisioningSubscription,
		},
	}
}

// decodeCpInfo reads and deserialises a CpInfo body, writing the error response
// itself and returning ok=false on failure.
func decodeCpInfo(gc *gin.Context) (*processor.CpInfo, bool) {
	var cpInfo processor.CpInfo

	reqBody, err := gc.GetRawData()
	if err != nil {
		logger.SBILog.Errorw("Request body could not be read", "error", err)
		pd := openapi.ProblemDetailsSystemFailure(err.Error())
		gc.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		gc.JSON(http.StatusInternalServerError, pd)
		return nil, false
	}

	if err = openapi.Deserialize(&cpInfo, reqBody, "application/json"); err != nil {
		logger.SBILog.Errorw("Request body could not be decoded", "error", err)
		pd := openapi.ProblemDetailsMalformedReqSyntax(err.Error())
		gc.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		gc.JSON(http.StatusBadRequest, pd)
		return nil, false
	}
	return &cpInfo, true
}

func (s *Server) apiGetCpProvisioningSubscriptions(gc *gin.Context) {
	s.Processor().GetCpProvisioningSubscriptions(gc, gc.Param("scsAsID"))
}

func (s *Server) apiPostCpProvisioningSubscription(gc *gin.Context) {
	cpInfo, ok := decodeCpInfo(gc)
	if !ok {
		return
	}
	s.Processor().PostCpProvisioningSubscription(gc, gc.Param("scsAsID"), cpInfo)
}

func (s *Server) apiGetIndividualCpProvisioningSubscription(gc *gin.Context) {
	s.Processor().GetIndividualCpProvisioningSubscription(
		gc, gc.Param("scsAsID"), gc.Param("subID"))
}

func (s *Server) apiPutIndividualCpProvisioningSubscription(gc *gin.Context) {
	cpInfo, ok := decodeCpInfo(gc)
	if !ok {
		return
	}
	s.Processor().PutIndividualCpProvisioningSubscription(
		gc, gc.Param("scsAsID"), gc.Param("subID"), cpInfo)
}

func (s *Server) apiDeleteIndividualCpProvisioningSubscription(gc *gin.Context) {
	s.Processor().DeleteIndividualCpProvisioningSubscription(
		gc, gc.Param("scsAsID"), gc.Param("subID"))
}
