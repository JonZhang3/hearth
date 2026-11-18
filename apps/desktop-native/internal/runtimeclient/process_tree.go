package runtimeclient

import (
	"context"
	"errors"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/processes"
	"math/big"
	"os"
	"strings"
	"syscall"
	"time"
)

// ProcessIdentity is the ownership projection of the original ProcessSample.
// StartedAt must come from the OS sampler, never an application creation time.
type ProcessIdentity struct {
	PID, ParentPID int
	StartedAt      string
}

type ProcessIdentityReader func(context.Context) ([]ProcessIdentity, error)

func uniqueProcesses(rows []ProcessIdentity) ([]int, map[int]ProcessIdentity) {
	order := []int{}
	byPID := map[int]ProcessIdentity{}
	ambiguous := map[int]bool{}
	for _, row := range rows {
		if _, exists := byPID[row.PID]; exists {
			ambiguous[row.PID] = true
		} else {
			order = append(order, row.PID)
		}
		byPID[row.PID] = row
	}
	for pid := range ambiguous {
		delete(byPID, pid)
	}
	return order, byPID
}
func decimalCounter(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
func processStartedAfter(child, parent string) bool {
	childNumeric, parentNumeric := decimalCounter(child), decimalCounter(parent)
	if childNumeric || parentNumeric {
		if !childNumeric || !parentNumeric {
			return false
		}
		a, _ := new(big.Int).SetString(child, 10)
		b, _ := new(big.Int).SetString(parent, 10)
		return a.Cmp(b) >= 0
	}
	// The Unix sampler emits LC_ALL=C lstart values. Keep local-zone semantics of
	// Date.parse; ISO forms also support injected, timezone-explicit snapshots.
	parse := func(value string) (time.Time, error) {
		for _, layout := range []string{"Mon Jan 2 15:04:05 2006", time.RFC3339Nano} {
			if parsed, err := time.ParseInLocation(layout, strings.Join(strings.Fields(value), " "), time.Local); err == nil {
				return parsed, nil
			}
		}
		return time.Time{}, errors.New("invalid process creation identity")
	}
	a, err := parse(child)
	if err != nil {
		return false
	}
	b, err := parse(parent)
	return err == nil && !a.Before(b)
}
func processDescendants(rows []ProcessIdentity, rootPID int) []ProcessIdentity {
	order, byPID := uniqueProcesses(rows)
	if _, exists := byPID[rootPID]; !exists {
		return nil
	}
	owned := map[int]bool{rootPID: true}
	result := []ProcessIdentity{}
	for {
		children := []ProcessIdentity{}
		for _, pid := range order {
			row, exists := byPID[pid]
			if !exists || owned[pid] || !owned[row.ParentPID] {
				continue
			}
			parent, exists := byPID[row.ParentPID]
			if exists && processStartedAfter(row.StartedAt, parent.StartedAt) {
				children = append(children, row)
			}
		}
		if len(children) == 0 {
			return result
		}
		for _, row := range children {
			owned[row.PID] = true
			result = append(result, row)
		}
	}
}

// PrepareRuntimeForceKill captures descendants before graceful shutdown reparents
// them, then requires a fresh ownership sweep before any signal. The kill callback
// supplies the platform operation; this function never falls back to PID-only kill.
func PrepareRuntimeForceKill(ctx context.Context, rootPID int, read ProcessIdentityReader, kill func(int) error) (func(context.Context, func() bool) error, error) {
	if rootPID <= 0 || read == nil || kill == nil {
		return nil, errors.New("Runtime process identity, sampler and kill operation are required")
	}
	before, err := read(ctx)
	if err != nil {
		before = nil
	} // Original capture is best-effort; verification is mandatory.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	_, initial := uniqueProcesses(before)
	root, capturedRoot := initial[rootPID]
	captured := processDescendants(before, rootPID)
	return func(ctx context.Context, owns func() bool) error {
		if owns == nil {
			return errors.New("Runtime ownership guard is required")
		}
		current, err := read(ctx)
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !owns() {
			return nil
		}
		_, byPID := uniqueProcesses(current)
		currentRoot, exists := byPID[rootPID]
		if !exists || (capturedRoot && currentRoot.StartedAt != root.StartedAt) {
			return errors.New("Runtime process identity changed before forced shutdown.")
		}
		order := []int{}
		targets := map[int]ProcessIdentity{}
		for _, row := range append(captured, processDescendants(current, rootPID)...) {
			if _, exists := targets[row.PID]; !exists {
				order = append(order, row.PID)
			}
			targets[row.PID] = row
		}
		for index := len(order) - 1; index >= 0; index-- {
			row := targets[order[index]]
			current, exists := byPID[row.PID]
			if !exists || current.StartedAt != row.StartedAt {
				continue
			}
			if err := kill(row.PID); err != nil && !errors.Is(err, syscall.ESRCH) {
				return err
			}
		}
		if err := kill(rootPID); err != nil && !errors.Is(err, syscall.ESRCH) {
			return err
		}
		return nil
	}, nil
}

// ReadProcessIdentities projects the same OS samples used for resource metrics.
func ReadProcessIdentities(ctx context.Context) ([]ProcessIdentity, error) {
	rows, err := processes.Read(ctx)
	if err != nil {
		return nil, err
	}
	identities := make([]ProcessIdentity, 0, len(rows))
	for _, row := range rows {
		identities = append(identities, ProcessIdentity{PID: row.PID, ParentPID: row.ParentPID, StartedAt: row.StartedAt})
	}
	return identities, nil
}

// PrepareSystemRuntimeForceKill binds the verified ownership algorithm to the OS.
// The caller must still supply the current Main-owned identity guard when stopping.
func PrepareSystemRuntimeForceKill(ctx context.Context, pid int) (func(context.Context, func() bool) error, error) {
	return PrepareRuntimeForceKill(ctx, pid, ReadProcessIdentities, func(pid int) error {
		process, err := os.FindProcess(pid)
		if err != nil {
			return err
		}
		defer func() { _ = process.Release() }()
		err = process.Kill()
		if errors.Is(err, os.ErrProcessDone) {
			return syscall.ESRCH
		}
		return err
	})
}
