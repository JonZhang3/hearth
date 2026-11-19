//go:build !darwin && !windows && !linux

package platform

import "errors"

type SleepAssertion struct{}

func NewSleepAssertion() *SleepAssertion { return &SleepAssertion{} }
func (*SleepAssertion) Start() error {
	return errors.New("sleep inhibition is unavailable on this platform")
}
func (*SleepAssertion) Stop() error  { return nil }
func (*SleepAssertion) Active() bool { return false }
