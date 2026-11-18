// Package mcphost provides the private inherited transport for MCP host operations.
package mcphost

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const maxFrame = 768 << 10

type request struct{ Operation, Value string }
type response struct {
	Value string
	OK    bool
}

type Client struct {
	mu   sync.Mutex
	out  *os.File
	in   *os.File
	read *bufio.Scanner
}

func FromInheritedFiles(handles string) *Client {
	first, second, ok := strings.Cut(handles, ",")
	read, readErr := strconv.ParseUint(first, 10, 64)
	write, writeErr := strconv.ParseUint(second, 10, 64)
	if !ok || readErr != nil || writeErr != nil || read < 3 || write < 3 || read == write {
		return nil
	}
	in, out := inheritedMcpFile(uintptr(read), "mcp-host-response"), inheritedMcpFile(uintptr(write), "mcp-host-request")
	if _, err := in.Stat(); err != nil {
		return nil
	}
	if _, err := out.Stat(); err != nil {
		return nil
	}
	// A Provider subprocess must never inherit the host channel.
	scan := bufio.NewScanner(in)
	scan.Buffer(make([]byte, 4096), maxFrame)
	return &Client{out: out, in: in, read: scan}
}

func (c *Client) Call(operation, value string) (string, error) {
	denied := errors.New("MCP_SECURE_STORAGE_UNAVAILABLE")
	if c == nil || len(value) > maxFrame/2 {
		return "", denied
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	deadline := time.Now().Add(12 * time.Second)
	_ = c.out.SetWriteDeadline(deadline)
	_ = c.in.SetReadDeadline(deadline)
	if err := json.NewEncoder(c.out).Encode(request{operation, value}); err != nil || !c.read.Scan() {
		return "", denied
	}
	var reply response
	if json.Unmarshal(c.read.Bytes(), &reply) != nil || !reply.OK {
		return "", denied
	}
	return reply.Value, nil
}

func (c *Client) Close() {
	if c != nil {
		_ = c.in.Close()
		_ = c.out.Close()
	}
}

func Serve(input io.ReadCloser, output io.WriteCloser, handle func(string, string) (string, error)) {
	defer func() { _ = input.Close() }()
	defer func() { _ = output.Close() }()
	scan := bufio.NewScanner(input)
	scan.Buffer(make([]byte, 4096), maxFrame)
	writer := json.NewEncoder(output)
	for scan.Scan() {
		var msg request
		if json.Unmarshal(scan.Bytes(), &msg) != nil || len(msg.Value) > maxFrame/2 {
			return
		}
		value, err := handle(msg.Operation, msg.Value)
		if writer.Encode(response{value, err == nil}) != nil {
			return
		}
	}
}
