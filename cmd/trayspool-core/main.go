// Command trayspool-core is the TraySpool core built as a C shared library (trayspool_core.dll on
// Windows): a small C ABI around the host package. include/trayspool_core.h declares it.
//
// Every string the library returns, and every event string passed to emit, is allocated with
// malloc and must be freed with TS_Free. The library keeps no pointer it was given: config, request
// and reply strings are copied before the call returns. emit is called from a thread of the
// library's own, one event at a time, in order; it is not called once TS_Stop has returned.
package main

/*
#include <stdlib.h>

typedef void (*ts_emit_fn)(char *event_json);

static void ts_emit(ts_emit_fn f, char *event_json) { f(event_json); }
*/
import "C"

import (
	"errors"
	"log"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/hmmdlthf/trayspool/host"
)

var (
	mu      sync.Mutex                // serialises TS_Start and TS_Stop
	running atomic.Pointer[host.Host] // read without mu, so TS_Call and TS_Reply never wait for them
	// startErr is why the last TS_Start returned 2; TS_Call reports it while no host runs.
	startErr atomic.Pointer[string]
)

func main() {}

// TS_Start builds the host from config_json and starts the bridge. It returns 0 even when a port
// can't be bound (status.startError says why), 1 when the core is already started and 2 when the
// config is not valid or the core can't be built; then, until a start succeeds, every TS_Call
// answers {"error":"TraySpool could not start: <reason>"}.
//
//export TS_Start
func TS_Start(configJSON *C.char, emit C.ts_emit_fn) C.int {
	mu.Lock()
	defer mu.Unlock()
	if running.Load() != nil {
		return startAlready
	}
	if configJSON == nil || emit == nil {
		return failStart(errors.New("TS_Start needs a config and an emit function"))
	}
	c, _, err := parseConfig([]byte(C.GoString(configJSON)))
	if err != nil {
		return failStart(err)
	}
	h, err := newHost(c, func(event []byte) {
		C.ts_emit(emit, C.CString(string(event))) // the receiver frees it with TS_Free
	})
	if err != nil {
		return failStart(err)
	}
	startErr.Store(nil)
	if err := h.Start(); err != nil {
		log.Printf("trayspool-core: %v", err) // status.startError reports it
	}
	running.Store(h)
	return startOK
}

// failStart records why TS_Start failed, for TS_Call to report, and returns 2.
func failStart(err error) C.int {
	log.Printf("trayspool-core: %v", err)
	reason := err.Error()
	startErr.Store(&reason)
	return startBadConfig
}

// TS_Call runs one request, {"method":…,"params":…}, and returns {"result":…} or {"error":…}.
// While the core is not running the answer is an error: why the last start failed, or that it
// has not started. The answer is never NULL; free it with TS_Free.
//
//export TS_Call
func TS_Call(requestJSON *C.char) *C.char {
	h := running.Load()
	if h == nil {
		reason := ""
		if p := startErr.Load(); p != nil {
			reason = *p
		}
		return C.CString(string(notRunningAnswer(reason)))
	}
	return C.CString(string(h.Call([]byte(C.GoString(requestJSON)))))
}

// TS_Reply answers the ask, pick or render event id. An unknown or cancelled id is ignored.
//
//export TS_Reply
func TS_Reply(id C.longlong, replyJSON *C.char) {
	if h := running.Load(); h != nil {
		h.Reply(int64(id), []byte(C.GoString(replyJSON)))
	}
}

// TS_Stop stops the bridge and the events, waiting at most about 10 s. After it returns, emit is
// not called again and TS_Start may start the core again.
//
//export TS_Stop
func TS_Stop() {
	mu.Lock()
	defer mu.Unlock()
	if h := running.Swap(nil); h != nil {
		h.Stop()
	}
}

// TS_Free frees a string the library returned or emitted. NULL is ignored.
//
//export TS_Free
func TS_Free(p *C.char) {
	C.free(unsafe.Pointer(p))
}
