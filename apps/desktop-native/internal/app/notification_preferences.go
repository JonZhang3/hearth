package app

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"
)

// NotificationPreferences is application policy, never proof of OS permission.
type NotificationPreferences struct {
	Timing            string `json:"timing"`
	PermissionEnabled bool   `json:"permissionEnabled"`
	QuestionEnabled   bool   `json:"questionEnabled"`
	Sound             string `json:"sound"`
	SoundVolume       int    `json:"soundVolume"`
}

// NotificationSound retains the source catalog's stable identifier and title.
type NotificationSound struct{ ID, Title, File string }

var NotificationSounds = []NotificationSound{
	{"correct-answer", "Correct answer tone", "correct-answer.wav"},
	{"long-pop", "Long pop", "long-pop.wav"},
	{"bell", "Bell notification", "bell.wav"},
	{"message-pop", "Message pop alert", "message-pop.mp3"},
	{"happy-bells", "Happy bells notification", "happy-bells.wav"},
	{"sci-fi-confirmation", "Sci Fi confirmation", "sci-fi-confirmation.wav"},
	{"positive", "Positive notification", "positive.wav"},
	{"confirmation", "Confirmation tone", "confirmation.wav"},
	{"magic-ring", "Magic notification ring", "magic-ring.wav"},
	{"clear-announce", "Clear announce tones", "clear-announce.wav"},
	{"interface-hint", "Interface hint notification", "interface-hint.wav"},
	{"digital-quick", "Digital quick tone", "digital-quick.wav"},
}

func DefaultNotificationPreferences() NotificationPreferences {
	return NotificationPreferences{Timing: "when-unfocused", PermissionEnabled: true, QuestionEnabled: true, Sound: "system", SoundVolume: 100}
}

func (p *NotificationPreferences) Normalize() {
	if !slices.Contains([]string{"never", "when-unfocused", "always"}, p.Timing) {
		p.Timing = "when-unfocused"
	}
	if p.Sound != "system" && !slices.ContainsFunc(NotificationSounds, func(sound NotificationSound) bool { return sound.ID == p.Sound }) {
		p.Sound = "system"
	}
	p.SoundVolume = min(100, max(0, p.SoundVolume))
}

// Allows evaluates current policy at dispatch time, including a delayed event.
func (p NotificationPreferences) Allows(activity string, focused bool) bool {
	if p.Timing == "never" || p.Timing == "when-unfocused" && focused {
		return false
	}
	switch activity {
	case "done":
		return true
	case "waiting-permission":
		return p.PermissionEnabled
	case "waiting-input":
		return p.QuestionEnabled
	default:
		return false
	}
}

// Restore the source's numeric/string volume representation before rounding.
// A legacy fractional value must not reset a quiet alert to full volume.
func readNotificationSoundVolume(raw json.RawMessage) int {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return 100
	}
	var number float64
	switch value := value.(type) {
	case float64:
		number = value
	case string:
		if value == "" {
			return 100
		}
		text := strings.Trim(strings.TrimSpace(value), "\ufeff")
		if text == "" {
			return 0
		}
		var err error
		if strings.HasPrefix(strings.ToLower(text), "0x") || strings.HasPrefix(strings.ToLower(text), "0b") || strings.HasPrefix(strings.ToLower(text), "0o") {
			var integer uint64
			integer, err = strconv.ParseUint(text, 0, 64)
			number = float64(integer)
		} else {
			number, err = strconv.ParseFloat(text, 64)
		}
		if err != nil {
			return 100
		}
	default:
		return 100
	}
	if math.IsNaN(number) || math.IsInf(number, 0) {
		return 100
	}
	return int(min(100, max(0, math.Round(number))))
}
