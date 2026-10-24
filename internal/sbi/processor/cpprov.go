// SPDX-FileCopyrightText: 2026 TOSSI Foundation
// SPDX-License-Identifier: Apache-2.0

package processor

import (
	"net/http"

	nef_context "github.com/free5gc/nef/internal/context"
	"github.com/free5gc/nef/internal/logger"
	"github.com/free5gc/nef/pkg/factory"
	"github.com/free5gc/openapi"
	"github.com/free5gc/openapi/models"
	"github.com/free5gc/util/metrics/sbi"
	"github.com/gin-gonic/gin"
)

// CP Parameter Provisioning - 3GPP TS 29.122 clause 5.10
//
// An AF tells the network how a device is expected to behave: how often it wakes,
// how long it talks, whether it is stationary, what its traffic looks like. The
// network uses that to optimise paging and reachability rather than guessing.
// The classic case is an IoT fleet - thousands of sensors that wake hourly and
// send a few hundred bytes.
//
// Path: AF -> NEF -> Nudm_ParameterProvision PATCH /{gpsi}/pp-data -> UDR.
//
// Note what is NOT in that path: no PCF, no SMF, no PDU session. Provisioning is
// subscriber data, so unlike the traffic-influence and QoS services this does not
// depend on a policy update being accepted by the SMF.

// validateCpInfo rejects requests the UDM would reject anyway, naming the field.
func validateCpInfo(cpInfo *CpInfo) *models.ProblemDetails {
	if cpInfo.gpsi() == "" {
		// externalGroupId is accepted by TS 29.122 but group provisioning needs a
		// group-to-member expansion the UDM does not offer here, so say so plainly
		// rather than silently provisioning nothing.
		if cpInfo.ExternalGroupId != "" {
			return openapi.ProblemDetailsMalformedReqSyntax(
				"externalGroupId is not supported; provide externalId or msisdn")
		}
		return openapi.ProblemDetailsMalformedReqSyntax(
			"Missing one of externalId or msisdn")
	}

	if len(cpInfo.CpParameterSets) == 0 {
		return openapi.ProblemDetailsMalformedReqSyntax("Missing cpParameterSets")
	}

	seen := make(map[string]struct{}, len(cpInfo.CpParameterSets))
	for i := range cpInfo.CpParameterSets {
		set := &cpInfo.CpParameterSets[i]
		if set.SetId == "" {
			return openapi.ProblemDetailsMalformedReqSyntax(
				"Missing setId in cpParameterSets at index " + itoa32(int32(i)))
		}
		if _, dup := seen[set.SetId]; dup {
			return openapi.ProblemDetailsMalformedReqSyntax(
				"Duplicate setId [" + set.SetId + "] in cpParameterSets")
		}
		seen[set.SetId] = struct{}{}

		switch set.PeriodicCommunicationIndicator {
		case "", PeriodicCommunicationIndicatorPeriodically, PeriodicCommunicationIndicatorOnDemand:
		default:
			return openapi.ProblemDetailsMalformedReqSyntax(
				"Invalid periodicCommunicationIndicator [" +
					string(set.PeriodicCommunicationIndicator) + "]")
		}

		// A periodic UE without a period tells the network nothing it can act on.
		if set.PeriodicCommunicationIndicator == PeriodicCommunicationIndicatorPeriodically &&
			set.PeriodicTime == 0 {
			return openapi.ProblemDetailsMalformedReqSyntax(
				"periodicTime is required when periodicCommunicationIndicator is PERIODICALLY")
		}
	}
	return nil
}

// PostCpProvisioningSubscription creates a CP provisioning subscription and
// pushes the parameters to the UDM.
// 3GPP TS 29.122 clause 5.10.2
func (p *Processor) PostCpProvisioningSubscription(
	c *gin.Context,
	scsAsID string,
	cpInfo *CpInfo,
) {
	logger.CpProvLog.Infof("PostCpProvisioningSubscription - scsAsID[%s]", scsAsID)

	if pd := validateCpInfo(cpInfo); pd != nil {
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

	cpSub := af.NewCpSub(cpInfo)

	// Provision every set. The UDM stores one ExpectedUeBehaviour per UE, so the
	// last set wins for overlapping fields; this is reported rather than hidden.
	if pd, err := p.provisionSets(scsAsID, cpInfo); err != nil {
		problemDetails := openapi.ProblemDetailsSystemFailure("Query to UDM failed")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, problemDetails.Cause)
		c.JSON(int(problemDetails.Status), problemDetails)
		return
	} else if pd != nil {
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	cpInfo.Self = p.genCpSubURI(scsAsID, cpSub.SubID)
	for i := range cpInfo.CpParameterSets {
		cpInfo.CpParameterSets[i].Self = cpInfo.Self + "/cpSets/" + cpInfo.CpParameterSets[i].SetId
	}

	af.CpSubs[cpSub.SubID] = cpSub
	nefCtx.AddAf(af)

	c.Header("Location", cpInfo.Self)
	cpSub.Log.Infof("CP provisioning subscription created for gpsi[%s], %d set(s)",
		cpInfo.gpsi(), len(cpInfo.CpParameterSets))
	c.JSON(http.StatusCreated, cpInfo)
}

// provisionSets pushes each parameter set to the UDM.
func (p *Processor) provisionSets(afID string, cpInfo *CpInfo) (*models.ProblemDetails, error) {
	for i := range cpInfo.CpParameterSets {
		set := &cpInfo.CpParameterSets[i]
		ppData := &models.PpData{
			ExpectedUeBehaviourParameters: set.toExpectedUeBehaviour(afID),
			SupportedFeatures:             cpInfo.SupportedFeatures,
		}
		pd, err := p.Consumer().ProvisionUeParameters(cpInfo.gpsi(), ppData)
		if err != nil {
			logger.CpProvLog.Errorf("UDM provisioning failed for set[%s]: %v", set.SetId, err)
			return nil, err
		}
		if pd != nil {
			logger.CpProvLog.Warnf("UDM rejected set[%s]: %s", set.SetId, pd.Detail)
			return pd, nil
		}
		logger.CpProvLog.Infof("Provisioned set[%s] for gpsi[%s]", set.SetId, cpInfo.gpsi())
	}
	return nil, nil
}

// GetCpProvisioningSubscriptions reads all of an AF's subscriptions.
// 3GPP TS 29.122 clause 5.10.2
func (p *Processor) GetCpProvisioningSubscriptions(c *gin.Context, scsAsID string) {
	logger.CpProvLog.Infof("GetCpProvisioningSubscriptions - scsAsID[%s]", scsAsID)

	af := p.Context().GetAf(scsAsID)
	if af == nil {
		pd := openapi.ProblemDetailsDataNotFound("Given AF is not existed")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	af.Mu.RLock()
	defer af.Mu.RUnlock()

	subs := make([]CpInfo, 0, len(af.CpSubs))
	for _, sub := range af.CpSubs {
		if info, ok := sub.CpInfo.(*CpInfo); ok {
			subs = append(subs, *info)
		}
	}
	c.JSON(http.StatusOK, subs)
}

// GetIndividualCpProvisioningSubscription reads one subscription.
// 3GPP TS 29.122 clause 5.10.3
func (p *Processor) GetIndividualCpProvisioningSubscription(c *gin.Context, scsAsID, subID string) {
	logger.CpProvLog.Infof("GetIndividualCpProvisioningSubscription - scsAsID[%s], subID[%s]",
		scsAsID, subID)

	af, sub, pd := p.findCpSub(scsAsID, subID)
	if pd != nil {
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}
	af.Mu.RLock()
	defer af.Mu.RUnlock()
	c.JSON(http.StatusOK, sub.CpInfo)
}

// PutIndividualCpProvisioningSubscription replaces a subscription and re-provisions.
// 3GPP TS 29.122 clause 5.10.3
func (p *Processor) PutIndividualCpProvisioningSubscription(
	c *gin.Context, scsAsID, subID string, cpInfo *CpInfo,
) {
	logger.CpProvLog.Infof("PutIndividualCpProvisioningSubscription - scsAsID[%s], subID[%s]",
		scsAsID, subID)

	if pd := validateCpInfo(cpInfo); pd != nil {
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	af, sub, pd := p.findCpSub(scsAsID, subID)
	if pd != nil {
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	af.Mu.Lock()
	defer af.Mu.Unlock()

	if pdUdm, err := p.provisionSets(scsAsID, cpInfo); err != nil {
		problemDetails := openapi.ProblemDetailsSystemFailure("Query to UDM failed")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, problemDetails.Cause)
		c.JSON(int(problemDetails.Status), problemDetails)
		return
	} else if pdUdm != nil {
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pdUdm.Cause)
		c.JSON(int(pdUdm.Status), pdUdm)
		return
	}

	cpInfo.Self = p.genCpSubURI(scsAsID, subID)
	sub.CpInfo = cpInfo
	c.JSON(http.StatusOK, cpInfo)
}

// DeleteIndividualCpProvisioningSubscription removes a subscription.
//
// The provisioned data is cleared by pushing an empty ExpectedUeBehaviour: the
// UDM has no "delete provisioned parameters" operation, and leaving stale
// behaviour hints in subscriber data after the AF has withdrawn them would let the
// network keep optimising for a pattern nobody claims any more.
// 3GPP TS 29.122 clause 5.10.3
func (p *Processor) DeleteIndividualCpProvisioningSubscription(c *gin.Context, scsAsID, subID string) {
	logger.CpProvLog.Infof("DeleteIndividualCpProvisioningSubscription - scsAsID[%s], subID[%s]",
		scsAsID, subID)

	af, sub, pd := p.findCpSub(scsAsID, subID)
	if pd != nil {
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	af.Mu.Lock()
	defer af.Mu.Unlock()

	// Removing the subscription also withdraws what it provisioned: the
	// parameters only describe this AF's expectation of the UE, so leaving them
	// in the UDR would keep influencing paging after the AF stopped asking.
	// A failure here is logged rather than returned - the subscription is being
	// deleted either way, and TS 29.122 gives DELETE no way to report a partial
	// result.
	if info, ok := sub.CpInfo.(*CpInfo); ok && info.gpsi() != "" {
		if pdUdm, err := p.Consumer().ClearUeParameters(info.gpsi()); err != nil {
			sub.Log.Warnf("Could not clear provisioned parameters for gpsi[%s]: %v",
				info.gpsi(), err)
		} else if pdUdm != nil {
			sub.Log.Warnf("UDM rejected clearing gpsi[%s]: %s", info.gpsi(), pdUdm.Detail)
		}
	}

	delete(af.CpSubs, subID)
	sub.Log.Infoln("CP provisioning subscription deleted")
	c.Status(http.StatusNoContent)
}

func (p *Processor) findCpSub(scsAsID, subID string) (
	*nef_context.AfData, *nef_context.AfCpSubscription, *models.ProblemDetails,
) {
	af := p.Context().GetAf(scsAsID)
	if af == nil {
		return nil, nil, openapi.ProblemDetailsDataNotFound("Given AF is not existed")
	}
	af.Mu.RLock()
	sub, ok := af.CpSubs[subID]
	af.Mu.RUnlock()
	if !ok {
		return nil, nil, openapi.ProblemDetailsDataNotFound("Subscription is not found")
	}
	return af, sub, nil
}

func (p *Processor) genCpSubURI(afID, subID string) string {
	return p.Config().ServiceUri(factory.ServiceCpProvisioning) + "/" + afID + "/subscriptions/" + subID
}
