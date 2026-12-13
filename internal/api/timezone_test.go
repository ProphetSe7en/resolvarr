package api

import "testing"

// The UI shows times in the zone the schedules run in, so a TZ that is
// not a known zone must come out as UTC.
func TestDetectTimezone(t *testing.T) {
	for tz, want := range map[string]string{
		"Europe/Paris":     "Europe/Paris",
		" Europe/Paris ":   "Europe/Paris",
		":Europe/Paris":    "Europe/Paris",
		"America/New_York": "America/New_York",
		"UTC":              "UTC",
		"Europe/Pariss":    "UTC",
		"Local":            "UTC",
		"CET-1CEST":        "UTC",
	} {
		t.Setenv("TZ", tz)
		if got := detectTimezone(); got != want {
			t.Errorf("TZ=%q: got %q, want %q", tz, got, want)
		}
	}
}
