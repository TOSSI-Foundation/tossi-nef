// SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
// SPDX-FileCopyrightText: 2026 TOSSI Foundation
// SPDX-License-Identifier: Apache-2.0

package processor

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/TOSSI-Foundation/tossi-nef/internal/logger"
)

// SenF selection (TS 23.137 5.2.1): with no senfUri configured the NEF
// discovers the SenF in the NRF (Nnrf_NFDiscovery, TS 29.510 5.3.2.2:
// target-nf-type SENF, service nsenf-sensing) and selects, among the
// registered instances, one whose SenF Service Area (senfInfo.serviceArea,
// TS 29.510 V20.1.0 6.1.6.2.143; a GeographicArea list here) covers the
// AF's target area. An instance without a service area serves any area and
// is taken when no instance names the area. The answer is cached for
// senfCacheTTL.

const senfCacheTTL = 30 * time.Second

type discoveredSenf struct {
	id      string
	apiRoot string
	areas   []json.RawMessage // GeographicArea; empty: any area
}

type senfCache struct {
	mu      sync.Mutex
	at      time.Time
	entries []discoveredSenf
}

var senfDisc senfCache

// nrfSearchResult is the part of SearchResult (TS 29.510 6.2.6.2.2) the
// selection reads.
type nrfSearchResult struct {
	NfInstances []nrfProfile `json:"nfInstances"`
}

type nrfProfile struct {
	NfInstanceID  string                `json:"nfInstanceId"`
	NfType        string                `json:"nfType"`
	NfStatus      string                `json:"nfStatus"`
	Fqdn          string                `json:"fqdn"`
	Ipv4Addresses []string              `json:"ipv4Addresses"`
	NfServices    []nrfService          `json:"nfServices"`
	NfServiceList map[string]nrfService `json:"nfServiceList"`
	SenfInfo      *struct {
		ServiceArea []json.RawMessage `json:"serviceArea"`
	} `json:"senfInfo"`
}

type nrfService struct {
	ServiceName     string `json:"serviceName"`
	Scheme          string `json:"scheme"`
	NfServiceStatus string `json:"nfServiceStatus"`
	Fqdn            string `json:"fqdn"`
	APIPrefix       string `json:"apiPrefix"`
	IPEndPoints     []struct {
		Ipv4Address string `json:"ipv4Address"`
		Port        int    `json:"port"`
	} `json:"ipEndPoints"`
}

// apiRoot of the nsenf-sensing service of a profile: apiPrefix when given,
// else scheme://host[:port] from the service, then the profile.
func (p nrfProfile) apiRoot() string {
	svcs := append([]nrfService(nil), p.NfServices...)
	for _, s := range p.NfServiceList {
		svcs = append(svcs, s)
	}
	for _, s := range svcs {
		if s.ServiceName != "nsenf-sensing" || (s.NfServiceStatus != "" && s.NfServiceStatus != "REGISTERED") {
			continue
		}
		if s.APIPrefix != "" {
			return s.APIPrefix
		}
		scheme := s.Scheme
		if scheme == "" {
			scheme = "https"
		}
		host, port := s.Fqdn, 0
		if len(s.IPEndPoints) > 0 {
			if host == "" {
				host = s.IPEndPoints[0].Ipv4Address
			}
			port = s.IPEndPoints[0].Port
		}
		if host == "" {
			host = p.Fqdn
		}
		if host == "" && len(p.Ipv4Addresses) > 0 {
			host = p.Ipv4Addresses[0]
		}
		if host == "" {
			return ""
		}
		u := url.URL{Scheme: scheme, Host: host}
		if port > 0 {
			u.Host = host + ":" + strconv.Itoa(port)
		}
		return u.String()
	}
	return ""
}

// discoverSenf queries the NRF (or returns the cached answer).
func (p *Processor) discoverSenf() ([]discoveredSenf, error) {
	senfDisc.mu.Lock()
	defer senfDisc.mu.Unlock()
	if senfDisc.entries != nil && time.Since(senfDisc.at) < senfCacheTTL {
		return senfDisc.entries, nil
	}
	q := url.Values{}
	q.Set("target-nf-type", "SENF")
	q.Set("requester-nf-type", "NEF")
	q.Set("service-names", "nsenf-sensing")
	target := p.Config().NrfUri() + "/nnrf-disc/v1/nf-instances?" + q.Encode()
	status, _, raw, err := p.sensing().senfCall(http.MethodGet, target, "", nil)
	if err != nil {
		return nil, fmt.Errorf("NRF discovery: %w", err)
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("NRF discovery answered %d: %s", status, raw)
	}
	var res nrfSearchResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("NRF discovery answer: %w", err)
	}
	var out []discoveredSenf
	for _, prof := range res.NfInstances {
		if prof.NfType != "SENF" || (prof.NfStatus != "" && prof.NfStatus != "REGISTERED") {
			continue
		}
		root := prof.apiRoot()
		if root == "" {
			continue
		}
		d := discoveredSenf{id: prof.NfInstanceID, apiRoot: root}
		if prof.SenfInfo != nil {
			d.areas = prof.SenfInfo.ServiceArea
		}
		out = append(out, d)
	}
	logger.CtxLog.Debugw("SenF instances discovered at the NRF", "instances", len(out))
	senfDisc.entries, senfDisc.at = out, time.Now()
	return out, nil
}

// selectSenf returns the SenF {apiRoot} for an AF target area.
func (p *Processor) selectSenf(target json.RawMessage) (string, error) {
	if u := p.Config().SenfUri(); u != "" {
		return u, nil
	}
	list, err := p.discoverSenf()
	if err != nil {
		return "", err
	}
	lat, lon, ok := areaCentre(target)
	var anyArea string
	for _, d := range list {
		if len(d.areas) == 0 {
			if anyArea == "" {
				anyArea = d.apiRoot
			}
			continue
		}
		if !ok {
			continue
		}
		for _, a := range d.areas {
			if areaCovers(a, lat, lon) {
				logger.CtxLog.Infow("SenF selected: its service area covers the target area", "nf_instance", d.id)
				return d.apiRoot, nil
			}
		}
	}
	if anyArea != "" {
		return anyArea, nil
	}
	return "", fmt.Errorf("no registered SenF serves the target area")
}

// geoArea is the part of a TS 29.572 GeographicArea the selection reads.
type geoArea struct {
	Shape string `json:"shape"`
	Point *struct {
		Lat float64 `json:"lat"`
		Lon float64 `json:"lon"`
	} `json:"point"`
	Uncertainty float64 `json:"uncertainty"`
	PointList   []struct {
		Lat float64 `json:"lat"`
		Lon float64 `json:"lon"`
	} `json:"pointList"`
}

// areaCentre returns a representative point of a GeographicArea: the point
// of a point shape, the vertex mean of a polygon.
func areaCentre(raw json.RawMessage) (lat, lon float64, ok bool) {
	var a geoArea
	if json.Unmarshal(raw, &a) != nil {
		return 0, 0, false
	}
	if a.Point != nil {
		return a.Point.Lat, a.Point.Lon, true
	}
	if len(a.PointList) > 0 {
		for _, p := range a.PointList {
			lat += p.Lat
			lon += p.Lon
		}
		n := float64(len(a.PointList))
		return lat / n, lon / n, true
	}
	return 0, 0, false
}

// areaCovers reports whether a service area contains the point: within the
// uncertainty radius of a point shape (spherical distance), inside a
// polygon (ray casting in latitude and longitude, adequate for the km
// sized areas of a SenF).
func areaCovers(raw json.RawMessage, lat, lon float64) bool {
	var a geoArea
	if json.Unmarshal(raw, &a) != nil {
		return false
	}
	switch {
	case len(a.PointList) >= 3:
		in := false
		n := len(a.PointList)
		for i, j := 0, n-1; i < n; j, i = i, i+1 {
			pi, pj := a.PointList[i], a.PointList[j]
			if (pi.Lat > lat) != (pj.Lat > lat) && lon < (pj.Lon-pi.Lon)*(lat-pi.Lat)/(pj.Lat-pi.Lat)+pi.Lon {
				in = !in
			}
		}
		return in
	case a.Point != nil:
		return greatCircle(a.Point.Lat, a.Point.Lon, lat, lon) <= a.Uncertainty
	}
	return false
}

func greatCircle(lat1, lon1, lat2, lon2 float64) float64 {
	const r = 6371008.8
	d := math.Pi / 180
	dlat, dlon := (lat2-lat1)*d, (lon2-lon1)*d
	h := math.Sin(dlat/2)*math.Sin(dlat/2) + math.Cos(lat1*d)*math.Cos(lat2*d)*math.Sin(dlon/2)*math.Sin(dlon/2)
	return 2 * r * math.Asin(math.Min(1, math.Sqrt(h)))
}
