package contracts

import "encoding/json"

// ParseSSHConnectionID preserves the non-empty profile identity contract.
func ParseSSHConnectionID(data []byte) (string, error) {
	o := readSchemaObject(data)
	id := o.text("id", 1, -1)
	return id, o.err
}
func ParseSSHConnectionState(data []byte) (*SSHConnectionState, error) { return parseSSHState(data) }
func ParseSSHConnectionStates(data []byte) ([]SSHConnectionState, error) {
	o := &schemaObject{fields: map[string]json.RawMessage{"states": data}}
	result := []SSHConnectionState{}
	for index, raw := range o.array("states", 0, -1) {
		state, err := parseSSHState(raw)
		o.acceptIndex("states", index, err)
		if err == nil {
			result = append(result, *state)
		}
	}
	if o.err != nil {
		return nil, o.err
	}
	return result, nil
}
