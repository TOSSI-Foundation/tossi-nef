package context

import (
	"go.uber.org/zap"
)

type AfPfdTransaction struct {
	TransID   string
	ExtAppIDs map[string]struct{}
	Log       *zap.SugaredLogger
}

func (a *AfPfdTransaction) GetExtAppIDs() []string {
	ids := make([]string, 0, len(a.ExtAppIDs))
	for id := range a.ExtAppIDs {
		ids = append(ids, id)
	}
	return ids
}

func (a *AfPfdTransaction) AddExtAppID(appID string) {
	a.ExtAppIDs[appID] = struct{}{}
	a.Log.Infow("PFD application added", "app_id", appID)
}

func (a *AfPfdTransaction) DeleteExtAppID(appID string) {
	delete(a.ExtAppIDs, appID)
	a.Log.Infow("PFD application deleted", "app_id", appID)
}

func (a *AfPfdTransaction) DeleteAllExtAppIDs() {
	a.ExtAppIDs = make(map[string]struct{})
}
