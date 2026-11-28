package sbi

import (
	"net/http"

	"github.com/TOSSI-Foundation/tossi-nef/internal/logger"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi/models"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/util/metrics/sbi"
	"github.com/gin-gonic/gin"
)

func (s *Server) getPFDFRoutes() []Route {
	return []Route{
		{
			Method:  http.MethodGet,
			Pattern: "/applications",
			APIFunc: s.apiGetApplicationsPFD,
		},
		{
			Method:  http.MethodGet,
			Pattern: "/applications/:appID",
			APIFunc: s.apiGetIndividualApplicationPFD,
		},
		{
			Method:  http.MethodPost,
			Pattern: "/subscriptions",
			APIFunc: s.apiPostPFDSubscriptions,
		},
		{
			Method:  http.MethodDelete,
			Pattern: "/subscriptions/:subID",
			APIFunc: s.apiDeleteIndividualPFDSubscription,
		},
	}
}

func (s *Server) apiGetApplicationsPFD(gc *gin.Context) {
	// TODO: support URI query parameters: supported-features
	s.Processor().GetApplicationsPFD(gc, gc.QueryArray("application-ids"))
}

func (s *Server) apiGetIndividualApplicationPFD(gc *gin.Context) {
	// TODO: support URI query parameters: supported-features
	s.Processor().GetIndividualApplicationPFD(gc, gc.Param("appID"))
}

func (s *Server) apiPostPFDSubscriptions(gc *gin.Context) {
	var pfdSubsc models.PfdSubscription
	reqBody, err := gc.GetRawData()
	if err != nil {
		logger.SBILog.Errorw("Request body could not be read", "error", err)
		pd := openapi.ProblemDetailsSystemFailure(err.Error())
		gc.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		gc.JSON(http.StatusInternalServerError, pd)
		return
	}

	err = openapi.Deserialize(&pfdSubsc, reqBody, "application/json")
	if err != nil {
		logger.SBILog.Errorw("Request body could not be decoded", "error", err)
		pd := openapi.ProblemDetailsMalformedReqSyntax(err.Error())
		gc.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		gc.JSON(http.StatusBadRequest, pd)
		return
	}

	s.Processor().PostPFDSubscriptions(gc, &pfdSubsc)
}

func (s *Server) apiDeleteIndividualPFDSubscription(gc *gin.Context) {
	s.Processor().DeleteIndividualPFDSubscription(gc, gc.Param("subID"))
}
