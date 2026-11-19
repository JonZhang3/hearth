package providers

import (
	"context"
	"time"
)

// AccountCommandOptions preserves interactive login ownership separately from
// ordinary discovery commands. Env is complete; probes do not overlap.
type AccountCommandOptions struct {
	Context         context.Context
	Cwd             string
	Env             []string
	Timeout         time.Duration
	Interactive     bool
	OnOutput        func(string)
	OnInput         func(func(string))
	CompletionProbe func() (bool, error)
	ProbeInterval   time.Duration
	ExitGrace       time.Duration
}

// AccountLoginError preserves the cancellation/timeout status consumed by the
// Runtime account error boundary, without exposing captured credential output.
type AccountLoginError struct{ Status, Message string }

func (e *AccountLoginError) Error() string { return e.Message }
