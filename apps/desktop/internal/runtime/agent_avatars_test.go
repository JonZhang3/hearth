package runtime

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// The ID of a role's picture can come from a settings file someone else wrote. It
// reads nothing but uploaded pictures, and only a picture can be uploaded.
func TestAvatarsReadOnlyUploadedPictures(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	avatars := NewAgentAvatars(root)
	call := func(method string, input c.AgentAvatar) (*c.AgentAvatar, error) {
		params, _ := json.Marshal(input)
		value, err := avatars.Handle(c.Request{Method: method, Params: params})
		if err != nil {
			return nil, err
		}
		return value.(*c.AgentAvatar), nil
	}
	picture := func(side int) []byte {
		var out bytes.Buffer
		if err := png.Encode(&out, image.NewRGBA(image.Rect(0, 0, side, side))); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	data := picture(c.AgentAvatarSize)
	saved, err := call(c.AgentAvatarSaveMethod, c.AgentAvatar{Data: data})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := call(c.AgentAvatarReadMethod, *saved); err != nil || !bytes.Equal(got.Data, data) {
		t.Fatal("the picture changed", err)
	}
	if err := os.WriteFile(filepath.Join(root, "secret.png"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"", "../secret", "stone", saved.ID + "/../../secret"} {
		if _, err := call(c.AgentAvatarReadMethod, c.AgentAvatar{ID: id}); err == nil {
			t.Fatalf("%q was read", id)
		}
	}
	for _, data := range [][]byte{nil, []byte("text"), picture(8)} {
		if _, err := call(c.AgentAvatarSaveMethod, c.AgentAvatar{Data: data}); err == nil {
			t.Fatal("something other than an avatar was saved")
		}
	}
}
