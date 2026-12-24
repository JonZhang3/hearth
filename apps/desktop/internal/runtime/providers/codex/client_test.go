package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
)

func TestMain(m *testing.M) {
	if os.Getenv("HEARTH_CODEX_FIXTURE") == "1" && len(os.Args) > 1 && os.Args[1] == "app-server" {
		runFixture()
		os.Exit(0)
	}
	os.Exit(m.Run())
}
func runFixture() {
	scanner := bufio.NewScanner(os.Stdin)
	encoder := json.NewEncoder(os.Stdout)
	send := func(message Message) {
		if err := encoder.Encode(message); err != nil {
			os.Exit(3)
		}
	}
	var accountResponse = json.RawMessage(`{}`)
	var delayed *Message
	var delayedTurn *Message
	lateInterrupts := 0
	for scanner.Scan() {
		var message Message
		if json.Unmarshal(scanner.Bytes(), &message) != nil {
			os.Exit(2)
		}
		switch message.Method {
		case "fixture/account":
			accountResponse = append(json.RawMessage{}, message.Params...)
			send(Message{ID: message.ID, Result: json.RawMessage(`{}`)})
		case "account/read":
			send(Message{ID: message.ID, Result: accountResponse})

		case "thread/start", "thread/resume", "turn/start", "turn/interrupt":
			send(Message{Method: "fixture/request", Params: message.Params})
			result := json.RawMessage(`{}`)
			switch message.Method {
			case "turn/interrupt":
				lateInterrupts++
				if lateInterrupts == 1 && strings.Contains(string(message.Params), "late-start") || lateInterrupts < 8 && strings.Contains(string(message.Params), "stuck-start") {
					send(Message{ID: message.ID, Error: &RPCError{Code: -32600, Message: "no active turn to interrupt"}})
					continue
				}
			case "thread/start":
				result = json.RawMessage(`{"thread":{"id":"new-thread"},"model":"fixture-model"}`)
			case "thread/resume":
				var params struct {
					ThreadID string `json:"threadId"`
				}
				if err := json.Unmarshal(message.Params, &params); err != nil {
					os.Exit(2)
				}
				if params.ThreadID == "wrong-result" {
					params.ThreadID = "foreign-thread"
				}
				result, _ = json.Marshal(map[string]any{"thread": map[string]string{"id": params.ThreadID}})
			case "turn/start":
				var params struct {
					ThreadID string `json:"threadId"`
				}
				if err := json.Unmarshal(message.Params, &params); err != nil {
					os.Exit(2)
				}
				if params.ThreadID == "early-complete" {
					send(Message{Method: "turn/completed", Params: json.RawMessage(`{"threadId":"early-complete","turn":{"id":"owned-turn","status":"completed"}}`)})
					copy := message
					delayedTurn = &copy
					continue
				}
				if params.ThreadID == "late-start" || params.ThreadID == "stuck-start" {
					copy := message
					delayedTurn = &copy
					continue
				}
				if params.ThreadID == "unacknowledged" {
					continue
				}
				if params.ThreadID == "no-turn-id" {
					send(Message{ID: message.ID, Result: json.RawMessage(`{"turn":{}}`)})
					continue
				}
				if params.ThreadID == "rejected" {
					send(Message{ID: message.ID, Error: &RPCError{Code: -32602, Message: "invalid turn"}})
					continue
				}
				result = json.RawMessage(`{"turn":{"id":"owned-turn","status":"inProgress"}}`)
			}
			send(Message{ID: message.ID, Result: result})
		case "fixture/release-turn":
			if delayedTurn != nil {
				send(Message{ID: delayedTurn.ID, Result: json.RawMessage(`{"turn":{"id":"owned-turn","status":"inProgress"}}`)})
				delayedTurn = nil
			}
		case "fixture/interrupts":
			send(Message{ID: message.ID, Result: json.RawMessage(strconv.Itoa(lateInterrupts))})
		case "fixture/raw":
			// Output of something other than the app-server, such as a wrapper.
			var raw string
			if json.Unmarshal(message.Params, &raw) != nil {
				os.Exit(4)
			}
			_, _ = os.Stdout.WriteString(raw)
			send(Message{ID: message.ID, Result: json.RawMessage(`{}`)})
		case "fixture/oversized":
			// Without a parameter to begin the message with, the reply is it.
			var head string
			if json.Unmarshal(message.Params, &head) != nil {
				os.Exit(4)
			}
			if head != "" {
				_, _ = os.Stdout.WriteString(head + strings.Repeat("x", 17<<20) + "\"}}}\n")
				send(Message{ID: message.ID, Result: json.RawMessage(`{}`)})
				continue
			}
			_, _ = os.Stdout.WriteString(`{"id":` + string(message.ID) + `,"result":"` + strings.Repeat("x", 17<<20) + "\"}\n")
		case "fixture/approval":
			var request Message
			if json.Unmarshal(message.Params, &request) != nil {
				os.Exit(4)
			}
			send(request)
			send(Message{ID: message.ID, Result: json.RawMessage(`{}`)})
		case "fixture/complete":
			send(Message{Method: "turn/completed", Params: message.Params})
			send(Message{ID: message.ID, Result: json.RawMessage(`{}`)})
		case "initialize":
			send(Message{ID: message.ID, Result: json.RawMessage(`{}`)})
			send(Message{Method: "thread/status/changed", Params: json.RawMessage(`{"threadId":"owned"}`)})
			send(Message{ID: json.RawMessage(`"approval"`), Method: "item/commandExecution/requestApproval", Params: json.RawMessage(`{"threadId":"owned"}`)})
		case "first":
			copy := message
			delayed = &copy
			send(Message{Method: "first/received"})
		case "second":
			send(Message{ID: message.ID, Result: json.RawMessage(`"second"`)})
			if delayed != nil {
				send(Message{ID: delayed.ID, Result: json.RawMessage(`"first"`)})
			}
		case "hold":
			send(Message{Method: "hold/received"})
		case "":
			if len(message.ID) > 0 {
				send(Message{Method: "approval/received", Params: message.Result})
			}
		}
	}
}
func fixture(t *testing.T) *Client {
	t.Helper()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	client, err := Start(providers.Launch{Path: binary}, t.TempDir(), append(os.Environ(), "HEARTH_CODEX_FIXTURE=1"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	return client
}

// A Provider approval must retain its original process/request owner, and
// out-of-order responses must return to the correct caller rather than another Chat.
func TestBidirectionalOwnershipAndCorrelation(t *testing.T) {
	client := fixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	var approval Message
	for range 2 {
		select {
		case event := <-client.Events():
			if len(event.ID) > 0 {
				approval = event
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if approval.Method != "item/commandExecution/requestApproval" {
		t.Fatal("approval lost")
	}
	if err := client.Respond(ctx, json.RawMessage(`"other-process"`), map[string]string{"decision": "accept"}, nil); err == nil {
		t.Fatal("foreign approval accepted")
	}
	canceled, stop := context.WithCancel(ctx)
	stop()
	if err := client.Respond(canceled, approval.ID, map[string]string{"decision": "decline"}, nil); err == nil {
		t.Fatal("canceled response sent")
	}
	if err := client.Respond(ctx, approval.ID, map[string]string{"decision": "decline"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := client.Respond(ctx, approval.ID, map[string]string{"decision": "accept"}, nil); err == nil {
		t.Fatal("approval answered twice")
	}
	select {
	case event := <-client.Events():
		if string(event.Params) != `{"decision":"decline"}` {
			t.Fatal("wrong approval decision delivered")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	first := make(chan error, 1)
	go func() {
		var value string
		err := client.Request(ctx, "first", nil, &value)
		if err == nil && value != "first" {
			err = &RPCError{Message: "wrong first reply"}
		}
		first <- err
	}()
	select {
	case event := <-client.Events():
		if event.Method != "first/received" {
			t.Fatal("first request not received")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	var second string
	if err := client.Request(ctx, "second", nil, &second); err != nil || second != "second" {
		t.Fatalf("second: %s %v", second, err)
	}
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	client.Close()
	select {
	case <-client.Done():
	default:
		t.Fatal("Codex process survived close")
	}
}

// Every Chat of an account shares this connection. Output that is not a
// message, one message over the limit, and requests Codex settled itself must
// not end it for all of them.
func TestUnusableOutputKeepsTheSharedConnection(t *testing.T) {
	client := fixture(t)
	go func() {
		for range client.Events() {
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := client.Request(ctx, "fixture/raw", "warning: wrapper is outdated\n[1,2]\n{\"level\":\"info\"}\n", nil); err != nil {
		t.Fatalf("stray output ended the connection: %v", err)
	}
	var rejected *RPCError
	if err := client.Request(ctx, "fixture/oversized", nil, nil); err == nil || errors.As(err, &rejected) || ctx.Err() != nil {
		t.Fatalf("oversized reply left its request waiting: %v", err)
	}
	for i := range maxServerRequests + 10 {
		id := strconv.Itoa(1000 + i)
		request := Message{ID: json.RawMessage(id), Method: "item/commandExecution/requestApproval", Params: json.RawMessage(`{"threadId":"owned"}`)}
		if err := client.Request(ctx, "fixture/approval", request, nil); err != nil {
			t.Fatal(err)
		}
		resolved := Message{Method: "serverRequest/resolved", Params: json.RawMessage(`{"threadId":"owned","requestId":` + id + `}`)}
		if err := client.Request(ctx, "fixture/approval", resolved, nil); err != nil {
			t.Fatalf("settled requests ended the connection: %v", err)
		}
	}
	if err := client.Request(ctx, "fixture/raw", strings.Repeat("noise\n", maxStrayFrames+1), nil); err == nil {
		t.Fatal("a stream of only noise passed for an app-server")
	}
}

// Closing a Provider process must fail outstanding calls, never report their
// unfinished operation as accepted or leave the owning Chat waiting forever.
func TestCloseFailsOutstandingRequest(t *testing.T) {
	client := fixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- client.Request(ctx, "hold", nil, nil) }()
	select {
	case event := <-client.Events():
		if event.Method != "hold/received" {
			t.Fatal("request not accepted by fixture")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	client.Close()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("unfinished operation reported success")
		}
	case <-ctx.Done():
		t.Fatal("request stranded after close")
	}
}
