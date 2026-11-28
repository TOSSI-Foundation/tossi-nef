package context

import (
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi/models"
	"go.uber.org/zap"
)

type AfSubscription struct {
	SubID        string
	TiSub        *models.NefTrafficInfluSub
	AppSessID    string // use in single UE case
	InfluID      string // use in multiple UE case
	NotifCorreID string
	Log          *zap.SugaredLogger
}

func (s *AfSubscription) PatchTiSubData(tiSubPatch *models.NefTrafficInfluSubPatch) {
	s.TiSub.AppReloInd = tiSubPatch.AppReloInd
	s.TiSub.TrafficFilters = tiSubPatch.TrafficFilters
	s.TiSub.EthTrafficFilters = tiSubPatch.EthTrafficFilters
	s.TiSub.TrafficRoutes = tiSubPatch.TrafficRoutes
	s.TiSub.TfcCorrInd = tiSubPatch.TfcCorrInd
	s.TiSub.TempValidities = tiSubPatch.TempValidities
	s.TiSub.ValidGeoZoneIds = tiSubPatch.ValidGeoZoneIds // deprecated
	s.TiSub.AfAckInd = tiSubPatch.AfAckInd
	s.TiSub.AddrPreserInd = tiSubPatch.AddrPreserInd
}
