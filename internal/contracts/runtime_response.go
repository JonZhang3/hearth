package contracts

import (
	"bytes"
	"encoding/json"
)

// ParseRuntimeResponse validates before a response can settle an owned request.
func ParseRuntimeResponse(data []byte) (*Response, error) {
	o := readSchemaObject(data)
	value := &Response{Kind: o.oneOf("kind", "response"), ID: o.text("id", 1, -1), OK: o.boolean("ok")}
	if value.OK {
		value.Result = append(json.RawMessage(nil), o.fields["result"]...)
	} else {
		child := o.child("error")
		detail := &RuntimeError{Code: child.text("code", 1, -1), Message: child.text("message", 1, -1), Retryable: child.boolean("retryable"), Provider: child.optionalText("provider", 0, -1)}
		if raw, exists := child.fields["details"]; exists {
			if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, &detail.Details) != nil {
				child.fail("details", "expected object")
			}
		}
		o.accept("error", child.err)
		value.Error = detail
	}
	return value, o.err
}
