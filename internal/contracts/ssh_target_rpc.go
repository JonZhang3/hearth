package contracts

import "encoding/json"

type SSHTargetParams struct {
	ID      string
	Target  SSHTargetFields
	Patch   SSHTargetUpdate
	Query   string
	Aliases []string
}

func ParseSSHTargetParams(method string, data []byte) (SSHTargetParams, error) {
	o := readSchemaObject(data)
	value := SSHTargetParams{}
	switch method {
	case "sshTarget.list":
	case "sshTarget.add":
		target, err := ParseSSHTargetCreate(o.fields["target"])
		o.accept("target", err)
		value.Target = target
	case "sshTarget.update":
		value.ID = o.text("id", 1, -1)
		patch, err := ParseSSHTargetUpdate(o.fields["patch"])
		o.accept("patch", err)
		value.Patch = patch
	case "sshTarget.remove", "sshTarget.resolve":
		value.ID = o.text("id", 1, -1)
	case "sshTarget.listConfigHosts":
		if query := o.optionalText("query", 0, 256); query != nil {
			value.Query = *query
		}
	case "sshTarget.importConfig":
		if _, exists := o.fields["aliases"]; exists {
			value.Aliases = []string{}
			for index, raw := range o.array("aliases", 0, 100) {
				child := readSchemaObject([]byte(`{"value":` + string(raw) + `}`))
				value.Aliases = append(value.Aliases, child.text("value", 1, -1))
				o.acceptIndex("aliases", index, child.err)
			}
		}
	default:
		o.fail("method", "unsupported SSH target method")
	}
	return value, o.err
}
func ParseSSHTargetList(data []byte) ([]SSHTarget, error) {
	o := &schemaObject{fields: map[string]json.RawMessage{"targets": data}}
	result := []SSHTarget{}
	for i, raw := range o.array("targets", 0, -1) {
		target, err := ParseSSHTarget(raw)
		o.acceptIndex("targets", i, err)
		if err == nil {
			result = append(result, *target)
		}
	}
	if o.err != nil {
		return nil, o.err
	}
	return result, nil
}

type SSHTargetRemoveResult struct {
	Removed bool `json:"removed"`
}

func ParseSSHTargetRemoveResult(data []byte) (SSHTargetRemoveResult, error) {
	o := readSchemaObject(data)
	result := SSHTargetRemoveResult{Removed: o.boolean("removed")}
	return result, o.err
}

type SSHTargetImportResult struct {
	Targets []SSHTarget `json:"targets"`
}

func ParseSSHTargetImportResult(data []byte) (SSHTargetImportResult, error) {
	o := readSchemaObject(data)
	targets, err := ParseSSHTargetList(o.fields["targets"])
	o.accept("targets", err)
	return SSHTargetImportResult{Targets: targets}, o.err
}
