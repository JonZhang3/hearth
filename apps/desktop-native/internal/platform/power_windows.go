//go:build windows

package platform

import (
	"errors"
	"sync"
	"syscall"
	"unsafe"
)

type SleepAssertion struct {
	mu     sync.Mutex
	handle uintptr
}

var powerKernel = syscall.NewLazyDLL("kernel32.dll")

// NewSleepAssertion creates a process-owned power request without activating it.
func NewSleepAssertion() *SleepAssertion { return &SleepAssertion{} }
func (s *SleepAssertion) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.activeLocked() {
		return nil
	}
	reason, _ := syscall.UTF16PtrFromString("Hearth Agent tasks are running")
	context := struct {
		version, flags uint32
		reason         *uint16
		padding        [2]uintptr
	}{flags: 1, reason: reason}
	create := powerKernel.NewProc("PowerCreateRequest")
	if err := create.Find(); err != nil {
		return err
	}
	handle, _, err := create.Call(uintptr(unsafe.Pointer(&context)))
	if handle == 0 || handle == ^uintptr(0) {
		return err
	}
	set := powerKernel.NewProc("PowerSetRequest")
	result, _, err := set.Call(handle, 1)
	if result == 0 {
		_, _, _ = powerKernel.NewProc("CloseHandle").Call(handle)
		return err
	}
	s.handle = handle
	if !s.activeLocked() {
		return errors.New("Windows did not retain the power request")
	}
	return nil
}
func (s *SleepAssertion) activeLocked() bool {
	if s.handle == 0 {
		return false
	}
	var flags uint32
	result, _, _ := powerKernel.NewProc("GetHandleInformation").Call(s.handle, uintptr(unsafe.Pointer(&flags)))
	if result == 0 {
		s.handle = 0
		return false
	}
	return true
}
func (s *SleepAssertion) Active() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.activeLocked() }
func (s *SleepAssertion) Stop() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.handle == 0 {
		return nil
	}
	result, _, err := powerKernel.NewProc("PowerClearRequest").Call(s.handle, 1)
	if result == 0 {
		return err
	}
	result, _, err = powerKernel.NewProc("CloseHandle").Call(s.handle)
	if result == 0 {
		return err
	}
	s.handle = 0
	return nil
}
