package assets_test

import (
	"testing"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/assets"
	"github.com/egoist/mygo/audio"
	_ "github.com/egoist/mygo/audio/mp3"
)

// The packaged WAV/MP3 files must decode with the codecs actually shipped in
// the native application; relying on a developer's external player would leave
// notification sound choices unusable after installation. No audio output opens.
func TestBundledNotificationSoundsDecodeWithShippedCodecs(t *testing.T) {
	for _, entry := range app.NotificationSounds {
		t.Run(entry.ID, func(t *testing.T) {
			data, err := assets.NotificationSounds.ReadFile("notification-sounds/" + entry.File)
			if err != nil {
				t.Fatal(err)
			}
			sound, err := audio.DecodeSound(data)
			if err != nil {
				t.Fatal("packaged sound cannot be decoded", err)
			}
			if sound.Duration() <= 0 {
				t.Fatal("packaged sound has no playable frames")
			}
		})
	}
}
