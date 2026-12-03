// SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
// SPDX-FileCopyrightText: 2026 TOSSI Foundation
// SPDX-License-Identifier: Apache-2.0

package processor

import (
	"time"

	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi/models"
)

// Northbound models for CP Parameter Provisioning - 3GPP TS 29.122 clause 5.10.
//
// These are hand-written rather than taken from internal/lib/openapi because that
// library has no TS 29.122 provisioning models: it carries the *southbound*
// payloads (ExpectedUeBehaviour, ScheduledCommunicationTime, PpData) but not the
// AF-facing CpInfo/CpParameterSet wrapper. Everything below therefore maps onto
// existing generated models rather than redefining them - only the wrapper and
// the enum that TS 29.122 adds on top are declared here.
//
// If these are ever contributed upstream they belong in internal/lib/openapi, generated
// from the TS 29.122 OpenAPI file, not hand-maintained in the NEF.

// PeriodicCommunicationIndicator - TS 29.122 table 5.10.2.1.3-1.
//
// Note the upstream spelling: the generated enum in internal/lib/openapi is
// "PIORIODICALLY" (a typo carried from the 3GPP YAML). We accept the correct
// spelling from AFs and normalise, so an AF is not forced to reproduce a typo.
type PeriodicCommunicationIndicator string

const (
	PeriodicCommunicationIndicatorPeriodically PeriodicCommunicationIndicator = "PERIODICALLY"
	PeriodicCommunicationIndicatorOnDemand     PeriodicCommunicationIndicator = "ON_DEMAND"
)

// CpParameterSet is one set of provisioned parameters - TS 29.122 clause 5.10.2.1.3.
type CpParameterSet struct {
	// SetId identifies the set within the CpInfo. Mandatory.
	SetId string `json:"setId" yaml:"setId" bson:"setId"`
	// Self is the URI of this individual set, filled in by the NEF.
	Self string `json:"self,omitempty" yaml:"self" bson:"self,omitempty"`

	ValidityTime *time.Time `json:"validityTime,omitempty" yaml:"validityTime" bson:"validityTime,omitempty"`

	PeriodicCommunicationIndicator PeriodicCommunicationIndicator `json:"periodicCommunicationIndicator,omitempty" yaml:"periodicCommunicationIndicator" bson:"periodicCommunicationIndicator,omitempty"`
	// CommunicationDurationTime in seconds.
	CommunicationDurationTime int32 `json:"communicationDurationTime,omitempty" yaml:"communicationDurationTime" bson:"communicationDurationTime,omitempty"`
	// PeriodicTime in seconds - how often the UE communicates.
	PeriodicTime int32 `json:"periodicTime,omitempty" yaml:"periodicTime" bson:"periodicTime,omitempty"`

	ScheduledCommunicationTime *models.ScheduledCommunicationTime `json:"scheduledCommunicationTime,omitempty" yaml:"scheduledCommunicationTime" bson:"scheduledCommunicationTime,omitempty"`
	ScheduledCommunicationType models.ScheduledCommunicationType  `json:"scheduledCommunicationType,omitempty" yaml:"scheduledCommunicationType" bson:"scheduledCommunicationType,omitempty"`
	StationaryIndication       models.StationaryIndication        `json:"stationaryIndication,omitempty" yaml:"stationaryIndication" bson:"stationaryIndication,omitempty"`
	BatteryIndication          *models.BatteryIndication          `json:"batteryIndication,omitempty" yaml:"batteryIndication" bson:"batteryIndication,omitempty"`
	TrafficProfile             models.TrafficProfile              `json:"trafficProfile,omitempty" yaml:"trafficProfile" bson:"trafficProfile,omitempty"`
	ExpectedUmts               []models.UdmPpLocationArea         `json:"expectedUmts,omitempty" yaml:"expectedUmts" bson:"expectedUmts,omitempty"`
}

// CpInfo is the CP provisioning subscription resource - TS 29.122 clause 5.10.2.1.2.
type CpInfo struct {
	// Self is the URI of this subscription, filled in by the NEF.
	Self              string `json:"self,omitempty" yaml:"self" bson:"self,omitempty"`
	SupportedFeatures string `json:"supportedFeatures,omitempty" yaml:"supportedFeatures" bson:"supportedFeatures,omitempty"`
	MtcProviderId     string `json:"mtcProviderId,omitempty" yaml:"mtcProviderId" bson:"mtcProviderId,omitempty"`

	// One UE identifier. TS 29.122 allows externalId, msisdn or externalGroupId;
	// this implementation addresses the UDM by GPSI, so externalId and msisdn are
	// both accepted and both become the GPSI.
	ExternalId      string `json:"externalId,omitempty" yaml:"externalId" bson:"externalId,omitempty"`
	Msisdn          string `json:"msisdn,omitempty" yaml:"msisdn" bson:"msisdn,omitempty"`
	ExternalGroupId string `json:"externalGroupId,omitempty" yaml:"externalGroupId" bson:"externalGroupId,omitempty"`

	Dnn    string         `json:"dnn,omitempty" yaml:"dnn" bson:"dnn,omitempty"`
	Snssai *models.Snssai `json:"snssai,omitempty" yaml:"snssai" bson:"snssai,omitempty"`

	// CpParameterSets is mandatory and must hold at least one set.
	CpParameterSets []CpParameterSet `json:"cpParameterSets" yaml:"cpParameterSets" bson:"cpParameterSets"`
}

// gpsi returns the UE identifier to address the UDM with.
//
// TS 29.122 lets the AF use either externalId or msisdn; the UDM's
// ParameterProvision resource is keyed by GPSI, and both forms are GPSIs, so
// whichever the AF supplied is used as-is.
func (c *CpInfo) gpsi() string {
	if c.ExternalId != "" {
		return c.ExternalId
	}
	return c.Msisdn
}

// toExpectedUeBehaviour maps one parameter set onto the southbound
// ExpectedUeBehaviour the UDM stores.
//
// The mapping is deliberately narrow: only fields with a real counterpart are
// carried. periodicCommunicationIndicator has none - the UDM infers periodicity
// from periodicTime - so it is validated and used for that inference rather than
// being invented into the payload.
func (s *CpParameterSet) toExpectedUeBehaviour(afInstanceID string) *models.ExpectedUeBehaviour {
	eub := &models.ExpectedUeBehaviour{
		AfInstanceId:               afInstanceID,
		StationaryIndication:       s.StationaryIndication,
		CommunicationDurationTime:  s.CommunicationDurationTime,
		ScheduledCommunicationType: s.ScheduledCommunicationType,
		PeriodicTime:               s.PeriodicTime,
		ScheduledCommunicationTime: s.ScheduledCommunicationTime,
		ExpectedUmts:               s.ExpectedUmts,
		TrafficProfile:             s.TrafficProfile,
		BatteryIndication:          s.BatteryIndication,
		ValidityTime:               s.ValidityTime,
	}
	return eub
}
