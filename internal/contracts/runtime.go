// Package contracts defines the transport-independent desktop/runtime boundary.
package contracts

import "encoding/json"

type Request struct {
	Kind         string          `json:"kind"`
	ID           string          `json:"id"`
	Method       string          `json:"method"`
	Params       json.RawMessage `json:"params"`
	Host         json.RawMessage `json:"host,omitempty"`
	PluginPolicy json.RawMessage `json:"pluginPolicy,omitempty"`
}

type RuntimeError struct {
	Code      string         `json:"code"`
	Message   string         `json:"message"`
	Retryable bool           `json:"retryable"`
	CauseCode string         `json:"causeCode,omitempty"`
	Provider  *string        `json:"provider,omitempty"`
	Details   map[string]any `json:"details,omitempty"`
}

func (e *RuntimeError) Error() string { return e.Code + ": " + e.Message }

type Response struct {
	Kind   string          `json:"kind"`
	ID     string          `json:"id"`
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *RuntimeError   `json:"error,omitempty"`
}

// MaxRPCFrameBytes admits the source 50 MiB file limit after worst-case JSON escaping.
const MaxRPCFrameBytes = 320 * 1024 * 1024

// RuntimeExitInUse ends a Runtime whose data directory another one owns.
const RuntimeExitInUse = 69

// Runtime startup exit statuses identify storage failures before RPC is available.
const (
	RuntimeExitStorageVersion     = 70
	RuntimeExitStorageCorrupt     = 71
	RuntimeExitStorageUnavailable = 72
)

// RuntimeActivity is what quitting the Runtime would stop.
type RuntimeActivity struct {
	Chats int `json:"chats"`
	// Computers are the other computers that work with this Runtime.
	Computers int `json:"computers"`
	// Desktop tells that the desktop of this computer is open.
	Desktop bool `json:"desktop"`
}

// RuntimeBackground tells a Runtime whether to go on without a desktop.
type RuntimeBackground struct {
	KeepRunning bool `json:"keepRunning"`
}

// RuntimeStorageStartupError translates storage startup status for desktop callers.
func RuntimeStorageStartupError(status int) *RuntimeError {
	switch status {
	case RuntimeExitStorageVersion:
		return &RuntimeError{Code: "STORAGE_VERSION", Message: "The database version is unsupported. Choose a new Hearth data directory or reopen it with the matching app version."}
	case RuntimeExitStorageCorrupt:
		return &RuntimeError{Code: "STORAGE_CORRUPT", Message: "The database is damaged. Its files were preserved."}
	case RuntimeExitStorageUnavailable:
		return &RuntimeError{Code: "STORAGE_UNAVAILABLE", Retryable: true, Message: "The application data directory or database could not be opened. Check its permissions and available disk space."}
	default:
		return nil
	}
}
