// SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
// SPDX-FileCopyrightText: 2026 TOSSI Foundation
// SPDX-License-Identifier: Apache-2.0

package processor

import (
	"time"

	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi/models"
)

// Northbound models for Monitoring Event - 3GPP TS 29.122 clause 5.3.
//
// Hand-written for the same reason as cpprov_model.go: internal/lib/openapi carries the
// *southbound* Namf_EventExposure payloads (AmfEventSubscription, AmfEvent,
// AmfEventReport) but nothing AF-facing from TS 29.122. Where a generated enum
// already means exactly the same thing it is reused rather than redeclared -
// models.LossOfConnectivityReason is the example.
//
// If these are ever contributed upstream they belong in internal/lib/openapi, generated
// from the TS 29.122 OpenAPI file, not hand-maintained in the NEF.

// MonitoringType - TS 29.122 clause 5.3.2.4.
//
// All the values the spec defines are declared, not just the supported ones, so a
// request naming a real monitoring type can be refused with a precise reason
// instead of being mistaken for a typo. supportedMonitoringTypes below records
// which of them this NEF can actually answer, and why.
type MonitoringType string

const (
	MonitoringTypeLossOfConnectivity          MonitoringType = "LOSS_OF_CONNECTIVITY"
	MonitoringTypeUeReachability              MonitoringType = "UE_REACHABILITY"
	MonitoringTypeLocationReporting           MonitoringType = "LOCATION_REPORTING"
	MonitoringTypeChangeOfImsiImeiAssociation MonitoringType = "CHANGE_OF_IMSI_IMEI_ASSOCIATION"
	MonitoringTypeRoamingStatus               MonitoringType = "ROAMING_STATUS"
	MonitoringTypeCommunicationFailure        MonitoringType = "COMMUNICATION_FAILURE"
	MonitoringTypeAvailabilityAfterDdnFailure MonitoringType = "AVAILABILITY_AFTER_DDN_FAILURE"
	MonitoringTypeNumberOfUesInAnArea         MonitoringType = "NUMBER_OF_UES_IN_AN_AREA"
	MonitoringTypePdnConnectivityStatus       MonitoringType = "PDN_CONNECTIVITY_STATUS"
	MonitoringTypeDownlinkDataDeliveryStatus  MonitoringType = "DOWNLINK_DATA_DELIVERY_STATUS"
	MonitoringTypeApiSupportCapability        MonitoringType = "API_SUPPORT_CAPABILITY"
	MonitoringTypeNumOfRegdUes                MonitoringType = "NUM_OF_REGD_UES"
	MonitoringTypeGroupMemberListChange       MonitoringType = "GROUP_MEMBER_LIST_CHANGE"
)

// ReachabilityType - TS 29.122 clause 5.3.2.4.
type ReachabilityType string

const (
	ReachabilityTypeSms  ReachabilityType = "SMS"
	ReachabilityTypeData ReachabilityType = "DATA"
)

// supportedMonitoringTypes maps each monitoring type this NEF can answer onto the
// Namf_EventExposure event that actually carries the data, and records why.
//
// The set is deliberately small, and it is set by what TOSSI Core's AMF really
// reports, not by what the AMF's event enum lists. NewAmfEventReport
// (producer/event_exposure.go) has a populated case for LOCATION_REPORT,
// TIMEZONE_REPORT, ACCESS_TYPE_REPORT, REGISTRATION_STATE_REPORT,
// CONNECTIVITY_STATE_REPORT and REACHABILITY_REPORT. Everything else either has no
// case at all or - COMMUNICATION_FAILURE_REPORT - has an empty one with a
// "// TODO : report.CommFailure", so subscribing to it would return a report with
// nothing in it. Promising those would be exactly the kind of stub this work is
// meant to avoid.
//
// UE_REACHABILITY is left out for the same reason, and it is the one that looks
// supported until you check. REACHABILITY_REPORT has a real case - it calls
// report.SetReachability(ue.GetReachability()) - but AmfUe.Reachability is declared
// and read and never assigned anywhere in the AMF; its own comment at
// context/amf_ue.go:697 says "Reachability has no writer". So the report always
// carries an empty string. Verified against a registered UE: the subscribe response
// came back with no reachability at all.
//
// The unsupported types are still declared above, so an AF asking for one gets a
// 501 naming what this deployment can answer instead of a vague rejection.
var supportedMonitoringTypes = map[MonitoringType]models.AmfEventType{
	MonitoringTypeLocationReporting: models.AmfEventType_LOCATION_REPORT,

	// LOSS_OF_CONNECTIVITY uses the registration state, not CONNECTIVITY_STATE_REPORT.
	// There is an AmfEventType_LOSS_OF_CONNECTIVITY, but TOSSI Core's AMF has no case
	// for it and would return an empty report. Of the two states it does report,
	// CmState is CONNECTED/IDLE - and idle is not loss of connectivity, it is a UE
	// with nothing to say - while RmState DEREGISTERED maps exactly onto
	// TS 29.122's LossOfConnectivityReason DEREGISTERED.
	MonitoringTypeLossOfConnectivity: models.AmfEventType_REGISTRATION_STATE_REPORT,
}

// LocationInfo - TS 29.122 clause 5.3.2.4.
//
// The identifiers are carried as the strings the AMF supplies them as: a 5G NCGI
// is a hex NR cell id and a TAI is a hex TAC, and reformatting them here would
// only lose information an AF may want to match on.
type LocationInfo struct {
	// AgeOfLocationInfo in minutes.
	AgeOfLocationInfo int32  `json:"ageOfLocationInfo,omitempty" bson:"ageOfLocationInfo,omitempty"`
	CellId            string `json:"cellId,omitempty" bson:"cellId,omitempty"`
	EnodeBId          string `json:"enodeBId,omitempty" bson:"enodeBId,omitempty"`
	TrackingAreaId    string `json:"trackingAreaId,omitempty" bson:"trackingAreaId,omitempty"`
	PlmnId            string `json:"plmnId,omitempty" bson:"plmnId,omitempty"`
}

// MonitoringEventReport - TS 29.122 clause 5.3.2.4.
type MonitoringEventReport struct {
	MonitoringType MonitoringType `json:"monitoringType" bson:"monitoringType"`

	ExternalId string `json:"externalId,omitempty" bson:"externalId,omitempty"`
	Msisdn     string `json:"msisdn,omitempty" bson:"msisdn,omitempty"`

	EventTime *time.Time `json:"eventTime,omitempty" bson:"eventTime,omitempty"`

	LocationInfo        *LocationInfo                   `json:"locationInfo,omitempty" bson:"locationInfo,omitempty"`
	ReachabilityType    ReachabilityType                `json:"reachabilityType,omitempty" bson:"reachabilityType,omitempty"`
	LossOfConnectReason models.LossOfConnectivityReason `json:"lossOfConnectReason,omitempty" bson:"lossOfConnectReason,omitempty"`
}

// MonitoringNotification - TS 29.122 clause 5.3.2.4.
//
// This is both the body the NEF would POST to notificationDestination for a
// continuous subscription, and the body it returns inline for a one-time request.
type MonitoringNotification struct {
	// Subscription is the URI of the subscription the reports belong to.
	Subscription           string                  `json:"subscription" bson:"subscription"`
	MonitoringEventReports []MonitoringEventReport `json:"monitoringEventReports,omitempty" bson:"monitoringEventReports,omitempty"`
	CancelInd              bool                    `json:"cancelInd,omitempty" bson:"cancelInd,omitempty"`
}

// MonitoringEventSubscription - TS 29.122 clause 5.3.2.4.
type MonitoringEventSubscription struct {
	// Self is the URI of this subscription, filled in by the NEF.
	Self              string `json:"self,omitempty" bson:"self,omitempty"`
	SupportedFeatures string `json:"supportedFeatures,omitempty" bson:"supportedFeatures,omitempty"`
	MtcProviderId     string `json:"mtcProviderId,omitempty" bson:"mtcProviderId,omitempty"`

	// One UE identifier. Both externalId and msisdn are GPSIs and either is
	// accepted; externalGroupId is parsed so it can be refused explicitly.
	ExternalId      string `json:"externalId,omitempty" bson:"externalId,omitempty"`
	Msisdn          string `json:"msisdn,omitempty" bson:"msisdn,omitempty"`
	ExternalGroupId string `json:"externalGroupId,omitempty" bson:"externalGroupId,omitempty"`

	Ipv4Addr string `json:"ipv4Addr,omitempty" bson:"ipv4Addr,omitempty"`
	Ipv6Addr string `json:"ipv6Addr,omitempty" bson:"ipv6Addr,omitempty"`

	// NotificationDestination is mandatory in TS 29.122 even for a one-time
	// request, where nothing is ever posted to it.
	NotificationDestination string `json:"notificationDestination" bson:"notificationDestination"`
	RequestTestNotification bool   `json:"requestTestNotification,omitempty" bson:"requestTestNotification,omitempty"`

	MonitoringType MonitoringType `json:"monitoringType" bson:"monitoringType"`

	// MaximumNumberOfReports == 1 makes this a one-time monitoring request.
	MaximumNumberOfReports int32      `json:"maximumNumberOfReports,omitempty" bson:"maximumNumberOfReports,omitempty"`
	MonitorExpireTime      *time.Time `json:"monitorExpireTime,omitempty" bson:"monitorExpireTime,omitempty"`
	// RepPeriod in seconds.
	RepPeriod int32 `json:"repPeriod,omitempty" bson:"repPeriod,omitempty"`
	// MaximumDetectionTime in seconds, for LOSS_OF_CONNECTIVITY.
	MaximumDetectionTime int32 `json:"maximumDetectionTime,omitempty" bson:"maximumDetectionTime,omitempty"`
	// ReachabilityType, for UE_REACHABILITY.
	ReachabilityType ReachabilityType `json:"reachabilityType,omitempty" bson:"reachabilityType,omitempty"`
	// LocationType, for LOCATION_REPORTING.
	LocationType string `json:"locationType,omitempty" bson:"locationType,omitempty"`
	Accuracy     string `json:"accuracy,omitempty" bson:"accuracy,omitempty"`

	// MonitoringEventReports carries the reports a one-time request produced, so a
	// stored subscription also shows what it has answered so far.
	MonitoringEventReports []MonitoringEventReport `json:"monitoringEventReports,omitempty" bson:"monitoringEventReports,omitempty"`
}

// gpsi returns the UE identifier to resolve. TS 29.122 lets the AF use either
// externalId or msisdn, and both forms are GPSIs.
func (m *MonitoringEventSubscription) gpsi() string {
	if m.ExternalId != "" {
		return m.ExternalId
	}
	return m.Msisdn
}

// isOneTime reports whether this is a one-time monitoring request.
//
// TS 29.122 defines maximumNumberOfReports == 1 as exactly that: the NEF answers
// with the report inline rather than creating a subscription that will notify
// later. It is the mode TOSSI Core can serve, because its AMF returns
// immediate-flagged reports in the subscribe response and never notifies after.
func (m *MonitoringEventSubscription) isOneTime() bool {
	return m.MaximumNumberOfReports == 1
}
