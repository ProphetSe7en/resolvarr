package api

import (
	"context"
	"encoding/json"
	"testing"

	"resolvarr/internal/arr"
	"resolvarr/internal/core"
	"resolvarr/internal/core/engine"
)

// An import event and a Library scan of the same file give the tag
// decision the same input, so they decide alike with the Video filter
// on and off.
func TestVideoFilterSameOnImportAndScan(t *testing.T) {
	on := engine.DefaultFilterConfig()
	on.Video, on.VideoDV, on.VideoHDR10Plus, on.VideoHDR10, on.VideoPQ, on.VideoHLG = true, true, true, true, true, true
	for _, c := range []struct {
		file string
		want bool
	}{
		{`{"relativePath":"Film.2020.MA.WEBDL-2160p.TrueHD.Atmos.7.1.DV.HDR10.h265-GRP.mkv","sceneName":"Film.2020.2160p.MA.WEB-DL.TrueHD.Atmos.7.1.DV.HDR10.H.265-GRP","releaseGroup":"GRP","mediaInfo":{"videoDynamicRangeType":"DV HDR10"}}`, true},
		{`{"relativePath":"Film.2020.MA.WEBDL-2160p.TrueHD.Atmos.7.1.h265-GRP.mkv","releaseGroup":"GRP","mediaInfo":{"videoDynamicRangeType":""}}`, false},
		{`{"relativePath":"Film.2020.MA.WEBDL-2160p.TrueHD.Atmos.7.1.h265-GRP.mkv","releaseGroup":"GRP"}`, false},
	} {
		var f arr.MovieFile
		if err := json.Unmarshal([]byte(c.file), &f); err != nil {
			t.Fatal(err)
		}
		fromScan := movieFileOf(arr.Item{MovieFile: &f})
		var p downloadEventPayload
		body := `{"movie":{"id":1,"title":"Film","tmdbId":1},"movieFile":` + c.file + `}`
		if err := json.Unmarshal([]byte(body), &p); err != nil {
			t.Fatal(err)
		}
		fromEvent := eventMovieFile(extractDownload("radarr", p))
		if fromScan != fromEvent {
			t.Errorf("scan %+v, event %+v", fromScan, fromEvent)
		}
		for _, cfg := range []engine.FilterConfig{engine.DefaultFilterConfig(), on} {
			a, b := engine.DecideFilterTag(fromScan, true, cfg), engine.DecideFilterTag(fromEvent, true, cfg)
			if a != b {
				t.Errorf("decisions differ: %+v vs %+v", a, b)
			}
		}
		if got := engine.DecideFilterTag(fromEvent, true, on).ShouldHave; got != c.want {
			t.Errorf("%s: Video on gave %v", c.file, got)
		}
		if !engine.DecideFilterTag(fromEvent, true, engine.DefaultFilterConfig()).ShouldHave {
			t.Errorf("%s: Video off must pass", c.file)
		}
	}
}

// With the Video filter off an event is decided as it comes; with it on
// an event for a file the Arr has not read waits for the next event.
func TestEventVideoReady(t *testing.T) {
	s := &Server{}
	rule := &core.WebhookRule{InstanceID: "gone", AppType: "radarr"}
	on := engine.DefaultFilterConfig()
	on.Video, on.VideoHDR10 = true, true
	notRead := extractedDownload{}
	if !s.eventVideoReady(context.Background(), core.Config{}, rule, &notRead, engine.DefaultFilterConfig()) {
		t.Error("Video off must never hold an event back")
	}
	if s.eventVideoReady(context.Background(), core.Config{}, rule, &notRead, on) {
		t.Error("Video on and a file that is not read must wait")
	}
	read := extractedDownload{HasMediaInfo: true}
	read.MediaInfo.VideoDynamicRangeType = "HDR10"
	if !s.eventVideoReady(context.Background(), core.Config{}, rule, &read, on) || read.MediaInfo.VideoDynamicRangeType != "HDR10" {
		t.Error("a read file is decided at once")
	}
}
