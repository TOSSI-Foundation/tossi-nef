// SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
// SPDX-FileCopyrightText: 2026 TOSSI Foundation
// SPDX-License-Identifier: Apache-2.0

package context

import "go.uber.org/zap"

// AfMonSubscription is one monitoring-event subscription of an AF
// (3GPP TS 29.122 clause 5.3).
//
// MonSub is held as `any` for the same reason AfCpSubscription.CpInfo is: the
// northbound model lives in internal/sbi/processor, and importing that from
// context would be a cycle.
//
// AmfSubID is the id the AMF gave the Namf_EventExposure subscription behind this
// one. It is kept so the southbound subscription can be released when the AF
// deletes or replaces its own - without it the AMF would keep state for an AF that
// has gone. A one-time request stores nothing here, because it releases the AMF
// subscription immediately.
type AfMonSubscription struct {
	SubID string
	// NotifCorreID is the notifyCorrelationId handed to the AMF. It is allocated
	// from the NEF-global counter, not from the per-AF subscription id, because the
	// AMF hands it back on a notification and the NEF has to find one subscription
	// out of all AFs from it - per-AF ids collide.
	NotifCorreID string
	MonSub       any
	AmfSubID     string
	Log          *zap.SugaredLogger
}
