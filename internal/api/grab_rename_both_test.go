package api

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"resolvarr/internal/core"
)

// TestGrabRenameBoth covers the Sonarr "both" target: the torrent name
// is renamed as with "torrent", and a season pack also gets its episode
// files renamed. A single episode keeps its file name.
func TestGrabRenameBoth(t *testing.T) {
	q := newGrQbit(t)
	grab := "Show.S01.1080p.AMZN.WEB-DL.DDP5.1.H.264-GRP"
	strippedFiles := []string{
		"Show.S01.1080p.WEB.h264-GRP/show.s01e01.1080p.web.h264-grp.mkv",
		"Show.S01.1080p.WEB.h264-GRP/show.s01e02.1080p.web.h264-grp.mkv",
		"Show.S01.1080p.WEB.h264-GRP/show.s01e01.1080p.web.h264-grp.nfo",
		"Show.S01.1080p.WEB.h264-GRP/sample.mkv",
	}
	cleanFiles := []string{
		"Show.S01.1080p.AMZN.WEB-DL.DDP5.1.H.264-GRP/Show.S01E01.1080p.AMZN.WEB-DL.DDP5.1.H.264-GRP.mkv",
		"Show.S01.1080p.AMZN.WEB-DL.DDP5.1.H.264-GRP/Show.S01E02.1080p.AMZN.WEB-DL.DDP5.1.H.264-GRP.mkv",
	}
	cases := []struct {
		name, torrent, grab string
		files               []string
		wantResult          string
		wantTorrent         bool
		wantMoves           int
	}{
		{"pack-both-stripped", "Show.S01.1080p.WEB.h264-GRP", grab, strippedFiles, "renamed", true, 2},
		{"pack-torrent-only", "Show.S01.1080p.WEB.h264-GRP", grab, cleanFiles, "renamed", true, 0},
		{"pack-files-only", grab, grab, strippedFiles, "renamed", false, 2},
		{"pack-clean", grab, grab, cleanFiles, "skipped", false, 0},
		{"single-episode", "Show.S01E05.1080p.WEB.h264-GRP", "Show.S01E05.1080p.AMZN.WEB-DL.DDP5.1.H.264-GRP",
			[]string{"show.s01e05.1080p.web.h264-grp.mkv"}, "renamed", true, 0},
	}
	c := &core.GrabRenameCriteria{QbitInstanceID: "q1", RenameTarget: core.GrabRenameTargetBoth, TriggerOnSourceMismatch: true}
	s, byName := grServer(t, q, "sonarr", map[string]*core.GrabRenameCriteria{"both": c})
	rule := byName["both"]
	if rule.GrabRename.RenameTarget != core.GrabRenameTargetBoth {
		t.Fatalf("target not kept on save: %q", rule.GrabRename.RenameTarget)
	}
	for _, tc := range cases {
		hash := "h-" + tc.name
		q.mu.Lock()
		q.names[hash] = tc.torrent
		q.files[hash] = tc.files
		q.mu.Unlock()
		res := grBothFire(s, rule, hash, tc.grab)

		q.mu.Lock()
		renamed, didRename := q.renames[hash]
		moves := q.moves[hash]
		q.mu.Unlock()

		result := "skipped"
		if !res.OK {
			result = "error"
		} else if res.Changed {
			result = "renamed"
		}
		if result != tc.wantResult {
			t.Errorf("%s: result %s, want %s (%s)", tc.name, result, tc.wantResult, res.Summary)
		}
		if didRename != tc.wantTorrent {
			t.Errorf("%s: torrent renamed %v (%q), want %v", tc.name, didRename, renamed, tc.wantTorrent)
		}
		if didRename && renamed != tc.grab {
			t.Errorf("%s: torrent renamed to %q, want %q", tc.name, renamed, tc.grab)
		}
		if len(moves) != tc.wantMoves {
			t.Errorf("%s: %d file moves, want %d: %v", tc.name, len(moves), tc.wantMoves, moves)
		}
		for _, mv := range moves {
			if strings.Contains(mv, ".nfo") || strings.Contains(mv, "sample") {
				t.Errorf("%s: touched a non-episode file: %s", tc.name, mv)
			}
		}
		if strings.Contains(res.Summary, "; ") {
			t.Errorf("%s: summary would split in the rule history: %q", tc.name, res.Summary)
		}
		if tc.wantTorrent && tc.wantMoves > 0 {
			if !strings.HasPrefix(res.Summary, "renamed \"") || !strings.HasSuffix(res.Summary, "and 2 episode file(s) inside the pack)") {
				t.Errorf("%s: summary %q", tc.name, res.Summary)
			}
			if d, ok := res.Detail.(GrabRenameDetail); !ok || d.To != tc.grab {
				t.Errorf("%s: detail should describe the torrent rename: %+v", tc.name, res.Detail)
			}
		}
	}
}

func grBothFire(s *Server, rule *core.WebhookRule, hash, grab string) functionResult {
	body, _ := json.Marshal(map[string]any{
		"eventType":          "Grab",
		"downloadId":         hash,
		"downloadClientType": "qBittorrent",
		"release":            map[string]any{"releaseTitle": grab, "releaseGroup": "GRP"},
		"series":             map[string]any{"id": 1, "title": "Show"},
	})
	env := &connectEventEnvelope{EventType: string(core.WebhookEventGrab)}
	return s.dispatchGrabRename(context.Background(), rule, s.App.Config.Get(), env, body)
}

// TestGrabRenameBothIsSonarrOnly: Radarr has no episode files, so the
// rule is refused on save, and an older rule on disk stops before qBit.
func TestGrabRenameBothIsSonarrOnly(t *testing.T) {
	c := &core.GrabRenameCriteria{QbitInstanceID: "q1", RenameTarget: core.GrabRenameTargetBoth, TriggerOnSourceMismatch: true}
	if err := validateGrabRenameCriteria(c, "radarr"); err == nil {
		t.Fatal("both accepted on a Radarr rule")
	}
	if err := validateGrabRenameCriteria(c, "sonarr"); err != nil {
		t.Fatalf("both refused on a Sonarr rule: %s", err.Message)
	}
	q := newGrQbit(t)
	s, byName := grServer(t, q, "radarr", map[string]*core.GrabRenameCriteria{
		"r": {QbitInstanceID: "q1", TriggerOnSourceMismatch: true},
	})
	rule := byName["r"]
	rule.GrabRename.RenameTarget = core.GrabRenameTargetBoth
	q.names["h"] = "Movie.2020.1080p.WEB.h264-GRP"
	res := grBothFire(s, rule, "h", "Movie.2020.1080p.AMZN.WEB-DL.H.264-GRP")
	if res.OK || len(q.renames) != 0 {
		t.Fatalf("Radarr rule with both ran: %+v", res)
	}
}

// TestCombineGrabRename: when the torrent was renamed, a failed file
// step still shows the torrent rename and the reason, and files qBit
// refused are counted.
func TestCombineGrabRename(t *testing.T) {
	tr := functionResult{Function: core.WebhookFnGrabRename, OK: true, Changed: true, Summary: `renamed "a" → "b" (triggers: source: WEB-DL)`}
	fail := functionResult{Function: core.WebhookFnGrabRename, OK: false, Summary: "no files renamed (2 failed)", Err: errors.New("409 conflict")}
	got := combineGrabRename(tr, fail, 0, 2)
	if got.OK || !got.Changed || got.Err != nil {
		t.Fatalf("failed files after a torrent rename: %+v", got)
	}
	if !strings.Contains(got.Summary, "renamed the torrent") || !strings.Contains(got.Summary, "409 conflict") || strings.Contains(got.Summary, "; ") {
		t.Errorf("summary %q", got.Summary)
	}
	part := functionResult{Function: core.WebhookFnGrabRename, OK: true, Changed: true, Summary: "renamed 3 episode file(s) inside the pack, 2 failed (triggers: source: WEB-DL)"}
	got = combineGrabRename(tr, part, 3, 2)
	if !strings.HasSuffix(got.Summary, ", and 3 episode file(s) inside the pack, 2 episode file(s) failed)") {
		t.Errorf("summary %q", got.Summary)
	}
	if got = combineGrabRename(functionResult{OK: true, Summary: "skipped (x)"}, fail, 0, 2); got.Err == nil {
		t.Errorf("files-only failure lost its error: %+v", got)
	}
}
