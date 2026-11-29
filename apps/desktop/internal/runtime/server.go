package runtime

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/JonZhang3/hearth/internal/contracts"
	"io"
	"sync"
)

// ServeContext provides framing and request ownership only. Product handlers must
// be supplied by the application after their original behavior has been ported.
func ServeContext(ctx context.Context, input io.Reader, output io.Writer, handler func(context.Context, contracts.Request) (any, error)) error {
	if handler == nil {
		return errors.New("runtime request handler is required")
	}
	return serveRequests(ctx, input, output, handler)
}

// serveRequests bounds concurrent work and serializes only frame writes. A slow
// Git or Provider request must not prevent another Chat from saving its draft.
// ServeContextWithEvents multiplexes the original event envelopes and responses
// on one serialized stream. EOF drains accepted work and its queued events;
// cancellation interrupts both without taking ownership of the shared event bus.
func ServeContextWithEvents(ctx context.Context, input io.Reader, output io.Writer, bus *RuntimeEventBus, handler func(context.Context, contracts.Request) (any, error)) error {
	if handler == nil || bus == nil {
		return errors.New("runtime handler and event bus are required")
	}
	return serveRequestsWithEvents(ctx, input, output, handler, bus)
}

func serveRequests(parent context.Context, input io.Reader, output io.Writer, handler func(context.Context, contracts.Request) (any, error)) error {
	return serveRequestsWithEvents(parent, input, output, handler, nil)
}

func serveRequestsWithEvents(parent context.Context, input io.Reader, output io.Writer, handler func(context.Context, contracts.Request) (any, error), bus *RuntimeEventBus) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	finished := make(chan struct{})
	defer close(finished)
	go func() {
		select {
		case <-finished:
			return
		case <-ctx.Done():
			select {
			case <-finished:
				return
			default:
			}
			if closer, ok := input.(io.Closer); ok {
				go func() { _ = closer.Close() }()
			}
			if closer, ok := output.(io.Closer); ok {
				go func() { _ = closer.Close() }()
			}
		}
	}()
	// Inherited stdin can use an uninterruptible blocking read on macOS. Keep
	// scanning off the dispatcher so termination never waits for another byte.
	type frame struct {
		data []byte
		err  error
		end  bool
	}
	frames := make(chan frame, 1)
	go func() {
		scanner := bufio.NewScanner(input)
		scanner.Buffer(make([]byte, 4096), contracts.MaxRPCFrameBytes)
		for scanner.Scan() {
			item := frame{data: append([]byte(nil), scanner.Bytes()...)}
			select {
			case frames <- item:
			case <-ctx.Done():
				return
			}
		}
		select {
		case frames <- frame{end: true, err: scanner.Err()}:
		case <-ctx.Done():
		}
	}()
	encoder := json.NewEncoder(output)
	var workers sync.WaitGroup
	slots := make(chan struct{}, 32)
	var mu sync.Mutex
	active := map[string]bool{}
	requestCancels := map[string]context.CancelFunc{}
	var firstError error
	fail := func(err error) {
		mu.Lock()
		if firstError == nil {
			firstError = err
		}
		mu.Unlock()
		cancel()
	}
	// One bounded writer owns stdout. Workers can abandon a pending reply on
	// termination even if the inherited descriptor is stuck inside Write.
	type writeJob struct {
		response any
		done     chan struct{}
	}
	writes := make(chan writeJob, 32)
	defer close(writes)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case job, ok := <-writes:
				if !ok {
					return
				}
				if ctx.Err() != nil {
					return
				}
				err := encoder.Encode(job.response)
				if err != nil {
					fail(err)
					return
				}
				close(job.done)
			}
		}
	}()
	var eventDone chan struct{}
	var subscription *RuntimeEventSubscription
	if bus != nil {
		subscription = bus.Subscribe()
		eventDone = make(chan struct{})
		go func() {
			defer close(eventDone)
			for {
				event, err := subscription.Next(ctx)
				if err != nil {
					return
				}
				job := writeJob{response: event, done: make(chan struct{})}
				select {
				case writes <- job:
				case <-ctx.Done():
					return
				}
				select {
				case <-job.done:
				case <-ctx.Done():
					return
				}
			}
		}()
	}
readLoop:
	for {
		var item frame
		select {
		case item = <-frames:
		case <-ctx.Done():
			break readLoop
		}
		if item.end {
			if item.err != nil {
				fail(item.err)
			}
			break
		}
		var request contracts.Request
		if err := json.Unmarshal(item.data, &request); err != nil {
			fail(fmt.Errorf("invalid runtime frame: %w", err))
			break
		}
		if request.Kind == "cancel" && request.ID != "" {
			mu.Lock()
			cancelRequest := requestCancels[request.ID]
			mu.Unlock()
			if cancelRequest != nil {
				cancelRequest()
			}
			continue
		}
		if request.Kind != "request" || request.ID == "" {
			fail(errors.New("invalid runtime request envelope"))
			break
		}
		requestCtx := ctx
		var cancelRequest context.CancelFunc
		mu.Lock()
		duplicate := active[request.ID]
		overloaded := len(active) >= 2*cap(slots)
		if !duplicate && !overloaded {
			active[request.ID] = true
			if contracts.RuntimeCancelable(request.Method) {
				if request.Method == contracts.FileRunNotebookCell {
					requestCtx, cancelRequest = context.WithTimeout(ctx, contracts.NotebookRunTimeout)
				} else {
					requestCtx, cancelRequest = context.WithCancel(ctx)
				}
				requestCancels[request.ID] = cancelRequest
			}
		}
		mu.Unlock()
		if duplicate {
			fail(errors.New("duplicate active runtime request identity"))
			break
		}
		if overloaded {
			response := contracts.Response{Kind: "response", ID: request.ID, Error: &contracts.RuntimeError{Code: "RUNTIME_BUSY", Message: "Runtime request queue is full", Retryable: true}}
			select {
			case writes <- writeJob{response: response, done: make(chan struct{})}:
			case <-ctx.Done():
				break readLoop
			}
			continue
		}
		workers.Add(1)
		go func() {
			defer workers.Done()
			defer func() {
				if cancelRequest != nil {
					cancelRequest()
				}
				mu.Lock()
				delete(requestCancels, request.ID)
				delete(active, request.ID)
				mu.Unlock()
			}()
			// Keep reading cancellation frames even when every execution slot is busy.
			var result any
			var err error
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
				if requestCtx.Err() != nil {
					err = requestCtx.Err()
				} else {
					result, err = handler(requestCtx, request)
				}
			case <-requestCtx.Done():
				err = requestCtx.Err()
			}
			response := contracts.Response{Kind: "response", ID: request.ID, OK: err == nil}
			if err == nil {
				response.Result, err = json.Marshal(result)
			}
			if err != nil {
				response.OK = false
				if !errors.As(err, &response.Error) {
					response.Error = &contracts.RuntimeError{Code: sqliteWriteErrorCode(err), Message: err.Error()}
				}
			}
			job := writeJob{response: response, done: make(chan struct{})}
			select {
			case writes <- job:
			case <-ctx.Done():
				return
			}
			select {
			case <-job.done:
			case <-ctx.Done():
				return
			}
		}()
	}
	workers.Wait()
	if subscription != nil {
		bus.unsubscribe(subscription)
		<-eventDone
	}
	mu.Lock()
	err := firstError
	mu.Unlock()
	if parent.Err() != nil {
		return parent.Err()
	}
	if err != nil {
		return err
	}
	return nil
}
