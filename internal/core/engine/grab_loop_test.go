package engine

import (
	"testing"
	"time"
)

func day(d int) time.Time { return time.Date(2026, 7, d, 12, 0, 0, 0, time.UTC) }

func grab(d int, title, id string) LoopEvent {
	return LoopEvent{Type: "grabbed", Date: day(d), SourceTitle: title, DownloadID: id}
}

func imp(d int, id string) LoopEvent {
	return LoopEvent{Type: "downloadFolderImported", Date: day(d), DownloadID: id}
}

func TestDetectGrabLoop(t *testing.T) {
	const rel = "Example.Movie.2024.2160p.WEB-DL.DDP5.1.H.265-GRP"
	cases := []struct {
		name      string
		events    []LoopEvent
		id        string
		wantGrabs int
		wantFirst time.Time
		wantLoop  bool
	}{
		{
			name:      "same torrent grabbed four times, never imported",
			events:    []LoopEvent{grab(1, rel, "AAA"), grab(5, rel, "AAA"), grab(9, rel, "AAA"), grab(20, rel, "AAA")},
			id:        "aaa",
			wantGrabs: 4, wantFirst: day(1), wantLoop: true,
		},
		{
			name:      "same release from two indexers (different ids, same name)",
			events:    []LoopEvent{grab(2, rel, "AAA"), grab(6, "example movie 2024 2160p web-dl ddp5 1 h 265-grp", "BBB")},
			id:        "BBB",
			wantGrabs: 2, wantFirst: day(2), wantLoop: true,
		},
		{
			name:      "grabbed once is not a loop",
			events:    []LoopEvent{grab(3, rel, "AAA")},
			id:        "AAA",
			wantGrabs: 1, wantFirst: day(3), wantLoop: false,
		},
		{
			name:      "stuck download itself imported",
			events:    []LoopEvent{grab(1, rel, "AAA"), grab(4, rel, "AAA"), imp(4, "AAA")},
			id:        "AAA",
			wantGrabs: 0, wantLoop: false,
		},
		{
			name:      "earlier grab of the same name that imported is not counted",
			events:    []LoopEvent{grab(1, rel, "OLD"), imp(1, "OLD"), grab(8, rel, "AAA")},
			id:        "AAA",
			wantGrabs: 1, wantFirst: day(8), wantLoop: false,
		},
		{
			name:      "other releases of the same movie are not counted",
			events:    []LoopEvent{grab(1, "Example.Movie.2024.1080p.BluRay-OTHER", "X1"), grab(2, "Example.Movie.2024.1080p.WEB-OTHER", "X2"), grab(9, rel, "AAA")},
			id:        "AAA",
			wantGrabs: 1, wantFirst: day(9), wantLoop: false,
		},
		{
			name:      "newest stuck grab has no title: name taken from an older one",
			events:    []LoopEvent{grab(1, rel, "AAA"), grab(4, "", "AAA"), grab(6, rel, "BBB")},
			id:        "AAA",
			wantGrabs: 3, wantFirst: day(1), wantLoop: true,
		},
		{
			name:      "grab without a date does not become the first grab",
			events:    []LoopEvent{{Type: "grabbed", SourceTitle: rel, DownloadID: "AAA"}, grab(5, rel, "AAA")},
			id:        "AAA",
			wantGrabs: 2, wantFirst: day(5), wantLoop: true,
		},
		{
			name:     "no download id",
			events:   []LoopEvent{grab(1, rel, ""), grab(2, rel, "")},
			id:       "",
			wantLoop: false,
		},
		{
			name:      "pruned history: stuck grab missing, nothing to compare by name",
			events:    []LoopEvent{grab(1, rel, "ZZZ")},
			id:        "AAA",
			wantGrabs: 0, wantLoop: false,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := DetectGrabLoop(c.events, c.id)
			if got.Grabs != c.wantGrabs {
				t.Errorf("Grabs = %d, want %d", got.Grabs, c.wantGrabs)
			}
			if c.wantGrabs > 0 && !got.FirstGrab.Equal(c.wantFirst) {
				t.Errorf("FirstGrab = %v, want %v", got.FirstGrab, c.wantFirst)
			}
			if got.IsLoop() != c.wantLoop {
				t.Errorf("IsLoop = %v, want %v", got.IsLoop(), c.wantLoop)
			}
		})
	}
}

func TestNormaliseReleaseName(t *testing.T) {
	for in, want := range map[string]string{
		"Movie.2024.1080p-GRP":  "movie 2024 1080p grp",
		" Movie  2024 [1080p] ": "movie 2024 1080p",
		"":                      "",
	} {
		if got := normaliseReleaseName(in); got != want {
			t.Errorf("normaliseReleaseName(%q) = %q, want %q", in, got, want)
		}
	}
}
