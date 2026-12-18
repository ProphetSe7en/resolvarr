package engine

// grab_loop.go: Loop Guard detection for Stuck downloads. A download
// "loops" when the Arr grabs the same release again and again but never
// imports it (for example a torrent whose name carries the wrong year:
// Radarr sees a higher score, grabs it, can't import it, grabs it again).
// Pure function over the item's history; the queue and history reads
// live in the API layer.

import (
	"sort"
	"strings"
	"time"
	"unicode"
)

// GrabLoopMinGrabs is how many grabs without an import make a loop.
const GrabLoopMinGrabs = 2

// LoopEvent is one history event of the movie, or of the one episode,
// a stuck download belongs to. Type is the Arr's eventType string.
type LoopEvent struct {
	Type        string
	Date        time.Time
	SourceTitle string
	DownloadID  string
	Indexer     string
}

// GrabLoop is what DetectGrabLoop found. Grabs counts the grabs of the
// stuck release that never imported; FirstGrab is the oldest of them.
type GrabLoop struct {
	Grabs     int
	FirstGrab time.Time
}

// IsLoop reports whether the release was grabbed often enough without
// importing to count as a loop.
func (g GrabLoop) IsLoop() bool { return g.Grabs >= GrabLoopMinGrabs }

// DetectGrabLoop counts how often the stuck release was grabbed without
// any of those grabs importing. A grab is the same release when it has
// the stuck download's id, or the same release name as the stuck grab
// (a re-grab from another indexer gets a new id but the same name).
// Grabs whose download later imported are not counted, and if the stuck
// download itself imported there is no loop.
func DetectGrabLoop(events []LoopEvent, downloadID string) GrabLoop {
	id := strings.ToLower(strings.TrimSpace(downloadID))
	if id == "" {
		return GrabLoop{}
	}
	imported := map[string]bool{}
	for _, e := range events {
		if IsImportEvent(e.Type) {
			if d := strings.ToLower(strings.TrimSpace(e.DownloadID)); d != "" {
				imported[d] = true
			}
		}
	}
	if imported[id] {
		return GrabLoop{}
	}

	// The release name of the stuck download, from its newest grab.
	name := ""
	var newest time.Time
	for _, e := range events {
		if e.Type != "grabbed" || strings.ToLower(strings.TrimSpace(e.DownloadID)) != id || normaliseReleaseName(e.SourceTitle) == "" {
			continue
		}
		if name == "" || e.Date.After(newest) {
			name, newest = normaliseReleaseName(e.SourceTitle), e.Date
		}
	}

	var out GrabLoop
	for _, e := range events {
		if e.Type != "grabbed" {
			continue
		}
		d := strings.ToLower(strings.TrimSpace(e.DownloadID))
		same := d == id || (name != "" && normaliseReleaseName(e.SourceTitle) == name)
		if !same || (d != "" && imported[d]) {
			continue
		}
		out.Grabs++
		if out.FirstGrab.IsZero() || (!e.Date.IsZero() && e.Date.Before(out.FirstGrab)) {
			out.FirstGrab = e.Date
		}
	}
	return out
}

// EarlierGrabs returns the ids of the downloads the Arr already got from
// the same release, the newest first. It is the same release when the name
// matches and it comes from the same indexer: another indexer has another
// torrent under that name. Imported or not does not matter, since the
// download client refuses a torrent it still has either way.
func EarlierGrabs(events []LoopEvent, title, indexer string) []string {
	name := normaliseReleaseName(title)
	if name == "" {
		return nil
	}
	var grabs []LoopEvent
	for _, e := range events {
		if e.Type != "grabbed" || strings.TrimSpace(e.DownloadID) == "" || normaliseReleaseName(e.SourceTitle) != name {
			continue
		}
		if e.Indexer != "" && indexer != "" && !strings.EqualFold(e.Indexer, indexer) {
			continue
		}
		grabs = append(grabs, e)
	}
	sort.SliceStable(grabs, func(i, j int) bool { return grabs[i].Date.After(grabs[j].Date) })
	var out []string
	seen := map[string]bool{}
	for _, e := range grabs {
		if id := strings.ToLower(strings.TrimSpace(e.DownloadID)); !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// IsImportEvent reports whether a history eventType is an import.
func IsImportEvent(t string) bool {
	switch t {
	case "downloadFolderImported", "movieFileImported", "episodeFileImported":
		return true
	}
	return false
}

// normaliseReleaseName lowercases a release name and turns every run of
// separators into one space, so "Movie.2024.1080p" and "Movie 2024 1080p"
// compare equal.
func normaliseReleaseName(s string) string {
	var b strings.Builder
	space := false
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			space = false
			b.WriteRune(r)
		} else {
			space = true
		}
	}
	return b.String()
}
