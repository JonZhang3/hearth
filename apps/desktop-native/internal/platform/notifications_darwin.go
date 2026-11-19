//go:build darwin && cgo

package platform

/*
#cgo LDFLAGS: -framework AppKit -framework UserNotifications
#include <stdint.h>
#include <stdlib.h>
void hearthNotificationPermission(uintptr_t token,int request);
int hearthPlayNotificationSound(void *data,int length,double volume);
int hearthOpenNotificationSettings(void);
*/
import "C"

import (
	"errors"
	"sync"
	"time"
	"unsafe"
)

type notificationPermissionRequest struct {
	done  []func(NotificationPermission)
	timer *time.Timer
}

var permissionRequests = struct {
	sync.Mutex
	next          uintptr
	activeRequest uintptr
	pending       map[uintptr]notificationPermissionRequest
}{pending: map[uintptr]notificationPermissionRequest{}}

// ReadNotificationPermission separates status reads from the source first-launch
// consent flow and explicit UI requests. The source's five-second/five-minute deadlines release a stuck UI;
// late native callbacks cannot resolve a timed-out request or a newer owner.
func ReadNotificationPermission(request bool, done func(NotificationPermission)) {
	deadline := 5 * time.Second
	flag := 0
	if request {
		flag = 1
		deadline = 5 * time.Minute
	}
	permissionRequests.Lock()
	if request && permissionRequests.activeRequest != 0 {
		token := permissionRequests.activeRequest
		pending := permissionRequests.pending[token]
		pending.done = append(pending.done, done)
		permissionRequests.pending[token] = pending
		permissionRequests.Unlock()
		return
	}
	permissionRequests.next++
	token := permissionRequests.next
	timer := time.AfterFunc(deadline, func() {
		finishNotificationPermission(token, NotificationPermission{Authorization: "unknown", Alert: "unknown", Sound: "unknown"})
	})
	permissionRequests.pending[token] = notificationPermissionRequest{done: []func(NotificationPermission){done}, timer: timer}
	if request {
		permissionRequests.activeRequest = token
	}
	permissionRequests.Unlock()
	C.hearthNotificationPermission(C.uintptr_t(token), C.int(flag))
}

func finishNotificationPermission(token uintptr, status NotificationPermission) {
	permissionRequests.Lock()
	request, exists := permissionRequests.pending[token]
	delete(permissionRequests.pending, token)
	if permissionRequests.activeRequest == token {
		permissionRequests.activeRequest = 0
	}
	permissionRequests.Unlock()
	if !exists {
		return
	}
	request.timer.Stop()
	for _, done := range request.done {
		done(status)
	}
}

//export hearthNotificationPermissionResult
func hearthNotificationPermissionResult(token C.uintptr_t, authorization, alert, sound C.int) {
	status := NotificationPermission{Authorization: "unknown", Alert: notificationSetting(alert), Sound: notificationSetting(sound), Authoritative: authorization >= 0}
	switch authorization {
	case 0:
		status.Authorization = "not-determined"
	case 1:
		status.Authorization = "denied"
	case 2, 3, 4:
		status.Authorization = "authorized"
	}
	finishNotificationPermission(uintptr(token), status)
}

func notificationSetting(value C.int) string {
	switch value {
	case 0:
		return "not-supported"
	case 1:
		return "disabled"
	case 2:
		return "enabled"
	default:
		return "unknown"
	}
}

// PlayNotificationSound replaces the previous preview and uses in-memory audio.
func PlayNotificationSound(data []byte, volume int) error {
	if len(data) == 0 {
		return errors.New("empty notification sound")
	}
	if C.hearthPlayNotificationSound(unsafe.Pointer(&data[0]), C.int(len(data)), C.double(min(100, max(0, volume)))/100) == 0 {
		return errors.New("notification sound playback failed")
	}
	return nil
}

func OpenNotificationSettings() error {
	if C.hearthOpenNotificationSettings() == 0 {
		return errors.New("cannot open notification settings")
	}
	return nil
}
