// SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
// SPDX-FileCopyrightText: 2026 TOSSI Foundation
// SPDX-License-Identifier: Apache-2.0

package context

import "go.uber.org/zap"

// AfCpSubscription is one CP-parameter-provisioning subscription of an AF
// (3GPP TS 29.122 clause 5.10).
//
// CpInfo is held as `any` deliberately. The northbound CpInfo model is declared in
// internal/sbi/processor (it has no generated counterpart in internal/lib/openapi and
// belongs with the code that maps it), and importing processor from context would
// create a cycle. The processor asserts the concrete type when it reads it back.
type AfCpSubscription struct {
	SubID  string
	CpInfo any
	Log    *zap.SugaredLogger
}
