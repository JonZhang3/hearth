//go:build darwin && cgo

package platform

/*
#cgo LDFLAGS: -framework Foundation -framework IOKit
#include <stdint.h>
uintptr_t hearthWatchHostConstraints(uintptr_t token);
void hearthStopHostConstraints(uintptr_t observer);
*/
import "C"

import "sync"

var hostConstraintObservers = struct {
	sync.Mutex
	next  uintptr
	items map[uintptr]*hostConstraintObserver
}{items: map[uintptr]*hostConstraintObserver{}}

type hostConstraintObserver struct {
	state   HostConstraints
	changed func(HostConstraints)
}

// WatchHostConstraints observes the same NSProcessInfo/IOKit signals as the
// source desktop, including their initial values. Call from the App main thread.
func WatchHostConstraints(changed func(HostConstraints)) func() {
	hostConstraintObservers.Lock()
	hostConstraintObservers.next++
	token := hostConstraintObservers.next
	hostConstraintObservers.items[token] = &hostConstraintObserver{state: HostConstraints{ThermalState: "unknown", SpeedLimit: 100}, changed: changed}
	hostConstraintObservers.Unlock()
	observer := C.hearthWatchHostConstraints(C.uintptr_t(token))
	var once sync.Once
	return func() {
		once.Do(func() {
			hostConstraintObservers.Lock()
			delete(hostConstraintObservers.items, token)
			hostConstraintObservers.Unlock()
			C.hearthStopHostConstraints(observer)
		})
	}
}

//export hearthHostConstraintsChanged
func hearthHostConstraintsChanged(token C.uintptr_t, kind, value C.int) {
	hostConstraintObservers.Lock()
	observer := hostConstraintObservers.items[uintptr(token)]
	if observer == nil {
		hostConstraintObservers.Unlock()
		return
	}
	if kind == 1 {
		observer.state.ThermalState = "unknown"
		if value >= 0 && value <= 3 {
			observer.state.ThermalState = []string{"nominal", "fair", "serious", "critical"}[int(value)]
		}
	} else if kind == 2 && value >= 0 && value <= 100 {
		observer.state.SpeedLimit = int(value)
	}
	state, changed := observer.state, observer.changed
	hostConstraintObservers.Unlock()
	changed(state)
}
