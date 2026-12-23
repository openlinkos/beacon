package kv

import (
	"go/token"
	"log/slog"
	"runtime"
	"strings"
	"sync"
	"time"
)

// failedReads holds when a failed read was last logged, by who made it.
var failedReads sync.Map

// readFailed logs a View that failed and returns its error. Many reads answer with a value alone: without
// the line, a failed one would be taken for an empty answer and nobody would know. A reader is logged at
// most once a minute, for a database that is down fails all of them.
func readFailed(err error) error {
	if strings.Contains(err.Error(), "database is closed") { // the service is stopping
		return err
	}
	reader := readerName()
	now := time.Now()
	if last, ok := failedReads.Load(reader); ok && now.Sub(last.(time.Time)) < time.Minute {
		return err
	}
	failedReads.Store(reader, now)
	slog.Error("database read failed", "reader", reader, "err", err)
	return err
}

// readerName is the exported function that called View, itself or through others: store.(*Store).Groups.
func readerName() string {
	pcs := make([]uintptr, 16)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(4, pcs)]) // past Callers, this, readFailed and View
	first := ""
	for {
		f, more := frames.Next()
		name := f.Function[strings.LastIndexByte(f.Function, '/')+1:]
		if token.IsExported(name[strings.LastIndexByte(name, '.')+1:]) {
			return name
		}
		if first == "" {
			first = name
		}
		if !more {
			return first
		}
	}
}
