package processes

import (
	"errors"
	"os/exec"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Tree owns a process and everything it starts, in a Job Object. Windows does
// not end descendants with their parent. If the Runtime itself ends, the tree
// ends with it.
type Tree struct {
	mu  sync.Mutex
	job windows.Handle // Zero once closed.
}

// StartTree starts cmd in its own Tree, with no console window. Cancelling
// cmd's context ends the tree. The caller must Close or Release it.
func StartTree(cmd *exec.Cmd) (*Tree, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	tree := &Tree{job: job}
	if err := tree.endWithOwner(true); err != nil {
		tree.Close()
		return nil, err
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	// It must be in the job before it can start anything.
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_SUSPENDED
	if cmd.Cancel != nil {
		cmd.Cancel = func() error {
			err := cmd.Process.Kill()
			tree.Kill()
			return err
		}
	}
	if err := cmd.Start(); err != nil {
		tree.Close()
		return nil, err
	}
	var assigned error
	err = cmd.Process.WithHandle(func(process uintptr) {
		assigned = windows.AssignProcessToJobObject(job, windows.Handle(process))
	})
	if err = errors.Join(err, assigned); err == nil {
		err = resumeProcess(uint32(cmd.Process.Pid))
	}
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		tree.Close()
		return nil, err
	}
	return tree, nil
}

// resumeProcess starts the threads of a process created suspended: its first.
func resumeProcess(pid uint32) error {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return err
	}
	defer func() { _ = windows.CloseHandle(snapshot) }()
	entry := windows.ThreadEntry32{Size: uint32(unsafe.Sizeof(windows.ThreadEntry32{}))}
	resumed := false
	for err = windows.Thread32First(snapshot, &entry); err == nil; err = windows.Thread32Next(snapshot, &entry) {
		if entry.OwnerProcessID != pid {
			continue
		}
		thread, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, entry.ThreadID)
		if err != nil {
			return err
		}
		_, err = windows.ResumeThread(thread)
		_ = windows.CloseHandle(thread)
		if err != nil {
			return err
		}
		resumed = true
	}
	if !resumed {
		return errors.New("the started process has no thread to resume")
	}
	return nil
}

func (t *Tree) endWithOwner(end bool) error {
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	if end {
		limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	}
	_, err := windows.SetInformationJobObject(t.job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)))
	return err
}

// Kill ends every process in the tree.
func (t *Tree) Kill() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.job != 0 {
		_ = windows.TerminateJobObject(t.job, 1)
	}
}

var procIsProcessInJob = windows.NewLazySystemDLL("kernel32.dll").NewProc("IsProcessInJob")

// Processes lists the PIDs that run in the tree.
func (t *Tree) Processes() []int {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.job == 0 {
		return nil
	}
	for size := 64; ; size *= 2 {
		// JOBOBJECT_BASIC_PROCESS_ID_LIST: two counts, then the PIDs.
		list := make([]uintptr, 1+size)
		err := windows.QueryInformationJobObject(t.job, windows.JobObjectBasicProcessIdList, uintptr(unsafe.Pointer(&list[0])), uint32(len(list))*uint32(unsafe.Sizeof(list[0])), nil)
		if errors.Is(err, windows.ERROR_MORE_DATA) {
			continue
		}
		if err != nil {
			return nil
		}
		listed := (*[2]uint32)(unsafe.Pointer(&list[0]))[1]
		pids := make([]int, listed)
		for i := range pids {
			pids[i] = int(list[1+i])
		}
		return pids
	}
}

// KillProcess ends one process if it is in the tree.
func (t *Tree) KillProcess(pid int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.job == 0 {
		return
	}
	process, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return
	}
	defer func() { _ = windows.CloseHandle(process) }()
	// The PID may be another process's by now.
	var member int32
	if ok, _, _ := procIsProcessInJob.Call(uintptr(process), uintptr(t.job), uintptr(unsafe.Pointer(&member))); ok != 0 && member != 0 {
		_ = windows.TerminateProcess(process, 1)
	}
}

// Gone reports that no process of the tree runs, or that it was given up.
func (t *Tree) Gone() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.job == 0 {
		return true
	}
	// JOBOBJECT_BASIC_ACCOUNTING_INFORMATION
	var counts struct {
		userTime, kernelTime, periodUserTime, periodKernelTime int64
		pageFaults, total, active, terminated                  uint32
	}
	err := windows.QueryInformationJobObject(t.job, windows.JobObjectBasicAccountingInformation, uintptr(unsafe.Pointer(&counts)), uint32(unsafe.Sizeof(counts)), nil)
	return err == nil && counts.active == 0
}

// Keep lets the tree outlive the Runtime. Kill still ends it.
func (t *Tree) Keep() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.job != 0 {
		_ = t.endWithOwner(false)
	}
}

// Close ends the tree and gives it up.
func (t *Tree) Close() {
	t.Kill()
	t.close()
}

// Release gives the tree up. What still runs in it goes on.
func (t *Tree) Release() {
	t.Keep()
	t.close()
}

func (t *Tree) close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.job != 0 {
		_ = windows.CloseHandle(t.job)
		t.job = 0
	}
}
