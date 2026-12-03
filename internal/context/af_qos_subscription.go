// SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
// SPDX-FileCopyrightText: 2026 TOSSI Foundation
// SPDX-License-Identifier: Apache-2.0

package context

import (
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi/models"
	"go.uber.org/zap"
)

// AfQosSubscription is one AsSessionWithQoS subscription belonging to an AF.
//
// It is kept separate from AfSubscription (Traffic Influence) because the two
// northbound APIs have independent resource spaces: TS 29.122 numbers
// /3gpp-as-session-with-qos/v1/{scsAsId}/subscriptions/{subId} independently of
// /3gpp-traffic-influence/v1/{afId}/subscriptions/{subId}, so sharing one
// counter would let a QoS subscription take the id an AF expects to belong to a
// traffic-influence subscription.
//
// AppSessID is the Npcf_PolicyAuthorization AppSessionContext this subscription
// created, and is what DELETE has to tear down.
type AfQosSubscription struct {
	SubID     string
	QosSub    *models.AsSessionWithQoSSubscription
	AppSessID string
	Log       *zap.SugaredLogger
}
