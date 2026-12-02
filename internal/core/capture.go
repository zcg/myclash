package core

import (
	"context"
	"sync"

	"github.com/sirupsen/logrus"

	mlog "github.com/metacubex/mihomo/log"
)

// CaptureLogs forwards mihomo's own logrus output into a callback. mihomo
// logs through logrus, while the REST /logs stream only carries what mihomo
// explicitly publishes: a failure like "Start TUN listening error: ..." is
// written nowhere the app can see it. That is why a broken TUN was invisible
// and only showed up as "no adapter appeared".
//
// The hook is process-wide, so this function may be called more than once; the
// last caller owns the sink.
var logSink struct {
	mu sync.Mutex
	fn func(level, payload string)
}

type captureHook struct{}

func (captureHook) Levels() []logrus.Level {
	return []logrus.Level{logrus.PanicLevel, logrus.FatalLevel, logrus.ErrorLevel, logrus.WarnLevel, logrus.InfoLevel, logrus.DebugLevel}
}

func (captureHook) Fire(e *logrus.Entry) error {
	logSink.mu.Lock()
	fn := logSink.fn
	logSink.mu.Unlock()
	if fn == nil {
		return nil
	}
	fn(e.Level.String(), e.Message)
	return nil
}

var captureOnce sync.Once

// CaptureLogs registers a process-wide hook on mihomo's logger. Passing nil
// clears the sink.
func CaptureLogs(fn func(level, payload string)) {
	logSink.mu.Lock()
	logSink.fn = fn
	logSink.mu.Unlock()
	captureOnce.Do(func() {
		logrus.AddHook(captureHook{})
		// mihomo sets logrus to Debug and writes to stdout; keep that output
		// quiet in a GUI app so a console window would not fill up.
		logrus.SetLevel(logrus.InfoLevel)
	})
}

// RecentLogs subscribes to mihomo's structured log stream for a short window
// and returns what arrived. It is used to explain a failed start (for example
// a TUN adapter that could not be created) instead of surfacing only a
// timeout.
func RecentLogs(ctx context.Context, fn func(level, payload string)) error {
	sub := mlog.Subscribe()
	defer mlog.UnSubscribe(sub)
	for {
		select {
		case e, ok := <-sub:
			if !ok {
				return nil
			}
			if e.LogLevel >= mlog.WARNING {
				fn(e.LogLevel.String(), e.Payload)
			}
		case <-ctx.Done():
			return nil
		}
	}
}
