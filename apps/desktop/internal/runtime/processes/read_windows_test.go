package processes

import (
	"os"
	"strconv"
	"testing"

	"golang.org/x/sys/windows"
)

// The creation time identifies a process before Hearth ends it: a rounded one
// could authorize ending a later process with the same PID.
func TestWindowsSamplingPreservesCreationIdentity(t *testing.T) {
	var start, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(windows.CurrentProcess(), &start, &exit, &kernel, &user); err != nil {
		t.Fatal(err)
	}
	rows, err := Read(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.PID == os.Getpid() {
			if row.ParentPID != os.Getppid() || row.StartedAt != strconv.FormatInt(int64(start.HighDateTime)<<32|int64(start.LowDateTime), 10) {
				t.Fatal("creation identity rounded or lost", row)
			}
			return
		}
	}
	t.Fatal("this process is missing from the sample")
}
