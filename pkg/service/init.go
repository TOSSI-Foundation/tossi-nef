// SPDX-FileCopyrightText: 2019 Communication Service/Software Laboratory, National Chiao Tung University (free5GC)
// SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
// SPDX-FileCopyrightText: 2026 TOSSI Foundation
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"fmt"
	tossilog "github.com/TOSSI-Foundation/Tossi-libs/util/logger"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	nef_context "github.com/TOSSI-Foundation/tossi-nef/internal/context"
	"github.com/TOSSI-Foundation/tossi-nef/internal/logger"
	"github.com/TOSSI-Foundation/tossi-nef/internal/sbi"
	"github.com/TOSSI-Foundation/tossi-nef/internal/sbi/consumer"
	"github.com/TOSSI-Foundation/tossi-nef/internal/sbi/notifier"
	"github.com/TOSSI-Foundation/tossi-nef/internal/sbi/processor"
	"github.com/TOSSI-Foundation/tossi-nef/pkg/app"
	"github.com/TOSSI-Foundation/tossi-nef/pkg/factory"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/util/metrics"
	"github.com/TOSSI-Foundation/tossi-nef/internal/lib/util/metrics/utils"
	"github.com/prometheus/client_golang/prometheus"
	"go.uber.org/zap/zapcore"
)

var NEF *NefApp

var _ app.App = &NefApp{}

type NefApp struct {
	app.App

	ctx           context.Context
	cancel        context.CancelFunc
	wg            sync.WaitGroup
	cfg           *factory.Config
	nefCtx        *nef_context.NefContext
	consumer      *consumer.Consumer
	notifier      *notifier.Notifier
	proc          *processor.Processor
	sbiServer     *sbi.Server
	metricsServer *metrics.Server
}

func NewApp(
	ctx context.Context,
	cfg *factory.Config,
	tlsKeyLogPath string,
) (*NefApp, error) {
	var err error
	nef := &NefApp{
		cfg: cfg,
		wg:  sync.WaitGroup{},
	}
	nef.SetLogEnable(cfg.GetLogEnable())
	nef.SetLogLevel(cfg.GetLogLevel())
	nef.SetReportCaller(cfg.GetLogReportCaller())

	nef.ctx, nef.cancel = context.WithCancel(ctx)
	if nef.nefCtx, err = nef_context.NewContext(nef); err != nil {
		return nil, err
	}
	if nef.consumer, err = consumer.NewConsumer(nef); err != nil {
		return nil, err
	}
	if nef.notifier, err = notifier.NewNotifier(); err != nil {
		return nil, err
	}
	if nef.proc, err = processor.NewProcessor(nef); err != nil {
		return nil, err
	}
	if nef.sbiServer, err = sbi.NewServer(nef, tlsKeyLogPath); err != nil {
		return nil, err
	}

	// We launch the server only if the user specified it, but we still defined the metrics to avoid checking if
	// the metrics are enabled each time the prometheus collector are called.
	features := map[utils.MetricTypeEnabled]bool{utils.SBI: true}
	customMetrics := make(map[utils.MetricTypeEnabled][]prometheus.Collector)
	if cfg.AreMetricsEnabled() {
		if nef.metricsServer, err = metrics.NewServer(
			getInitMetrics(cfg, features, customMetrics), tlsKeyLogPath, logger.Logrus(logger.InitLog)); err != nil {
			return nil, err
		}
	}

	return nef, nil
}

func getInitMetrics(
	cfg *factory.Config,
	features map[utils.MetricTypeEnabled]bool,
	customMetrics map[utils.MetricTypeEnabled][]prometheus.Collector,
) metrics.InitMetrics {
	metricsInfo := metrics.Metrics{
		BindingIPv4: cfg.GetMetricsBindingAddr(),
		Scheme:      cfg.GetMetricsScheme(),
		Namespace:   cfg.GetMetricsNamespace(),
		Port:        cfg.GetMetricsPort(),
		Tls: metrics.Tls{
			Key: cfg.GetMetricsCertKeyPath(),
			Pem: cfg.GetMetricsCertPemPath(),
		},
	}

	return metrics.NewInitMetrics(metricsInfo, "amf", features, customMetrics)
}

func (a *NefApp) Terminate() {
	a.cancel()
}

func (a *NefApp) Config() *factory.Config {
	return a.cfg
}

func (a *NefApp) Context() *nef_context.NefContext {
	return a.nefCtx
}

func (a *NefApp) CancelContext() context.Context {
	return a.ctx
}

func (a *NefApp) Consumer() *consumer.Consumer {
	return a.consumer
}

func (a *NefApp) Notifier() *notifier.Notifier {
	return a.notifier
}

func (a *NefApp) Processor() *processor.Processor {
	return a.proc
}

func (a *NefApp) SbiServer() *sbi.Server {
	return a.sbiServer
}

func (a *NefApp) SetLogEnable(enable bool) {
	logger.MainLog.Infow("Log output set", "enabled", enable)
	if enable == logger.Enabled() {
		return
	}

	a.cfg.SetLogEnable(enable)
	logger.SetEnabled(enable)
}

func (a *NefApp) SetLogLevel(level string) {
	lvl, err := parseLevel(level)
	if err != nil {
		logger.MainLog.Warnw("Log level not understood", "level", level)
		return
	}

	logger.MainLog.Infow("Log level set", "level", level)
	if lvl == logger.Level() {
		return
	}

	a.cfg.SetLogLevel(level)
	logger.SetLevel(lvl)
}

// SetReportCaller keeps the config's choice; TossiCore lines name the code location on every WARN and above anyway.
func (a *NefApp) SetReportCaller(reportCaller bool) {
	logger.MainLog.Infow("Code location reporting set", "report_caller", reportCaller)
	a.cfg.SetLogReportCaller(reportCaller)
}

// parseLevel reads a log level as NEF configs write it, including the old names trace (= debug) and warning.
func parseLevel(level string) (zapcore.Level, error) {
	switch strings.ToLower(level) {
	case "trace":
		return zapcore.DebugLevel, nil
	case "warning":
		return zapcore.WarnLevel, nil
	}
	return zapcore.ParseLevel(level)
}

func (a *NefApp) registerToNrf(ctx context.Context) error {
	nefContext := a.nefCtx

	_, NfInstID, err := a.consumer.RegisterNFInstance(ctx, nefContext)
	if err != nil {
		return fmt.Errorf("failed to register NEF to NRF: %s", err.Error())
	}
	a.nefCtx.SetNfInstID(NfInstID)

	return nil
}

// keepAliveWithNrf renews the NEF's NF profile for as long as the app runs.
//
// An NRF that implements profile expiry drops any NF that stops checking in, and a
// registration on its own is therefore good for minutes, not for the life of the pod.
// The NEF notices nothing when it is dropped - it keeps working, because the URIs it
// discovered are cached - so the failure is invisible from the inside while every
// other NF quietly loses the ability to discover it.
//
// A failed heartbeat is treated as "the NRF has forgotten us" and answered by
// registering again, which is the recovery the spec intends and also covers an NRF
// restart.
//
// 3GPP TS 29.510 clause 6.1.6.2.6.
func (a *NefApp) keepAliveWithNrf(ctx context.Context) {
	defer func() {
		if p := recover(); p != nil {
			logger.MainLog.Errorw("Panic in the NRF heartbeat loop", "panic", fmt.Sprint(p), "stack", string(debug.Stack()))
		}
		a.wg.Done()
	}()

	interval := consumer.DefaultNfHeartbeatInterval
	for {
		select {
		case <-ctx.Done():
			logger.MainLog.Infow("NRF heartbeat loop stopped")
			return
		case <-time.After(interval):
		}

		profile, pd, err := a.consumer.UpdateNFInstance()
		if err != nil || pd != nil {
			if pd != nil {
				logger.MainLog.Warnw("NRF refused the heartbeat: registering again", "status", pd.Status, "detail", pd.Detail)
			} else {
				logger.MainLog.Warnw("NRF heartbeat failed: registering again", "error", err)
			}
			if regErr := a.registerToNrf(ctx); regErr != nil {
				logger.MainLog.Errorw("Registering with the NRF again failed", "error", regErr)
			} else {
				logger.MainLog.Infow("Registered with the NRF again after a failed heartbeat")
			}
			continue
		}

		// Honour the NRF's own interval when it states one; TOSSI Core's does not.
		if profile != nil && profile.HeartBeatTimer > 0 {
			interval = time.Duration(profile.HeartBeatTimer) * time.Second
		}
		logger.MainLog.Debugw("NRF heartbeat ok, next", "interval", interval)
	}
}

func (a *NefApp) Start() error {
	tossilog.StartStatus(logger.MainLog, "NEF", a.nefCtx.StatusNumbers)
	a.wg.Add(1)
	/* Go Routine is spawned here for listening for cancellation event on
	 * context */
	go a.listenShutdownEvent()

	if err := a.sbiServer.Run(&a.wg); err != nil {
		return err
	}

	if a.cfg.AreMetricsEnabled() && a.metricsServer != nil {
		go func() {
			a.metricsServer.Run(&a.wg)
		}()
	}

	err := a.registerToNrf(a.ctx)
	if err != nil {
		logger.MainLog.Errorw("NRF registration failed", "error", err)
	} else {
		logger.MainLog.Infow("Registered with the NRF")
		tossilog.LogReady(logger.MainLog, "NEF", "nf_instance", a.nefCtx.NfInstID())
		// Registering is not enough on its own - see keepAliveWithNrf.
		a.wg.Add(1)
		go a.keepAliveWithNrf(a.ctx)
	}

	a.WaitRoutineStopped()
	return nil
}

func (a *NefApp) listenShutdownEvent() {
	defer func() {
		if p := recover(); p != nil {
			// Print stack for panic to log. Fatalf() will let program exit.
			logger.InitLog.Fatalw("Panic", "p", tossilog.Text(p), "stack", string(debug.Stack()))
		}

		a.wg.Done()
	}()

	<-a.ctx.Done()
	a.terminateProcedure()
}

func (a *NefApp) CallServersStop() {
	if a.sbiServer != nil {
		a.sbiServer.Terminate()
	}

	if a.metricsServer != nil {
		a.metricsServer.Stop()
	}
}

func (a *NefApp) terminateProcedure() {
	logger.MainLog.Infow("TossiCore NEF stopping")

	a.CallServersStop()

	// deregister with NRF
	if _, err := a.consumer.DeregisterNFInstance(); err != nil {
		logger.MainLog.Errorw("Terminate procedure failed", "error", err)
	} else {
		logger.MainLog.Infow("Deregistered from the NRF")
	}
}

func (a *NefApp) WaitRoutineStopped() {
	a.wg.Wait()
	logger.MainLog.Infow("TossiCore NEF stopped")
}
