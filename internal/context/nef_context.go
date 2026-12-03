// SPDX-FileCopyrightText: 2019 Communication Service/Software Laboratory, National Chiao Tung University (free5GC)
// SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
// SPDX-FileCopyrightText: 2026 TOSSI Foundation
// SPDX-License-Identifier: Apache-2.0

package context

import (
	"context"
	"fmt"
	"sync"

	"github.com/TOSSI-Foundation/tossi-nef/internal/logger"
	"github.com/TOSSI-Foundation/tossi-nef/pkg/factory"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi/models"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi/oauth"
)

type nef interface {
	Config() *factory.Config
}

// NFContext is the interface used by middleware to perform inbound OAuth2 token checks.
type NFContext interface {
	AuthorizationCheck(token string, serviceName models.ServiceName) error
}

var _ NFContext = &NefContext{}

type NefContext struct {
	nef

	nfInstID       string // NF Instance ID
	pcfPaUri       string
	udrDrUri       string
	udmSdmUri      string
	udmPpUri       string
	amfEvtsUri     string
	pcfBdtUri      string
	numCorreID     uint64
	OAuth2Required bool
	afs            map[string]*AfData
	mu             sync.RWMutex
}

func NewContext(nef nef) (*NefContext, error) {
	c := &NefContext{
		nef:      nef,
		nfInstID: nef.Config().GetNfInstanceId(),
	}
	c.afs = make(map[string]*AfData)
	logger.CtxLog.Infow("NF instance ID generated", "nf_instance", c.nfInstID)
	return c, nil
}

func (c *NefContext) NfInstID() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.nfInstID
}

func (c *NefContext) SetNfInstID(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nfInstID = id
	logger.CtxLog.Infow("NF instance ID set", "nf_instance", c.nfInstID)
}

func (c *NefContext) PcfPaUri() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.pcfPaUri
}

func (c *NefContext) SetPcfPaUri(uri string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pcfPaUri = uri
	logger.CtxLog.Infow("PCF policy authorization address set", "uri", c.pcfPaUri)
}

func (c *NefContext) PcfBdtUri() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.pcfBdtUri
}

func (c *NefContext) SetPcfBdtUri(uri string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pcfBdtUri = uri
	logger.CtxLog.Infow("PCF BDT policy address set", "uri", c.pcfBdtUri)
}

func (c *NefContext) UdmPpUri() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.udmPpUri
}

func (c *NefContext) SetUdmPpUri(uri string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.udmPpUri = uri
	logger.CtxLog.Infow("UDM parameter provisioning address set", "uri", c.udmPpUri)
}

func (c *NefContext) AmfEvtsUri() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.amfEvtsUri
}

func (c *NefContext) SetAmfEvtsUri(uri string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.amfEvtsUri = uri
	logger.CtxLog.Infow("AMF event exposure address set", "uri", c.amfEvtsUri)
}

func (c *NefContext) UdmSdmUri() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.udmSdmUri
}

func (c *NefContext) SetUdmSdmUri(uri string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.udmSdmUri = uri
	logger.CtxLog.Infow("UDM subscriber data address set", "uri", c.udmSdmUri)
}

func (c *NefContext) UdrDrUri() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.udrDrUri
}

func (c *NefContext) SetUdrDrUri(uri string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.udrDrUri = uri
	logger.CtxLog.Infow("UDR data repository address set", "uri", c.udrDrUri)
}

func (c *NefContext) NewAf(afID string) *AfData {
	af := &AfData{
		AfID:     afID,
		Subs:     make(map[string]*AfSubscription),
		QosSubs:  make(map[string]*AfQosSubscription),
		CpSubs:   make(map[string]*AfCpSubscription),
		MonSubs:  make(map[string]*AfMonSubscription),
		BdtSubs:  make(map[string]*AfBdtSubscription),
		PfdTrans: make(map[string]*AfPfdTransaction),
		Log:      logger.CtxLog.With(logger.FieldAFID, fmt.Sprintf("AF:%s", afID)),
	}
	return af
}

// StatusNumbers gives the NEF's numbers for its status line: the AFs it serves.
func (c *NefContext) StatusNumbers() []any {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return []any{"afs", len(c.afs)}
}

func (c *NefContext) AddAf(af *AfData) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.afs[af.AfID] = af
	af.Log.Infow("AF added")
}

func (c *NefContext) GetAf(afID string) *AfData {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.afs[afID]
}

func (c *NefContext) DeleteAf(afID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.afs, afID)
	logger.CtxLog.Infow("AF deleted", "af_id", afID)
}

func (c *NefContext) NewCorreID() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.numCorreID++
	return c.numCorreID
}

func (c *NefContext) ResetCorreID() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.numCorreID = 0
}

func (c *NefContext) IsAppIDExisted(appID string) (string, string, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, af := range c.afs {
		af.Mu.RLock()
		if transID, ok := af.IsAppIDExisted(appID); ok {
			defer af.Mu.RUnlock()
			return af.AfID, transID, true
		}
		af.Mu.RUnlock()
	}
	return "", "", false
}

func (c *NefContext) FindAfSub(CorrID string) (*AfData, *AfSubscription) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, af := range c.afs {
		af.Mu.RLock()
		for _, sub := range af.Subs {
			if sub.NotifCorreID == CorrID {
				defer af.Mu.RUnlock()
				return af, sub
			}
		}
		af.Mu.RUnlock()
	}
	return nil, nil
}

// FindAfMonSub locates a monitoring-event subscription by the notifyCorrelationId
// the AMF echoes back on a notification.
func (c *NefContext) FindAfMonSub(corrID string) (*AfData, *AfMonSubscription) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, af := range c.afs {
		af.Mu.RLock()
		for _, sub := range af.MonSubs {
			if sub.NotifCorreID == corrID {
				defer af.Mu.RUnlock()
				return af, sub
			}
		}
		af.Mu.RUnlock()
	}
	return nil, nil
}

func (c *NefContext) GetTokenCtx(serviceName models.ServiceName, targetNF models.NrfNfManagementNfType) (
	context.Context, *models.ProblemDetails, error,
) {
	if !c.OAuth2Required {
		return context.TODO(), nil, nil
	}
	return oauth.GetTokenCtx(models.NrfNfManagementNfType_NEF, targetNF,
		c.nfInstID, c.Config().NrfUri(), string(serviceName))
}

// AuthorizationCheck validates the inbound OAuth2 bearer token against serviceName.
// When OAuth2 is disabled it returns nil immediately (pass-through for dev/test).
func (c *NefContext) AuthorizationCheck(token string, serviceName models.ServiceName) error {
	if !c.OAuth2Required {
		logger.CtxLog.Debugw("NefContext::AuthorizationCheck: OAuth2 not required")
		return nil
	}
	logger.CtxLog.Debugw("NefContext::AuthorizationCheck: tokenPresent tokenLen serviceName", "token_len", len(token), "service_name", serviceName)
	return oauth.VerifyOAuth(token, string(serviceName), c.Config().NrfCertPem())
}
