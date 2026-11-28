package consumer

import (
	"github.com/TOSSI-Foundation/tossi-nef/internal/logger"
	"github.com/TOSSI-Foundation/tossi-nef/pkg/app"
	"github.com/free5gc/openapi"
	"github.com/free5gc/openapi/amf/EventExposure"
	"github.com/free5gc/openapi/nrf/NFDiscovery"
	"github.com/free5gc/openapi/nrf/NFManagement"
	"github.com/free5gc/openapi/pcf/BDTPolicyControl"
	"github.com/free5gc/openapi/pcf/PolicyAuthorization"
	"github.com/free5gc/openapi/udm/ParameterProvision"
	"github.com/free5gc/openapi/udm/SubscriberDataManagement"
	"github.com/free5gc/openapi/udr/DataRepository"
)

type nef interface {
	app.App
}

type Consumer struct {
	nef

	// consumer services
	*nnrfService
	*npcfService
	*npcfBdtService
	*nudrService
	*nudmService
	*namfService
}

func NewConsumer(nef nef) (*Consumer, error) {
	c := &Consumer{
		nef: nef,
	}

	c.nnrfService = &nnrfService{
		consumer:        c,
		nfDiscClients:   make(map[string]*NFDiscovery.APIClient),
		nfMngmntClients: make(map[string]*NFManagement.APIClient),
	}

	c.npcfService = &npcfService{
		consumer: c,
		clients:  make(map[string]*PolicyAuthorization.APIClient),
	}

	c.npcfBdtService = &npcfBdtService{
		consumer: c,
		clients:  make(map[string]*BDTPolicyControl.APIClient),
		configs:  make(map[string]*BDTPolicyControl.Configuration),
	}

	c.nudrService = &nudrService{
		consumer: c,
		clients:  make(map[string]*DataRepository.APIClient),
	}

	c.nudmService = &nudmService{
		consumer:  c,
		clients:   make(map[string]*SubscriberDataManagement.APIClient),
		ppConfigs: make(map[string]*ParameterProvision.Configuration),
	}

	c.namfService = &namfService{
		consumer: c,
		clients:  make(map[string]*EventExposure.APIClient),
	}
	return c, nil
}

func handleAPIServiceNoResponse(err error) (int, interface{}) {
	detail := "server no response"
	if err != nil {
		detail = err.Error()
	}
	logger.ConsumerLog.Errorw("API service error", "detail", detail)
	pd := openapi.ProblemDetailsSystemFailure(detail)
	return int(pd.Status), pd
}
