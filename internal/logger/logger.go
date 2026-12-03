// SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
// SPDX-FileCopyrightText: 2026 TOSSI Foundation
// SPDX-License-Identifier: Apache-2.0

package logger

import (
	"io"
	"os"
	"path/filepath"

	tossilog "github.com/TOSSI-Foundation/Tossi-libs/util/logger"
	"github.com/sirupsen/logrus"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

var (
	Log          *zap.Logger
	NfLog        *zap.SugaredLogger
	MainLog      *zap.SugaredLogger
	InitLog      *zap.SugaredLogger
	CfgLog       *zap.SugaredLogger
	CmiLog       *zap.SugaredLogger
	CtxLog       *zap.SugaredLogger
	GinLog       *zap.SugaredLogger
	SBILog       *zap.SugaredLogger
	ConsumerLog  *zap.SugaredLogger
	ProcessorLog *zap.SugaredLogger
	UtilLog      *zap.SugaredLogger
	TrafInfluLog *zap.SugaredLogger
	QosLog       *zap.SugaredLogger
	CpProvLog    *zap.SugaredLogger
	MonEvtLog    *zap.SugaredLogger
	BdtLog       *zap.SugaredLogger
	PFDManageLog *zap.SugaredLogger
	PFDFLog      *zap.SugaredLogger
	OamLog       *zap.SugaredLogger
)

const (
	FieldAFID       string = "AFID"
	FieldSubID      string = "SubID"
	FieldPfdTransID string = "PfdTRID"
)

// level decides which lines are written; wanted is the level set in the config, kept while logging is off (muted).
var (
	level  = zap.NewAtomicLevelAt(zap.InfoLevel)
	wanted = zapcore.InfoLevel
	muted  bool
)

func init() {
	build(tossilog.NewTossiLogger(level))
}

// build makes every NEF logger from log: one per category, all with component NEF.
func build(log *zap.Logger) {
	Log = log
	NfLog = log.Sugar().With("component", "NEF")
	MainLog = NfLog.With("category", "Main")
	InitLog = NfLog.With("category", "Init")
	CfgLog = NfLog.With("category", "CFG")
	CtxLog = NfLog.With("category", "CTX")
	CmiLog = NfLog.With("category", "CMI")
	GinLog = NfLog.With("category", "GIN")
	SBILog = NfLog.With("category", "SBI")
	ConsumerLog = NfLog.With("category", "Consumer")
	ProcessorLog = NfLog.With("category", "Proc")
	UtilLog = NfLog.With("category", "Util")
	TrafInfluLog = NfLog.With("category", "TraffInfl")
	QosLog = NfLog.With("category", "AsSessQos")
	CpProvLog = NfLog.With("category", "CpProv")
	MonEvtLog = NfLog.With("category", "MonEvt")
	BdtLog = NfLog.With("category", "BDT")
	PFDManageLog = NfLog.With("category", "PFDMng")
	PFDFLog = NfLog.With("category", "PFDF")
	OamLog = NfLog.With("category", "OAM")
}

// Level returns the log level set for the NEF.
func Level() zapcore.Level {
	return wanted
}

// SetLevel sets the NEF's log level; while logging is off it takes effect when logging is turned on again.
func SetLevel(l zapcore.Level) {
	wanted = l
	if !muted {
		level.SetLevel(l)
	}
}

// Enabled reports whether the NEF writes log lines.
func Enabled() bool {
	return !muted
}

// SetEnabled turns the NEF's log lines on or off.
func SetEnabled(on bool) {
	muted = !on
	if on {
		level.SetLevel(wanted)
	} else {
		level.SetLevel(zapcore.FatalLevel + 1)
	}
}

// AddLogFile writes every NEF line also to the file at path (plain, no colour), creating its folder if needed.
func AddLogFile(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o775); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	file := tossilog.NewTossiCore(level, zapcore.Lock(f), false)
	build(zap.New(zapcore.NewTee(Log.Core(), file), zap.AddCaller(), zap.ErrorOutput(zapcore.Lock(os.Stderr))))
	return nil
}

// Logrus returns a logrus logger whose lines are written by log, in the TossiCore format, for libraries that accept
// only logrus (the metrics server in internal/lib/util). It writes nothing itself; the level is decided by log.
func Logrus(log *zap.SugaredLogger) *logrus.Entry {
	l := logrus.New()
	l.SetOutput(io.Discard)
	l.SetLevel(logrus.TraceLevel)
	l.AddHook(zapHook{log})
	return logrus.NewEntry(l)
}

// zapHook passes every logrus line, with its fields, to a zap logger.
type zapHook struct {
	log *zap.SugaredLogger
}

func (zapHook) Levels() []logrus.Level {
	return logrus.AllLevels
}

func (h zapHook) Fire(e *logrus.Entry) error {
	fields := make([]interface{}, 0, 2*len(e.Data))
	for k, v := range e.Data {
		fields = append(fields, k, v)
	}
	switch e.Level {
	case logrus.PanicLevel, logrus.FatalLevel, logrus.ErrorLevel:
		h.log.Errorw(e.Message, fields...)
	case logrus.WarnLevel:
		h.log.Warnw(e.Message, fields...)
	case logrus.InfoLevel:
		h.log.Infow(e.Message, fields...)
	default:
		h.log.Debugw(e.Message, fields...)
	}
	return nil
}
