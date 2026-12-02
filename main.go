package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"time"

	"github.com/egoist/mygo"

	"myclash/internal/app"
)

func main() {
	// Capture panics before they reach the runtime's default handler: a GUI app
	// has no console, so a panic otherwise looks like "它自己闪退了" with no
	// trace at all. The stack goes to <userData>/logs/panic.log.
	defer func() {
		if r := recover(); r != nil {
			writePanicLog(r, debug.Stack())
			panic(r)
		}
	}()
	// Do NOT set debug.SetMemoryLimit here. A hard soft-limit below the app's
	// working set makes the runtime run the collector continuously and, on a
	// busy proxy, ends in a crash under load. The multi-gigabyte "virtual size"
	// in Task Manager is Go's reserved address space, not memory in use; leave
	// the runtime's defaults alone.
	//
	// GC is left at its default for the same reason: a proxy client allocates
	// constantly (every connection, every log line), and collecting early buys
	// a smaller heap at the cost of CPU on the hot path.
	_ = debug.SetGCPercent

	if err := app.Run(); err != nil {
		writePanicLog(err, nil)
		log.Fatal(err)
	}
}

func writePanicLog(v any, stack []byte) {
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil || dir == "" {
		return
	}
	path := filepath.Join(dir, "logs", "panic.log")
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "==== %s ====\n%v\n%s\n", time.Now().Format(time.RFC3339), v, stack)
}
