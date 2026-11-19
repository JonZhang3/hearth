//go:build !darwin || !cgo

package platform

import (
	"sync"

	"github.com/egoist/mygo/audio"
	_ "github.com/egoist/mygo/audio/mp3"
)

var notificationAudio struct {
	sync.Mutex
	player *audio.Player
}

// PlayNotificationSound replaces the preceding preview rather than mixing
// alerts. MyGo decodes WAV/MP3 and uses WASAPI, PulseAudio/ALSA or Audio Queue;
// media stays in memory and no external player or JavaScript runtime is needed.
func PlayNotificationSound(data []byte, volume int) error {
	notificationAudio.Lock()
	defer notificationAudio.Unlock()
	if notificationAudio.player != nil {
		notificationAudio.player.Stop()
		notificationAudio.player = nil
	}
	sound, err := audio.DecodeSound(data)
	if err != nil {
		return err
	}
	notificationAudio.player = sound.NewPlayer().SetVolume(float64(min(100, max(0, volume))) / 100)
	notificationAudio.player.Play()
	return nil
}
