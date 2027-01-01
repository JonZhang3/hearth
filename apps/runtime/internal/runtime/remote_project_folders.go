package runtime

import (
	"context"
	"encoding/json"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// HandleFolder serves what the person does with a folder of an SSH host before a Project
// has it.
func (s *RemoteProjectBindings) HandleFolder(ctx context.Context, host string, request c.Request) (any, error) {
	relay, err := s.hosts.Relay(ctx, host)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(request.Params, &fields); err != nil {
		return nil, err
	}
	delete(fields, "connectionProfileId")
	params, err := json.Marshal(fields)
	if err != nil {
		return nil, err
	}
	options := RemoteRPCOptions{}
	if request.Method == "project.folder.clone" {
		// A clone takes as long as it takes. The person can stop it.
		longest := time.Duration(c.RemoteRequestMaxTimeoutMS) * time.Millisecond
		options.Timeout = &longest
	}
	return relay.Request(ctx, request.Method, params, options)
}
