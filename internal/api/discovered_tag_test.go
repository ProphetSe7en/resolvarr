package api

import "testing"

func TestDiscoveredGroupTag(t *testing.T) {
	for in, want := range map[string]string{
		"FLUX": "flux", "D-Z0N3": "d-z0n3", "W4.NK_3R": "w4-nk-3r", "[Group]": "group", "Группа": "",
	} {
		if got := discoveredGroupTag(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}
