package config

import (
	"errors"
	"fmt"
	"time"

	"github.com/dop251/goja"
)

// Limits for the script sandbox.
const (
	// maxScriptCallDepth bounds recursive JS calls; goja throws instead of
	// growing the Go stack without limit.
	maxScriptCallDepth = 512
	// maxScriptResult bounds the serialised config a script may return. The
	// largest real profiles are a few MB.
	maxScriptResult = 32 << 20
)

// ApplyScript runs a profile override script in a small JS runtime:
//
//	function main(config) {
//	  config["dns"] = { enable: true }
//	  return config
//	}
//
// No require/os/net/process APIs are exposed. The runtime is interrupted after
// two seconds so a bad script cannot keep the app from starting.
func ApplyScript(base, script []byte) ([]byte, error) {
	if len(script) == 0 {
		return base, nil
	}
	doc, err := decodeMapping(base)
	if err != nil {
		return nil, fmt.Errorf("script: parse base: %w", err)
	}
	vm := goja.New()
	// Bound recursive scripts with an ordinary exception instead of a Go stack
	// overflow. Allocation is bounded by the result-size limit below and by the
	// 2s interrupt; this goja version has no heap cap.
	vm.SetMaxCallStackSize(maxScriptCallDepth)
	_ = vm.Set("console", map[string]any{"log": func(...any) {}})

	// The interrupt must cover the whole script, not just main(): a top-level
	// `while (true) {}` never reaches the main() call, and without a timer here
	// RunString would spin forever and hang the config pipeline on the startup
	// path. ClearInterrupt afterwards so a transient timeout does not poison
	// later calls on the same VM.
	timer := time.AfterFunc(2*time.Second, func() { vm.Interrupt("script timeout") })
	defer func() {
		timer.Stop()
		vm.ClearInterrupt()
	}()

	// Report the real syntax/runtime error from the top level. Discarding it
	// turned every malformed script into the misleading "define function main",
	// which sent users hunting for a missing main() instead of a broken line.
	if _, err := vm.RunString(string(script)); err != nil {
		return nil, fmt.Errorf("script: %w", err)
	}
	main, ok := goja.AssertFunction(vm.Get("main"))
	if !ok {
		return nil, errors.New("script: define function main(config)")
	}
	value, err := main(goja.Undefined(), vm.ToValue(doc))
	if err != nil {
		return nil, fmt.Errorf("script: %w", err)
	}

	// Convert through the script engine's own JSON encoder, not Export().
	//
	// Export() leaves nested *goja.Object values in the Go map, and a self-
	// reference then reaches encoding/json or yaml as a real cycle: yaml.Marshal
	// recurses until the runtime dies with "fatal error: stack overflow", which
	// recover cannot catch. Every later start crashed the same way because the
	// script lives on disk, leaving the user with an app that could not open.
	// JSON.stringify throws a TypeError instead, which is reported normally.
	encoded, err := jsonInVM(vm, value)
	if err != nil {
		return nil, fmt.Errorf("script: %w", err)
	}
	if len(encoded) > maxScriptResult {
		return nil, fmt.Errorf("script: result is %d bytes, over the %d-byte limit", len(encoded), maxScriptResult)
	}
	out, err := decodeMapping(encoded)
	if err != nil {
		return nil, fmt.Errorf("script: main(config) did not return an object: %w", err)
	}
	b, err := encodeMapping(out)
	if err != nil {
		return nil, fmt.Errorf("script: encode: %w", err)
	}
	return b, nil
}

// jsonInVM serialises a script value inside the VM. goja implements JSON, so a
// cycle or a BigInt fails the way it does in a browser instead of crashing Go.
func jsonInVM(vm *goja.Runtime, value goja.Value) ([]byte, error) {
	stringify, ok := goja.AssertFunction(vm.Get("JSON").ToObject(vm).Get("stringify"))
	if !ok {
		return nil, errors.New("JSON.stringify is unavailable")
	}
	res, err := stringify(goja.Undefined(), value)
	if err != nil {
		return nil, fmt.Errorf("main(config) returned a value that cannot be serialised: %w", err)
	}
	if goja.IsUndefined(res) {
		return nil, errors.New("main(config) must return the config object")
	}
	s, ok := res.Export().(string)
	if !ok {
		return nil, errors.New("main(config) must return the config object")
	}
	return []byte(s), nil
}
