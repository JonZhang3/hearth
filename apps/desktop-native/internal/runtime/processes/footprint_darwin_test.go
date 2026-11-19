package processes

import (
	"context"
	"os"
	"testing"
)

func TestFootprintReadsOnlyTheSampledProcessIdentity(t *testing.T) {
	// BSD ps recognizes this POSIX timezone even when Go's local zone does not.
	for _, zone := range []string{"UTC", "JPN-9"} {
		t.Run(zone, func(t *testing.T) {
			t.Setenv("TZ", zone)
			checkCurrentProcessFootprint(t)
		})
	}
}

func checkCurrentProcessFootprint(t *testing.T) {
	t.Helper()
	read := BeginFootprintSweep()
	if read == nil {
		t.Fatal("the Darwin footprint API could not sample this process")
	}
	rows, err := Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.PID != os.Getpid() {
			continue
		}
		if memory := read(row); memory == nil || *memory <= 0 {
			t.Fatalf("no measured footprint for this process: %+v", row)
		}
		// A reused PID means the sampled process exited after ps ran.
		row.StartedAt = "previous process"
		if memory := read(row); memory == nil || *memory != 0 {
			t.Fatal("a mismatched identity inherited this process's memory")
		}
		row.PID = 0x7fffffff
		if memory := read(row); memory == nil || *memory != 0 {
			t.Fatal("an exited process kept the whole memory total unknown")
		}
		return
	}
	t.Fatal("process sweep did not contain this process")
}
