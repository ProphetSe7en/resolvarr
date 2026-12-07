package api

import (
	"testing"

	"resolvarr/internal/arr"
	"resolvarr/internal/core/dvdetect"
	"resolvarr/internal/core/engine"
)

func TestOverviewSource(t *testing.T) {
	cases := map[string]string{
		"Remux-2160p": "remux", "Bluray-1080p": "bluray", "WEBDL-2160p": "web",
		"WEBRip-1080p": "web", "HDTV-720p": "tv", "DVD": "dvd", "": "", "Unknown": "other",
	}
	for in, want := range cases {
		if got := overviewSource(in); got != want {
			t.Errorf("overviewSource(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOverviewRadarrRows(t *testing.T) {
	items := []arr.Item{
		{ID: 1, Title: "Example Movie", Year: 2020, TmdbID: 11, Tags: []int{2, 1},
			MovieFile: &arr.MovieFile{ID: 50, Size: 1000, RelativePath: "Example.Movie.2020.2160p.mkv",
				MediaInfo: &arr.MediaInfo{VideoResolution: "3840x1600", VideoDynamicRangeType: "DV HDR10", AudioCodec: "TrueHD", AudioChannels: 7.1, AudioAdditionalFeatures: "Atmos"},
				Quality:   &arr.Quality{Quality: arr.QualityValue{Name: "Remux-2160p", Resolution: 2160}}}},
		{ID: 2, Title: "Missing Movie"},
		{ID: 3, Title: "Old DVD", MovieFile: &arr.MovieFile{ID: 51, Size: 10, Quality: &arr.Quality{Quality: arr.QualityValue{Name: "DVD", Resolution: 480}}}},
	}
	labels := map[int]string{1: "lossless-web", 2: "atmos"}
	dv := map[string]dvdetect.Entry{dvdetect.FileKey(50, 1000): {MovieFileID: 50, Size: 1000, Found: true, Detail: engine.DvDetail{Profile: 7, Layer: "fel"}}}
	rows := overviewRadarrRows(items, labels, dv)
	if len(rows) != 3 {
		t.Fatalf("rows = %d", len(rows))
	}
	r := rows[0]
	if r.N != 1 || r.Res != 2160 || !r.DV || r.Range != "hdr10" || r.Audio != "truehd" || !r.Atmos || r.Source != "remux" || r.Key != "tmdb:11" {
		t.Errorf("file row wrong: %+v", r)
	}
	if !r.DVChecked || r.DVProfile != "7 FEL" {
		t.Errorf("dv profile wrong: %+v", r)
	}
	if len(r.Tags) != 2 || r.Tags[0] != "atmos" {
		t.Errorf("tags wrong: %v", r.Tags)
	}
	if m := rows[1]; m.N != 0 || m.Res != 0 || m.DV {
		t.Errorf("missing row wrong: %+v", m)
	}
	if sd := rows[2]; sd.Res != 480 || sd.Source != "dvd" {
		t.Errorf("SD row wrong: %+v", sd)
	}
}
