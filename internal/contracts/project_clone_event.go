package contracts

import "encoding/json"

type ProjectCloneProgressEvent struct {
	Type        string         `json:"type"`
	Host        *ExecutionHost `json:"host,omitempty"`
	OperationID string         `json:"operationId"`
	Phase       string         `json:"phase"`
	Percent     int            `json:"percent"`
}

func ParseProjectCloneProgressEvent(raw []byte) (*ProjectCloneProgressEvent, error) {
	o := readSchemaObject(raw)
	value := &ProjectCloneProgressEvent{Type: o.oneOf("type", "project.clone.progress"), OperationID: o.uuid("operationId"), Phase: o.oneOf("phase", "preparing", "enumerating-objects", "counting-objects", "compressing-objects", "receiving-objects", "resolving-deltas", "updating-files", "checking-out-files", "cloning", "finalizing"), Percent: int(o.number("percent", 0, 100, true))}
	if host, exists := o.fields["host"]; exists {
		parsed, err := parseExecutionHost(host)
		o.accept("host", err)
		value.Host = &parsed
	}
	return value, o.err
}
func (e *ProjectCloneProgressEvent) marshal() ([]byte, error) {
	type plain ProjectCloneProgressEvent
	return json.Marshal((*plain)(e))
}
