// Package mcphost carries what the Runtime asks of the desktop: operations of
// the secret vault and the built-in browser. Each has a connection of its own.
package mcphost

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"time"
)

const maxFrame = 768 << 10

type request struct{ Operation, Value string }
type response struct {
	Value string
	OK    bool
}

// Client calls the vault operations of the desktop at the other end.
type Client struct {
	mu   sync.Mutex
	conn net.Conn
	read *bufio.Scanner
}

func NewClient(conn net.Conn) *Client {
	scan := bufio.NewScanner(conn)
	scan.Buffer(make([]byte, 4096), maxFrame)
	return &Client{conn: conn, read: scan}
}

// Call asks for one operation. A failed exchange closes the connection, as a
// late answer would otherwise be taken for the next call's.
func (c *Client) Call(operation, value string) (string, error) {
	denied := errors.New("MCP_SECURE_STORAGE_UNAVAILABLE")
	if c == nil || len(value) > maxFrame/2 {
		return "", denied
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = c.conn.SetDeadline(time.Now().Add(12 * time.Second))
	if err := json.NewEncoder(c.conn).Encode(request{operation, value}); err != nil || !c.read.Scan() {
		_ = c.conn.Close()
		return "", denied
	}
	var reply response
	if json.Unmarshal(c.read.Bytes(), &reply) != nil || !reply.OK {
		return "", denied
	}
	return reply.Value, nil
}

func (c *Client) Close() { _ = c.conn.Close() }

// Serve answers the calls that arrive on conn until it closes.
func Serve(conn net.Conn, handle func(string, string) (string, error)) {
	defer func() { _ = conn.Close() }()
	scan := bufio.NewScanner(conn)
	scan.Buffer(make([]byte, 4096), maxFrame)
	writer := json.NewEncoder(conn)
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
