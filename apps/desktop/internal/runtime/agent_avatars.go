package runtime

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"os"
	"path/filepath"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// agentAvatarBytes is more than a PNG of the picture's size can need.
const agentAvatarBytes = 1 << 20

// AgentAvatars keeps the pictures that the user uploaded for roles. A picture
// stays after its role took another one or was removed, because the Chats that
// worked as the role still show it.
type AgentAvatars struct{ directory string }

// NewAgentAvatars keeps the pictures under the data directory.
func NewAgentAvatars(data string) AgentAvatars {
	return AgentAvatars{filepath.Join(data, "agent-avatars")}
}

// Handle saves a picture and answers with its ID, or reads the picture of an ID.
func (a AgentAvatars) Handle(request c.Request) (any, error) {
	var input c.AgentAvatar
	if err := json.Unmarshal(request.Params, &input); err != nil {
		return nil, err
	}
	switch request.Method {
	case c.AgentAvatarSaveMethod:
		return a.save(input.Data)
	case c.AgentAvatarReadMethod:
		return a.read(input.ID)
	}
	return nil, errors.New("Unknown avatar request")
}

func (a AgentAvatars) save(data []byte) (*c.AgentAvatar, error) {
	if len(data) > agentAvatarBytes {
		return nil, errors.New("The avatar is too large")
	}
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if config.Width != c.AgentAvatarSize || config.Height != c.AgentAvatarSize {
		return nil, errors.New("The avatar has the wrong size")
	}
	id := fmt.Sprintf("upload-%x", sha256.Sum256(data))
	return &c.AgentAvatar{ID: id}, writeFileAtomically(a.path(id), data)
}

func (a AgentAvatars) read(id string) (*c.AgentAvatar, error) {
	// The ID can come from the settings file, so it must not lead elsewhere.
	if !c.UploadedAgentAvatar(id) {
		return nil, errors.New("Unknown avatar")
	}
	data, err := os.ReadFile(a.path(id))
	if err != nil {
		return nil, err
	}
	return &c.AgentAvatar{ID: id, Data: data}, nil
}

func (a AgentAvatars) path(id string) string { return filepath.Join(a.directory, id+".png") }
