package processes

import (
	"strings"
	"testing"
)

// Creation counters identify an OS lifetime and must not pass through float64
// metrics, where rounding could authorize signaling a replacement process.
func TestWindowsSamplingPreservesCreationIdentityAndUnknownMetrics(t *testing.T) {
	rows := ParseWindows("12\t1\tunknown\t-\t0\t638902345678901239\tC:\\private\\service.exe\n13\t1\t0\t0\t0\t638902345678901240\tservice.exe")
	if len(rows) != 2 || rows[0].StartedAt != "638902345678901239" || rows[1].StartedAt != "638902345678901240" {
		t.Fatal("creation identities rounded or lost")
	}
	if rows[0].Name != "service.exe" || rows[0].CPUMs != nil || rows[0].Memory != nil {
		t.Fatal("sampling leaked path or presented unknown usage as zero")
	}
	if rows[1].CPUMs == nil || *rows[1].CPUMs != 0 || rows[1].Memory == nil || *rows[1].Memory != 0 {
		t.Fatal("known idle process presented as unknown")
	}
}

// Parentheses in Linux comm must not shift the parent PID or start counter: that
// would attach an unrelated process to Runtime's shutdown ownership tree.
func TestLinuxSamplingKeepsOwnershipFieldsAfterParenthesizedName(t *testing.T) {
	fields := strings.Fields("R 8 0 0 0 0 0 0 0 0 0 23 45 0 0 0 0 0 0 900719925474099312345 0 17")
	row := ParseLinuxStat("12 (my (worker)) "+strings.Join(fields, " "), 100, 4096)
	if row == nil || row.PID != 12 || row.ParentPID != 8 || row.StartedAt != "900719925474099312345" || row.Name != "my (worker)" {
		t.Fatal("wrong ownership projection", row)
	}
	if row.CPUMs == nil || *row.CPUMs != 680 || row.Memory == nil || *row.Memory != 69632 {
		t.Fatal("wrong resource units", row)
	}
	fields[1] = "-1"
	if ParseLinuxStat("12 (worker) "+strings.Join(fields, " "), 100, 4096) != nil {
		t.Fatal("invalid parent admitted to ownership tree")
	}
}

// Unavailable Unix metrics cannot conceal process identity, and full executable
// paths must not cross the UI resource boundary as process display names.
func TestUnixSamplingRetainsIdentityWithoutAvailableMetrics(t *testing.T) {
	rows := ParseUnix(" 12 1 - - Sat Nov  7 11:12:13 2026 /private/work/service\ninvalid sample")
	if len(rows) != 1 || rows[0].StartedAt != "Sat Nov 7 11:12:13 2026" || rows[0].PID != 12 || rows[0].ParentPID != 1 {
		t.Fatal("lost ownership identity")
	}
	if rows[0].Name != "service" || rows[0].CPUMs != nil || rows[0].Memory != nil {
		t.Fatal("resource display exposed path or invented metrics")
	}
}
