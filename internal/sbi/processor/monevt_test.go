// SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
// SPDX-FileCopyrightText: 2026 TOSSI Foundation
// SPDX-License-Identifier: Apache-2.0

package processor

import (
	"net/http"
	"testing"
	"time"

	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/openapi/models"
	"github.com/stretchr/testify/require"
)

func monSubFor(t MonitoringType) *MonitoringEventSubscription {
	return &MonitoringEventSubscription{
		ExternalId:              "msisdn-0900000000",
		NotificationDestination: "http://127.0.0.100:8000/n",
		MonitoringType:          t,
		MaximumNumberOfReports:  1,
	}
}

func TestValidateMonSub(t *testing.T) {
	t.Run("accepts a well-formed one-time request", func(t *testing.T) {
		require.Nil(t, validateMonSub(monSubFor(MonitoringTypeLocationReporting)))
	})

	t.Run("requires a UE identifier", func(t *testing.T) {
		sub := monSubFor(MonitoringTypeLocationReporting)
		sub.ExternalId = ""
		pd := validateMonSub(sub)
		require.NotNil(t, pd)
		require.Equal(t, int32(http.StatusBadRequest), pd.Status)
		require.Contains(t, pd.Detail, "externalId or msisdn")
	})

	t.Run("refuses a group request explicitly", func(t *testing.T) {
		sub := monSubFor(MonitoringTypeLocationReporting)
		sub.ExternalId = ""
		sub.ExternalGroupId = "extgroupid-1"
		pd := validateMonSub(sub)
		require.NotNil(t, pd)
		require.Contains(t, pd.Detail, "externalGroupId is not supported")
	})

	t.Run("requires notificationDestination even for a one-time request", func(t *testing.T) {
		sub := monSubFor(MonitoringTypeLocationReporting)
		sub.NotificationDestination = ""
		pd := validateMonSub(sub)
		require.NotNil(t, pd)
		require.Contains(t, pd.Detail, "notificationDestination")
	})

	// The distinction that matters to an AF: a typo is a 400, while a real
	// monitoring type this deployment cannot serve is a 501 that names what it can.
	t.Run("a bogus monitoringType is a 400", func(t *testing.T) {
		sub := monSubFor("NOT_A_TYPE")
		pd := validateMonSub(sub)
		require.NotNil(t, pd)
		require.Equal(t, int32(http.StatusBadRequest), pd.Status)
		require.Contains(t, pd.Detail, "Invalid monitoringType")
	})

	t.Run("a real but unbacked monitoringType is a 501 listing what works", func(t *testing.T) {
		for _, unbacked := range []MonitoringType{
			MonitoringTypeCommunicationFailure,
			// UE_REACHABILITY looks supported - the AMF has a REACHABILITY_REPORT
			// case - but AmfUe.Reachability is never written, so the report is
			// always empty. See supportedMonitoringTypes.
			MonitoringTypeUeReachability,
			MonitoringTypePdnConnectivityStatus,
		} {
			pd := validateMonSub(monSubFor(unbacked))
			require.NotNil(t, pd, "%s should be refused", unbacked)
			require.Equal(t, int32(http.StatusNotImplemented), pd.Status)
			require.Contains(t, pd.Detail, "LOCATION_REPORTING")
		}
	})

	t.Run("rejects an expiry in the past", func(t *testing.T) {
		sub := monSubFor(MonitoringTypeLocationReporting)
		past := time.Now().Add(-time.Hour)
		sub.MonitorExpireTime = &past
		pd := validateMonSub(sub)
		require.NotNil(t, pd)
		require.Contains(t, pd.Detail, "in the past")
	})
}

func TestIsDeregistered(t *testing.T) {
	// This is the case a live AMF returns for a perfectly healthy UE: registered on
	// 3GPP access, and "deregistered" on non-3GPP simply because it has no non-3GPP
	// access. Treating that as loss of connectivity - which an "any access" rule
	// would - reports every UE on the network as lost.
	t.Run("a UE registered on 3GPP access has not lost connectivity", func(t *testing.T) {
		require.False(t, isDeregistered([]models.RmInfo{
			{RmState: models.RmState_REGISTERED, AccessType: models.AccessType__3_GPP_ACCESS},
			{RmState: models.RmState_DEREGISTERED, AccessType: models.AccessType_NON_3_GPP_ACCESS},
		}))
	})

	t.Run("a UE deregistered everywhere has lost connectivity", func(t *testing.T) {
		require.True(t, isDeregistered([]models.RmInfo{
			{RmState: models.RmState_DEREGISTERED, AccessType: models.AccessType__3_GPP_ACCESS},
			{RmState: models.RmState_DEREGISTERED, AccessType: models.AccessType_NON_3_GPP_ACCESS},
		}))
	})

	t.Run("no registration info is not evidence of loss", func(t *testing.T) {
		require.False(t, isDeregistered(nil))
	})
}

func TestToMonitoringEventReport(t *testing.T) {
	t.Run("LOCATION_REPORTING carries the NR cell, TAC and PLMN", func(t *testing.T) {
		sub := monSubFor(MonitoringTypeLocationReporting)
		rep, ok := toMonitoringEventReport(sub, &models.AmfEventReport{
			Type: models.AmfEventType_LOCATION_REPORT,
			Location: &models.UserLocation{
				NrLocation: &models.NrLocation{
					Tai:  &models.Tai{PlmnId: &models.PlmnId{Mcc: "208", Mnc: "93"}, Tac: "000001"},
					Ncgi: &models.Ncgi{PlmnId: &models.PlmnId{Mcc: "208", Mnc: "93"}, NrCellId: "000000010"},
				},
			},
		})
		require.True(t, ok)
		require.Equal(t, MonitoringTypeLocationReporting, rep.MonitoringType)
		require.Equal(t, "msisdn-0900000000", rep.ExternalId)
		require.NotNil(t, rep.LocationInfo)
		require.Equal(t, "000000010", rep.LocationInfo.CellId)
		require.Equal(t, "000001", rep.LocationInfo.TrackingAreaId)
		require.Equal(t, "20893", rep.LocationInfo.PlmnId)
		require.NotNil(t, rep.EventTime)
	})

	t.Run("LOCATION_REPORTING with no location produces nothing", func(t *testing.T) {
		_, ok := toMonitoringEventReport(monSubFor(MonitoringTypeLocationReporting),
			&models.AmfEventReport{Type: models.AmfEventType_LOCATION_REPORT})
		require.False(t, ok)
	})

	// TOSSI Core's AMF fills ageOfLocationInformation from an absolute NGAP timestamp,
	// which overflows int32 and arrives negative. An age is elapsed minutes and
	// cannot be negative, so it must not be passed through.
	t.Run("a negative age is dropped, not reported", func(t *testing.T) {
		rep, ok := toMonitoringEventReport(monSubFor(MonitoringTypeLocationReporting),
			&models.AmfEventReport{
				Type: models.AmfEventType_LOCATION_REPORT,
				Location: &models.UserLocation{
					NrLocation: &models.NrLocation{
						Ncgi:                     &models.Ncgi{NrCellId: "000000010"},
						AgeOfLocationInformation: -295741542,
					},
				},
			})
		require.True(t, ok)
		require.Equal(t, int32(0), rep.LocationInfo.AgeOfLocationInfo)
	})

	t.Run("a plausible age is kept", func(t *testing.T) {
		rep, ok := toMonitoringEventReport(monSubFor(MonitoringTypeLocationReporting),
			&models.AmfEventReport{
				Type: models.AmfEventType_LOCATION_REPORT,
				Location: &models.UserLocation{
					NrLocation: &models.NrLocation{
						Ncgi:                     &models.Ncgi{NrCellId: "000000010"},
						AgeOfLocationInformation: 5,
					},
				},
			})
		require.True(t, ok)
		require.Equal(t, int32(5), rep.LocationInfo.AgeOfLocationInfo)
	})

	t.Run("LOSS_OF_CONNECTIVITY reports DEREGISTERED when the UE is gone", func(t *testing.T) {
		rep, ok := toMonitoringEventReport(monSubFor(MonitoringTypeLossOfConnectivity),
			&models.AmfEventReport{
				Type: models.AmfEventType_REGISTRATION_STATE_REPORT,
				RmInfoList: []models.RmInfo{
					{RmState: models.RmState_DEREGISTERED, AccessType: models.AccessType__3_GPP_ACCESS},
				},
			})
		require.True(t, ok)
		require.Equal(t, MonitoringTypeLossOfConnectivity, rep.MonitoringType)
		require.Equal(t, models.LossOfConnectivityReason_DEREGISTERED, rep.LossOfConnectReason)
	})

	t.Run("LOSS_OF_CONNECTIVITY stays silent for a registered UE", func(t *testing.T) {
		_, ok := toMonitoringEventReport(monSubFor(MonitoringTypeLossOfConnectivity),
			&models.AmfEventReport{
				Type: models.AmfEventType_REGISTRATION_STATE_REPORT,
				RmInfoList: []models.RmInfo{
					{RmState: models.RmState_REGISTERED, AccessType: models.AccessType__3_GPP_ACCESS},
					{RmState: models.RmState_DEREGISTERED, AccessType: models.AccessType_NON_3_GPP_ACCESS},
				},
			})
		require.False(t, ok)
	})
}

func TestToLocationInfoEutra(t *testing.T) {
	// TOSSI Core reports NR, but the NEF must not silently return nothing if it is
	// handed an LTE location.
	got := toLocationInfo(&models.UserLocation{
		EutraLocation: &models.EutraLocation{
			Tai:  &models.Tai{PlmnId: &models.PlmnId{Mcc: "001", Mnc: "01"}, Tac: "0001"},
			Ecgi: &models.Ecgi{PlmnId: &models.PlmnId{Mcc: "001", Mnc: "01"}, EutraCellId: "0000101"},
		},
	})
	require.NotNil(t, got)
	require.Equal(t, "0000101", got.CellId)
	require.Equal(t, "0001", got.TrackingAreaId)
	require.Equal(t, "00101", got.PlmnId)
}

func TestIsOneTime(t *testing.T) {
	require.True(t, monSubFor(MonitoringTypeLocationReporting).isOneTime())

	continuous := monSubFor(MonitoringTypeLocationReporting)
	continuous.MaximumNumberOfReports = 10
	require.False(t, continuous.isOneTime())

	unset := monSubFor(MonitoringTypeLocationReporting)
	unset.MaximumNumberOfReports = 0
	require.False(t, unset.isOneTime())
}
