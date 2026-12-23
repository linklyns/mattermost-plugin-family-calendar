package main

import (
	"fmt"
	"runtime/debug"
)

// recoverPanic keeps a panic from ending the plugin process, which would take the
// plugin down for everyone. Use it as `defer p.recoverPanic(...)`; onPanic may be nil.
func (p *Plugin) recoverPanic(where string, onPanic func()) {
	recovered := recover()
	if recovered == nil {
		return
	}
	p.API.LogError("Recovered from panic", "in", where, "error", fmt.Sprint(recovered), "stack", string(debug.Stack()))
	if onPanic != nil {
		onPanic()
	}
}
