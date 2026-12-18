package engine

import (
	"reflect"
	"testing"
)

func allVideo() FilterConfig {
	c := DefaultFilterConfig()
	c.Video, c.VideoDV, c.VideoHDR10Plus, c.VideoHDR10, c.VideoPQ, c.VideoHLG = true, true, true, true, true, true
	return c
}

func TestVideoTypes(t *testing.T) {
	for raw, want := range map[string][]string{
		"":             nil,
		"SDR":          nil,
		"HDR10":        {"hdr10"},
		"HDR10Plus":    {"hdr10plus"},
		"DV":           {"dv"},
		"DV HDR10":     {"dv", "hdr10"},
		"DV HDR10Plus": {"dv", "hdr10plus"},
		"DV HLG":       {"dv", "hlg"},
		"DV SDR":       {"dv"},
		"PQ":           {"pq"},
		"HLG":          {"hlg"},
	} {
		if got := VideoTypes(raw); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: got %v, want %v", raw, got, want)
		}
	}
}

func TestCheckVideo(t *testing.T) {
	off := DefaultFilterConfig()
	if off.Video {
		t.Fatal("Video must be off by default")
	}
	// Off: everything passes, also a file the Arr has not read.
	for _, r := range []string{"", "HDR10", "DV"} {
		if !CheckVideo(off, r, true) || !CheckVideo(off, r, false) {
			t.Errorf("off must pass %q", r)
		}
	}
	all := allVideo()
	for r, want := range map[string]bool{"": false, "SDR": false, "HDR10": true, "HDR10Plus": true, "DV": true, "DV HDR10": true, "PQ": true, "HLG": true} {
		if got := CheckVideo(all, r, true); got != want {
			t.Errorf("all ticked, %q: got %v", r, got)
		}
	}
	if CheckVideo(all, "DV HDR10", false) {
		t.Error("a file the Arr has not read must fail")
	}
	dvOnly := allVideo()
	dvOnly.VideoHDR10Plus, dvOnly.VideoHDR10, dvOnly.VideoPQ, dvOnly.VideoHLG = false, false, false, false
	for r, want := range map[string]bool{"DV HDR10": true, "DV": true, "HDR10": false, "HDR10Plus": false, "": false} {
		if got := CheckVideo(dvOnly, r, true); got != want {
			t.Errorf("Dolby Vision only, %q: got %v", r, got)
		}
	}
	none := allVideo()
	none.VideoDV, none.VideoHDR10Plus, none.VideoHDR10, none.VideoPQ, none.VideoHLG = false, false, false, false, false
	if CheckVideo(none, "DV HDR10", true) {
		t.Error("Video on with nothing ticked passes nothing")
	}
}

// With Video off a decision is the same as before Video existed,
// whatever the file's media info says.
func TestVideoOffKeepsDecisions(t *testing.T) {
	cfg := DefaultFilterConfig()
	files := []MovieFile{
		{RelativePath: "Film.2020.MA.WEBDL-2160p.TrueHD.Atmos.7.1.h265-GRP.mkv", ReleaseGroup: "GRP"},
		{RelativePath: "Film.2020.WEBDL-2160p.EAC3.5.1.h265-GRP.mkv", ReleaseGroup: "GRP"},
		{RelativePath: "Film.2020.MA.WEBDL-2160p.EAC3.5.1.h265-GRP.mkv", ReleaseGroup: "GRP"},
		{RelativePath: "Film.2020.AMZN.WEBDL-2160p.DTS-HD.MA.5.1.h265-GRP.mkv", ReleaseGroup: "GRP"},
	}
	for _, f := range files {
		for _, v := range []MovieFile{{}, {VideoRange: "", MediaInfoKnown: true}, {VideoRange: "DV HDR10", MediaInfoKnown: true}} {
			g := f
			g.VideoRange, g.MediaInfoKnown = v.VideoRange, v.MediaInfoKnown
			if a, b := DecideFilterTag(f, true, cfg), DecideFilterTag(g, true, cfg); !reflect.DeepEqual(a, b) {
				t.Errorf("filter tag changed: %+v vs %+v", a, b)
			}
			gc := GroupConfig{Search: "GRP", Tag: "grp", Mode: "filtered"}
			if a, b := DecideTag(f, gc, cfg), DecideTag(g, gc, cfg); !reflect.DeepEqual(a, b) {
				t.Errorf("group tag changed: %+v vs %+v", a, b)
			}
		}
	}
	d := DecideFilterTag(files[1], true, cfg)
	if d.Reason != "Failed quality & audio" || d.VideoResult != "" {
		t.Errorf("reason or video result changed: %+v", d)
	}
}

func TestVideoOnDecisions(t *testing.T) {
	cfg := allVideo()
	pass := MovieFile{RelativePath: "Film.2020.MA.WEBDL-2160p.TrueHD.Atmos.7.1.h265-GRP.mkv", ReleaseGroup: "GRP", MediaInfoKnown: true}
	for _, c := range []struct {
		rng    string
		known  bool
		ok     bool
		detail string
	}{
		{"DV HDR10", true, true, "DV HDR10"},
		{"", true, false, "SDR"},
		{"HDR10", false, false, "Not read by the Arr yet"},
	} {
		f := pass
		f.VideoRange, f.MediaInfoKnown = c.rng, c.known
		d := DecideFilterTag(f, true, cfg)
		if d.ShouldHave != c.ok || d.VideoDetail != c.detail {
			t.Errorf("%q known=%v: %+v", c.rng, c.known, d)
		}
		if !c.ok && d.Reason != "Failed video" {
			t.Errorf("reason: %q", d.Reason)
		}
		g := DecideTag(f, GroupConfig{Search: "GRP", Tag: "grp", Mode: "filtered"}, cfg)
		if g.ShouldHave != c.ok {
			t.Errorf("group decision differs from filter tag for %q", c.rng)
		}
		// A simple group never runs filters.
		if !DecideTag(f, GroupConfig{Search: "GRP", Tag: "grp", Mode: "simple"}, cfg).ShouldHave {
			t.Error("simple mode must ignore the Video filter")
		}
	}
	sdr := MovieFile{RelativePath: "Film.2020.WEBDL-2160p.EAC3.5.1.h265-GRP.mkv", MediaInfoKnown: true}
	if d := DecideFilterTag(sdr, true, cfg); d.Reason != "Failed quality & audio & video" {
		t.Errorf("reason: %q", d.Reason)
	}
}
