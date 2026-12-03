// SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
// SPDX-FileCopyrightText: 2026 TOSSI Foundation
// SPDX-License-Identifier: Apache-2.0

package processor

import (
	"net/http"
	"strconv"

	nef_context "github.com/TOSSI-Foundation/tossi-nef/internal/context"
	"github.com/TOSSI-Foundation/tossi-nef/internal/logger"
	"github.com/TOSSI-Foundation/tossi-nef/pkg/factory"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi/models"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/util/metrics/sbi"
	"github.com/gin-gonic/gin"
)

// AsSessionWithQoS (3GPP TS 29.122 clause 4.4)
//
// An AF asks for a QoS treatment on specific flows of one UE - "guarantee this
// bitrate for this video session". The NEF turns that into an
// Npcf_PolicyAuthorization AppSessionContext whose MedComponents carry the flow
// descriptions and the requested QoS reference; the PCF builds a PCC rule with
// the matching QoS data and pushes it to the SMF.
//
// Media components are the reason this API and Traffic Influence belong
// together: the PCF derives a PCC rule's packet filters from MedComponents, so
// anything that needs flow-level treatment has to supply them. buildMedComponents
// below is shared with ti.go for exactly that reason.

const (
	// defaultMedCompN is the media component number used when the AF supplies
	// flows without numbering them. TS 29.514 requires medCompN to be present
	// and to be unique within the AppSessionContext.
	defaultMedCompN int32 = 1
)

// buildMedComponents converts TS 29.122 flow information into the
// TS 29.514 MediaComponent/MediaSubComponent structure the PCF expects.
//
// Why this exists, and why it is shared:
//
// The PCF derives a PCC rule's packet filters from medComponents[].medSubComps[].fDescs.
// Given an AppSessionContext with no media components it creates a PCC rule with
// no flow information at all, which the SMF cannot install - the SMF
// rejects it outright while parsing an empty flow description. So any NEF service
// that wants flow-level treatment has to populate this, and both
// AsSessionWithQoS and Traffic Influence do.
//
// qosReference, when present, is attached to the media component; the PCF maps it
// to preconfigured QoS data. afRoutReq is attached when the caller wants traffic
// steering alongside (or instead of) a QoS treatment.
func buildMedComponents(
	flowInfo []models.FlowInfo,
	qosReference string,
	afRoutReq *models.AfRoutingRequirement,
) map[string]models.MediaComponent {
	if len(flowInfo) == 0 && qosReference == "" && afRoutReq == nil {
		return nil
	}

	subComps := make(map[string]models.MediaSubComponent)
	for i, fi := range flowInfo {
		if len(fi.FlowDescriptions) == 0 {
			continue
		}
		// fNum identifies the sub-component. Prefer the AF's flowId so the AF can
		// correlate; fall back to the index when it did not set one (flowId is an
		// int32 and 0 is indistinguishable from unset).
		fNum := fi.FlowId
		if fNum == 0 {
			fNum = int32(i + 1) // #nosec G115 -- bounded by len(flowInfo)
		}
		subComps[itoa32(fNum)] = models.MediaSubComponent{
			FNum:   fNum,
			FDescs: fi.FlowDescriptions,
			// Let the flows through; the point of the request is the treatment,
			// not gating. An AF that wants to block traffic uses a different API.
			FlowUsage: models.FlowUsage_NO_INFO,
		}
	}

	medComp := models.MediaComponent{
		MedCompN: defaultMedCompN,
	}
	if len(subComps) > 0 {
		medComp.MedSubComps = subComps
	}
	if qosReference != "" {
		medComp.QosReference = qosReference
	}
	if afRoutReq != nil {
		medComp.AfRoutReq = afRoutReq
	}

	return map[string]models.MediaComponent{
		itoa32(defaultMedCompN): medComp,
	}
}

func itoa32(v int32) string {
	return strconv.FormatInt(int64(v), 10)
}

// convertQosSubToAppSessionContext maps an AsSessionWithQoS subscription onto an
// Npcf_PolicyAuthorization AppSessionContext.
func (p *Processor) convertQosSubToAppSessionContext(
	qosSub *models.AsSessionWithQoSSubscription,
) *models.AppSessionContext {
	asc := &models.AppSessionContext{
		AscReqData: &models.AppSessionContextReqData{
			AfAppId:       qosSub.ExterAppId,
			UeIpv4:        qosSub.UeIpv4Addr,
			UeIpv6:        qosSub.UeIpv6Addr,
			UeMac:         qosSub.MacAddr,
			NotifUri:      qosSub.NotificationDestination,
			SuppFeat:      qosSub.SupportedFeatures,
			Dnn:           qosSub.Dnn,
			SliceInfo:     qosSub.Snssai,
			MedComponents: buildMedComponents(qosSub.FlowInfo, qosSub.QosReference, nil),
		},
	}
	// Sponsored connectivity is optional; only set it when the AF asked for it,
	// because the PCF gates it behind its own supported-feature check and
	// rejects the request outright if the pair is present but unsupported.
	if qosSub.SponsorInfo != nil {
		asc.AscReqData.SponId = qosSub.SponsorInfo.SponsorId
		asc.AscReqData.AspId = qosSub.SponsorInfo.AspId
	}
	return asc
}

// validateQosSub rejects requests the PCF would reject anyway, with a message an
// AF can act on.
func validateQosSub(qosSub *models.AsSessionWithQoSSubscription) *models.ProblemDetails {
	if qosSub.NotificationDestination == "" {
		return openapi.ProblemDetailsMalformedReqSyntax("Missing notificationDestination")
	}

	// TS 29.122 4.4: one UE address identifier is required. The PCF enforces the
	// same thing and reports it as a generic 400, so catch it here where we can
	// name the field.
	if qosSub.UeIpv4Addr == "" && qosSub.UeIpv6Addr == "" && qosSub.MacAddr == "" {
		return openapi.ProblemDetailsMalformedReqSyntax(
			"Missing one of ueIpv4Addr, ueIpv6Addr or macAddr")
	}

	// A request that asks for nothing is a programming error on the AF side, not
	// a no-op: without flows or a QoS reference the PCF has no rule to build.
	if len(qosSub.FlowInfo) == 0 && qosSub.QosReference == "" {
		return openapi.ProblemDetailsMalformedReqSyntax(
			"At least one of flowInfo or qosReference shall be included")
	}

	for i, fi := range qosSub.FlowInfo {
		if len(fi.FlowDescriptions) == 0 {
			return openapi.ProblemDetailsMalformedReqSyntax(
				"Empty flowDescriptions in flowInfo at index " + itoa32(int32(i)))
		}
	}
	return nil
}

// PostAsSessionWithQoSSubscription creates an AsSessionWithQoS subscription.
// 3GPP TS 29.122 clause 4.4.2
func (p *Processor) PostAsSessionWithQoSSubscription(
	c *gin.Context,
	scsAsID string,
	qosSub *models.AsSessionWithQoSSubscription,
) {
	logger.QosLog.Infow("QoS session subscription create request received", "scs_as_id", scsAsID)

	if pd := validateQosSub(qosSub); pd != nil {
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	nefCtx := p.Context()
	af := nefCtx.GetAf(scsAsID)
	if af == nil {
		// Unlike the PFD API, create the AF on demand: an AF's first call to the
		// NEF may legitimately be a QoS request, and requiring it to make an
		// unrelated call first would be a trap.
		af = nefCtx.NewAf(scsAsID)
		if af == nil {
			pd := openapi.ProblemDetailsSystemFailure("No resource can be allocated")
			c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
			c.JSON(int(pd.Status), pd)
			return
		}
	}

	af.Mu.Lock()
	defer af.Mu.Unlock()

	qosAfSub := af.NewQosSub(qosSub)

	asc := p.convertQosSubToAppSessionContext(qosSub)
	appSessID, pd, err := p.Consumer().PostAppSessions(asc)
	switch {
	case pd != nil:
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	case err != nil:
		problemDetails := openapi.ProblemDetailsSystemFailure("Query to PCF failed")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, problemDetails.Cause)
		c.JSON(int(problemDetails.Status), problemDetails)
		return
	}
	qosAfSub.AppSessID = appSessID

	af.QosSubs[qosAfSub.SubID] = qosAfSub
	nefCtx.AddAf(af)

	qosSub.Self = p.genQosSubURI(scsAsID, qosAfSub.SubID)
	c.Header("Location", qosSub.Self)
	qosAfSub.Log.Infow("QoS session subscription created", "app_sess_id", appSessID)
	c.JSON(http.StatusCreated, qosSub)
}

// GetAsSessionWithQoSSubscriptions reads all of an AF's subscriptions.
// 3GPP TS 29.122 clause 4.4.2
func (p *Processor) GetAsSessionWithQoSSubscriptions(c *gin.Context, scsAsID string) {
	logger.QosLog.Infow("QoS session subscriptions read request received", "scs_as_id", scsAsID)

	af := p.Context().GetAf(scsAsID)
	if af == nil {
		pd := openapi.ProblemDetailsDataNotFound("Given AF is not existed")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	af.Mu.RLock()
	defer af.Mu.RUnlock()

	subs := make([]models.AsSessionWithQoSSubscription, 0, len(af.QosSubs))
	for _, sub := range af.QosSubs {
		subs = append(subs, *sub.QosSub)
	}
	c.JSON(http.StatusOK, subs)
}

// GetIndividualAsSessionWithQoSSubscription reads one subscription.
// 3GPP TS 29.122 clause 4.4.3
func (p *Processor) GetIndividualAsSessionWithQoSSubscription(
	c *gin.Context, scsAsID, subID string,
) {
	logger.QosLog.Infow("QoS session subscription read request received", "scs_as_id", scsAsID, "sub_id", subID)

	af, sub, pd := p.findQosSub(scsAsID, subID)
	if pd != nil {
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}
	af.Mu.RLock()
	defer af.Mu.RUnlock()
	c.JSON(http.StatusOK, sub.QosSub)
}

// PutIndividualAsSessionWithQoSSubscription replaces a subscription.
// 3GPP TS 29.122 clause 4.4.3
func (p *Processor) PutIndividualAsSessionWithQoSSubscription(
	c *gin.Context, scsAsID, subID string,
	qosSub *models.AsSessionWithQoSSubscription,
) {
	logger.QosLog.Infow("QoS session subscription replace request received", "scs_as_id", scsAsID, "sub_id", subID)

	if pd := validateQosSub(qosSub); pd != nil {
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	af, sub, pd := p.findQosSub(scsAsID, subID)
	if pd != nil {
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	af.Mu.Lock()
	defer af.Mu.Unlock()

	asc := p.convertQosSubToAppSessionContext(qosSub)
	appSessID, pdPcf, err := p.Consumer().PostAppSessions(asc)
	switch {
	case pdPcf != nil:
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pdPcf.Cause)
		c.JSON(int(pdPcf.Status), pdPcf)
		return
	case err != nil:
		problemDetails := openapi.ProblemDetailsSystemFailure("Query to PCF failed")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, problemDetails.Cause)
		c.JSON(int(problemDetails.Status), problemDetails)
		return
	}

	sub.QosSub = qosSub
	sub.AppSessID = appSessID
	qosSub.Self = p.genQosSubURI(scsAsID, subID)
	c.JSON(http.StatusOK, qosSub)
}

// DeleteIndividualAsSessionWithQoSSubscription removes a subscription and the
// PCF application session it created.
// 3GPP TS 29.122 clause 4.4.3
func (p *Processor) DeleteIndividualAsSessionWithQoSSubscription(
	c *gin.Context, scsAsID, subID string,
) {
	logger.QosLog.Infow("QoS session subscription delete request received", "scs_as_id", scsAsID, "sub_id", subID)

	af, sub, pd := p.findQosSub(scsAsID, subID)
	if pd != nil {
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	af.Mu.Lock()
	defer af.Mu.Unlock()

	if sub.AppSessID != "" {
		if _, pdPcf, err := p.Consumer().DeleteAppSession(sub.AppSessID); err != nil {
			// The subscription is going away regardless: leaving it in place
			// because the PCF is unreachable would strand the AF with a resource
			// it cannot remove. Log loudly instead.
			sub.Log.Warnw("PCF application session could not be deleted", "app_sess_id", sub.AppSessID, "error", err)
		} else if pdPcf != nil {
			sub.Log.Warnw("PCF refused to delete the application session", "app_sess_id", sub.AppSessID, "detail", pdPcf.Detail)
		}
	}

	delete(af.QosSubs, subID)
	sub.Log.Infow("QoS session subscription deleted")
	c.Status(http.StatusNoContent)
}

// findQosSub looks up one subscription, returning ProblemDetails when either the
// AF or the subscription is unknown.
func (p *Processor) findQosSub(scsAsID, subID string) (
	*nef_context.AfData, *nef_context.AfQosSubscription, *models.ProblemDetails,
) {
	af := p.Context().GetAf(scsAsID)
	if af == nil {
		return nil, nil, openapi.ProblemDetailsDataNotFound("Given AF is not existed")
	}
	af.Mu.RLock()
	sub, ok := af.QosSubs[subID]
	af.Mu.RUnlock()
	if !ok {
		return nil, nil, openapi.ProblemDetailsDataNotFound("Subscription is not found")
	}
	return af, sub, nil
}

func (p *Processor) genQosSubURI(afID, subID string) string {
	// e.g. https://nef:29505/3gpp-as-session-with-qos/v1/{scsAsId}/subscriptions/{subId}
	return p.Config().ServiceUri(factory.ServiceAsSessWithQos) + "/" + afID + "/subscriptions/" + subID
}
