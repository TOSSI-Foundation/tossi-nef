// SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
// SPDX-FileCopyrightText: 2026 TOSSI Foundation
// SPDX-License-Identifier: Apache-2.0

package processor

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func resetSenfCache() {
	senfDisc.mu.Lock()
	senfDisc.entries = nil
	senfDisc.mu.Unlock()
}

// With no senfUri the NEF discovers the SenF in the NRF and takes the
// instance whose service area covers the AF's target area.
func TestSensingSelectsSenfByNRFDiscovery(t *testing.T) {
	var near, far *recorder
	answer := func(r *http.Request) (int, http.Header, string) {
		if r.Method == http.MethodPost {
			loc := "http://" + r.Host + "/nsenf-sensing/v1/subscriptions/s-9"
			return http.StatusCreated, http.Header{"Location": {loc}}, "{}"
		}
		return http.StatusNoContent, nil, ""
	}
	near, far = newRecorder(answer), newRecorder(answer)
	defer near.srv.Close()
	defer far.srv.Close()
	host := func(r *recorder) (string, int) {
		u, err := url.Parse(r.srv.URL)
		require.NoError(t, err)
		h, p, _ := strings.Cut(u.Host, ":")
		var port int
		_, err = jsonNumber(p, &port)
		require.NoError(t, err)
		return h, port
	}
	nh, np := host(near)
	fh, fp := host(far)
	profiles := map[string]any{"validityPeriod": 60, "nfInstances": []any{
		map[string]any{
			"nfInstanceId": "far-senf", "nfType": "SENF", "nfStatus": "REGISTERED",
			"nfServices": []any{map[string]any{"serviceName": "nsenf-sensing", "scheme": "http", "nfServiceStatus": "REGISTERED",
				"ipEndPoints": []any{map[string]any{"ipv4Address": fh, "port": fp}}}},
			"senfInfo": map[string]any{"serviceArea": []any{map[string]any{"shape": "POINT_UNCERTAINTY_CIRCLE",
				"point": map[string]any{"lat": 40.0, "lon": -3.7}, "uncertainty": 2000}}},
		},
		map[string]any{
			"nfInstanceId": "near-senf", "nfType": "SENF", "nfStatus": "REGISTERED", "ipv4Addresses": []any{nh},
			"nfServiceList": map[string]any{"1": map[string]any{"serviceName": "nsenf-sensing", "scheme": "http",
				"ipEndPoints": []any{map[string]any{"ipv4Address": nh, "port": np}}}},
			"senfInfo": map[string]any{"serviceArea": []any{map[string]any{"shape": "POINT_UNCERTAINTY_CIRCLE",
				"point": map[string]any{"lat": 48.1, "lon": 11.6}, "uncertainty": 3000}}},
		},
	}}
	body, err := json.Marshal(profiles)
	require.NoError(t, err)
	var query url.Values
	nrf := newRecorder(func(r *http.Request) (int, http.Header, string) {
		query = r.URL.Query()
		return http.StatusOK, http.Header{"Content-Type": {"application/json"}}, string(body)
	})
	defer nrf.srv.Close()
	af := newRecorder(func(*http.Request) (int, http.Header, string) { return http.StatusNoContent, nil, "" })
	defer af.srv.Close()

	oldNrf, oldSenf := nefApp.cfg.Configuration.NrfUri, nefApp.cfg.Configuration.SenfUri
	defer func() {
		nefApp.cfg.Configuration.NrfUri, nefApp.cfg.Configuration.SenfUri = oldNrf, oldSenf
		resetSenfCache()
	}()
	nefApp.cfg.Configuration.NrfUri, nefApp.cfg.Configuration.SenfUri = nrf.srv.URL, ""
	resetSenfCache()
	p := nefApp.Processor()

	w := run(t, func(c *gin.Context) { p.PostSensingSubscription(c, "utm-1", sensingRequest(af.srv.URL)) })
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	require.Equal(t, "SENF", query.Get("target-nf-type"))
	require.Equal(t, "NEF", query.Get("requester-nf-type"))
	require.Equal(t, "nsenf-sensing", query.Get("service-names"))
	require.Equal(t, "/nsenf-sensing/v1/subscriptions", near.last().Path, "the SenF covering 48.1 N 11.6 E")
	far.mu.Lock()
	require.Empty(t, far.reqs)
	far.mu.Unlock()

	// an area no registered SenF serves
	resetSenfCache()
	elsewhere := sensingRequest(af.srv.URL)
	elsewhere.SensReq.ExtTargetArea = json.RawMessage(
		`{"shape":"POINT_UNCERTAINTY_CIRCLE","point":{"lat":10,"lon":10},"uncertainty":100}`)
	w = run(t, func(c *gin.Context) { p.PostSensingSubscription(c, "utm-1", elsewhere) })
	require.Equal(t, http.StatusInternalServerError, w.Code)
	require.Contains(t, w.Body.String(), "no registered SenF serves the target area")
}

func TestAreaCovers(t *testing.T) {
	poly := json.RawMessage(`{"shape":"POLYGON","pointList":[{"lat":48.0,"lon":11.5},{"lat":48.0,"lon":11.7},` +
		`{"lat":48.2,"lon":11.7},{"lat":48.2,"lon":11.5}]}`)
	require.True(t, areaCovers(poly, 48.1, 11.6))
	require.False(t, areaCovers(poly, 48.3, 11.6))
	circle := json.RawMessage(`{"shape":"POINT_UNCERTAINTY_CIRCLE","point":{"lat":48.1,"lon":11.6},"uncertainty":1000}`)
	require.True(t, areaCovers(circle, 48.1+800.0/111195, 11.6))
	require.False(t, areaCovers(circle, 48.1+1200.0/111195, 11.6))
	lat, lon, ok := areaCentre(poly)
	require.True(t, ok)
	require.InDelta(t, 48.1, lat, 1e-9)
	require.InDelta(t, 11.6, lon, 1e-9)
}

func jsonNumber(s string, v *int) (int, error) {
	return 0, json.Unmarshal([]byte(s), v)
}
