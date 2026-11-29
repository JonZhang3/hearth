package assets

import "embed"

// NotificationSounds embeds the original product sounds without network fetches.
//
//go:embed notification-sounds/*
var NotificationSounds embed.FS
