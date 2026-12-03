// SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
// SPDX-FileCopyrightText: 2026 TOSSI Foundation
// SPDX-License-Identifier: Apache-2.0

package processor

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// recorder is an h2c server that keeps the requests it gets.
type recorder struct {
	mu     sync.Mutex
	reqs   []recorded
	srv    *httptest.Server
	answer func(r *http.Request) (int, http.Header, string)
}

type recorded struct {
	Method, Path, Type string
	Body               []byte
}

func newRecorder(answer func(r *http.Request) (int, http.Header, string)) *recorder {
	rec := &recorder{answer: answer}
	rec.srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		rec.mu.Lock()
		rec.reqs = append(rec.reqs, recorded{r.Method, r.URL.Path, r.Header.Get("Content-Type"), body})
		rec.mu.Unlock()
		status, hdr, out := rec.answer(r)
		for k, v := range hdr {
			w.Header()[k] = v
		}
		w.WriteHeader(status)
		if out != "" {
			if _, err := w.Write([]byte(out)); err != nil {
				return
			}
		}
	}))
	p := new(http.Protocols)
	p.SetHTTP1(true)
	p.SetUnencryptedHTTP2(true)
	rec.srv.Config.Protocols = p
	rec.srv.Start()
	return rec
}

func (r *recorder) last() recorded {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reqs[len(r.reqs)-1]
}

const (
	testArea     = `{"shape":"POINT_UNCERTAINTY_CIRCLE","point":{"lat":48.1,"lon":11.6},"uncertainty":600}`
	testAltitude = `{"maxAltitude":300,"minAltitude":20}`
	testReport   = `{"notifCorreId":"x","sensingReport":{"reportIdentifier":"s-1-1","sensingResults":[{"objId":"o1"}]}}`
)

func sensingRequest(af string) *SensingSrvSubs {
	period := 1500
	start := time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)
	return &SensingSrvSubs{
		NotifURI: af + "/af-notify", NotifCorrID: "af-corr-1",
		SensReq: &SensingSrvReqInfo{SensingType: "OBJECT_TRACKING",
			ExtTargetArea: json.RawMessage(testArea),
			AltitudeInfo:  json.RawMessage(testAltitude)},
		SensRepParam: &SensingSrvRepInfo{TimeWindow: &TimeWindow{StartTime: start, StopTime: start.Add(time.Hour)},
			ReportMode: "PERIODIC", RepPeriod: &period},
	}
}

func run(t *testing.T, f func(c *gin.Context)) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	f(c)
	c.Writer.WriteHeaderNow()
	return w
}

func TestSensingRelay(t *testing.T) {
	var senf *recorder
	senf = newRecorder(func(r *http.Request) (int, http.Header, string) {
		switch r.Method {
		case http.MethodPost:
			loc := senf.srv.URL + "/nsenf-sensing/v1/subscriptions/s-1"
			return http.StatusCreated, http.Header{"Location": {loc}}, "{}"
		default:
			return http.StatusNoContent, nil, ""
		}
	})
	defer senf.srv.Close()
	af := newRecorder(func(*http.Request) (int, http.Header, string) { return http.StatusNoContent, nil, "" })
	defer af.srv.Close()
	nefApp.cfg.Configuration.SenfUri = senf.srv.URL
	p := nefApp.Processor()

	// create: mapped to Nsenf_SensingService_Subscribe
	w := run(t, func(c *gin.Context) { p.PostSensingSubscription(c, "utm-1", sensingRequest(af.srv.URL)) })
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	loc := w.Header().Get("Location")
	require.True(t, strings.HasPrefix(loc, "http://127.0.0.5:8000/3gpp-sensing/v1/utm-1/subscriptions/"), loc)
	subID := loc[strings.LastIndex(loc, "/")+1:]

	got := senf.last()
	require.Equal(t, "/nsenf-sensing/v1/subscriptions", got.Path)
	var n nsenfSubscription
	require.NoError(t, json.Unmarshal(got.Body, &n))
	require.Equal(t, "utm-1", n.AfID)
	require.Equal(t, subID, n.NotifCorreID)
	require.Equal(t, "http://127.0.0.5:8000/nnef-callback/v1/sensing/"+subID, n.NotifURI)
	require.Equal(t, "PERIODIC", n.SensRepParams.RepMode)
	require.Equal(t, 2, *n.SensRepParams.RepInterval) // 1500 ms rounded up to whole seconds
	require.JSONEq(t, testArea, string(n.SensReq.TargetSensingArea[0].TargetArea))
	require.JSONEq(t, testAltitude, string(n.SensReq.TargetSensingArea[0].AltInfo))

	// read back
	w = run(t, func(c *gin.Context) { p.GetIndividualSensingSubscription(c, "utm-1", subID) })
	require.Equal(t, http.StatusOK, w.Code)
	w = run(t, func(c *gin.Context) { p.GetIndividualSensingSubscription(c, "other-af", subID) })
	require.Equal(t, http.StatusNotFound, w.Code)

	// a report from the SenF reaches the AF with the AF's correlation id
	note := &nsenfNotification{NotifCorreID: subID}
	require.NoError(t, json.Unmarshal([]byte(testReport), note))
	w = run(t, func(c *gin.Context) { p.SensingNotification(c, subID, note) })
	require.Equal(t, http.StatusNoContent, w.Code)
	var relayed SensingSrvNotif
	require.NoError(t, json.Unmarshal(af.last().Body, &relayed))
	require.Equal(t, "af-corr-1", relayed.NotifCorrID)
	require.Equal(t, "s-1-1", relayed.ReportIdentifier)
	require.JSONEq(t, `[{"objId":"o1"}]`, string(relayed.SensingResults))

	// modify: the changed parts go to the SenF as a JSON Patch
	newPeriod := 4000
	w = run(t, func(c *gin.Context) {
		p.PatchIndividualSensingSubscription(c, "utm-1", subID, &SensingSrvSubsPatch{
			SensRepParam: &SensingSrvRepInfo{
				TimeWindow: sensingRequest(af.srv.URL).SensRepParam.TimeWindow,
				ReportMode: "PERIODIC", RepPeriod: &newPeriod,
			},
		})
	})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	got = senf.last()
	require.Equal(t, http.MethodPatch, got.Method)
	require.Equal(t, "application/json-patch+json", got.Type)
	require.Contains(t, string(got.Body), `"path":"/sensRepParams"`)
	require.Contains(t, string(got.Body), `"repInterval":4`)

	// delete: Nsenf_SensingService_Unsubscribe
	w = run(t, func(c *gin.Context) { p.DeleteIndividualSensingSubscription(c, "utm-1", subID) })
	require.Equal(t, http.StatusNoContent, w.Code)
	require.Equal(t, http.MethodDelete, senf.last().Method)
	require.Equal(t, "/s-1", senf.last().Path[len(senf.last().Path)-4:])
	w = run(t, func(c *gin.Context) { p.GetIndividualSensingSubscription(c, "utm-1", subID) })
	require.Equal(t, http.StatusNotFound, w.Code)
}

func TestSensingErrors(t *testing.T) {
	senf := newRecorder(func(*http.Request) (int, http.Header, string) {
		return http.StatusForbidden, http.Header{"Content-Type": {"application/problem+json"}},
			`{"status":403,"cause":"SENSING_NOT_AUTHORIZED","detail":"unknown AF"}`
	})
	defer senf.srv.Close()
	nefApp.cfg.Configuration.SenfUri = senf.srv.URL
	p := nefApp.Processor()

	bad := sensingRequest("http://af")
	bad.SensRepParam.TimeWindow = nil
	w := run(t, func(c *gin.Context) { p.PostSensingSubscription(c, "utm-1", bad) })
	require.Equal(t, http.StatusBadRequest, w.Code)
	require.Contains(t, w.Body.String(), "sensRepParam.timeWindow")

	// the SenF's refusal reaches the AF with its cause (TS 29.522 5.49)
	w = run(t, func(c *gin.Context) { p.PostSensingSubscription(c, "utm-1", sensingRequest("http://af")) })
	require.Equal(t, http.StatusForbidden, w.Code)
	require.Contains(t, w.Body.String(), "SENSING_NOT_AUTHORIZED")

	// a notification for an unknown subscription
	w = run(t, func(c *gin.Context) { p.SensingNotification(c, "nope", &nsenfNotification{}) })
	require.Equal(t, http.StatusBadRequest, w.Code)
	require.Contains(t, w.Body.String(), "RESOURCE_CONTEXT_NOT_FOUND")
}
