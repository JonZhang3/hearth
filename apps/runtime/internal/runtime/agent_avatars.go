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
	"slices"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// agentAvatarBytes is more than a PNG of the picture's size can need.
const agentAvatarBytes = 1 << 20

// AgentAvatars keeps the pictures that the user uploaded for roles, and which
// picture each role has or had last. A role's own folder holds its picture too,
// but goes with the role, while the Chats that worked as it still show it.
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
	case c.AgentAvatarListMethod:
		return a.owners()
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
	if _, err := os.Stat(a.path(id)); err == nil {
		return &c.AgentAvatar{ID: id}, nil
	}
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

// owners lists every role there was with its last picture.
func (a AgentAvatars) owners() ([]c.AgentAvatarOwner, error) {
	owners := []c.AgentAvatarOwner{}
	raw, err := os.ReadFile(a.ownersPath())
	if errors.Is(err, os.ErrNotExist) {
		return owners, nil
	}
	if err == nil {
		err = json.Unmarshal(raw, &owners)
	}
	return owners, err
}

// own records the pictures that the roles have now. names are those of roles that
// just got their ID, by which earlier Chats know them.
func (a AgentAvatars) own(roles []c.AgentModel, names []string) error {
	owners, err := a.owners()
	if err != nil {
		return err
	}
	previous := slices.Clone(owners)
	for _, role := range roles {
		if role.ID == "" {
			continue
		}
		i := slices.IndexFunc(owners, func(owner c.AgentAvatarOwner) bool { return owner.ID == role.ID })
		if i < 0 {
			i, owners = len(owners), append(owners, c.AgentAvatarOwner{ID: role.ID})
		}
		owners[i].Avatar = role.Avatar
		for _, name := range names {
			if strings.EqualFold(role.Name, name) && !slices.ContainsFunc(owners, func(owner c.AgentAvatarOwner) bool { return strings.EqualFold(owner.Name, name) }) {
				owners[i].Name = name
			}
		}
	}
	if slices.Equal(previous, owners) {
		return nil
	}
	raw, err := json.MarshalIndent(owners, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomically(a.ownersPath(), raw)
}

func (a AgentAvatars) ownersPath() string { return filepath.Join(a.directory, "owners.json") }

func (a AgentAvatars) path(id string) string { return filepath.Join(a.directory, id+".png") }
