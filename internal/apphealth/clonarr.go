package apphealth

import (
	"context"
	"fmt"
	"strings"
)

// clonarrRule is a sync rule in clonarr: one profile in one Radarr or Sonarr.
type clonarrRule struct {
	InstanceID     string `json:"instanceId"`
	InstanceName   string `json:"instanceName"`
	TrashProfileID string `json:"trashProfileId"`
	ProfileName    string `json:"profileName"`
	ArrProfileID   int    `json:"arrProfileId"`
	ArrProfileName string `json:"arrProfileName"`
	LastSyncError  string `json:"lastSyncError"`
	Orphaned       bool   `json:"orphaned"`
}

func (r clonarrRule) id() string { return fmt.Sprintf("%s:%d", r.InstanceID, r.ArrProfileID) }

// profile names the profile for the start of a sentence.
func (r clonarrRule) profile() string {
	switch {
	case r.ArrProfileName != "":
		return "Profile " + r.ArrProfileName
	case r.ProfileName != "" && r.ProfileName != r.TrashProfileID:
		return "Profile " + r.ProfileName
	}
	return "A profile" // Clonarr only knows its id
}

func readClonarr(ctx context.Context, c *client) ([]Issue, error) {
	return readParts(KindClonarr, []part{
		{"Sync rules", "sync:", func() ([]Issue, error) { return clonarrRules(ctx, c) }},
		{"TRaSH Guides", "guides", func() ([]Issue, error) { return clonarrGuides(ctx, c) }},
	})
}

func clonarrRules(ctx context.Context, c *client) ([]Issue, error) {
	var sum struct {
		Rules struct {
			List []clonarrRule `json:"list"`
		} `json:"rules"`
	}
	if err := c.json(ctx, "/api/widget/summary", &sum); err != nil {
		return nil, err
	}
	if sum.Rules.List == nil {
		return nil, errOddAnswer()
	}
	var out []Issue
	var off map[string]bool
	keys := uniqueKeys{}
	down := map[string]*clonarrDown{}
	for _, r := range sum.Rules.List {
		if !r.Orphaned && r.LastSyncError == "" {
			continue
		}
		arr := r.InstanceName
		if arr == "" {
			arr = "Radarr or Sonarr"
		}
		if r.Orphaned {
			out = append(out, Issue{
				Key:      keys.key("gone:" + r.id()),
				Severity: SevWarning,
				Title:    r.profile() + " is gone from " + arr,
				Help:     "It was deleted in " + arr + ", so Clonarr no longer syncs it. Restore the profile in Clonarr, or remove its rule there.",
			})
			continue
		}
		// Clonarr gives every profile the same error then.
		if d := down[r.InstanceID]; d != nil && clonarrNotReached(r.LastSyncError) {
			d.profiles++
			continue
		} else if clonarrNotReached(r.LastSyncError) {
			down[r.InstanceID] = &clonarrDown{profiles: 1, at: len(out)}
			out = append(out, Issue{
				Key:      "sync:" + r.InstanceID + ":unreachable",
				Severity: SevError,
				Title:    "Clonarr could not reach " + arr + " at the last sync",
				Message:  r.LastSyncError,
			})
			continue
		}
		if off == nil {
			off = clonarrOff(ctx, c)
		}
		help := "Clonarr tries again at the next sync. If it goes on, check the message and the profile in Clonarr, and that Clonarr can reach " + arr + "."
		if off[r.id()] {
			// Clonarr does not tell which of the two it is.
			help = "The rule is off in Clonarr, so the profile is not synced. Clonarr turns a rule off itself when " + arr + " does not accept the profile. " +
				"Solve what the message says and turn the rule on again. If you turned it off yourself, you can ignore this."
		}
		out = append(out, Issue{
			Key:      keys.key("sync:" + r.id()),
			Severity: SevError,
			Title:    r.profile() + " could not be synced to " + arr,
			Message:  r.LastSyncError,
			Help:     help,
		})
	}
	for _, d := range down {
		n := "One profile was"
		if d.profiles > 1 {
			n = fmt.Sprintf("%d profiles were", d.profiles)
		}
		out[d.at].Help = n + " not synced. Check that it runs, and its address and API key in Clonarr. This stays here until the next sync that works."
	}
	return out, nil
}

// clonarrDown counts the profiles that were not synced to an app that did
// not answer. at is its place in the list.
type clonarrDown struct{ profiles, at int }

func clonarrNotReached(msg string) bool {
	return strings.Contains(msg, "is not reachable") || strings.Contains(msg, "became unreachable")
}

// clonarrOff returns the rules that are turned off. The summary does not
// tell. This list is made for Clonarr's own pages and can change, so it is
// only used for the advice, and it is fine without it.
func clonarrOff(ctx context.Context, c *client) map[string]bool {
	var rules []struct {
		clonarrRule
		Enabled *bool `json:"enabled"`
	}
	off := map[string]bool{}
	if c.json(ctx, "/api/auto-sync/rules", &rules) != nil {
		return off
	}
	for _, r := range rules {
		if r.Enabled != nil && !*r.Enabled {
			off[r.id()] = true
		}
	}
	return off
}

func clonarrGuides(ctx context.Context, c *client) ([]Issue, error) {
	var st struct {
		PullError string `json:"pullError"`
	}
	if err := c.json(ctx, "/api/trash/status", &st); err != nil {
		return nil, err
	}
	if st.PullError == "" {
		return nil, nil
	}
	return []Issue{{
		Key:      "guides",
		Severity: SevWarning,
		Title:    "Clonarr could not get the TRaSH Guides",
		Message:  st.PullError,
		Help:     "Clonarr goes on with the guides it already has, so your profiles can be out of date. Check that it can reach github.com, then use Pull in Clonarr.",
	}}, nil
}
