// SPDX-FileCopyrightText: 2019 Communication Service/Software Laboratory, National Chiao Tung University (free5GC)
// SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
// SPDX-FileCopyrightText: 2026 TOSSI Foundation
// SPDX-License-Identifier: Apache-2.0

package processor

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/TOSSI-Foundation/tossi-nef/internal/logger"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi/models"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/util/metrics/sbi"
	"github.com/gin-gonic/gin"
	"golang.org/x/oauth2"
)

var afCallbackHTTPClient = &http.Client{}

func (p *Processor) SmfNotification(
	c *gin.Context,
	eeNotif *models.NsmfEventExposureNotification,
) {
	logger.TrafInfluLog.Infow("SMF event notification received", "notif_id", eeNotif.NotifId)

	af, sub := p.Context().FindAfSub(eeNotif.NotifId)
	if sub == nil {
		pd := openapi.ProblemDetailsDataNotFound("Subscription is not found")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(http.StatusNotFound, pd)
		return
	}

	af.Mu.RLock()
	notifDestination := ""
	if sub.TiSub != nil {
		notifDestination = sub.TiSub.NotificationDestination
	}
	af.Mu.RUnlock()

	if notifDestination == "" {
		pd := openapi.ProblemDetailsSystemFailure("AF notification destination is empty")
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(http.StatusInternalServerError, pd)
		return
	}

	afCallbackTokenCtx, pd, err := p.Context().GetTokenCtx(
		models.ServiceName("nnef-callback"), models.NrfNfManagementNfType_AF)
	if err != nil {
		logger.TrafInfluLog.Errorw("No access token for the AF callback", "status", pd.Status, "detail", pd.Detail)
		failure := openapi.ProblemDetailsSystemFailure("get token for AF callback failed")
		if pd != nil && pd.Cause != "" {
			c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		} else {
			c.Set(sbi.IN_PB_DETAILS_CTX_STR, failure.Cause)
		}
		c.JSON(http.StatusBadGateway, failure)
		return
	}

	if err := postSmfEventExposureNotificationToAf(notifDestination, eeNotif, afCallbackTokenCtx); err != nil {
		logger.TrafInfluLog.Errorw("SMF notification not forwarded to the AF", "error", err)
		pd := openapi.ProblemDetailsSystemFailure(err.Error())
		c.Set(sbi.IN_PB_DETAILS_CTX_STR, pd.Cause)
		c.JSON(http.StatusBadGateway, pd)
		return
	}

	c.Status(http.StatusNoContent)
}

func postSmfEventExposureNotificationToAf(
	notifDestination string,
	eeNotif *models.NsmfEventExposureNotification,
	requestCtx context.Context,
) error {
	return postJSONToAf(notifDestination, eeNotif, requestCtx)
}

// postJSONToAf POSTs a notification body to an AF's notificationDestination,
// carrying the OAuth2 token from requestCtx when there is one.
//
// Shared by every northbound callback: the transport, the token binding and the
// response draining are identical whatever the payload, and only the body differs.
func postJSONToAf(
	notifDestination string,
	payload any,
	requestCtx context.Context,
) error {
	reqBody, err := openapi.Serialize(payload, "application/json")
	if err != nil {
		return fmt.Errorf("serialize notification failed: %w", err)
	}
	if requestCtx == nil {
		requestCtx = context.Background()
	}

	httpReq, err := http.NewRequestWithContext(requestCtx, http.MethodPost, notifDestination, bytes.NewReader(reqBody))
	if err != nil {
		return fmt.Errorf("create AF callback request failed: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if err = bindOAuthTokenToRequest(httpReq, requestCtx); err != nil {
		return fmt.Errorf("bind OAuth2 token for AF callback failed: %w", err)
	}

	httpRsp, err := afCallbackHTTPClient.Do(httpReq)
	if err != nil {
		return fmt.Errorf("send AF callback failed: %w", err)
	}
	defer func() {
		if _, copyErr := io.Copy(io.Discard, httpRsp.Body); copyErr != nil {
			logger.TrafInfluLog.Warnw("AF callback response body could not be drained", "error", copyErr)
		}
		if closeErr := httpRsp.Body.Close(); closeErr != nil {
			logger.TrafInfluLog.Warnw("AF callback response body could not be closed", "error", closeErr)
		}
	}()

	if httpRsp.StatusCode < http.StatusOK || httpRsp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("AF callback returned status code %d", httpRsp.StatusCode)
	}

	return nil
}

func bindOAuthTokenToRequest(req *http.Request, requestCtx context.Context) error {
	if requestCtx == nil {
		return nil
	}

	tok, ok := requestCtx.Value(openapi.ContextOAuth2).(oauth2.TokenSource)
	if !ok {
		return nil
	}

	latestToken, err := tok.Token()
	if err != nil {
		return err
	}
	latestToken.SetAuthHeader(req)
	return nil
}
