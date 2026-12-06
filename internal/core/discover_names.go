package core

import (
	"strings"
	"unicode/utf8"
)

// DiscoverNames holds the user's verdicts on release-group names that
// Discover found, for one app type ("radarr" or "sonarr").
//
// Ignored names are never suggested again and never added on their
// own. Confirmed names are long names the user has checked and said
// are real release groups, so they are no longer flagged as
// "looks like a message".
//
// Names are stored lowercased; matching is case-insensitive.
type DiscoverNames struct {
	Ignored   []string `json:"ignored,omitempty"`
	Confirmed []string `json:"confirmed,omitempty"`
}

// DiscoverMessageLen is the length above which a release-group name
// looks like a message rather than a group. Real group names are
// short (FraMeSToR, SPARKS); long ones are usually a sentence that
// ended up in the release-group field.
const DiscoverMessageLen = 20

// DiscoverNameMaxLen caps a stored name, and DiscoverNamesMax caps
// each list, so a client cannot grow the config without bound.
const (
	DiscoverNameMaxLen = 200
	DiscoverNamesMax   = 5000
)

// Discover name verdicts accepted by SetStatus.
const (
	DiscoverNameIgnored = "ignored"
	DiscoverNameGroup   = "group"
	DiscoverNameNone    = "none"
)

// LooksLikeMessage reports whether a release-group name is long enough
// to look like a message instead of a group.
func LooksLikeMessage(name string) bool {
	return utf8.RuneCountInString(strings.TrimSpace(name)) > DiscoverMessageLen
}

func normDiscoverName(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

func containsName(list []string, key string) bool {
	for _, n := range list {
		if n == key {
			return true
		}
	}
	return false
}

func removeName(list []string, key string) []string {
	out := list[:0:0]
	for _, n := range list {
		if n != key {
			out = append(out, n)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// IsIgnored reports whether the user said this name is not a group.
func (d DiscoverNames) IsIgnored(name string) bool {
	return containsName(d.Ignored, normDiscoverName(name))
}

// IsConfirmed reports whether the user said this long name is a group.
func (d DiscoverNames) IsConfirmed(name string) bool {
	return containsName(d.Confirmed, normDiscoverName(name))
}

// NeedsCheck reports whether a name looks like a message and the user
// has not yet said what it is. Such names are shown with a flag and
// are never added automatically.
func (d DiscoverNames) NeedsCheck(name string) bool {
	return LooksLikeMessage(name) && !d.IsConfirmed(name) && !d.IsIgnored(name)
}

// SetStatus records the user's verdict for a name. A name is on at
// most one list: "ignored" moves it to Ignored, "group" to Confirmed,
// "none" removes it from both. Returns false for an unknown status.
func (d *DiscoverNames) SetStatus(name, status string) bool {
	key := normDiscoverName(name)
	if key == "" {
		return false
	}
	switch status {
	case DiscoverNameIgnored:
		d.Confirmed = removeName(d.Confirmed, key)
		if !containsName(d.Ignored, key) {
			d.Ignored = append(d.Ignored, key)
		}
	case DiscoverNameGroup:
		d.Ignored = removeName(d.Ignored, key)
		if !containsName(d.Confirmed, key) {
			d.Confirmed = append(d.Confirmed, key)
		}
	case DiscoverNameNone:
		d.Ignored = removeName(d.Ignored, key)
		d.Confirmed = removeName(d.Confirmed, key)
	default:
		return false
	}
	return true
}

// IsEmpty reports whether both lists are empty.
func (d DiscoverNames) IsEmpty() bool {
	return len(d.Ignored) == 0 && len(d.Confirmed) == 0
}

// DiscoverNamesFor returns the verdicts for an app type; the zero
// value when there are none.
func (c Config) DiscoverNamesFor(appType string) DiscoverNames {
	return c.DiscoverNames[strings.ToLower(appType)]
}
