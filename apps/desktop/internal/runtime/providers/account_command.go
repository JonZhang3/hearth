package providers

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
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

type accountCommandChunk struct{ data []byte }
type accountCommandWriter struct {
	chunks  chan accountCommandChunk
	stopped <-chan struct{}
}

func (w *accountCommandWriter) Write(data []byte) (int, error) {
	chunk := accountCommandChunk{data: append([]byte(nil), data...)}
	select {
	case w.chunks <- chunk:
	case <-w.stopped:
	}
	return len(data), nil
}

// runAccountProcess runs a prepared command to its end. start starts it and gives
// what ends it with everything it started, and what gives it up.
func runAccountProcess(command *exec.Cmd, o AccountCommandOptions, start func(*exec.Cmd) (terminate, release func(), err error)) (string, error) {
	ctx := o.Context
	if ctx == nil {
		ctx = context.Background()
	}
	if o.OnInput != nil {
		defer o.OnInput(nil)
	}
	stopped := make(chan struct{})
	defer close(stopped)
	chunks := make(chan accountCommandChunk, 16)
	command.Dir, command.Env = o.Cwd, append([]string{}, o.Env...)
	writer := &accountCommandWriter{chunks: chunks, stopped: stopped}
	command.Stdout = writer
	command.Stderr = writer
	var inputMu sync.Mutex
	var inputQueue []string
	inputClosed := false
	defer func() { inputMu.Lock(); inputClosed = true; inputQueue = nil; inputMu.Unlock() }()
	wakeInput := make(chan struct{}, 1)
	writeInput := func(string) {}
	if o.Interactive {
		input, err := command.StdinPipe()
		if err != nil {
			return "", err
		}
		defer func() { _ = input.Close() }()
		writeInput = func(value string) {
			inputMu.Lock()
			if inputClosed {
				inputMu.Unlock()
				return
			}
			inputQueue = append(inputQueue, value)
			inputMu.Unlock()
			select {
			case wakeInput <- struct{}{}:
			default:
			}
		}
		go func() {
			for {
				select {
				case <-stopped:
					return
				case <-wakeInput:
				}
				for {
					inputMu.Lock()
					if len(inputQueue) == 0 {
						inputMu.Unlock()
						break
					}
					value := inputQueue[0]
					inputQueue = inputQueue[1:]
					inputMu.Unlock()
					if _, err := input.Write([]byte(value)); err != nil {
						return
					}
				}
			}
		}()
	}
	terminate, release, err := start(command)
	if err != nil {
		return "", err
	}
	defer release()
	if o.OnInput != nil {
		o.OnInput(writeInput)
	}
	exited := make(chan error, 1)
	go func() { exited <- command.Wait() }()
	if ctx.Err() != nil {
		terminate()
		return "", &AccountLoginError{Status: "cancelled", Message: "Provider sign-in was cancelled."}
	}
	timeout := time.NewTimer(o.Timeout)
	defer timeout.Stop()
	var tick <-chan time.Time
	if o.CompletionProbe != nil {
		interval := o.ProbeInterval
		if interval <= 0 {
			interval = time.Second
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		tick = ticker.C
	}
	probeResults := make(chan bool, 1)
	probing, observed := false, false
	var grace <-chan time.Time
	var graceTimer *time.Timer
	defer func() {
		if graceTimer != nil {
			graceTimer.Stop()
		}
	}()
	output := ""
	appendOutput := func(chunk accountCommandChunk) {
		units := utf16.Encode([]rune(output + decodeCommandUTF8(chunk.data)))
		if len(units) > 8000 {
			units = units[len(units)-8000:]
		}
		output = string(utf16.Decode(units))
		if o.OnOutput != nil {
			o.OnOutput(output)
		}
	}
	for {
		select {
		case chunk := <-chunks:
			appendOutput(chunk)
		case err := <-exited:
			// Wait has completed both output-copy goroutines, so all remaining chunks
			// belong to this command and must precede its final result.
			for len(chunks) > 0 {
				appendOutput(<-chunks)
			}
			// A process the command left behind can hold its output open.
			if err == nil || errors.Is(err, exec.ErrWaitDelay) || observed {
				return output, nil
			}
			var exit *exec.ExitError
			if !errors.As(err, &exit) {
				return "", err
			}
			message := strings.TrimFunc(output, func(r rune) bool {
				return strings.ContainsRune("\u0009\u000a\u000b\u000c\u000d\u0020\u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff", r)
			})
			if message == "" {
				code := fmt.Sprint(exit.ExitCode())
				if exit.ExitCode() < 0 {
					code = "null"
				}
				message = fmt.Sprintf("Provider command exited with code %s.", code)
			}
			return "", errors.New(message)
		case <-ctx.Done():
			terminate()
			return "", &AccountLoginError{Status: "cancelled", Message: "Provider sign-in was cancelled."}
		case <-timeout.C:
			terminate()
			if o.Interactive {
				return "", &AccountLoginError{Status: "timed_out", Message: "Provider sign-in took too long."}
			}
			return "", errors.New("Provider command took too long.")
		case <-tick:
			if probing || observed {
				continue
			}
			probing = true
			go func() { found, err := o.CompletionProbe(); probeResults <- found && err == nil }()
		case found := <-probeResults:
			probing = false
			if !found {
				continue
			}
			observed = true
			timeout.Stop()
			tick = nil
			duration := o.ExitGrace
			if duration <= 0 {
				duration = 5 * time.Second
			}
			graceTimer = time.NewTimer(duration)
			grace = graceTimer.C
		case <-grace:
			terminate()
			return output, nil
		}
	}
}
