package processes

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

const rusageInfoV2 = 2

// rusageInfo matches the rusage_info_v2 ABI in <sys/resource.h>.
type rusageInfo struct {
	_                 [16]byte
	_                 [7]uint64
	physicalFootprint uint64
	_                 [10]uint64
}

var footprintCall = sync.OnceValue(func() func(int32, int32, *rusageInfo) int32 {
	library, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil
	}
	symbol, err := purego.Dlsym(library, "proc_pid_rusage")
	if err != nil {
		return nil
	}
	var read func(int32, int32, *rusageInfo) int32
	purego.RegisterFunc(&read, symbol)
	return read
})

// BeginFootprintSweep returns a reader for the rows of the following sweep.
// A nil reader indicates that this sweep must use RSS throughout.
//
// The reader checks each counted row against the kernel after ps has run, so
// it never enumerates the whole process table. A process that exited after ps
// sampled it, or whose PID now names another process, reports zero; a live
// process it cannot read (for example a root-owned sudo) reports nil.
func BeginFootprintSweep() func(Sample) *float64 {
	read := footprintCall()
	var probe rusageInfo
	if read == nil || read(int32(os.Getpid()), rusageInfoV2, &probe) != 0 {
		return nil
	}
	return func(row Sample) *float64 {
		gone := float64(0)
		before, err := unix.SysctlKinfoProc("kern.proc.pid", row.PID)
		if errors.Is(err, unix.EIO) || err == nil && int(before.Proc.P_pid) != row.PID {
			return &gone
		}
		if err != nil {
			return nil
		}
		start := before.Proc.P_starttime
		// The ps sweep uses UTC and second precision. CEF rows may already
		// carry their more precise kernel start time instead.
		seconds := time.Unix(start.Sec, 0).UTC().Format("Mon Jan _2 15:04:05 2006")
		micros := strconv.FormatInt(start.Sec*1_000_000+int64(start.Usec), 10)
		if row.StartedAt != strings.Join(strings.Fields(seconds), " ") && row.StartedAt != micros {
			return &gone
		}
		var result rusageInfo
		if read(int32(row.PID), rusageInfoV2, &result) != 0 {
			return nil
		}
		after, err := unix.SysctlKinfoProc("kern.proc.pid", row.PID)
		if errors.Is(err, unix.EIO) || err == nil && (int(after.Proc.P_pid) != row.PID || after.Proc.P_starttime != start) {
			return &gone
		}
		if err != nil {
			return nil
		}
		bytes := float64(result.physicalFootprint)
		return &bytes
	}
}
