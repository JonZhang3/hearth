package processes

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type limitedOutput struct {
	bytes.Buffer
	limit  int
	cancel context.CancelFunc
}

func (output *limitedOutput) Write(data []byte) (int, error) {
	if output.Len()+len(data) > output.limit {
		output.cancel()
		return 0, errors.New("process sampling output exceeds limit")
	}
	return output.Buffer.Write(data)
}
func command(ctx context.Context, name string, args []string, limit int, env ...string) (string, int, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	configureCommand(cmd)
	cmd.Env = append(append(cmd.Environ(), "LC_ALL=C", "LANG=C"), env...)
	output := &limitedOutput{limit: limit, cancel: cancel}
	cmd.Stdout = output
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return "", 0, err
	}
	id := cmd.Process.Pid
	if err := cmd.Wait(); err != nil {
		return "", id, err
	}
	if ctx.Err() != nil {
		return "", id, ctx.Err()
	}
	return output.String(), id, nil
}

// Read performs one bounded host sweep with fixed arguments and no shell.
func Read(ctx context.Context) ([]Sample, error) {
	if runtime.GOOS == "linux" {
		return readLinux(ctx)
	}
	// UTC lstart values match the kernel start time used by the footprint
	// sampler and stay unambiguous across DST transitions.
	name, args, env := "ps", []string{"-axo", "pid=,ppid=,time=,rss=,lstart=,comm="}, []string{"TZ=UTC"}
	if runtime.GOOS == "windows" {
		name, env = "powershell.exe", nil
		args = []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-Command", windowsScript}
	}
	output, samplerPID, err := command(ctx, name, args, 10*1024*1024, env...)
	if err != nil {
		return nil, err
	}
	rows := ParseUnix(output)
	if runtime.GOOS == "windows" {
		rows = ParseWindows(output)
	}
	if len(rows) == 0 {
		return nil, errors.New("Process sampling returned no usable rows.")
	}
	byPID := map[int]Sample{}
	for _, row := range rows {
		byPID[row.PID] = row
	}
	result := []Sample{}
	for _, row := range rows {
		current, exists := row, true
		seen := map[int]bool{}
		own := false
		for exists && !seen[current.PID] {
			if current.PID == samplerPID {
				own = true
				break
			}
			seen[current.PID] = true
			current, exists = byPID[current.ParentPID]
		}
		if !own {
			result = append(result, row)
		}
	}
	return result, nil
}

const windowsScript = "$ErrorActionPreference = 'Stop'; $ProgressPreference = 'SilentlyContinue'; " +
	"[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new(); " +
	"Get-CimInstance Win32_Process -Property ProcessId,ParentProcessId,WorkingSetSize,KernelModeTime,UserModeTime,CreationDate,Name,CommandLine | " +
	"ForEach-Object { if ($_.CreationDate) { $token = ''; if ($_.Name -eq 'hearth-cef.exe' -and $_.CommandLine -match '(?:^|\\s)--hearth-renderer=([a-f0-9-]{36}\\.[0-9]+)(?:\\s|$)') { $token = $Matches[1] }; [string]::Join([char]9, @($_.ProcessId,$_.ParentProcessId,$_.WorkingSetSize,[string]$_.KernelModeTime,[string]$_.UserModeTime,$_.CreationDate.ToUniversalTime().Ticks,$_.Name,$token)) } }"

var linuxUnits struct {
	sync.Mutex
	ticks, page float64
}

func readLinux(ctx context.Context) ([]Sample, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	linuxUnits.Lock()
	if linuxUnits.ticks == 0 {
		values := []float64{}
		for _, name := range []string{"CLK_TCK", "PAGESIZE"} {
			out, _, err := command(ctx, "getconf", []string{name}, 1024)
			if err != nil {
				linuxUnits.Unlock()
				return nil, err
			}
			value, err := strconv.ParseUint(string(bytes.TrimSpace([]byte(out))), 10, 53)
			if err != nil || value == 0 {
				linuxUnits.Unlock()
				return nil, errors.New("Invalid Linux sampling units.")
			}
			values = append(values, float64(value))
		}
		linuxUnits.ticks, linuxUnits.page = values[0], values[1]
	}
	ticks, page := linuxUnits.ticks, linuxUnits.page
	linuxUnits.Unlock()
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	jobs := make(chan string, len(entries))
	for _, entry := range entries {
		if decimalPattern.MatchString(entry.Name()) {
			jobs <- entry.Name()
		}
	}
	close(jobs)
	var group sync.WaitGroup
	var mu sync.Mutex
	var failure error
	rows := []Sample{}
	for range min(16, len(jobs)) {
		group.Go(func() {
			for id := range jobs {
				if ctx.Err() != nil {
					return
				}
				data, err := os.ReadFile(filepath.Join("/proc", id, "stat"))
				if err != nil {
					if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.ESRCH) {
						continue
					}
					mu.Lock()
					if failure == nil {
						failure = err
					}
					mu.Unlock()
					return
				}
				row := ParseLinuxStat(string(data), ticks, page)
				if row != nil && strconv.Itoa(row.PID) == id {
					mu.Lock()
					rows = append(rows, *row)
					mu.Unlock()
				}
			}
		})
	}
	group.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if failure != nil {
		return nil, failure
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("No readable Linux process samples.")
	}
	return rows, nil
}

// LinuxRendererToken reads only the private launch switch of a CEF descendant.
// Recheck the sampled process lifetime after reading its command line.
func LinuxRendererToken(row Sample) string {
	dir := filepath.Join("/proc", strconv.Itoa(row.PID))
	args, err := os.ReadFile(filepath.Join(dir, "cmdline"))
	if err != nil {
		return ""
	}
	for _, arg := range strings.Fields(strings.ReplaceAll(string(args), "\x00", " ")) {
		if token, ok := strings.CutPrefix(arg, "--hearth-renderer="); ok {
			stat, err := os.ReadFile(filepath.Join(dir, "stat"))
			if err == nil {
				if live := ParseLinuxStat(string(stat), 1, 1); live != nil && live.StartedAt == row.StartedAt && live.ParentPID == row.ParentPID {
					return token
				}
			}
			break
		}
	}
	return ""
}
