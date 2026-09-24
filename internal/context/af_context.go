package context

import (
	"fmt"
	"strconv"
	"sync"

	"github.com/free5gc/nef/internal/logger"
	"github.com/free5gc/openapi/models"
	"github.com/sirupsen/logrus"
)

type AfData struct {
	AfID          string
	NumSubscID    uint64
	NumTransID    uint64
	NumQosSubscID uint64
	NumCpSubscID  uint64
	NumMonSubscID uint64
	NumBdtSubscID uint64
	Subs          map[string]*AfSubscription
	QosSubs       map[string]*AfQosSubscription
	CpSubs        map[string]*AfCpSubscription
	MonSubs       map[string]*AfMonSubscription
	BdtSubs       map[string]*AfBdtSubscription
	PfdTrans      map[string]*AfPfdTransaction
	Mu            sync.RWMutex
	Log           *logrus.Entry
}

func (a *AfData) NewSub(numCorreID uint64, tiSub *models.NefTrafficInfluSub) *AfSubscription {
	a.NumSubscID++
	sub := AfSubscription{
		NotifCorreID: strconv.FormatUint(numCorreID, 10),
		SubID:        strconv.FormatUint(a.NumSubscID, 10),
		TiSub:        tiSub,
		Log:          a.Log.WithField(logger.FieldSubID, fmt.Sprintf("SUB:%d", a.NumSubscID)),
	}
	sub.Log.Infoln("New subscription")
	return &sub
}

// NewQosSub allocates an AsSessionWithQoS subscription for this AF. The id
// counter is separate from the traffic-influence one: see AfQosSubscription.
func (a *AfData) NewQosSub(qosSub *models.AsSessionWithQoSSubscription) *AfQosSubscription {
	a.NumQosSubscID++
	sub := AfQosSubscription{
		SubID:  strconv.FormatUint(a.NumQosSubscID, 10),
		QosSub: qosSub,
		Log:    a.Log.WithField(logger.FieldSubID, fmt.Sprintf("QOS:%d", a.NumQosSubscID)),
	}
	sub.Log.Infoln("New AsSessionWithQoS subscription")
	return &sub
}

// NewCpSub allocates a CP-provisioning subscription for this AF, with its own id
// counter for the same reason NewQosSub has one: TS 29.122 numbers each API's
// resources independently.
func (a *AfData) NewCpSub(cpInfo any) *AfCpSubscription {
	a.NumCpSubscID++
	sub := AfCpSubscription{
		SubID:  strconv.FormatUint(a.NumCpSubscID, 10),
		CpInfo: cpInfo,
		Log:    a.Log.WithField(logger.FieldSubID, fmt.Sprintf("CPPROV:%d", a.NumCpSubscID)),
	}
	sub.Log.Infoln("New CP provisioning subscription")
	return &sub
}

func (a *AfData) NewPfdTrans() *AfPfdTransaction {
	a.NumTransID++
	pfdTr := AfPfdTransaction{
		TransID:   strconv.FormatUint(a.NumTransID, 10),
		ExtAppIDs: make(map[string]struct{}),
		Log:       a.Log.WithField(logger.FieldPfdTransID, fmt.Sprintf("PFDT:%d", a.NumTransID)),
	}
	pfdTr.Log.Infoln("New pfd transcation")
	return &pfdTr
}

func (a *AfData) IsAppIDExisted(appID string) (string, bool) {
	for _, pfdTrans := range a.PfdTrans {
		if _, ok := pfdTrans.ExtAppIDs[appID]; ok {
			return pfdTrans.TransID, true
		}
	}
	return "", false
}

// NewMonSub allocates a monitoring-event subscription for this AF, with its own id
// counter for the same reason NewQosSub and NewCpSub have one: TS 29.122 numbers
// each API's resources independently.
func (a *AfData) NewMonSub(numCorreID uint64, monSub any) *AfMonSubscription {
	a.NumMonSubscID++
	sub := AfMonSubscription{
		SubID:        strconv.FormatUint(a.NumMonSubscID, 10),
		NotifCorreID: strconv.FormatUint(numCorreID, 10),
		MonSub:       monSub,
		Log:          a.Log.WithField(logger.FieldSubID, fmt.Sprintf("MONEVT:%d", a.NumMonSubscID)),
	}
	sub.Log.Infoln("New monitoring event subscription")
	return &sub
}

// NewBdtSub allocates a background-data-transfer subscription for this AF, with its
// own id counter for the same reason the others have one: TS 29.122 numbers each
// API's resources independently.
func (a *AfData) NewBdtSub(bdt any) *AfBdtSubscription {
	a.NumBdtSubscID++
	sub := AfBdtSubscription{
		SubID: strconv.FormatUint(a.NumBdtSubscID, 10),
		Bdt:   bdt,
		Log:   a.Log.WithField(logger.FieldSubID, fmt.Sprintf("BDT:%d", a.NumBdtSubscID)),
	}
	sub.Log.Infoln("New BDT subscription")
	return &sub
}
