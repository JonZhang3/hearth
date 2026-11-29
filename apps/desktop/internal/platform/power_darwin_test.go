//go:build darwin

package platform

import (
	"os"
	"testing"
)

// This opt-in OS integration check proves acquisition and release of only the
// caller's IOPM assertion. It does not simulate Agent activity or launch windows.
func TestDarwinSleepAssertionOwnsAndReleasesRealOSResource(t *testing.T) {
	if os.Getenv("HEARTH_RUN_POWER_TESTS") != "1" {
		t.Skip("set HEARTH_RUN_POWER_TESTS=1 for real OS power assertions")
	}
	owner := NewSleepAssertion()
	t.Cleanup(func() {
		if err := owner.Stop(); err != nil {
			t.Error(err)
		}
	})
	if owner.Active() {
		t.Fatal("new owner claimed an existing process's assertion")
	}
	if err := owner.Start(); err != nil {
		t.Fatal(err)
	}
	if !owner.Active() {
		t.Fatal("successful acquisition was not retained by IOPM")
	}
	if err := owner.Start(); err != nil {
		t.Fatal(err)
	}
	if err := owner.Stop(); err != nil {
		t.Fatal(err)
	}
	if owner.Active() {
		t.Fatal("release left a live assertion")
	}
	if err := owner.Stop(); err != nil {
		t.Fatal(err)
	}
}
