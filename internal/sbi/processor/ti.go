// SPDX-FileCopyrightText: 2019 Communication Service/Software Laboratory, National Chiao Tung University (free5GC)
// SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
// SPDX-FileCopyrightText: 2026 TOSSI Foundation
// SPDX-License-Identifier: Apache-2.0

package processor

import (
	"fmt"
	"net/http"
	"net/url"

	nef_context "github.com/TOSSI-Foundation/tossi-nef/internal/context"
	"github.com/TOSSI-Foundation/tossi-nef/internal/logger"
	"github.com/TOSSI-Foundation/tossi-nef/pkg/factory"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi/models"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/util/metrics/sbi"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// GetTrafficInfluenceSubscription Read all subscriptions for a given AF
// 3GPP TS 29.522 Release 17 version 17.6.0
// Resource structure: 5.4.1
// Request/Response  : 5.4.1.2.3.2
func (p *Processor) GetTrafficInfluenceSubscription(
	c *gin.Context,
	afID string,
) {
	logger.TrafInfluLog.Infow("Traffic influence subscriptions read request received", "af_id", afID)

	af := p.Context().GetAf(afID)
	if af == nil {
		pd := openapi.ProblemDetailsDataNotFound("AF is not found")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(http.StatusNotFound, pd)
		return
	}

	af.Mu.RLock()
	defer af.Mu.RUnlock()

	var tiSubs []models.NefTrafficInfluSub
	for _, sub := range af.Subs {
		if sub.TiSub == nil {
			continue
		}
		tiSubs = append(tiSubs, *sub.TiSub)
	}
	c.JSON(http.StatusOK, &tiSubs)
}

// PostTrafficInfluenceSubscription Create a new subscription to traffic influence
// 3GPP TS 29.522 Release 17 version 17.6.0
// Resource structure: 5.4.1
// Request/Response  : 5.4.1.2.3.3
func (p *Processor) PostTrafficInfluenceSubscription(
	c *gin.Context,
	afID string,
	tiSub *models.NefTrafficInfluSub,
) {
	logger.TrafInfluLog.Infow("Traffic influence subscription create request received", "af_id", afID)

	problemDetails := validateTrafficInfluenceData(tiSub)
	if problemDetails != nil {
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, problemDetails.Cause)
		c.JSON(int(problemDetails.Status), problemDetails)
		return
	}

	nefCtx := p.Context()
	af := nefCtx.GetAf(afID)
	if af == nil {
		af = nefCtx.NewAf(afID)
		if af == nil {
			pd := openapi.ProblemDetailsSystemFailure("No resource can be allocated")
			c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
			c.JSON(int(pd.Status), pd)
			return
		}
	}

	af.Mu.Lock()
	defer af.Mu.Unlock()

	correID := nefCtx.NewCorreID()
	afSub := af.NewSub(correID, tiSub)
	if afSub == nil {
		pd := openapi.ProblemDetailsSystemFailure("No resource can be allocated")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	if len(tiSub.Gpsi) > 0 || len(tiSub.Ipv4Addr) > 0 || len(tiSub.Ipv6Addr) > 0 {
		// Single UE, sent to PCF.
		//
		// When the AF identified the UE by GPSI (an MSISDN or External Id) we
		// must translate it to the internal SUPI first: the PCF binds an
		// application session by SUPI, GPSI or UE address, and a GPSI it has
		// never been told about matches nothing. Without this an AF that
		// addresses a UE the way TS 29.522 intends - which is the only way a
		// real AF can, since it cannot know the UE's assigned IP - reaches the
		// PCF carrying no usable identifier at all.
		supi, ok := p.resolveSupiForPcf(c, af, tiSub)
		if !ok {
			return
		}

		asc := p.convertTrafficInfluSubToAppSessionContext(tiSub, afSub.NotifCorreID, supi)
		appSessId, pd, err := p.Consumer().PostAppSessions(asc)
		switch {
		case pd != nil:
			c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
			c.JSON(int(pd.Status), pd)
			return
		case err != nil:
			problemDetails := &models.ProblemDetails{
				Status: http.StatusInternalServerError,
				Detail: "Query to PCF failed",
			}
			c.Set(sbi.IN_PB_DETAILS_CTX_STR, problemDetails.Cause)
			c.JSON(int(problemDetails.Status), problemDetails)
			return
		default:
			afSub.AppSessID = appSessId
		}
	} else if len(tiSub.ExternalGroupId) > 0 || tiSub.AnyUeInd {
		// Group or any UE, sent to UDR
		afSub.InfluID = uuid.New().String()
		tiData := p.convertTrafficInfluSubToTrafficInfluData(tiSub, afSub.NotifCorreID)

		_, pd, err := p.Consumer().AppDataInfluenceDataPut(afSub.InfluID, tiData)
		switch {
		case pd != nil:
			c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
			c.JSON(int(pd.Status), pd)
			return
		case err != nil:
			problemDetails := &models.ProblemDetails{
				Status: http.StatusInternalServerError,
				Detail: "Query to UDR failed",
			}
			c.Set(sbi.IN_PB_DETAILS_CTX_STR, problemDetails.Cause)
			c.JSON(int(problemDetails.Status), problemDetails)
			return
		}
	} else {
		// Invalid case. Return Error
		pd := openapi.ProblemDetailsMalformedReqSyntax("Not individual UE case, nor group case")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	af.Subs[afSub.SubID] = afSub
	af.Log.Infow("Traffic influence subscription added")

	nefCtx.AddAf(af)

	// Create Location URI
	tiSub.Self = p.genTrafficInfluSubURI(afID, afSub.SubID)
	headers := map[string][]string{
		"Location": {tiSub.Self},
	}

	for hdrName, hdrValues := range headers {
		for _, hdrValue := range hdrValues {
			c.Header(hdrName, hdrValue)
		}
	}
	af.Log.Infow("Traffic influence subscription answered")
	c.JSON(http.StatusCreated, tiSub)
}

// GetIndividualTrafficInfluenceSubscription Read a subscription to traffic influence
// 3GPP TS 29.522 Release 17 version 17.6.0
// Resource structure: 5.4.1
// Request/Response  : 5.4.1.3.3.2
func (p *Processor) GetIndividualTrafficInfluenceSubscription(
	c *gin.Context,
	afID, subID string,
) {
	logger.TrafInfluLog.Infow("Traffic influence subscription read request received", "af_id", afID, "sub_id", subID)

	af := p.Context().GetAf(afID)
	if af == nil {
		pd := openapi.ProblemDetailsDataNotFound("AF is not found")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	af.Mu.RLock()
	defer af.Mu.RUnlock()

	afSub, ok := af.Subs[subID]
	if !ok {
		pd := openapi.ProblemDetailsDataNotFound("Subscription is not found")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	c.JSON(http.StatusOK, afSub.TiSub)
}

// PutIndividualTrafficInfluenceSubscription Modify all the properties of an existing subscription to traffic influence
// 3GPP TS 29.522 Release 17 version 17.6.0
// Resource structure: 5.4.1
// Request/Response  : 5.4.1.3.3.3
func (p *Processor) PutIndividualTrafficInfluenceSubscription(
	c *gin.Context,
	afID, subID string,
	tiSub *models.NefTrafficInfluSub,
) {
	logger.TrafInfluLog.Infow("Traffic influence subscription replace request received", "af_id", afID, "sub_id", subID)

	problemDetails := validateTrafficInfluenceData(tiSub)
	if problemDetails != nil {
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, problemDetails.Cause)
		c.JSON(int(problemDetails.Status), problemDetails)
		return
	}

	af := p.Context().GetAf(afID)
	if af == nil {
		pd := openapi.ProblemDetailsDataNotFound("AF is not found")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	af.Mu.Lock()
	defer af.Mu.Unlock()

	afSub, ok := af.Subs[subID]
	if !ok {
		pd := openapi.ProblemDetailsDataNotFound("Subscription is not found")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	afSub.TiSub = tiSub
	if afSub.AppSessID != "" {
		supi, ok := p.resolveSupiForPcf(c, af, tiSub)
		if !ok {
			return
		}

		asc := p.convertTrafficInfluSubToAppSessionContext(tiSub, afSub.NotifCorreID, supi)
		appSessId, pd, err := p.Consumer().PostAppSessions(asc)

		switch {
		case pd != nil:
			c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
			c.JSON(int(pd.Status), pd)
			return
		case err != nil:
			problemDetails := &models.ProblemDetails{
				Status: http.StatusInternalServerError,
				Detail: "Query to PCF failed",
			}
			c.Set(sbi.IN_PB_DETAILS_CTX_STR, problemDetails.Cause)
			c.JSON(int(problemDetails.Status), problemDetails)
			return
		default:
			afSub.AppSessID = appSessId
		}
	} else if afSub.InfluID != "" {
		tiData := p.convertTrafficInfluSubToTrafficInfluData(tiSub, afSub.NotifCorreID)

		_, pd, err := p.Consumer().AppDataInfluenceDataPut(afSub.InfluID, tiData)
		switch {
		case pd != nil:
			c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
			c.JSON(int(pd.Status), pd)
			return
		case err != nil:
			problemDetails := &models.ProblemDetails{
				Status: http.StatusInternalServerError,
				Detail: "Query to UDR failed",
			}
			c.Set(sbi.IN_PB_DETAILS_CTX_STR, problemDetails.Cause)
			c.JSON(int(problemDetails.Status), problemDetails)
			return
		}
	} else {
		pd := openapi.ProblemDetailsDataNotFound("No AppSessID or InfluID")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	c.JSON(http.StatusOK, afSub.TiSub)
}

// PatchIndividualTrafficInfluenceSubscription Modify part of the properties of an existing subscription
// to traffic influence
// 3GPP TS 29.522 Release 17 version 17.6.0
// Resource structure: 5.4.1
// Request/Response  : 5.4.1.3.3.4
func (p *Processor) PatchIndividualTrafficInfluenceSubscription(
	c *gin.Context,
	afID, subID string,
	tiSubPatch *models.NefTrafficInfluSubPatch,
) {
	logger.TrafInfluLog.Infow("Traffic influence subscription update request received", "af_id", afID, "sub_id", subID)

	af := p.Context().GetAf(afID)
	if af == nil {
		pd := openapi.ProblemDetailsDataNotFound("AF is not found")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	af.Mu.Lock()
	defer af.Mu.Unlock()

	afSub, ok := af.Subs[subID]
	if !ok {
		pd := openapi.ProblemDetailsDataNotFound("Subscription is not found")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	if afSub.AppSessID != "" {
		ascUpdateData := p.convertTrafficInfluSubPatchToAppSessionContextUpdateData(tiSubPatch)

		_, pd, err := p.Consumer().PatchAppSession(afSub.AppSessID, ascUpdateData)
		switch {
		case pd != nil:
			c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
			c.JSON(int(pd.Status), pd)
			return
		case err != nil:
			problemDetails := &models.ProblemDetails{
				Status: http.StatusInternalServerError,
				Detail: "Query to PCF failed",
			}
			c.Set(sbi.IN_PB_DETAILS_CTX_STR, problemDetails.Cause)
			c.JSON(int(problemDetails.Status), problemDetails)
			return
		}
	} else if afSub.InfluID != "" {
		tiDataPatch := p.convertTrafficInfluSubPatchToTrafficInfluDataPatch(tiSubPatch)
		_, pd, err := p.Consumer().AppDataInfluenceDataPatch(afSub.InfluID, tiDataPatch)

		switch {
		case pd != nil:
			c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
			c.JSON(int(pd.Status), pd)
			return
		case err != nil:
			problemDetails := &models.ProblemDetails{
				Status: http.StatusInternalServerError,
				Detail: "Query to UDR failed",
			}
			c.Set(sbi.IN_PB_DETAILS_CTX_STR, problemDetails.Cause)
			c.JSON(int(problemDetails.Status), problemDetails)
			return
		}
	} else {
		pd := openapi.ProblemDetailsDataNotFound("No AppSessID or InfluID")
		c.JSON(int(pd.Status), pd)
		return
	}

	afSub.PatchTiSubData(tiSubPatch)
	c.JSON(http.StatusOK, afSub.TiSub)
}

// DeleteIndividualTrafficInfluenceSubscription Delete a subscription to traffic influence
// 3GPP TS 29.522 Release 17 version 17.6.0
// Resource structure: 5.4.1
// Request/Response  : 5.4.1.3.3.5
func (p *Processor) DeleteIndividualTrafficInfluenceSubscription(
	c *gin.Context,
	afID, subID string,
) {
	logger.TrafInfluLog.Infow("Traffic influence subscription delete request received", "af_id", afID, "sub_id", subID)

	af := p.Context().GetAf(afID)
	if af == nil {
		pd := openapi.ProblemDetailsDataNotFound("AF is not found")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	af.Mu.Lock()
	defer af.Mu.Unlock()

	sub, ok := af.Subs[subID]
	if !ok {
		pd := openapi.ProblemDetailsDataNotFound("Subscription is not found")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	if sub.AppSessID != "" {
		_, pd, err := p.Consumer().DeleteAppSession(sub.AppSessID)
		switch {
		case err != nil:
			problemDetails := &models.ProblemDetails{
				Status: http.StatusInternalServerError,
				Detail: "Query to PCF failed",
			}
			c.JSON(int(problemDetails.Status), problemDetails)
			return
		case pd != nil:
			c.JSON(int(pd.Status), pd)
			return
		}
	} else {
		pd, errInfluenceDataDelete := p.Consumer().AppDataInfluenceDataDelete(sub.InfluID)

		switch {
		case pd != nil:
			c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
			c.JSON(int(pd.Status), pd)
			return
		case errInfluenceDataDelete != nil:
			problemDetails := &models.ProblemDetails{
				Status: http.StatusInternalServerError,
				Detail: "Query to UDR failed",
			}
			c.Set(sbi.IN_PB_DETAILS_CTX_STR, problemDetails.Cause)
			c.JSON(int(problemDetails.Status), problemDetails)
			return
		}
	}
	delete(af.Subs, subID)
	c.Status(http.StatusNoContent)
}

func validateTrafficInfluenceData(
	tiSub *models.NefTrafficInfluSub,
) *models.ProblemDetails {
	if tiSub.NotificationDestination == "" {
		pd := openapi.ProblemDetailsMalformedReqSyntax("Missing notificationDestination")
		return pd
	}

	parsedNotificationDestination, err := url.ParseRequestURI(tiSub.NotificationDestination)
	if err != nil || parsedNotificationDestination.Scheme == "" || parsedNotificationDestination.Host == "" {
		pd := openapi.ProblemDetailsMalformedReqSyntax("Invalid notificationDestination")
		return pd
	}

	// TS29.522: One of "afAppId", "trafficFilters" or "ethTrafficFilters" shall be included.
	if tiSub.AfAppId == "" &&
		len(tiSub.TrafficFilters) == 0 &&
		len(tiSub.EthTrafficFilters) == 0 {
		pd := openapi.
			ProblemDetailsMalformedReqSyntax(
				"Missing one of afAppId, trafficFilters or ethTrafficFilters")
		return pd
	}

	// TS29.522: One of individual UE identifier
	// (i.e. "gpsi", “macAddr”, "ipv4Addr" or "ipv6Addr"),
	// External Group Identifier (i.e. "externalGroupId") or
	// any UE indication "anyUeInd" shall be included.
	if tiSub.Gpsi == "" &&
		tiSub.Ipv4Addr == "" &&
		tiSub.Ipv6Addr == "" &&
		tiSub.ExternalGroupId == "" &&
		!tiSub.AnyUeInd {
		pd := openapi.
			ProblemDetailsMalformedReqSyntax(
				"Missing one of Gpsi, Ipv4Addr, Ipv6Addr, ExternalGroupId, AnyUeInd")
		return pd
	}

	if len(tiSub.TrafficRoutes) == 0 {
		pd := openapi.
			ProblemDetailsMalformedReqSyntax(
				"Missing trafficRoutes")
		return pd
	}

	for i, route := range tiSub.TrafficRoutes {
		if route == nil {
			pd := openapi.
				ProblemDetailsMalformedReqSyntax(
					fmt.Sprintf("Illegal null route element at index %d", i))
			return pd
		}
	}
	return nil
}

func (p *Processor) genTrafficInfluSubURI(
	afID, subscriptionId string,
) string {
	// E.g. https://localhost:29505/3gpp-traffic-Influence/v1/{afId}/subscriptions/{subscriptionId}
	return p.Config().ServiceUri(factory.ServiceTraffInflu) + "/" + afID + "/subscriptions/" + subscriptionId
}

func (p *Processor) genNotificationUri() string {
	return p.Config().ServiceUri(factory.ServiceNefCallback) + "/notification/smf"
}

// resolveSupiForPcf translates the subscription's GPSI into the internal SUPI so
// the PCF can bind the application session on its SUPI branch.
//
// The PCF matches an AppSessionContext by SUPI, GPSI or UE address. A GPSI the
// PCF was never told about matches nothing, so an AF that addresses the UE the
// way TS 29.522 intends - by external identifier, the only way a real AF can,
// since it cannot know the UE's assigned IP - would otherwise reach the PCF
// carrying no usable identifier at all.
//
// Returns ok=false when it has already written an error response to the client.
// An empty SUPI with ok=true is the normal result when the AF identified the UE
// by address rather than by GPSI.
//
// 3GPP TS 29.503 clause 5.2.2.6 (Nudm_SDM ID translation).
func (p *Processor) resolveSupiForPcf(
	c *gin.Context,
	af *nef_context.AfData,
	tiSub *models.NefTrafficInfluSub,
) (string, bool) {
	if len(tiSub.Gpsi) == 0 {
		return "", true
	}

	supi, pd, err := p.Consumer().GpsiToSupi(tiSub.Gpsi)
	switch {
	case pd != nil:
		af.Log.Warnw("GPSI could not be translated to a SUPI", "gpsi", tiSub.Gpsi, "detail", pd.Detail)
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return "", false
	case err != nil:
		af.Log.Errorw("GPSI to SUPI translation failed", "gpsi", tiSub.Gpsi, "error", err)
		problemDetails := openapi.ProblemDetailsSystemFailure("Query to UDM failed")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, problemDetails.Cause)
		c.JSON(int(problemDetails.Status), problemDetails)
		return "", false
	}

	af.Log.Infow("GPSI translated to a SUPI", "gpsi", tiSub.Gpsi, "supi", supi)
	return supi, true
}

func (p *Processor) convertTrafficInfluSubToAppSessionContext(
	tiSub *models.NefTrafficInfluSub,
	notifCorreID string,
	supi string,
) *models.AppSessionContext {
	asc := &models.AppSessionContext{
		AscReqData: &models.AppSessionContextReqData{
			AfAppId: tiSub.AfAppId,
			// Supi is set when the AF identified the UE by GPSI and the UDM
			// resolved it. It lets the PCF bind the application session on its
			// SUPI branch instead of having to match on the UE's IP address.
			Supi: supi,
			AfRoutReq: &models.AfRoutingRequirement{
				AppReloc:    tiSub.AppReloInd,
				RouteToLocs: tiSub.TrafficRoutes,
				TempVals:    tiSub.TempValidities,
			},
			// NOTE: MedComponents are deliberately NOT set here, even though doing so
			// would give the PCC rule the packet filters it currently lacks.
			//
			// the TOSSI Core PCF's media-component branch is
			//     if medComp.MedSubComps != nil { ... }
			//     else if medComp.AfAppId != "" { routeReq = medComp.AfRoutReq }
			// and only the second branch feeds provisioningOfTrafficRoutingInfo. So
			// supplying media components makes the PCF build a rule WITH flow filters
			// but WITHOUT routeToLocs - losing the DNAI route, which is the whole point
			// of traffic influence. Flow filters and a DNAI route are mutually
			// exclusive until that branch is fixed upstream, and the route matters more.
			//
			// buildMedComponents (qos.go) is ready for the day it is fixed.
			UeIpv4:    tiSub.Ipv4Addr,
			UeIpv6:    tiSub.Ipv6Addr,
			UeMac:     tiSub.MacAddr,
			NotifUri:  tiSub.NotificationDestination,
			SuppFeat:  tiSub.SuppFeat,
			Dnn:       tiSub.Dnn,
			SliceInfo: tiSub.Snssai,
		},
	}

	if tiSub.DnaiChgType != "" {
		asc.AscReqData.AfRoutReq.UpPathChgSub = &models.UpPathChgEvent{
			DnaiChgType:     tiSub.DnaiChgType,
			NotificationUri: p.genNotificationUri(),
			NotifCorreId:    notifCorreID,
		}
	}
	return asc
}

func (p *Processor) convertTrafficInfluSubPatchToAppSessionContextUpdateData(
	tiSubPatch *models.NefTrafficInfluSubPatch,
) *models.AppSessionContextUpdateData {
	ascUpdate := &models.AppSessionContextUpdateData{
		AfRoutReq: &models.AfRoutingRequirementRm{
			AppReloc:    tiSubPatch.AppReloInd,
			RouteToLocs: tiSubPatch.TrafficRoutes,
			TempVals:    tiSubPatch.TempValidities,
		},
	}
	return ascUpdate
}

func (p *Processor) convertTrafficInfluSubToTrafficInfluData(
	tiSub *models.NefTrafficInfluSub,
	notifCorreID string,
) *models.TrafficInfluData {
	tiData := &models.TrafficInfluData{
		AfAppId:    tiSub.AfAppId,
		AppReloInd: tiSub.AppReloInd,
		// Supi: ,
		DnaiChgType:           tiSub.DnaiChgType,
		UpPathChgNotifUri:     p.genNotificationUri(),
		UpPathChgNotifCorreId: notifCorreID,
		Dnn:                   tiSub.Dnn,
		Snssai:                tiSub.Snssai,
		EthTrafficFilters:     tiSub.EthTrafficFilters,
		TrafficFilters:        tiSub.TrafficFilters,
		TrafficRoutes:         tiSub.TrafficRoutes,
		TraffCorreInd:         tiSub.TfcCorrInd,
		// ValidStartTime: ,
		// ValidEndTime: ,
		TempValidities:    tiSub.TempValidities,
		AfAckInd:          tiSub.AfAckInd,
		AddrPreserInd:     tiSub.AddrPreserInd,
		SupportedFeatures: tiSub.SuppFeat,
	}

	// TODO: handle ExternalGroupId
	if tiSub.AnyUeInd {
		tiData.InterGroupId = "AnyUE"
	}

	return tiData
}

func (p *Processor) convertTrafficInfluSubPatchToTrafficInfluDataPatch(
	tiSubPatch *models.NefTrafficInfluSubPatch,
) *models.TrafficInfluDataPatch {
	tiDataPatch := &models.TrafficInfluDataPatch{
		AppReloInd:        tiSubPatch.AppReloInd,
		EthTrafficFilters: tiSubPatch.EthTrafficFilters,
		TrafficFilters:    tiSubPatch.TrafficFilters,
		TrafficRoutes:     tiSubPatch.TrafficRoutes,
	}
	return tiDataPatch
}
