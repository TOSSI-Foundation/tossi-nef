// SPDX-FileCopyrightText: 2019 Communication Service/Software Laboratory, National Chiao Tung University (free5GC)
// SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
// SPDX-FileCopyrightText: 2026 TOSSI Foundation
// SPDX-License-Identifier: Apache-2.0

package sbi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"runtime/debug"
	"sync"
	"time"

	tossilog "github.com/TOSSI-Foundation/Tossi-libs/util/logger"
	"github.com/TOSSI-Foundation/tossi-nef/internal/logger"
	"github.com/TOSSI-Foundation/tossi-nef/internal/sbi/processor"
	nef_util "github.com/TOSSI-Foundation/tossi-nef/internal/util"
	"github.com/TOSSI-Foundation/tossi-nef/pkg/app"
	"github.com/TOSSI-Foundation/tossi-nef/pkg/factory"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi/models"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/util/httpwrapper"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/util/metrics"
	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
)

const (
	CorsConfigMaxAge = 86400
)

type nef interface {
	app.App
	Processor() *processor.Processor
}

type Server struct {
	nef

	httpServer *http.Server
	router     *gin.Engine
}

func NewServer(nef nef, tlsKeyLogPath string) (*Server, error) {
	s := &Server{
		nef: nef,
	}

	s.router = tossilog.NewGinWithZap(logger.GinLog)

	s.router.Use(metrics.InboundMetrics())

	// Callback endpoint: protected by OAuth2 middleware (callers must present
	// a valid nnef-callback Bearer token issued by NRF).
	callbackAuthCheck := nef_util.NewRouterAuthorizationCheck(models.ServiceName("nnef-callback"))
	callbackGroup := s.router.Group(factory.NefCallbackResUriPrefix)
	callbackGroup.Use(func(c *gin.Context) {
		callbackAuthCheck.Check(c, s.Context())
	})
	applyRoutes(callbackGroup, s.getCallbackRoutes())

	// All other route groups are mounted only when their service is declared in
	// ServiceList, and each group is protected by OAuth2 middleware.
	for _, service := range s.Config().ServiceList() {
		switch service.ServiceName {
		case factory.ServiceNefPfd:
			// nnef-pfdmanagement covers both the external AF-facing API
			// (/3gpp-pfd-management) and the SBI PFDF API (/nnef-pfdmanagement).
			authCheck := nef_util.NewRouterAuthorizationCheck(models.ServiceName_NNEF_PFDMANAGEMENT)

			pfdMngGroup := s.router.Group(factory.PfdMngResUriPrefix)
			pfdMngGroup.Use(func(c *gin.Context) {
				authCheck.Check(c, s.Context())
			})
			applyRoutes(pfdMngGroup, s.getPFDManagementRoutes())

			pfdFGroup := s.router.Group(factory.NefPfdMngResUriPrefix)
			pfdFGroup.Use(func(c *gin.Context) {
				authCheck.Check(c, s.Context())
			})
			applyRoutes(pfdFGroup, s.getPFDFRoutes())

		case factory.ServiceNefOam:
			authCheck := nef_util.NewRouterAuthorizationCheck(models.ServiceName(factory.ServiceNefOam))

			oamGroup := s.router.Group(factory.NefOamResUriPrefix)
			oamGroup.Use(func(c *gin.Context) {
				authCheck.Check(c, s.Context())
			})
			applyRoutes(oamGroup, s.getOamRoutes())

		case factory.ServiceCpProvisioning:
			// 3gpp-cp-parameter-provisioning is an AF-facing API (3GPP TS 29.122 5.10)
			authCheck := nef_util.NewRouterAuthorizationCheck(
				models.ServiceName(factory.ServiceCpProvisioning))
			cpGroup := s.router.Group(factory.CpProvisioningResUriPrefix)
			cpGroup.Use(func(c *gin.Context) {
				authCheck.Check(c, s.Context())
			})
			applyRoutes(cpGroup, s.getCpProvisioningRoutes())

		case factory.ServiceBdt:
			// 3gpp-bdt is an AF-facing API (3GPP TS 29.122 5.9)
			authCheck := nef_util.NewRouterAuthorizationCheck(
				models.ServiceName(factory.ServiceBdt))
			bdtGroup := s.router.Group(factory.BdtResUriPrefix)
			bdtGroup.Use(func(c *gin.Context) {
				authCheck.Check(c, s.Context())
			})
			applyRoutes(bdtGroup, s.getBdtRoutes())

		case factory.ServiceMonitoringEvent:
			// 3gpp-monitoring-event is an AF-facing API (3GPP TS 29.122 5.3)
			authCheck := nef_util.NewRouterAuthorizationCheck(
				models.ServiceName(factory.ServiceMonitoringEvent))
			monGroup := s.router.Group(factory.MonitoringEventResUriPrefix)
			monGroup.Use(func(c *gin.Context) {
				authCheck.Check(c, s.Context())
			})
			applyRoutes(monGroup, s.getMonitoringEventRoutes())

		case factory.ServiceAsSessWithQos:
			// 3gpp-as-session-with-qos is an AF-facing API (3GPP TS 29.122 4.4)
			authCheck := nef_util.NewRouterAuthorizationCheck(
				models.ServiceName(factory.ServiceAsSessWithQos))
			qosGroup := s.router.Group(factory.AsSessWithQosResUriPrefix)
			qosGroup.Use(func(c *gin.Context) {
				authCheck.Check(c, s.Context())
			})
			applyRoutes(qosGroup, s.getAsSessionWithQoSRoutes())

		case factory.ServiceSensing:
			// 3gpp-sensing is an AF-facing API (3GPP TS 29.522 5.49)
			authCheck := nef_util.NewRouterAuthorizationCheck(models.ServiceName(factory.ServiceSensing))
			senGroup := s.router.Group(factory.SensingResUriPrefix)
			senGroup.Use(func(c *gin.Context) {
				authCheck.Check(c, s.Context())
			})
			applyRoutes(senGroup, s.getSensingRoutes())

		case factory.ServiceTraffInflu:
			// 3gpp-traffic-influence is an AF-facing API (3GPP TS 29.522);
			authCheck := nef_util.NewRouterAuthorizationCheck(models.ServiceName_3GPP_TRAFFIC_INFLUENCE)
			tiGroup := s.router.Group(factory.TraffInfluResUriPrefix)
			tiGroup.Use(func(c *gin.Context) {
				authCheck.Check(c, s.Context())
			})
			applyRoutes(tiGroup, s.getTrafficInfluenceRoutes())
		}
	}

	s.router.Use(cors.New(cors.Config{
		AllowMethods: []string{"GET", "POST", "OPTIONS", "PUT", "PATCH", "DELETE"},
		AllowHeaders: []string{
			"Origin", "Content-Length", "Content-Type", "User-Agent",
			"Referrer", "Host", "Token", "X-Requested-With",
		},
		ExposeHeaders:    []string{"Content-Length"},
		AllowCredentials: true,
		AllowAllOrigins:  true,
		MaxAge:           CorsConfigMaxAge,
	}))

	bindAddr := s.Config().SbiBindingAddr()
	logger.SBILog.Infow("SBI server address", "addr", bindAddr)
	var err error
	if s.httpServer, err = httpwrapper.NewHttp2Server(bindAddr, tlsKeyLogPath, s.router); err != nil {
		logger.InitLog.Errorw("SBI server could not be set up", "error", err)
		return nil, err
	}

	return s, nil
}

func (s *Server) Run(wg *sync.WaitGroup) error {
	wg.Add(1)
	go s.startServer(wg)
	return nil
}

func (s *Server) Terminate() {
	const defaultShutdownTimeout time.Duration = 2 * time.Second

	if s.httpServer != nil {
		logger.SBILog.Infow("Stopping the SBI server", "addr", s.httpServer.Addr)
		toCtx, cancel := context.WithTimeout(context.Background(), defaultShutdownTimeout)
		defer cancel()
		if err := s.httpServer.Shutdown(toCtx); err != nil {
			logger.SBILog.Errorw("SBI server could not be closed", "error", err)
		}
	}
}

func (s *Server) startServer(wg *sync.WaitGroup) {
	defer func() {
		if p := recover(); p != nil {
			// Print stack for panic to log. Fatalf() will let program exit.
			logger.SBILog.Fatalw("Panic", "p", tossilog.Text(p), "stack", string(debug.Stack()))
			s.Terminate()
		}

		wg.Done()
	}()

	logger.SBILog.Infow("Starting the SBI server", "addr", s.httpServer.Addr)

	var err error

	scheme := s.Config().SbiScheme()
	switch scheme {
	case "http":
		err = s.httpServer.ListenAndServe()
	case "https":
		// TODO: use config file to config path
		err = s.httpServer.ListenAndServeTLS(s.Config().GetCertPemPath(), s.Config().GetCertKeyPath())
	default:
		err = fmt.Errorf("scheme [%s] is not supported", scheme)
	}

	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.SBILog.Errorw("SBI server stopped with an error", "error", err)
	}
	logger.SBILog.Warnw("SBI server stopped", "addr", s.httpServer.Addr)
}
