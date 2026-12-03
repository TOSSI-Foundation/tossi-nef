// SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
// SPDX-FileCopyrightText: 2026 TOSSI Foundation
// SPDX-License-Identifier: Apache-2.0

package logger

import (
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

func TestLogrusLinesGoToZap(t *testing.T) {
	core, logs := observer.New(zap.DebugLevel)
	entry := Logrus(zap.New(core).Sugar())
	entry.Infof("Binding addr: [%s]", ":9091")
	entry.WithField("addr", ":9091").Warnf("Metrics server stopped")

	all := logs.All()
	if len(all) != 2 {
		t.Fatalf("%d lines, want 2", len(all))
	}
	if all[0].Level != zapcore.InfoLevel || all[0].Message != "Binding addr: [:9091]" {
		t.Errorf("line 1 = %v %q", all[0].Level, all[0].Message)
	}
	if all[1].Level != zapcore.WarnLevel || all[1].ContextMap()["addr"] != ":9091" {
		t.Errorf("line 2 = %v %v", all[1].Level, all[1].ContextMap())
	}
}

func TestOffAndLevel(t *testing.T) {
	t.Cleanup(func() { SetEnabled(true); SetLevel(zapcore.InfoLevel) })
	SetLevel(zapcore.DebugLevel)
	SetEnabled(false)
	if level.Enabled(zapcore.FatalLevel) {
		t.Error("logging off still writes FATAL lines")
	}
	SetEnabled(true)
	if !level.Enabled(zapcore.DebugLevel) || Level() != zapcore.DebugLevel {
		t.Error("turning logging on again lost the DEBUG level")
	}
}
