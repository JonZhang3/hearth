//go:build darwin

package platform

import (
	"errors"
	"fmt"
	"sync"

	"github.com/ebitengine/purego"
)

type SleepAssertion struct {
	mu sync.Mutex
	id uint32
}

var sleepAPI struct {
	once            sync.Once
	err             error
	create          func(uintptr, uint32, uintptr, *uint32) int32
	release         func(uint32) int32
	properties      func(uint32) uintptr
	stringCreate    func(uintptr, string, uint32) uintptr
	cfRelease       func(uintptr)
	dictionaryValue func(uintptr, uintptr) uintptr
	numberValue     func(uintptr, int64, *int32) bool
}

func loadSleepAPI() error {
	sleepAPI.once.Do(func() {
		io, err := purego.Dlopen("/System/Library/Frameworks/IOKit.framework/IOKit", purego.RTLD_LAZY|purego.RTLD_LOCAL)
		if err != nil {
			sleepAPI.err = err
			return
		}
		cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_LAZY|purego.RTLD_LOCAL)
		if err != nil {
			sleepAPI.err = err
			return
		}
		for _, binding := range []struct {
			target  any
			library uintptr
			name    string
		}{{&sleepAPI.create, io, "IOPMAssertionCreateWithName"}, {&sleepAPI.release, io, "IOPMAssertionRelease"}, {&sleepAPI.properties, io, "IOPMAssertionCopyProperties"}, {&sleepAPI.stringCreate, cf, "CFStringCreateWithCString"}, {&sleepAPI.cfRelease, cf, "CFRelease"}, {&sleepAPI.dictionaryValue, cf, "CFDictionaryGetValue"}, {&sleepAPI.numberValue, cf, "CFNumberGetValue"}} {
			address, err := purego.Dlsym(binding.library, binding.name)
			if err != nil {
				sleepAPI.err = err
				return
			}
			purego.RegisterFunc(binding.target, address)
		}
	})
	return sleepAPI.err
}

// NewSleepAssertion creates a host-owned IOPM assertion without requesting it.
func NewSleepAssertion() *SleepAssertion { return &SleepAssertion{} }
func (s *SleepAssertion) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := loadSleepAPI(); err != nil {
		return err
	}
	if s.activeLocked() {
		return nil
	}
	if s.id != 0 {
		if result := sleepAPI.release(s.id); result != 0 {
			return fmt.Errorf("stale IOPM assertion release failed: %d", result)
		}
		s.id = 0
	}
	kind := sleepAPI.stringCreate(0, "PreventUserIdleSystemSleep", 0x08000100)
	reason := sleepAPI.stringCreate(0, "Hearth Agent tasks are running", 0x08000100)
	if kind == 0 || reason == 0 {
		if kind != 0 {
			sleepAPI.cfRelease(kind)
		}
		if reason != 0 {
			sleepAPI.cfRelease(reason)
		}
		return errors.New("cannot create power assertion metadata")
	}
	defer sleepAPI.cfRelease(kind)
	defer sleepAPI.cfRelease(reason)
	var id uint32
	if result := sleepAPI.create(kind, 1, reason, &id); result != 0 {
		return fmt.Errorf("IOPM assertion failed: %d", result)
	}
	s.id = id
	if !s.activeLocked() {
		return errors.New("IOPM did not retain the power assertion")
	}
	return nil
}
func (s *SleepAssertion) Active() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if loadSleepAPI() != nil {
		return false
	}
	return s.activeLocked()
}
func (s *SleepAssertion) activeLocked() bool {
	if s.id == 0 {
		return false
	}
	properties := sleepAPI.properties(s.id)
	if properties == 0 {
		s.id = 0
		return false
	}
	defer sleepAPI.cfRelease(properties)
	key := sleepAPI.stringCreate(0, "AssertLevel", 0x08000100)
	if key == 0 {
		return false
	}
	defer sleepAPI.cfRelease(key)
	level := sleepAPI.dictionaryValue(properties, key)
	var value int32
	active := level != 0 && sleepAPI.numberValue(level, 3, &value) && value == 1
	if !active && sleepAPI.release(s.id) == 0 {
		s.id = 0
	}
	return active
}
func (s *SleepAssertion) Stop() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.id == 0 {
		return nil
	}
	if result := sleepAPI.release(s.id); result != 0 {
		return fmt.Errorf("IOPM assertion release failed: %d", result)
	}
	s.id = 0
	return nil
}
