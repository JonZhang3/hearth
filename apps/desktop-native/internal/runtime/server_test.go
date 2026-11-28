package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/internal/contracts"
)

func TestRuntimeCancelsAbandonedMarkdownDownloadWithoutStoppingOtherWork(t *testing.T) {
	t.Parallel()
	requests := strings.NewReader(
		"{\"kind\":\"request\",\"id\":\"save\",\"method\":\"chat.draft.update\"}\n" +
			"{\"kind\":\"request\",\"id\":\"image\",\"method\":\"" + contracts.MarkdownImageOpenMethod + "\"}\n" +
			"{\"kind\":\"request\",\"id\":\"preview\",\"method\":\"" + contracts.FilePreviewOpenMethod + "\"}\n" +
			"{\"kind\":\"cancel\",\"id\":\"save\"}\n" +
			"{\"kind\":\"cancel\",\"id\":\"image\"}\n" +
			"{\"kind\":\"cancel\",\"id\":\"preview\"}\n" +
			"{\"kind\":\"request\",\"id\":\"after-cancel\",\"method\":\"runtime.health\"}\n",
	)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	var output bytes.Buffer
	afterCancel := make(chan struct{})
	err := serveRequests(ctx, requests, &output, func(requestCtx context.Context, request contracts.Request) (any, error) {
		switch request.ID {
		case "image", "preview":
			<-requestCtx.Done()
			return nil, requestCtx.Err()
		case "after-cancel":
			close(afterCancel)
			return true, nil
		case "save":
			<-afterCancel
			return true, requestCtx.Err()
		default:
			return nil, nil
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	results := map[string]bool{}
	decoder := json.NewDecoder(&output)
	for range 4 {
		var response contracts.Response
		if err := decoder.Decode(&response); err != nil {
			t.Fatal(err)
		}
		results[response.ID] = response.OK
	}
	if len(results) != 4 || !results["after-cancel"] || !results["save"] || results["image"] || results["preview"] || ctx.Err() != nil {
		t.Fatalf("cancellation affected the wrong Runtime request: %+v", results)
	}
}

// A slow operation in one Worktree must not prevent another Chat's save, and
// EOF must drain both accepted operations before Runtime shutdown completes.
func TestRuntimeIndependentRequestsAndDrain(t *testing.T) {
	t.Parallel()
	input, send := io.Pipe()
	output, receive := io.Pipe()
	defer func() { _ = input.Close() }()
	defer func() { _ = send.Close() }()
	defer func() { _ = output.Close() }()
	defer func() { _ = receive.Close() }()
	slow := make(chan struct{})
	defer func() {
		select {
		case <-slow:
		default:
			close(slow)
		}
	}()
	done := make(chan error, 1)
	go func() {
		done <- serveRequests(context.Background(), input, receive, func(ctx context.Context, r contracts.Request) (any, error) {
			if r.ID == "slow" {
				select {
				case <-slow:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			return r.ID, nil
		})
	}()
	go func() {
		encoder := json.NewEncoder(send)
		_ = encoder.Encode(contracts.Request{Kind: "request", ID: "slow"})
		_ = encoder.Encode(contracts.Request{Kind: "request", ID: "draft-save"})
		_ = send.Close()
	}()
	replies := make(chan contracts.Response, 2)
	go func() {
		decoder := json.NewDecoder(output)
		for range 2 {
			var response contracts.Response
			if decoder.Decode(&response) != nil {
				return
			}
			replies <- response
		}
	}()
	select {
	case first := <-replies:
		if first.ID != "draft-save" || !first.OK {
			t.Fatalf("wrong first response: %+v", first)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("slow request blocked independent save")
	}
	select {
	case err := <-done:
		t.Fatal("EOF discarded pending operation:", err)
	default:
	}
	close(slow)
	select {
	case second := <-replies:
		if second.ID != "slow" {
			t.Fatal("lost response correlation")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("pending response not drained")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Runtime did not shut down after drain")
	}
}

// Main-owned termination must cancel active operations even when stdin remains
// open; waiting for another request cannot strand the supervised child.
func TestRuntimeTerminationCancelsActiveWork(t *testing.T) {
	t.Parallel()
	input, send := io.Pipe()
	defer func() { _ = send.Close() }()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- serveRequests(ctx, input, io.Discard, func(ctx context.Context, _ contracts.Request) (any, error) {
			close(started)
			<-ctx.Done()
			return nil, ctx.Err()
		})
	}()
	if err := json.NewEncoder(send).Encode(contracts.Request{Kind: "request", ID: "active"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("work not started")
	}
	cancel()
	select {
	case err := <-done:
		if err != context.Canceled {
			t.Fatalf("termination: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("termination stranded active work")
	}
}

type stalledOutput struct {
	started chan struct{}
	release chan struct{}
}

func (w *stalledOutput) Write(p []byte) (int, error) {
	close(w.started)
	<-w.release
	return len(p), nil
}

// A desktop that stops reading stdout cannot prevent Main from terminating its
// Runtime. The worker must release ownership even if Write cannot be interrupted.
func TestRuntimeTerminationWithStalledOutput(t *testing.T) {
	t.Parallel()
	input, send := io.Pipe()
	defer func() { _ = send.Close() }()
	output := &stalledOutput{started: make(chan struct{}), release: make(chan struct{})}
	defer close(output.release)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- serveRequests(ctx, input, output, func(context.Context, contracts.Request) (any, error) { return "reply", nil })
	}()
	if err := json.NewEncoder(send).Encode(contracts.Request{Kind: "request", ID: "blocked-output"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-output.started:
	case <-time.After(5 * time.Second):
		t.Fatal("reply not started")
	}
	cancel()
	select {
	case err := <-done:
		if err != context.Canceled {
			t.Fatalf("termination: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stdout backpressure stranded Runtime")
	}
}

// EOF cannot discard invalidations produced by an accepted persistence request;
// the transport must drain events and responses without closing the shared bus.
func TestRuntimeEventTransportDrainsAcceptedInvalidations(t *testing.T) {
	t.Parallel()
	bus, _ := NewRuntimeEventBus("drain-runtime")
	defer bus.Close()
	otherConsumer := bus.Subscribe()
	input := strings.NewReader("{\"kind\":\"request\",\"id\":\"write\",\"method\":\"fixture.write\",\"params\":{}}\n")
	var output bytes.Buffer
	err := ServeContextWithEvents(context.Background(), input, &output, bus, func(context.Context, contracts.Request) (any, error) {
		for range 50 {
			if _, err := bus.Publish(contracts.RuntimeEvent{Type: "sidebar.changed"}); err != nil {
				return nil, err
			}
		}
		return true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(&output)
	events, responses := uint64(0), 0
	for {
		var raw json.RawMessage
		if err := decoder.Decode(&raw); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		var kind struct {
			Kind string `json:"kind"`
		}
		if err := json.Unmarshal(raw, &kind); err != nil {
			t.Fatal(err)
		}
		if kind.Kind == "event" {
			event, err := contracts.ParseRuntimeEventEnvelope(raw)
			if err != nil {
				t.Fatal(err)
			}
			events++
			if event.Sequence != events {
				t.Fatal("event order changed", event)
			}
		} else {
			var response contracts.Response
			if err := json.Unmarshal(raw, &response); err != nil || !response.OK || response.ID != "write" {
				t.Fatal("lost write response", err)
			}
			responses++
		}
	}
	if events != 50 || responses != 1 {
		t.Fatalf("EOF lost accepted work: events=%d responses=%d", events, responses)
	}
	if _, err := bus.Publish(contracts.RuntimeEvent{Type: "sidebar.changed"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	for seq := uint64(1); seq <= 51; seq++ {
		event, err := otherConsumer.Next(ctx)
		if err != nil || event.Sequence != seq {
			t.Fatal("transport closed another consumer", event, err)
		}
	}
}
