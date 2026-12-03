// SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
// SPDX-FileCopyrightText: 2026 TOSSI Foundation
// SPDX-License-Identifier: Apache-2.0

package context

import "go.uber.org/zap"

// AfBdtSubscription is one background-data-transfer subscription of an AF
// (3GPP TS 29.122 clause 5.9).
//
// Bdt is held as `any` for the same reason AfCpSubscription.CpInfo is: the
// northbound model lives in internal/sbi/processor, and importing that from context
// would be a cycle.
//
// BdtPolicyID is the PCF's own resource id for the negotiated policy, taken from the
// Location header of the Npcf_BDTPolicyControl create. It has to be kept, because
// selecting a transfer policy later is a PATCH addressed to it - the AF's own
// subscription id means nothing to the PCF.
type AfBdtSubscription struct {
	SubID       string
	BdtPolicyID string
	Bdt         any
	Log         *zap.SugaredLogger
}
