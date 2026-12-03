// SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
// SPDX-FileCopyrightText: 2026 TOSSI Foundation
// SPDX-License-Identifier: Apache-2.0

package processor

import (
	"net/http"

	nef_context "github.com/TOSSI-Foundation/tossi-nef/internal/context"
	"github.com/TOSSI-Foundation/tossi-nef/internal/logger"
	"github.com/TOSSI-Foundation/tossi-nef/pkg/factory"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi/models"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/util/metrics/sbi"
	"github.com/gin-gonic/gin"
)

// Background Data Transfer - 3GPP TS 29.122 clause 5.9
//
// An application with a lot of non-urgent data - a firmware image for a fleet of
// devices, a map update, an overnight backup - asks the network when to send it.
// The network answers with candidate time windows, each with a rating group and
// bit-rate caps, and the application picks one. Both sides win: the operator moves
// the load off peak, and the application gets a cheaper rating group for agreeing
// to wait.
//
// Path: AF -> NEF -> Npcf_BDTPolicyControl POST /bdtpolicies -> PCF -> UDR.
//
// The PCF decides, so nothing here touches a PDU session and D-1 does not apply.
// What the AF gets back is a referenceId, which it later quotes when it actually
// starts the transfer.

// validateBdt rejects what the PCF would reject anyway, or what this deployment
// cannot honour, naming the field.
func validateBdt(bdt *Bdt) *models.ProblemDetails {
	if bdt.AspId == "" {
		return openapi.ProblemDetailsMalformedReqSyntax("Missing aspId")
	}

	if bdt.NumberOfUEs <= 0 {
		return openapi.ProblemDetailsMalformedReqSyntax("numberOfUEs must be greater than zero")
	}

	if bdt.VolumePerUE == nil {
		return openapi.ProblemDetailsMalformedReqSyntax("Missing volumePerUE")
	}
	// A request to move zero bytes has nothing to negotiate about.
	if bdt.VolumePerUE.TotalVolume <= 0 &&
		bdt.VolumePerUE.DownlinkVolume <= 0 &&
		bdt.VolumePerUE.UplinkVolume <= 0 {
		return openapi.ProblemDetailsMalformedReqSyntax(
			"volumePerUE must set one of totalVolume, downlinkVolume or uplinkVolume")
	}

	if bdt.DesiredTimeWindow == nil {
		return openapi.ProblemDetailsMalformedReqSyntax("Missing desiredTimeWindow")
	}
	if bdt.DesiredTimeWindow.StartTime == nil || bdt.DesiredTimeWindow.StopTime == nil {
		return openapi.ProblemDetailsMalformedReqSyntax(
			"desiredTimeWindow needs both startTime and stopTime")
	}
	if !bdt.DesiredTimeWindow.StopTime.After(*bdt.DesiredTimeWindow.StartTime) {
		return openapi.ProblemDetailsMalformedReqSyntax(
			"desiredTimeWindow stopTime must be after startTime")
	}

	// warningNotification asks the PCF to tell the AF when a negotiated policy stops
	// being valid. TOSSI Core's PCF never sends it: BdtNotification appears in its
	// routers only as an inbound stub, and nothing in the repo builds or posts one.
	// Accepting the flag would promise a warning that never arrives - and an AF that
	// asked for one may well be relying on it - so it is refused explicitly.
	if bdt.WarningNotification {
		pd := openapi.ProblemDetailsMalformedReqSyntax(
			"warningNotification is not supported: this PCF never sends a BdtNotification")
		pd.Status = http.StatusNotImplemented
		pd.Title = "Not Implemented"
		return pd
	}
	return nil
}

// PostBdtSubscription negotiates a background transfer window with the PCF.
// 3GPP TS 29.122 clause 5.9.2
func (p *Processor) PostBdtSubscription(c *gin.Context, scsAsID string, bdt *Bdt) {
	logger.BdtLog.Infow("BDT subscription create request received", "scs_as_id", scsAsID, "asp_id", bdt.AspId)

	if pd := validateBdt(bdt); pd != nil {
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	nefCtx := p.Context()
	af := nefCtx.GetAf(scsAsID)
	if af == nil {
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

	policy, bdtPolicyID, pd, err := p.Consumer().CreateBdtPolicy(bdt.toBdtReqData())
	if err != nil {
		logger.BdtLog.Errorw("BDT negotiation with the PCF failed", "error", err)
		problemDetails := openapi.ProblemDetailsSystemFailure("Query to PCF failed")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, problemDetails.Cause)
		c.JSON(int(problemDetails.Status), problemDetails)
		return
	}
	if pd != nil {
		// 503 "UDR query failed" here means the UDR's /policy-data/bdt-data route is
		// not answering - the PCF treats that as fatal. See D-13.
		logger.BdtLog.Warnw("PCF refused the BDT request", "status", pd.Status, "detail", pd.Detail)
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	bdtSub := af.NewBdtSub(bdt)
	bdtSub.BdtPolicyID = bdtPolicyID

	bdt.applyBdtPolicy(policy)
	bdt.Self = p.genBdtSubURI(scsAsID, bdtSub.SubID)

	af.BdtSubs[bdtSub.SubID] = bdtSub
	nefCtx.AddAf(af)

	c.Header("Location", bdt.Self)
	bdtSub.Log.Infow("BDT negotiated with the PCF", "asp_id", bdt.AspId, "candidate_policies", len(bdt.TransferPolicies), "reference_id", bdt.ReferenceId)
	c.JSON(http.StatusCreated, bdt)
}

// GetBdtSubscriptions reads all of an AF's BDT subscriptions.
// 3GPP TS 29.122 clause 5.9.2
func (p *Processor) GetBdtSubscriptions(c *gin.Context, scsAsID string) {
	logger.BdtLog.Infow("BDT subscriptions read request received", "scs_as_id", scsAsID)

	af := p.Context().GetAf(scsAsID)
	if af == nil {
		pd := openapi.ProblemDetailsDataNotFound("Given AF is not existed")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	af.Mu.RLock()
	defer af.Mu.RUnlock()

	subs := make([]Bdt, 0, len(af.BdtSubs))
	for _, sub := range af.BdtSubs {
		if info, ok := sub.Bdt.(*Bdt); ok {
			subs = append(subs, *info)
		}
	}
	c.JSON(http.StatusOK, subs)
}

// GetIndividualBdtSubscription reads one subscription, refreshed from the PCF.
//
// The PCF is asked rather than the cached copy returned, because the negotiated
// policy is the PCF's to change - it may have revised the candidates since.
// 3GPP TS 29.122 clause 5.9.3
func (p *Processor) GetIndividualBdtSubscription(c *gin.Context, scsAsID, subID string) {
	logger.BdtLog.Infow("BDT subscription read request received", "scs_as_id", scsAsID, "sub_id", subID)

	af, sub, pd := p.findBdtSub(scsAsID, subID)
	if pd != nil {
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	af.Mu.Lock()
	defer af.Mu.Unlock()

	bdt, ok := sub.Bdt.(*Bdt)
	if !ok {
		problemDetails := openapi.ProblemDetailsSystemFailure("Subscription holds no BDT request")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, problemDetails.Cause)
		c.JSON(int(problemDetails.Status), problemDetails)
		return
	}

	if sub.BdtPolicyID != "" {
		policy, pdPcf, err := p.Consumer().GetBdtPolicy(sub.BdtPolicyID)
		switch {
		case err != nil:
			// Answer from the stored copy rather than failing the read outright: the
			// AF's resource does exist, and a stale policy is more useful than a 500.
			sub.Log.Warnw("BDT policy could not be refreshed from the PCF", "bdt_policy_id", sub.BdtPolicyID, "error", err)
		case pdPcf != nil:
			sub.Log.Warnw("PCF would not return the BDT policy", "bdt_policy_id", sub.BdtPolicyID, "detail", pdPcf.Detail)
		default:
			bdt.applyBdtPolicy(policy)
		}
	}
	c.JSON(http.StatusOK, bdt)
}

// PatchIndividualBdtSubscription selects one of the offered transfer policies.
//
// This is the operation the whole service exists for: until the AF picks a window,
// the PCF has only offered candidates.
// 3GPP TS 29.122 clause 5.9.3
func (p *Processor) PatchIndividualBdtSubscription(
	c *gin.Context, scsAsID, subID string, patch *BdtPatch,
) {
	logger.BdtLog.Infow("BDT subscription update request received", "scs_as_id", scsAsID, "sub_id", subID, "selected_policy", patch.SelectedPolicy)

	if patch.WarningNotification {
		pd := openapi.ProblemDetailsMalformedReqSyntax(
			"warningNotification is not supported: this PCF never sends a BdtNotification")
		pd.Status = http.StatusNotImplemented
		pd.Title = "Not Implemented"
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}
	if patch.SelectedPolicy == 0 {
		pd := openapi.ProblemDetailsMalformedReqSyntax("Missing selectedPolicy")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	af, sub, pd := p.findBdtSub(scsAsID, subID)
	if pd != nil {
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	af.Mu.Lock()
	defer af.Mu.Unlock()

	bdt, ok := sub.Bdt.(*Bdt)
	if !ok {
		problemDetails := openapi.ProblemDetailsSystemFailure("Subscription holds no BDT request")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, problemDetails.Cause)
		c.JSON(int(problemDetails.Status), problemDetails)
		return
	}

	// Check the choice against what was actually offered. The PCF would refuse an
	// unknown id too, but with "Cannot find TransPolicyId[N]" and a 404, which reads
	// as if the subscription were missing rather than the choice invalid.
	if !bdt.offersPolicy(patch.SelectedPolicy) {
		problemDetails := openapi.ProblemDetailsMalformedReqSyntax(
			"selectedPolicy is not one of the offered transferPolicies")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, problemDetails.Cause)
		c.JSON(int(problemDetails.Status), problemDetails)
		return
	}

	policy, pdPcf, err := p.Consumer().SelectTransferPolicy(sub.BdtPolicyID, patch.SelectedPolicy)
	if err != nil {
		sub.Log.Errorw("Transfer policy selection at the PCF failed", "error", err)
		problemDetails := openapi.ProblemDetailsSystemFailure("Query to PCF failed")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, problemDetails.Cause)
		c.JSON(int(problemDetails.Status), problemDetails)
		return
	}
	if pdPcf != nil {
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pdPcf.Cause)
		c.JSON(int(pdPcf.Status), pdPcf)
		return
	}

	bdt.applyBdtPolicy(policy)
	// The PCF echoes the whole policy back, so trust the AF's choice only after it
	// has been reflected; if the PCF returned nothing usable, record it anyway.
	if bdt.SelectedPolicy == 0 {
		bdt.SelectedPolicy = patch.SelectedPolicy
	}

	sub.Log.Infow("Transfer policy selected", "selected_policy", bdt.SelectedPolicy, "asp_id", bdt.AspId, "reference_id", bdt.ReferenceId)
	c.JSON(http.StatusOK, bdt)
}

// PutIndividualBdtSubscription replaces a subscription, which means renegotiating.
//
// The PCF has no replace operation for a BDT policy - and no delete either - so a
// new policy is negotiated and the old one is left behind. That is recorded rather
// than glossed over: see D-14.
// 3GPP TS 29.122 clause 5.9.3
func (p *Processor) PutIndividualBdtSubscription(
	c *gin.Context, scsAsID, subID string, bdt *Bdt,
) {
	logger.BdtLog.Infow("BDT subscription replace request received", "scs_as_id", scsAsID, "sub_id", subID)

	if pd := validateBdt(bdt); pd != nil {
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	af, sub, pd := p.findBdtSub(scsAsID, subID)
	if pd != nil {
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	af.Mu.Lock()
	defer af.Mu.Unlock()

	policy, bdtPolicyID, pdPcf, err := p.Consumer().CreateBdtPolicy(bdt.toBdtReqData())
	if err != nil {
		problemDetails := openapi.ProblemDetailsSystemFailure("Query to PCF failed")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, problemDetails.Cause)
		c.JSON(int(problemDetails.Status), problemDetails)
		return
	}
	if pdPcf != nil {
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pdPcf.Cause)
		c.JSON(int(pdPcf.Status), pdPcf)
		return
	}

	if sub.BdtPolicyID != "" && sub.BdtPolicyID != bdtPolicyID {
		sub.Log.Warnw("BDT policy left behind by this replacement: the PCF has no DELETE on /bdtpolicies, so it "+
			"cannot be released", "bdt_policy_id", sub.BdtPolicyID)
	}

	sub.BdtPolicyID = bdtPolicyID
	bdt.applyBdtPolicy(policy)
	bdt.Self = p.genBdtSubURI(scsAsID, subID)
	sub.Bdt = bdt

	c.JSON(http.StatusOK, bdt)
}

// DeleteIndividualBdtSubscription removes the AF's subscription.
//
// The PCF's BDT resource cannot be withdrawn - TS 29.554 gives the Individual BDT
// policy resource no DELETE, and TOSSI Core's PCF mounts only POST, GET and PATCH - so
// the negotiated policy and the UDR's bdtData outlive the AF's subscription. That is
// logged rather than hidden. The NEF does not reach into the UDR to delete the data
// itself: it is the PCF's, written by the PCF, and deleting it behind the PCF's back
// would leave the PCF's in-memory BdtPolicyPool disagreeing with the database.
// 3GPP TS 29.122 clause 5.9.3
func (p *Processor) DeleteIndividualBdtSubscription(c *gin.Context, scsAsID, subID string) {
	logger.BdtLog.Infow("BDT subscription delete request received", "scs_as_id", scsAsID, "sub_id", subID)

	af, sub, pd := p.findBdtSub(scsAsID, subID)
	if pd != nil {
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	af.Mu.Lock()
	defer af.Mu.Unlock()

	if sub.BdtPolicyID != "" {
		sub.Log.Infow("BDT policy stays in the PCF: the PCF has no DELETE for it", "bdt_policy_id", sub.BdtPolicyID)
	}

	delete(af.BdtSubs, subID)
	sub.Log.Infow("BDT subscription deleted")
	c.Status(http.StatusNoContent)
}

func (p *Processor) findBdtSub(scsAsID, subID string) (
	*nef_context.AfData, *nef_context.AfBdtSubscription, *models.ProblemDetails,
) {
	af := p.Context().GetAf(scsAsID)
	if af == nil {
		return nil, nil, openapi.ProblemDetailsDataNotFound("Given AF is not existed")
	}
	af.Mu.RLock()
	sub, ok := af.BdtSubs[subID]
	af.Mu.RUnlock()
	if !ok {
		return nil, nil, openapi.ProblemDetailsDataNotFound("Subscription is not found")
	}
	return af, sub, nil
}

func (p *Processor) genBdtSubURI(afID, subID string) string {
	return p.Config().ServiceUri(factory.ServiceBdt) + "/" + afID + "/subscriptions/" + subID
}
