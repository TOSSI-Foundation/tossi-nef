// SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
// SPDX-FileCopyrightText: 2026 TOSSI Foundation
// SPDX-License-Identifier: Apache-2.0

package processor

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/TOSSI-Foundation/tossi-nef/internal/logger"
	"github.com/TOSSI-Foundation/tossi-nef/pkg/factory"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi/models"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/util/metrics/sbi"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// Sensing service - 3GPP TS 29.522 V20.1.0 clause 5.49 (northbound) relayed
// to the SenF's Nsenf_SensingService (TS 29.545 V0.3.0), as TS 23.137
// clause 6.2 describes: the NEF authorizes the AF (the OAuth middleware of
// the route group), selects the SenF (TS 23.137 5.2.1: by NRF discovery and
// the SenF Service Area, or a configured senfUri; sensing_discovery.go),
// subscribes there on the AF's behalf with its own notification URI, and
// relays the SenF's notifications to the AF. The SBI is HTTP/2: over TLS
// for https URIs (roots from the system or SSL_CERT_FILE), with prior
// knowledge for http.
//
// Path: AF -> NEF {apiRoot}/3gpp-sensing/v1/{afId}/subscriptions -> SenF
// {apiRoot}/nsenf-sensing/v1/subscriptions; SenF -> NEF
// /nnef-callback/v1/sensing/{nefSubId} -> AF notifUri.

// SensingNotifyPath is the callback path of the SenF notifications under
// the nnef-callback service.
const SensingNotifyPath = "/sensing"

// sensingSub is one AF subscription and its SenF counterpart.
type sensingSub struct {
	afID     string
	id       string
	af       SensingSrvSubs
	senfURI  string // the SenF's Location of the subscription
	notifURI string // the AF's
	corrID   string // the AF's
}

type sensingStore struct {
	mu     sync.Mutex
	subs   map[string]*sensingSub // by NEF subscription id
	client *http.Client
}

var (
	sensingOnce  sync.Once
	sensingState *sensingStore
)

func (p *Processor) sensing() *sensingStore {
	sensingOnce.Do(func() {
		proto := new(http.Protocols)
		proto.SetHTTP2(true)
		proto.SetUnencryptedHTTP2(true)
		sensingState = &sensingStore{subs: map[string]*sensingSub{}, client: &http.Client{
			Timeout:       5 * time.Second,
			Transport:     &http.Transport{Protocols: proto},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}}
	})
	return sensingState
}

func sensingProblem(c *gin.Context, pd *models.ProblemDetails) {
	c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
	c.JSON(int(pd.Status), pd)
}

// validateSensing checks the attributes TS 29.522 5.49.5 makes mandatory.
func validateSensing(s *SensingSrvSubs) *models.ProblemDetails {
	missing := func(attr string) *models.ProblemDetails {
		pd := openapi.ProblemDetailsMalformedReqSyntax("Missing " + attr)
		pd.Cause = "MANDATORY_IE_MISSING"
		pd.InvalidParams = []models.InvalidParam{{Param: attr}}
		return pd
	}
	switch {
	case s.NotifURI == "":
		return missing("notifUri")
	case s.SensReq == nil:
		return missing("sensReq")
	case s.SensReq.SensingType == "":
		return missing("sensReq.sensingType")
	case len(s.SensReq.ExtTargetArea) == 0:
		return missing("sensReq.extTargetArea")
	case s.SensRepParam == nil:
		return missing("sensRepParam")
	case s.SensRepParam.TimeWindow == nil:
		return missing("sensRepParam.timeWindow")
	case s.SensRepParam.ReportMode == "":
		return missing("sensRepParam.reportMode")
	case s.SensRepParam.ReportMode == "PERIODIC" && s.SensRepParam.RepPeriod == nil:
		return missing("sensRepParam.repPeriod")
	}
	return nil
}

// toNsenf maps a SensingSrvSubs to the SenF subscription: the NEF's
// callback as notifUri, its subscription id as correlation, the AF id for
// the SenF's authorization (TS 23.137 5.1.2), repPeriod (ms) to repInterval
// (s, at least 1), reportingTime to expectedRepTime.
func toNsenf(afID, nefSubID, callback string, s *SensingSrvSubs) nsenfSubscription {
	rep := s.SensRepParam
	out := nsenfSubscription{
		AfID: afID, NotifURI: callback, NotifCorreID: nefSubID,
		SensReq: &nsenfReq{SensingType: s.SensReq.SensingType, TargetSensingArea: []nsenfTargetArea{{
			TargetArea: s.SensReq.ExtTargetArea, AltInfo: s.SensReq.AltitudeInfo,
		}}},
		SensRepParams: &nsenfRep{TimeWindow: rep.TimeWindow, RepMode: rep.ReportMode, ExpectedRepTime: rep.ReportingTime,
			MaxRepNum: rep.MaxReportNbr, EventCondList: rep.EventCondList},
		SensPerfParams: s.SensPerfParam,
	}
	if rep.RepPeriod != nil {
		sec := (*rep.RepPeriod + 999) / 1000
		if sec < 1 {
			sec = 1
		}
		out.SensRepParams.RepInterval = &sec
	}
	return out
}

func (p *Processor) sensingCallback(nefSubID string) string {
	return p.Config().ServiceUri(factory.ServiceNefCallback) + SensingNotifyPath + "/" + nefSubID
}

func (p *Processor) genSensingURI(afID, subID string) string {
	return p.Config().ServiceUri(factory.ServiceSensing) + "/" + afID + "/subscriptions/" + subID
}

// senfCall sends a request to the SenF and returns the status, the headers
// and the body.
func (st *sensingStore) senfCall(method, url, ctype string, body any) (int, http.Header, []byte, error) {
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, nil, nil, err
		}
		rd = bytes.NewReader(raw)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, url, rd)
	if err != nil {
		return 0, nil, nil, err
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	resp, err := st.client.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if cerr := resp.Body.Close(); err == nil {
		err = cerr
	}
	return resp.StatusCode, resp.Header, raw, err
}

// relayProblem answers the AF with the SenF's error (TS 29.522 5.49: the
// NEF relays the error and its application cause).
func relayProblem(c *gin.Context, status int, raw []byte) {
	var pd models.ProblemDetails
	if err := json.Unmarshal(raw, &pd); err != nil || pd.Status == 0 {
		pd = models.ProblemDetails{Status: int32(status), Title: http.StatusText(status), Detail: string(raw)}
	}
	c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
	c.JSON(status, pd)
}

// PostSensingSubscription creates a subscription (TS 29.522 5.49.2.2.3.1).
func (p *Processor) PostSensingSubscription(c *gin.Context, afID string, s *SensingSrvSubs) {
	logger.CtxLog.Infow("Sensing subscription request received", "af_id", afID)
	if pd := validateSensing(s); pd != nil {
		sensingProblem(c, pd)
		return
	}
	senf, err := p.selectSenf(s.SensReq.ExtTargetArea)
	if err != nil {
		logger.CtxLog.Errorw("No SenF selected", "error", err)
		sensingProblem(c, openapi.ProblemDetailsSystemFailure("SenF selection: "+err.Error()))
		return
	}
	st := p.sensing()
	id := uuid.New().String()
	status, hdr, raw, err := st.senfCall(http.MethodPost, senf+"/nsenf-sensing/v1/subscriptions", "application/json",
		toNsenf(afID, id, p.sensingCallback(id), s))
	if err != nil {
		logger.CtxLog.Errorw("SenF unreachable", "error", err)
		sensingProblem(c, openapi.ProblemDetailsSystemFailure("SenF unreachable"))
		return
	}
	if status != http.StatusCreated {
		relayProblem(c, status, raw)
		return
	}
	sub := &sensingSub{
		afID: afID, id: id, af: *s, senfURI: hdr.Get("Location"),
		notifURI: s.NotifURI, corrID: s.NotifCorrID,
	}
	st.mu.Lock()
	st.subs[id] = sub
	st.mu.Unlock()
	uri := p.genSensingURI(afID, id)
	c.Header("Location", uri)
	c.JSON(http.StatusCreated, s)
}

func (p *Processor) findSensing(c *gin.Context, afID, subID string) *sensingSub {
	st := p.sensing()
	st.mu.Lock()
	sub := st.subs[subID]
	st.mu.Unlock()
	if sub == nil || sub.afID != afID {
		pd := openapi.ProblemDetailsDataNotFound("Sensing subscription not found")
		sensingProblem(c, pd)
		return nil
	}
	return sub
}

// GetSensingSubscriptions returns the AF's subscriptions (5.49.2.2.3.2).
func (p *Processor) GetSensingSubscriptions(c *gin.Context, afID string) {
	st := p.sensing()
	st.mu.Lock()
	out := []SensingSrvSubs{}
	for _, s := range st.subs {
		if s.afID == afID {
			out = append(out, s.af)
		}
	}
	st.mu.Unlock()
	c.JSON(http.StatusOK, out)
}

// GetIndividualSensingSubscription returns one (5.49.2.3.3.1).
func (p *Processor) GetIndividualSensingSubscription(c *gin.Context, afID, subID string) {
	if sub := p.findSensing(c, afID, subID); sub != nil {
		c.JSON(http.StatusOK, sub.af)
	}
}

// modifySensing sends the changed parts to the SenF as JSON Patch
// replace operations (TS 29.545 5.2.2.2.3) and keeps the AF view.
func (p *Processor) modifySensing(c *gin.Context, sub *sensingSub, updated SensingSrvSubs) {
	n := toNsenf(sub.afID, sub.id, p.sensingCallback(sub.id), &updated)
	ops := []nsenfPatchItem{
		{Op: "replace", Path: "/sensReq", Value: n.SensReq},
		{Op: "replace", Path: "/sensRepParams", Value: n.SensRepParams},
	}
	if len(n.SensPerfParams) > 0 {
		ops = append(ops, nsenfPatchItem{Op: "add", Path: "/sensPerfParams", Value: n.SensPerfParams})
	}
	status, _, raw, err := p.sensing().senfCall(http.MethodPatch, sub.senfURI, "application/json-patch+json", ops)
	if err != nil {
		sensingProblem(c, openapi.ProblemDetailsSystemFailure("SenF unreachable"))
		return
	}
	if status != http.StatusNoContent && status != http.StatusOK {
		relayProblem(c, status, raw)
		return
	}
	st := p.sensing()
	st.mu.Lock()
	sub.af, sub.notifURI, sub.corrID = updated, updated.NotifURI, updated.NotifCorrID
	st.mu.Unlock()
	c.JSON(http.StatusOK, updated)
}

// PutIndividualSensingSubscription replaces a subscription (5.49.2.3.3.2).
func (p *Processor) PutIndividualSensingSubscription(c *gin.Context, afID, subID string, s *SensingSrvSubs) {
	sub := p.findSensing(c, afID, subID)
	if sub == nil {
		return
	}
	if pd := validateSensing(s); pd != nil {
		sensingProblem(c, pd)
		return
	}
	p.modifySensing(c, sub, *s)
}

// PatchIndividualSensingSubscription modifies a subscription
// (5.49.2.3.3.3): the attributes present replace the stored ones.
func (p *Processor) PatchIndividualSensingSubscription(c *gin.Context, afID, subID string, patch *SensingSrvSubsPatch) {
	sub := p.findSensing(c, afID, subID)
	if sub == nil {
		return
	}
	updated := sub.af
	if patch.SensReq != nil {
		updated.SensReq = patch.SensReq
	}
	if patch.SensRepParam != nil {
		updated.SensRepParam = patch.SensRepParam
	}
	if len(patch.SensPerfParam) > 0 {
		updated.SensPerfParam = patch.SensPerfParam
	}
	if patch.NotifURI != "" {
		updated.NotifURI = patch.NotifURI
	}
	if patch.NotifCorrID != "" {
		updated.NotifCorrID = patch.NotifCorrID
	}
	if pd := validateSensing(&updated); pd != nil {
		sensingProblem(c, pd)
		return
	}
	p.modifySensing(c, sub, updated)
}

// DeleteIndividualSensingSubscription ends a subscription (5.49.2.3.3.4):
// Nsenf_SensingService_Unsubscribe towards the SenF.
func (p *Processor) DeleteIndividualSensingSubscription(c *gin.Context, afID, subID string) {
	sub := p.findSensing(c, afID, subID)
	if sub == nil {
		return
	}
	st := p.sensing()
	status, _, raw, err := st.senfCall(http.MethodDelete, sub.senfURI, "", nil)
	if err != nil {
		sensingProblem(c, openapi.ProblemDetailsSystemFailure("SenF unreachable"))
		return
	}
	// a subscription the SenF already ended is gone on both sides
	if status != http.StatusNoContent && status != http.StatusNotFound {
		relayProblem(c, status, raw)
		return
	}
	st.mu.Lock()
	delete(st.subs, subID)
	st.mu.Unlock()
	c.Status(http.StatusNoContent)
}

// SensingNotification relays a SenF notification to the AF (TS 23.137
// 6.2.1 steps 11a and 12a) as a SensingSrvNotif.
func (p *Processor) SensingNotification(c *gin.Context, nefSubID string, n *nsenfNotification) {
	st := p.sensing()
	st.mu.Lock()
	sub := st.subs[nefSubID]
	if sub != nil && n.TerminationInd {
		delete(st.subs, nefSubID)
	}
	st.mu.Unlock()
	if sub == nil {
		// TS 29.500 5.2.7.2: RESOURCE_CONTEXT_NOT_FOUND for an unknown context
		pd := openapi.ProblemDetailsMalformedReqSyntax("unknown sensing subscription " + nefSubID)
		pd.Cause = "RESOURCE_CONTEXT_NOT_FOUND"
		sensingProblem(c, pd)
		return
	}
	out := SensingSrvNotif{NotifCorrID: sub.corrID, Cause: n.Cause, TerminationInd: n.TerminationInd}
	if n.SensingReport != nil {
		out.ReportIdentifier = n.SensingReport.ReportIdentifier
		out.SensingResults = n.SensingReport.SensingResults
	}
	status, _, _, err := st.senfCall(http.MethodPost, sub.notifURI, "application/json", out)
	if err != nil || status/100 != 2 {
		logger.CtxLog.Warnw("AF notification failed", "subscription", nefSubID, "error", err, "status", status)
	}
	c.Status(http.StatusNoContent)
}
