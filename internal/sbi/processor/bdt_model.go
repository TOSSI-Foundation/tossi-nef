// SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
// SPDX-FileCopyrightText: 2026 TOSSI Foundation
// SPDX-License-Identifier: Apache-2.0

package processor

import (
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi/models"
)

// Northbound models for Background Data Transfer - 3GPP TS 29.122 clause 5.9.
//
// Hand-written for the same reason as cpprov_model.go and monevt_model.go:
// internal/lib/openapi carries the *southbound* TS 29.554 payloads (BdtReqData,
// BdtPolicy, PcfBdtPolicyControlTransferPolicy) but nothing AF-facing. The types
// that mean the same thing in both directions - UsageThreshold, TimeWindow,
// NetworkAreaInfo, Snssai - are reused rather than redeclared.
//
// The southbound names are not the northbound ones, which is the whole reason this
// file exists:
//
//	TS 29.122 (AF-facing)        TS 29.554 (PCF-facing)
//	transferPolicyId        <->  transPolicyId
//	recommendedTimeWindow   <->  recTimeInt
//	desiredTimeWindow       <->  desTimeInt
//	volumePerUE             <->  volPerUe
//	numberOfUEs             <->  numOfUes
//	referenceId             <->  bdtRefId
//	selectedPolicy          <->  selTransPolicyId

// TransferPolicy is one candidate window the network offers - TS 29.122 clause 5.9.2.4.
type TransferPolicy struct {
	// TransferPolicyId identifies this candidate. It is what an AF selects.
	TransferPolicyId int32 `json:"transferPolicyId" bson:"transferPolicyId"`
	// RatingGroup the transfer would be charged under.
	RatingGroup int32 `json:"ratingGroup" bson:"ratingGroup"`
	// RecommendedTimeWindow is when the network would rather the transfer happened.
	RecommendedTimeWindow *models.TimeWindow `json:"recommendedTimeWindow" bson:"recommendedTimeWindow"`

	MaxBitRateDl string `json:"maxBitRateDl,omitempty" bson:"maxBitRateDl,omitempty"`
	MaxBitRateUl string `json:"maxBitRateUl,omitempty" bson:"maxBitRateUl,omitempty"`
}

// Bdt is the background-data-transfer subscription - TS 29.122 clause 5.9.2.4.
type Bdt struct {
	// Self is the URI of this subscription, filled in by the NEF.
	Self              string `json:"self,omitempty" bson:"self,omitempty"`
	SupportedFeatures string `json:"supportedFeatures,omitempty" bson:"supportedFeatures,omitempty"`

	// AspId identifies the application service provider. Mandatory, and not
	// cosmetic: the PCF keys its stored policy data by it, so two requests with the
	// same aspId are answered with the same negotiated policy.
	AspId string `json:"aspId" bson:"aspId"`

	// VolumePerUE, NumberOfUEs and DesiredTimeWindow are the request: how much data,
	// for how many devices, and when the AF would like to send it.
	VolumePerUE       *models.UsageThreshold `json:"volumePerUE" bson:"volumePerUE"`
	NumberOfUEs       int32                  `json:"numberOfUEs" bson:"numberOfUEs"`
	DesiredTimeWindow *models.TimeWindow     `json:"desiredTimeWindow" bson:"desiredTimeWindow"`

	NetworkAreaInfo *models.NetworkAreaInfo `json:"networkAreaInfo,omitempty" bson:"networkAreaInfo,omitempty"`
	ExternalGroupId string                  `json:"externalGroupId,omitempty" bson:"externalGroupId,omitempty"`
	Dnn             string                  `json:"dnn,omitempty" bson:"dnn,omitempty"`
	Snssai          *models.Snssai          `json:"snssai,omitempty" bson:"snssai,omitempty"`
	TrafficDes      string                  `json:"trafficDescriptor,omitempty" bson:"trafficDescriptor,omitempty"`

	// TransferPolicies are the candidates the network offered. Response only.
	TransferPolicies []TransferPolicy `json:"transferPolicies,omitempty" bson:"transferPolicies,omitempty"`
	// SelectedPolicy is the transferPolicyId in force.
	SelectedPolicy int32 `json:"selectedPolicy,omitempty" bson:"selectedPolicy,omitempty"`
	// ReferenceId is the network's handle for the negotiated policy, which the AF
	// quotes when it actually starts the transfer.
	ReferenceId string `json:"referenceId,omitempty" bson:"referenceId,omitempty"`

	WarningNotification     bool   `json:"warningNotification,omitempty" bson:"warningNotification,omitempty"`
	NotificationDestination string `json:"notificationDestination,omitempty" bson:"notificationDestination,omitempty"`
}

// BdtPatch selects one of the offered transfer policies - TS 29.122 clause 5.9.3.4.
type BdtPatch struct {
	SelectedPolicy      int32 `json:"selectedPolicy,omitempty" bson:"selectedPolicy,omitempty"`
	WarningNotification bool  `json:"warningNotification,omitempty" bson:"warningNotification,omitempty"`
}

// toBdtReqData maps the AF's request onto the PCF's.
//
// warningNotification is deliberately not carried: see validateBdt.
func (b *Bdt) toBdtReqData() *models.BdtReqData {
	return &models.BdtReqData{
		AspId:      b.AspId,
		DesTimeInt: b.DesiredTimeWindow,
		NumOfUes:   b.NumberOfUEs,
		VolPerUe:   b.VolumePerUE,
		NwAreaInfo: b.NetworkAreaInfo,
		Dnn:        b.Dnn,
		Snssai:     b.Snssai,
		TrafficDes: b.TrafficDes,
		SuppFeat:   b.SupportedFeatures,
	}
}

// applyBdtPolicy copies what the PCF decided back onto the AF-facing resource.
func (b *Bdt) applyBdtPolicy(policy *models.BdtPolicy) {
	if policy == nil || policy.BdtPolData == nil {
		return
	}
	b.ReferenceId = policy.BdtPolData.BdtRefId
	b.SelectedPolicy = policy.BdtPolData.SelTransPolicyId
	b.TransferPolicies = toTransferPolicies(policy.BdtPolData.TransfPolicies)
}

// toTransferPolicies renames the PCF's candidates into the AF's vocabulary.
func toTransferPolicies(in []models.PcfBdtPolicyControlTransferPolicy) []TransferPolicy {
	out := make([]TransferPolicy, 0, len(in))
	for i := range in {
		out = append(out, TransferPolicy{
			TransferPolicyId:      in[i].TransPolicyId,
			RatingGroup:           in[i].RatingGroup,
			RecommendedTimeWindow: in[i].RecTimeInt,
			MaxBitRateDl:          in[i].MaxBitRateDl,
			MaxBitRateUl:          in[i].MaxBitRateUl,
		})
	}
	return out
}

// offersPolicy reports whether id is one of the candidates the network offered.
func (b *Bdt) offersPolicy(id int32) bool {
	for i := range b.TransferPolicies {
		if b.TransferPolicies[i].TransferPolicyId == id {
			return true
		}
	}
	return false
}
