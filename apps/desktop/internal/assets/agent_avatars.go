package assets

import (
	"embed"
	"sync"

	n "github.com/egoist/mygo/ui"
)

//go:embed agent-avatars/*.png
var agentAvatarSources embed.FS

// AgentAvatars lists the pictures that come with Hearth for the user's roles.
// Settings keep these IDs, so none may be renamed.
var AgentAvatars = []string{"lantern", "drop", "leaf", "moon", "cloud", "pine", "star", "cat", "stone", "crystal", "berry", "wind", "hearthling", "hearthling-smile"}

var agentAvatars sync.Map

// AgentAvatar is the picture of an ID in AgentAvatars, or nil for another one.
func AgentAvatar(id string) *n.Bitmap {
	if cached, ok := agentAvatars.Load(id); ok {
		return cached.(*n.Bitmap)
	}
	data, err := agentAvatarSources.ReadFile("agent-avatars/" + id + ".png")
	if err != nil {
		return nil
	}
	picture, err := n.DecodeBitmap(data)
	if err != nil {
		panic(err)
	}
	cached, _ := agentAvatars.LoadOrStore(id, picture)
	return cached.(*n.Bitmap)
}
