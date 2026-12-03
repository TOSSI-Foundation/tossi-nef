// SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
// SPDX-FileCopyrightText: 2026 TOSSI Foundation
// SPDX-License-Identifier: Apache-2.0

package processor

import (
	"encoding/json"
	"time"
)

// SensingService API types, 3GPP TS 29.522 V20.1.0 clause 5.49.5. The types
// marked FFS in that version (the target area, the altitude, the
// performance parameters, the results) are carried as raw JSON with the
// TS 29.545 / TS 29.571 / TS 29.572 forms; the NEF does not interpret them.

// SensingSrvSubs, 5.49.5.2.2.
type SensingSrvSubs struct {
	SensReq       *SensingSrvReqInfo `json:"sensReq,omitempty"`
	SensRepParam  *SensingSrvRepInfo `json:"sensRepParam,omitempty"`
	SensPerfParam json.RawMessage    `json:"sensPerfParam,omitempty"` // FFS: TS 29.571 SensingPerfParams
	NotifURI      string             `json:"notifUri"`
	NotifCorrID   string             `json:"notifCorrId,omitempty"`
	SuppFeat      string             `json:"suppFeat,omitempty"`
}

// SensingSrvSubsPatch, 5.49.5.2.3.
type SensingSrvSubsPatch struct {
	SensReq       *SensingSrvReqInfo `json:"sensReq,omitempty"`
	SensRepParam  *SensingSrvRepInfo `json:"sensRepParam,omitempty"`
	SensPerfParam json.RawMessage    `json:"sensPerfParam,omitempty"`
	NotifURI      string             `json:"notifUri,omitempty"`
	NotifCorrID   string             `json:"notifCorrId,omitempty"`
}

// SensingSrvReqInfo, 5.49.5.2.5.
type SensingSrvReqInfo struct {
	SensingType   string          `json:"sensingType"`
	ExtTargetArea json.RawMessage `json:"extTargetArea"`          // FFS: TS 29.572 GeographicArea
	AltitudeInfo  json.RawMessage `json:"altitudeInfo,omitempty"` // FFS: TS 29.571 SensingAltitudeRange
}

// SensingSrvRepInfo, 5.49.5.2.6, with the event conditions of TS 29.545
// (not in the V20.1.0 data type; TOSSI addition so EVENT_TRIGGER works).
type SensingSrvRepInfo struct {
	TimeWindow    *TimeWindow     `json:"timeWindow,omitempty"`
	ReportMode    string          `json:"reportMode"`
	MaxReportNbr  *int            `json:"maxReportNbr,omitempty"`
	RepPeriod     *int            `json:"repPeriod,omitempty"` // DurationMilliSec
	ReportingTime *time.Time      `json:"reportingTime,omitempty"`
	EventCondList json.RawMessage `json:"eventCondList,omitempty"`
}

// TimeWindow, TS 29.122.
type TimeWindow struct {
	StartTime time.Time `json:"startTime"`
	StopTime  time.Time `json:"stopTime"`
}

// SensingSrvNotif, 5.49.5.2.4. sensingResults is FFS in V20.1.0: here the
// TS 29.545 SensingResult list of one report, with the report identifier
// and, from TS 29.545 SensingServiceNotification, the cause and the
// termination indication (TOSSI choices).
type SensingSrvNotif struct {
	NotifCorrID      string          `json:"notifCorrId,omitempty"`
	ReportIdentifier string          `json:"reportIdentifier,omitempty"`
	SensingResults   json.RawMessage `json:"sensingResults,omitempty"`
	Cause            string          `json:"cause,omitempty"`
	TerminationInd   bool            `json:"terminationInd,omitempty"`
}

// The Nsenf_SensingService types (TS 29.545 V0.3.0 6.1.6.2) the NEF sends
// and receives.

type nsenfSubscription struct {
	AfID           string          `json:"afId,omitempty"`
	NotifURI       string          `json:"notifUri"`
	NotifCorreID   string          `json:"notifCorreId"`
	SensReq        *nsenfReq       `json:"sensReq,omitempty"`
	SensRepParams  *nsenfRep       `json:"sensRepParams,omitempty"`
	SensPerfParams json.RawMessage `json:"sensPerfParams,omitempty"`
}

type nsenfReq struct {
	SensingType       string            `json:"sensingType,omitempty"`
	TargetSensingArea []nsenfTargetArea `json:"targetSensingArea,omitempty"`
}

type nsenfTargetArea struct {
	TargetArea json.RawMessage `json:"targetArea"`
	AltInfo    json.RawMessage `json:"altInfo,omitempty"`
}

type nsenfRep struct {
	TimeWindow      *TimeWindow     `json:"timeWindow,omitempty"`
	RepMode         string          `json:"repMode,omitempty"`
	ExpectedRepTime *time.Time      `json:"expectedRepTime,omitempty"`
	RepInterval     *int            `json:"repInterval,omitempty"` // DurationSec
	MaxRepNum       *int            `json:"maxRepNum,omitempty"`
	EventCondList   json.RawMessage `json:"eventCondList,omitempty"`
}

// SensingNotificationBody is the SenF's SensingServiceNotification.
type SensingNotificationBody = nsenfNotification

type nsenfNotification struct {
	NotifCorreID  string `json:"notifCorreId"`
	SensingReport *struct {
		ReportIdentifier string          `json:"reportIdentifier"`
		SensingResults   json.RawMessage `json:"sensingResults"`
	} `json:"sensingReport,omitempty"`
	Cause          string `json:"cause,omitempty"`
	TerminationInd bool   `json:"terminationInd,omitempty"`
}

type nsenfPatchItem struct {
	Op    string `json:"op"`
	Path  string `json:"path"`
	Value any    `json:"value,omitempty"`
}
