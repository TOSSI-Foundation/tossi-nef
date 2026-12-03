// SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
// SPDX-FileCopyrightText: 2026 TOSSI Foundation
// SPDX-License-Identifier: Apache-2.0

package processor

import (
	"net/http"

	"github.com/TOSSI-Foundation/tossi-nef/internal/logger"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi/models"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/util/metrics/sbi"
	"github.com/gin-gonic/gin"
)

// AmfEventNotifyPath is the NEF's own callback for Namf_EventExposure
// notifications, under the nnef-callback service.
const AmfEventNotifyPath = "/notification/amf-event"

// AmfEventNotification relays an AMF event notification to the AF that asked for
// it, translated into TS 29.122 form.
//
// Nothing reaches this handler on TOSSI Core: its AMF stores eventNotifyUri and never
// posts to it (AmfEventNotification is not built anywhere in the repo and the
// callback route is a stub). It is implemented anyway because the gap is the AMF's,
// not the NEF's - against a compliant AMF, continuous monitoring works through this
// path, and leaving it out would make the NEF the broken half of a pair. It is also
// what an AMF notifier added to the TOSSI Core AMF would need on the other side.
//
// 3GPP TS 29.518 clause 5.3.2.4 (Namf_EventExposure Notify) inbound,
// TS 29.122 clause 5.3.2 (MonitoringNotification) outbound.
func (p *Processor) AmfEventNotification(
	c *gin.Context, notif *models.AmfEventNotification,
) {
	logger.MonEvtLog.Infow("AMF event notification received", "correlation_id", notif.NotifyCorrelationId, "reports", len(notif.ReportList))

	af, sub := p.Context().FindAfMonSub(notif.NotifyCorrelationId)
	if sub == nil {
		pd := openapi.ProblemDetailsDataNotFound("Subscription is not found")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(http.StatusNotFound, pd)
		return
	}

	af.Mu.RLock()
	monSub, ok := sub.MonSub.(*MonitoringEventSubscription)
	af.Mu.RUnlock()
	if !ok {
		pd := openapi.ProblemDetailsSystemFailure("Subscription holds no monitoring request")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	if monSub.NotificationDestination == "" {
		pd := openapi.ProblemDetailsSystemFailure("AF notification destination is empty")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(int(pd.Status), pd)
		return
	}

	reports := make([]MonitoringEventReport, 0, len(notif.ReportList))
	for i := range notif.ReportList {
		if rep, converted := toMonitoringEventReport(monSub, &notif.ReportList[i]); converted {
			reports = append(reports, rep)
		}
	}
	if len(reports) == 0 {
		// The AMF reported something this monitoring type cannot express - for
		// LOSS_OF_CONNECTIVITY, a UE that came back. Nothing to tell the AF, and
		// the AMF still needs its 204.
		sub.Log.Infow("AMF notification has nothing to report", "type", monSub.MonitoringType)
		c.Status(http.StatusNoContent)
		return
	}

	afCallbackTokenCtx, pd, err := p.Context().GetTokenCtx(
		models.ServiceName("nnef-callback"), models.NrfNfManagementNfType_AF)
	if err != nil {
		logger.MonEvtLog.Errorw("No access token for the AF callback", "status", pd.Status, "detail", pd.Detail)
		failure := openapi.ProblemDetailsSystemFailure("get token for AF callback failed")
		if pd != nil && pd.Cause != "" {
			c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		} else {
			c.Set(sbi.IN_PB_DETAILS_CTX_STR, failure.Cause)
		}
		c.JSON(http.StatusBadGateway, failure)
		return
	}

	notification := MonitoringNotification{
		Subscription:           monSub.Self,
		MonitoringEventReports: reports,
	}
	if err := postJSONToAf(monSub.NotificationDestination, notification, afCallbackTokenCtx); err != nil {
		logger.MonEvtLog.Errorw("AMF notification not forwarded to the AF", "error", err)
		problemDetails := openapi.ProblemDetailsSystemFailure(err.Error())
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, problemDetails.Cause)
		c.JSON(http.StatusBadGateway, problemDetails)
		return
	}

	sub.Log.Infow("Reports relayed to the AF", "reports", len(reports), "type", monSub.MonitoringType)
	c.Status(http.StatusNoContent)
}
