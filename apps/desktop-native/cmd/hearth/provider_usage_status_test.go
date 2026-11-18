package main

import (
	"strings"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/i18n"
)

func TestProviderUsageCountdownKeepsSummaryCompact(t *testing.T) {
	now := time.Date(2026, time.November, 18, 18, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		until time.Duration
		want  string
	}{
		{-time.Second, ""},
		{0, ""},
		{30 * time.Second, "1m"},
		{4*time.Hour + 54*time.Minute, "4h 54m"},
		{(5*24 + 13) * time.Hour, "5d 13h"},
	} {
		reset := now.Add(tc.until)
		if got := providerUsageCountdown(&reset, now); got != tc.want {
			t.Errorf("reset in %v: got %q, want %q", tc.until, got, tc.want)
		}
	}
}

func TestProviderUsageResetTimeUsesLocalCalendar(t *testing.T) {
	zone := time.FixedZone("UTC+08", 8*60*60)
	now := time.Date(2026, time.November, 18, 18, 0, 0, 0, zone)
	tr := i18n.Translator{Locale: "zh-CN"}
	today := now.Add(110 * time.Minute).UTC()
	if got := providerUsageResetAt(tr, &today, now); got != "19:50 重置" {
		t.Fatalf("same-day reset: %q", got)
	}
	friday := now.Add(52 * time.Hour).UTC()
	weekly := providerUsageResetAt(tr, &friday, now)
	if !strings.Contains(weekly, "周五") || !strings.Contains(weekly, "22:00") {
		t.Fatalf("weekly reset missing local day or time: %q", weekly)
	}
	if got := providerUsageResetAt(tr, nil, now); got != "" {
		t.Fatalf("missing reset time should not render: %q", got)
	}
}
