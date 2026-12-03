// SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
// SPDX-FileCopyrightText: 2026 TOSSI Foundation
// SPDX-License-Identifier: Apache-2.0

package processor

import (
	tossilog "github.com/TOSSI-Foundation/Tossi-libs/util/logger"
	"net/http"
	"sort"
	"strings"
	"time"

	nef_context "github.com/TOSSI-Foundation/tossi-nef/internal/context"
	"github.com/TOSSI-Foundation/tossi-nef/internal/logger"
	"github.com/TOSSI-Foundation/tossi-nef/pkg/factory"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi/models"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/util/metrics/sbi"
	"github.com/gin-gonic/gin"
)

// Monitoring Event - 3GPP TS 29.122 clause 5.3
//
// An AF asks the network about a UE it cannot see for itself: where is it, is it
// reachable, has it dropped off the network. This is the service a fleet operator
// uses to find a vehicle, or a metering platform uses to tell "the device is
// broken" apart from "the device is asleep".
//
// Path: AF -> NEF -> Namf_EventExposure POST /subscriptions -> AMF.
//
// Two things shape this implementation, both established by reading TOSSI Core's AMF
// rather than assumed:
//
//  1. The AMF returns reports for events flagged immediateFlag in the *subscribe
//     response*, and has no outbound notifier at all - it stores eventNotifyUri and
//     never posts to it. So a one-time monitoring request (TS 29.122:
//     maximumNumberOfReports == 1) is answered completely and correctly here, while
//     a continuous subscription is stored and will not notify on this core. That is
//     an AMF gap, not a NEF one, and it is logged loudly rather than hidden.
//  2. The AMF matches UEs by SUPI and refuses anything else with
//     "UE is not served by this AMF". An AF only knows the GPSI, so every request
//     goes through the identifier translation built for Step 1.

// validateMonSub rejects what the AMF would reject anyway, or what this NEF cannot
// answer, naming the field.
func validateMonSub(monSub *MonitoringEventSubscription) *models.ProblemDetails {
	if monSub.gpsi() == "" {
		if monSub.ExternalGroupId != "" {
			// The AMF can subscribe by groupId, but it matches its own internal
			// group identity, and nothing maps an external group to it here.
			return openapi.ProblemDetailsMalformedReqSyntax(
				"externalGroupId is not supported; provide externalId or msisdn")
		}
		return openapi.ProblemDetailsMalformedReqSyntax(
			"Missing one of externalId or msisdn")
	}

	// TS 29.122 makes notificationDestination mandatory even for a one-time
	// request, where it is never used.
	if monSub.NotificationDestination == "" {
		return openapi.ProblemDetailsMalformedReqSyntax("Missing notificationDestination")
	}

	if monSub.MonitoringType == "" {
		return openapi.ProblemDetailsMalformedReqSyntax("Missing monitoringType")
	}

	if _, ok := supportedMonitoringTypes[monSub.MonitoringType]; !ok {
		// Distinguish "not a monitoring type" from "a real monitoring type this
		// deployment cannot answer": an AF can act on the second, and telling it
		// which types do work saves it guessing.
		if !isKnownMonitoringType(monSub.MonitoringType) {
			return openapi.ProblemDetailsMalformedReqSyntax(
				"Invalid monitoringType [" + string(monSub.MonitoringType) + "]")
		}
		pd := openapi.ProblemDetailsMalformedReqSyntax(
			"monitoringType [" + string(monSub.MonitoringType) +
				"] is not supported; supported types are " + supportedTypeList())
		pd.Status = http.StatusNotImplemented
		pd.Title = "Not Implemented"
		return pd
	}

	if monSub.MaximumNumberOfReports < 0 {
		return openapi.ProblemDetailsMalformedReqSyntax(
			"maximumNumberOfReports must not be negative")
	}

	if monSub.ReachabilityType != "" &&
		monSub.ReachabilityType != ReachabilityTypeSms &&
		monSub.ReachabilityType != ReachabilityTypeData {
		return openapi.ProblemDetailsMalformedReqSyntax(
			"Invalid reachabilityType [" + string(monSub.ReachabilityType) + "]")
	}

	if monSub.MonitorExpireTime != nil && monSub.MonitorExpireTime.Before(time.Now()) {
		return openapi.ProblemDetailsMalformedReqSyntax("monitorExpireTime is in the past")
	}
	return nil
}

func isKnownMonitoringType(t MonitoringType) bool {
	switch t {
	case MonitoringTypeLossOfConnectivity, MonitoringTypeUeReachability,
		MonitoringTypeLocationReporting, MonitoringTypeChangeOfImsiImeiAssociation,
		MonitoringTypeRoamingStatus, MonitoringTypeCommunicationFailure,
		MonitoringTypeAvailabilityAfterDdnFailure, MonitoringTypeNumberOfUesInAnArea,
		MonitoringTypePdnConnectivityStatus, MonitoringTypeDownlinkDataDeliveryStatus,
		MonitoringTypeApiSupportCapability, MonitoringTypeNumOfRegdUes,
		MonitoringTypeGroupMemberListChange:
		return true
	}
	return false
}

// supportedTypeList renders the supported types in a stable order, so the error an
// AF sees does not change between calls with Go's map iteration.
func supportedTypeList() string {
	names := make([]string, 0, len(supportedMonitoringTypes))
	for t := range supportedMonitoringTypes {
		names = append(names, string(t))
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

// toAmfEventSubscription builds the southbound subscription for one UE.
//
// The AMF is asked for the event with immediateFlag set, because that is what makes
// it evaluate the event at subscribe time and return the report in the response.
// A one-time request additionally uses trigger ONE_TIME, which makes the AMF mark
// the report state inactive so it does not hold the subscription open for a report
// it will never send.
func (p *Processor) toAmfEventSubscription(
	supi string, monSub *MonitoringEventSubscription, notifyUri, correlationID string,
) *models.AmfEventSubscription {
	event := models.AmfEvent{
		Type:          supportedMonitoringTypes[monSub.MonitoringType],
		ImmediateFlag: true,
	}
	if monSub.MaximumNumberOfReports > 0 {
		event.MaxReports = monSub.MaximumNumberOfReports
	}

	sub := &models.AmfEventSubscription{
		EventList: []models.AmfEvent{event},
		// All three are non-optional in AmfEventSubscription. The notify URI is the
		// NEF's own callback, not the AF's notificationDestination: the AF must
		// never be handed a core-internal notification, and the NEF is the one that
		// would translate the report.
		EventNotifyUri:      notifyUri,
		NotifyCorrelationId: correlationID,
		NfId:                p.Context().NfInstID(),
		Supi:                supi,
	}

	if monSub.isOneTime() {
		sub.Options = &models.AmfEventMode{
			Trigger: models.AmfEventTrigger_ONE_TIME,
		}
	} else {
		sub.Options = &models.AmfEventMode{
			Trigger:    models.AmfEventTrigger_CONTINUOUS,
			MaxReports: monSub.MaximumNumberOfReports,
			Expiry:     monSub.MonitorExpireTime,
		}
	}
	return sub
}

// toMonitoringEventReport translates one AMF report into the AF-facing report.
//
// Only fields with a real counterpart are carried; an AMF report for one event type
// leaves everything else zero, so translating blindly would emit fields that say
// nothing. ok=false means the report holds nothing worth sending - for
// LOSS_OF_CONNECTIVITY a registered UE is the normal case and produces no report,
// which is itself the answer.
func toMonitoringEventReport(
	monSub *MonitoringEventSubscription, rep *models.AmfEventReport,
) (MonitoringEventReport, bool) {
	out := MonitoringEventReport{
		MonitoringType: monSub.MonitoringType,
		ExternalId:     monSub.ExternalId,
		Msisdn:         monSub.Msisdn,
		EventTime:      rep.TimeStamp,
	}
	if out.EventTime == nil {
		now := time.Now().UTC()
		out.EventTime = &now
	}

	switch monSub.MonitoringType {
	case MonitoringTypeLocationReporting:
		loc := toLocationInfo(rep.Location)
		if loc == nil {
			return out, false
		}
		out.LocationInfo = loc

	case MonitoringTypeLossOfConnectivity:
		if !isDeregistered(rep.RmInfoList) {
			return out, false
		}
		out.LossOfConnectReason = models.LossOfConnectivityReason_DEREGISTERED
	}
	return out, true
}

// isDeregistered reports whether the UE is deregistered on every access it has.
//
// Any single registered access means the UE is still on the network, so this is
// deliberately "all", not "any".
func isDeregistered(rmInfos []models.RmInfo) bool {
	if len(rmInfos) == 0 {
		return false
	}
	for _, rm := range rmInfos {
		if rm.RmState != models.RmState_DEREGISTERED {
			return false
		}
	}
	return true
}

// toLocationInfo maps the AMF's UserLocation onto TS 29.122's LocationInfo.
//
// Both the NR and the E-UTRA shapes are handled: TOSSI Core reports NR for a 5G UE,
// but the same NEF must not silently return nothing if it is told about an LTE one.
func toLocationInfo(loc *models.UserLocation) *LocationInfo {
	if loc == nil {
		return nil
	}

	out := &LocationInfo{}
	switch {
	case loc.NrLocation != nil:
		nr := loc.NrLocation
		out.AgeOfLocationInfo = ageOfLocation(nr.AgeOfLocationInformation)
		if nr.Ncgi != nil {
			out.CellId = nr.Ncgi.NrCellId
			out.PlmnId = plmnString(nr.Ncgi.PlmnId)
		}
		if nr.Tai != nil {
			out.TrackingAreaId = nr.Tai.Tac
			if out.PlmnId == "" {
				out.PlmnId = plmnString(nr.Tai.PlmnId)
			}
		}
	case loc.EutraLocation != nil:
		eu := loc.EutraLocation
		out.AgeOfLocationInfo = ageOfLocation(eu.AgeOfLocationInformation)
		if eu.Ecgi != nil {
			out.CellId = eu.Ecgi.EutraCellId
			out.PlmnId = plmnString(eu.Ecgi.PlmnId)
		}
		if eu.Tai != nil {
			out.TrackingAreaId = eu.Tai.Tac
			if out.PlmnId == "" {
				out.PlmnId = plmnString(eu.Tai.PlmnId)
			}
		}
	default:
		return nil
	}

	if *out == (LocationInfo{}) {
		return nil
	}
	return out
}

// ageOfLocation passes an age through only when it could be one.
//
// TS 29.122's ageOfLocationInfo is elapsed minutes, so it is never negative.
// TOSSI Core's AMF puts an absolute NGAP timestamp there instead of an elapsed time
// (context/ran_ue.go: SetAgeOfLocationInformation(ngapConvert.TimeStampToInt32(...))),
// and seconds-since-1900 overflows int32 in this decade, which is why a live UE
// reports an age of -295741542 minutes. Emitting that as an age would be worse than
// omitting it, and a compliant AMF sending a real age is unaffected.
func ageOfLocation(age int32) int32 {
	if age < 0 {
		return 0
	}
	return age
}

func plmnString(plmn *models.PlmnId) string {
	if plmn == nil {
		return ""
	}
	return plmn.Mcc + plmn.Mnc
}

// PostMonitoringEventSubscription creates a monitoring subscription, or answers a
// one-time request outright.
// 3GPP TS 29.122 clause 5.3.2
func (p *Processor) PostMonitoringEventSubscription(
	c *gin.Context, scsAsID string, monSub *MonitoringEventSubscription,
) {
	logger.MonEvtLog.Infow("Monitoring event subscription create request received", "scs_as_id", scsAsID, "type", monSub.MonitoringType)

	if pd := validateMonSub(monSub); pd != nil {
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	// The AMF knows the UE only by SUPI.
	supi, pd, err := p.Consumer().GpsiToSupi(monSub.gpsi())
	if err != nil {
		logger.MonEvtLog.Errorw("GPSI to SUPI translation failed", "gpsi", monSub.gpsi(), "error", err)
		problemDetails := openapi.ProblemDetailsSystemFailure("Query to UDM failed")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, problemDetails.Cause)
		c.JSON(int(problemDetails.Status), problemDetails)
		return
	}
	if pd != nil {
		logger.MonEvtLog.Warnw("No SUPI for this GPSI", "gpsi", monSub.gpsi(), "detail", pd.Detail)
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	nefCtx := p.Context()
	af := nefCtx.GetAf(scsAsID)
	if af == nil {
		af = nefCtx.NewAf(scsAsID)
		if af == nil {
			problemDetails := openapi.ProblemDetailsSystemFailure("No resource can be allocated")
			c.Set(sbi.IN_PB_DETAILS_CTX_STR, problemDetails.Cause)
			c.JSON(int(problemDetails.Status), problemDetails)
			return
		}
	}

	af.Mu.Lock()
	defer af.Mu.Unlock()

	monSubCtx := af.NewMonSub(nefCtx.NewCorreID(), monSub)
	subURI := p.genMonSubURI(scsAsID, monSubCtx.SubID)

	amfSub := p.toAmfEventSubscription(supi, monSub, p.amfNotifyUri(), monSubCtx.NotifCorreID)

	created, pdAmf, err := p.Consumer().CreateAmfEventSubscription(amfSub)
	if err != nil {
		logger.MonEvtLog.Errorw("AMF event subscription failed", "error", err)
		problemDetails := openapi.ProblemDetailsSystemFailure("Query to AMF failed")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, problemDetails.Cause)
		c.JSON(int(problemDetails.Status), problemDetails)
		return
	}
	if pdAmf != nil {
		// The usual case here is 403 "UE is not served by this AMF" - the UE is
		// provisioned but not registered. Pass the AMF's own answer through.
		logger.MonEvtLog.Warnw("AMF rejected the event subscription", "supi", supi, "status", pdAmf.Status, "detail", pdAmf.Detail)
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pdAmf.Cause)
		c.JSON(int(pdAmf.Status), pdAmf)
		return
	}

	reports := make([]MonitoringEventReport, 0, len(created.ReportList))
	for i := range created.ReportList {
		// Log what the AMF actually said before translating. A monitoring type can
		// legitimately produce no report - a registered UE has not lost
		// connectivity - and without this there is no way to tell that apart from
		// the AMF having returned nothing at all.
		logger.MonEvtLog.Debugw("AMF report", "i", i, "report_list", tossilog.Lazy(created.ReportList[i]))
		if rep, ok := toMonitoringEventReport(monSub, &created.ReportList[i]); ok {
			reports = append(reports, rep)
		}
	}
	monSub.MonitoringEventReports = reports
	monSub.Self = subURI

	if monSub.isOneTime() {
		// A one-time request creates no resource, so the AMF subscription it used
		// is released rather than left behind. Failing to release it is not worth
		// failing the AF's request over - the report is already in hand - but it
		// must be visible.
		if created.SubscriptionId != "" {
			if pdDel, errDel := p.Consumer().DeleteAmfEventSubscription(
				created.SubscriptionId); errDel != nil {
				monSubCtx.Log.Warnw("AMF event subscription could not be released", "amf_sub_id", created.SubscriptionId, "error", errDel)
			} else if pdDel != nil {
				monSubCtx.Log.Warnw("AMF refused to release the event subscription", "amf_sub_id", created.SubscriptionId, "detail", pdDel.Detail)
			}
		}

		monSubCtx.Log.Infow("One-time monitoring request answered", "type", monSub.MonitoringType, "gpsi", monSub.gpsi(), "reports", len(reports))

		// TS 29.122: a one-time request is answered with 200 and the report
		// inline, not 201 and a subscription.
		c.JSON(http.StatusOK, MonitoringNotification{
			Subscription:           subURI,
			MonitoringEventReports: reports,
		})
		return
	}

	monSubCtx.AmfSubID = created.SubscriptionId
	af.MonSubs[monSubCtx.SubID] = monSubCtx
	nefCtx.AddAf(af)

	// Say this once, clearly, per subscription: the resource exists and is correct,
	// but on this core nothing will ever be posted to notificationDestination.
	monSubCtx.Log.Warnw("Continuous monitoring subscription stored, but the TossiCore AMF has no event "+
		"notification sender: no further report reaches the AF (use maximumNumberOfReports=1 for an answer now)",
		"type", monSub.MonitoringType, "gpsi", monSub.gpsi(), "notification_destination", monSub.NotificationDestination)

	c.Header("Location", subURI)
	c.JSON(http.StatusCreated, monSub)
}

// GetMonitoringEventSubscriptions reads all of an AF's subscriptions.
// 3GPP TS 29.122 clause 5.3.2
func (p *Processor) GetMonitoringEventSubscriptions(c *gin.Context, scsAsID string) {
	logger.MonEvtLog.Infow("Monitoring event subscriptions read request received", "scs_as_id", scsAsID)

	af := p.Context().GetAf(scsAsID)
	if af == nil {
		pd := openapi.ProblemDetailsDataNotFound("Given AF is not existed")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	af.Mu.RLock()
	defer af.Mu.RUnlock()

	subs := make([]MonitoringEventSubscription, 0, len(af.MonSubs))
	for _, sub := range af.MonSubs {
		if info, ok := sub.MonSub.(*MonitoringEventSubscription); ok {
			subs = append(subs, *info)
		}
	}
	c.JSON(http.StatusOK, subs)
}

// GetIndividualMonitoringEventSubscription reads one subscription.
// 3GPP TS 29.122 clause 5.3.3
func (p *Processor) GetIndividualMonitoringEventSubscription(c *gin.Context, scsAsID, subID string) {
	logger.MonEvtLog.Infow("Monitoring event subscription read request received", "scs_as_id", scsAsID, "sub_id", subID)

	af, sub, pd := p.findMonSub(scsAsID, subID)
	if pd != nil {
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}
	af.Mu.RLock()
	defer af.Mu.RUnlock()
	c.JSON(http.StatusOK, sub.MonSub)
}

// PutIndividualMonitoringEventSubscription replaces a subscription.
//
// The AMF has no update operation for an event subscription in TOSSI Core, so the old
// southbound subscription is released and a new one created. Doing it in that order
// would leave the UE unmonitored if the create then failed, so the new one is made
// first and the old one released only once it succeeded.
// 3GPP TS 29.122 clause 5.3.3
func (p *Processor) PutIndividualMonitoringEventSubscription(
	c *gin.Context, scsAsID, subID string, monSub *MonitoringEventSubscription,
) {
	logger.MonEvtLog.Infow("Monitoring event subscription replace request received", "scs_as_id", scsAsID, "sub_id", subID)

	if pd := validateMonSub(monSub); pd != nil {
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	af, sub, pd := p.findMonSub(scsAsID, subID)
	if pd != nil {
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	supi, pdUdm, err := p.Consumer().GpsiToSupi(monSub.gpsi())
	if err != nil {
		problemDetails := openapi.ProblemDetailsSystemFailure("Query to UDM failed")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, problemDetails.Cause)
		c.JSON(int(problemDetails.Status), problemDetails)
		return
	}
	if pdUdm != nil {
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pdUdm.Cause)
		c.JSON(int(pdUdm.Status), pdUdm)
		return
	}

	af.Mu.Lock()
	defer af.Mu.Unlock()

	amfSub := p.toAmfEventSubscription(supi, monSub, p.amfNotifyUri(), sub.NotifCorreID)

	created, pdAmf, err := p.Consumer().CreateAmfEventSubscription(amfSub)
	if err != nil {
		problemDetails := openapi.ProblemDetailsSystemFailure("Query to AMF failed")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, problemDetails.Cause)
		c.JSON(int(problemDetails.Status), problemDetails)
		return
	}
	if pdAmf != nil {
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pdAmf.Cause)
		c.JSON(int(pdAmf.Status), pdAmf)
		return
	}

	// The replacement is in place; drop the one it replaced.
	if sub.AmfSubID != "" {
		if _, errDel := p.Consumer().DeleteAmfEventSubscription(sub.AmfSubID); errDel != nil {
			sub.Log.Warnw("Replaced AMF event subscription could not be released", "amf_sub_id", sub.AmfSubID, "error", errDel)
		}
	}

	reports := make([]MonitoringEventReport, 0, len(created.ReportList))
	for i := range created.ReportList {
		if rep, ok := toMonitoringEventReport(monSub, &created.ReportList[i]); ok {
			reports = append(reports, rep)
		}
	}
	monSub.MonitoringEventReports = reports
	monSub.Self = p.genMonSubURI(scsAsID, subID)

	sub.AmfSubID = created.SubscriptionId
	sub.MonSub = monSub
	c.JSON(http.StatusOK, monSub)
}

// DeleteIndividualMonitoringEventSubscription removes a subscription and releases
// the AMF subscription behind it.
// 3GPP TS 29.122 clause 5.3.3
func (p *Processor) DeleteIndividualMonitoringEventSubscription(c *gin.Context, scsAsID, subID string) {
	logger.MonEvtLog.Infow("Monitoring event subscription delete request received", "scs_as_id", scsAsID, "sub_id", subID)

	af, sub, pd := p.findMonSub(scsAsID, subID)
	if pd != nil {
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	af.Mu.Lock()
	defer af.Mu.Unlock()

	// Leaving the AMF subscription behind would keep the AMF doing work for an AF
	// that has gone. A failure is logged, not returned: the AF's resource is being
	// deleted either way and TS 29.122 gives DELETE no way to report a partial
	// result.
	if sub.AmfSubID != "" {
		if pdAmf, err := p.Consumer().DeleteAmfEventSubscription(sub.AmfSubID); err != nil {
			sub.Log.Warnw("AMF event subscription could not be released", "amf_sub_id", sub.AmfSubID, "error", err)
		} else if pdAmf != nil {
			sub.Log.Warnw("AMF refused to release the event subscription", "amf_sub_id", sub.AmfSubID, "detail", pdAmf.Detail)
		}
	}

	delete(af.MonSubs, subID)
	sub.Log.Infow("Monitoring event subscription deleted")
	c.Status(http.StatusNoContent)
}

func (p *Processor) findMonSub(scsAsID, subID string) (
	*nef_context.AfData, *nef_context.AfMonSubscription, *models.ProblemDetails,
) {
	af := p.Context().GetAf(scsAsID)
	if af == nil {
		return nil, nil, openapi.ProblemDetailsDataNotFound("Given AF is not existed")
	}
	af.Mu.RLock()
	sub, ok := af.MonSubs[subID]
	af.Mu.RUnlock()
	if !ok {
		return nil, nil, openapi.ProblemDetailsDataNotFound("Subscription is not found")
	}
	return af, sub, nil
}

// amfNotifyUri is where the AMF is told to send notifications: the NEF's own
// callback, never the AF's notificationDestination. An AF must not be handed a
// core-internal AmfEventNotification, and the NEF is the one that translates it.
func (p *Processor) amfNotifyUri() string {
	return p.Config().ServiceUri(factory.ServiceNefCallback) + AmfEventNotifyPath
}

func (p *Processor) genMonSubURI(afID, subID string) string {
	return p.Config().ServiceUri(factory.ServiceMonitoringEvent) + "/" + afID + "/subscriptions/" + subID
}
