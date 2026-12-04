package api

// parity_autotag_test.go locks Audio tags, Video tags and Tag DV
// Details across every entry point that writes them:
//
//   - Library scan, preview and apply (the reference)
//   - Quick fix-all / Run-now overlay
//   - Scheduled single-mode rule (audiotags / videotags / dvdetail)
//   - Combined schedule running all three phases
//   - Webhook, with the rule snapshot and with the global fallback
//
// Each path starts once from a clean library and once from a library
// where every movie already carries every label the config could
// manage plus one foreign label. Comparing the FINAL tag set covers
// adds, keeps, removals, RemoveOrphanedTags and the "never touch a
// label we do not manage" bound in one go.
//
// Radarr hands the two kinds of caller differently shaped mediaInfo:
// the API (Library scan) sends "resolution" as a WxH string plus
// videoBitDepth and a nested quality with a resolution, while the
// Connect webhook sends width + height, no videoBitDepth and quality
// as a bare name. The fixture builds both shapes from one set of facts
// per file, so the test sees what production sees. The webhook reads
// the file back from the API (refreshFileMedia), and
// TestAutoTagParity_WebhookFallback covers the case where that read
// fails and the payload's own values are used.
//
// The edge cases where the two paths used to disagree (10-bit SDR,
// files without mediaInfo, no-dv on files that are not DV) are pinned
// by hand in TestAutoTagParity_EdgeCases.
//
// The DV path runs the real dvdetect pipeline against two small shell
// stand-ins for ffmpeg and dovi_tool (see writeFakeDvTools), so the
// compatibility-ID read, RPU extraction and summary parsing are part
// of the test.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"

	"resolvarr/internal/arr"
	"resolvarr/internal/core"
	"resolvarr/internal/core/dvdetect"
	"resolvarr/internal/core/engine"
)

// ---------------------------------------------------------------------
// Fixture
// ---------------------------------------------------------------------

type mediaFacts struct {
	ID          int
	ACodec      string
	Ch          float64
	VCodec      string
	Bit         int
	HDR         string // Radarr videoDynamicRangeType
	W, H        int
	QName       string
	QRes        int
	NoFile      bool
	NoMediaInfo bool
	// DV stand-in input: compatibility ID in ffmpeg's DOVI record and
	// the dovi_tool summary ("|" separates lines). NoRPU = extraction
	// finds nothing.
	DvCompat  int
	DvSummary string
	NoRPU     bool
}

// Values taken from the shapes Radarr reports in real libraries:
// codec names like "TrueHD Atmos" / "EAC3 Atmos" / "DTS-HD MA",
// "h265" / "x264" / "HEVC", 6.1 channels, letterboxed heights.
var mediaLibrary = []mediaFacts{
	{ID: 1, ACodec: "TrueHD Atmos", Ch: 7.1, VCodec: "h265", Bit: 10, HDR: "DV HDR10", W: 3840, H: 1600, QName: "WEBDL-2160p", QRes: 2160, DvCompat: 1, DvSummary: "Profile: 8.1|DM version: 2|CM v4.0"},
	{ID: 2, ACodec: "EAC3 Atmos", Ch: 5.1, VCodec: "h265", Bit: 10, HDR: "DV HDR10Plus", W: 3840, H: 2160, QName: "WEBDL-2160p", QRes: 2160, DvCompat: 1, DvSummary: "Profile: 8.1|DM version: 2|CM v2.9"},
	{ID: 3, ACodec: "DTS-HD MA", Ch: 5.1, VCodec: "x264", Bit: 8, HDR: "", W: 1920, H: 800, QName: "Bluray-1080p", QRes: 1080},
	{ID: 4, ACodec: "DTS-X", Ch: 7.1, VCodec: "HEVC", Bit: 10, HDR: "HDR10", W: 3840, H: 2160, QName: "Remux-2160p", QRes: 2160},
	// 10-bit SDR: the API carries videoBitDepth, the webhook does not.
	{ID: 5, ACodec: "EAC3", Ch: 5.1, VCodec: "h265", Bit: 10, HDR: "", W: 1920, H: 1080, QName: "WEBDL-1080p", QRes: 1080},
	{ID: 6, ACodec: "AAC", Ch: 2, VCodec: "h265", Bit: 10, HDR: "HDR10Plus", W: 3840, H: 2160, QName: "WEBDL-2160p", QRes: 2160},
	{ID: 7, ACodec: "TrueHD", Ch: 7.1, VCodec: "HEVC", Bit: 10, HDR: "DV HDR10", W: 3836, H: 1604, QName: "Remux-2160p", QRes: 2160, DvSummary: "Profile: 7.6|FEL|CM v4.0"},
	{ID: 8, ACodec: "TrueHD Atmos", Ch: 7.1, VCodec: "h265", Bit: 10, HDR: "DV HLG", W: 3840, H: 2160, QName: "WEBDL-2160p", QRes: 2160, DvCompat: 4, DvSummary: "Profile: 8.4|CM v2.9"},
	{ID: 9, ACodec: "FLAC", Ch: 2, VCodec: "h265", Bit: 10, HDR: "PQ", W: 3840, H: 2160, QName: "WEBDL-2160p", QRes: 2160},
	// Claims DV, extraction finds no RPU.
	{ID: 10, ACodec: "EAC3", Ch: 5.1, VCodec: "h265", Bit: 10, HDR: "DV HDR10", W: 3840, H: 2160, QName: "WEBDL-2160p", QRes: 2160, NoRPU: true},
	{ID: 11, NoMediaInfo: true, QName: "WEBDL-1080p", QRes: 1080},
	{ID: 12, NoFile: true},
	{ID: 13, ACodec: "AC3", Ch: 6.1, VCodec: "x264", Bit: 8, HDR: "", W: 1280, H: 720, QName: "HDTV-720p", QRes: 720},
	{ID: 14, ACodec: "TrueHD", Ch: 7.1, VCodec: "h265", Bit: 10, HDR: "DV", W: 3840, H: 2160, QName: "WEBDL-2160p", QRes: 2160, DvSummary: "Profile: 5|CM v2.9"},
	{ID: 15, ACodec: "TrueHD Atmos", Ch: 7.1, VCodec: "HEVC", Bit: 10, HDR: "DV HDR10", W: 3840, H: 2160, QName: "Remux-2160p", QRes: 2160, DvSummary: "Profile: 7.6|DM version: 1|CM v2.9"},
}

func (m mediaFacts) mediaPath(dir string) string {
	return filepath.Join(dir, fmt.Sprintf("movie-%02d.mkv", m.ID))
}

// writeMediaFiles creates one small file per movie. Its content is
// the DV stand-in's script: what the fake ffmpeg reports and what the
// fake dovi_tool returns for it.
func writeMediaFiles(t *testing.T, dir string) {
	t.Helper()
	for _, m := range mediaLibrary {
		if m.NoFile {
			continue
		}
		var b strings.Builder
		if m.DvCompat > 0 {
			fmt.Fprintf(&b, "COMPAT=%d\n", m.DvCompat)
		}
		if m.NoRPU || m.DvSummary == "" {
			b.WriteString("NORPU\n")
		} else {
			fmt.Fprintf(&b, "SUMMARY=%s\n", m.DvSummary)
		}
		if err := os.WriteFile(m.mediaPath(dir), []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// writeFakeDvTools puts ffmpeg and dovi_tool stand-ins in dir. They
// speak just enough of the real command lines dvdetect.Runner uses.
func writeFakeDvTools(t *testing.T, dir string) {
	t.Helper()
	ffmpeg := `#!/bin/sh
f=""
while [ $# -gt 0 ]; do
  if [ "$1" = "-i" ]; then f="$2"; fi
  shift
done
c=$(sed -n 's/^COMPAT=//p' "$f")
if [ -n "$c" ]; then
  echo "    DOVI configuration record: version: 1.0, profile: 8, level: 6, rpu flag: 1, el flag: 0, bl flag: 1, compatibility id: $c, dv_md_compression: none" >&2
fi
cat "$f"
`
	dovi := `#!/bin/sh
case "$1" in
  extract-rpu)
    out="$4"
    data=$(cat)
    if printf '%s' "$data" | grep -q NORPU; then
      : > "$out"
    else
      printf '%s\n' "$data" > "$out"
    fi
    ;;
  info)
    sed -n 's/^SUMMARY=//p' "$3" | tr '|' '\n'
    ;;
esac
`
	for name, body := range map[string]string{"ffmpeg": ffmpeg, "dovi_tool": dovi} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// apiItems builds the library the way GET /api/v3/movie returns it.
func apiItems(dir string) []arr.Item {
	var out []arr.Item
	for _, m := range mediaLibrary {
		it := arr.Item{ID: m.ID, TmdbID: 2000 + m.ID, Title: "Movie " + strconv.Itoa(m.ID)}
		if !m.NoFile {
			mf := &arr.MovieFile{
				ID: 500 + m.ID, Path: m.mediaPath(dir), Size: 1000 + int64(m.ID),
				RelativePath: filepath.Base(m.mediaPath(dir)),
				Quality:      &arr.Quality{Quality: arr.QualityValue{Name: m.QName, Resolution: m.QRes}},
			}
			if !m.NoMediaInfo {
				mf.MediaInfo = &arr.MediaInfo{
					VideoResolution:       fmt.Sprintf("%dx%d", m.W, m.H),
					VideoCodec:            m.VCodec,
					VideoBitDepth:         m.Bit,
					VideoDynamicRangeType: m.HDR,
					AudioCodec:            m.ACodec,
					AudioChannels:         m.Ch,
				}
			}
			it.MovieFile = mf
		}
		out = append(out, it)
	}
	return out
}

// webhookBody builds a Radarr Connect Download event for one movie,
// with the webhook's own mediaInfo shape.
func webhookBody(m mediaFacts, dir string) []byte {
	file := map[string]any{
		"id": 500 + m.ID, "path": m.mediaPath(dir), "size": 1000 + m.ID,
		"relativePath": filepath.Base(m.mediaPath(dir)), "quality": m.QName,
	}
	if !m.NoMediaInfo {
		dr := ""
		if m.HDR != "" {
			dr = "HDR"
		}
		file["mediaInfo"] = map[string]any{
			"audioChannels": m.Ch, "audioCodec": m.ACodec,
			"width": m.W, "height": m.H,
			"videoCodec": m.VCodec, "videoDynamicRange": dr, "videoDynamicRangeType": m.HDR,
		}
	}
	body, _ := json.Marshal(map[string]any{
		"eventType":          "Download",
		"downloadClientType": "qBittorrent",
		"movie":              map[string]any{"id": m.ID, "tmdbId": 2000 + m.ID, "title": "Movie " + strconv.Itoa(m.ID)},
		"movieFile":          file,
	})
	return body
}

// ---------------------------------------------------------------------
// Families and their configs
// ---------------------------------------------------------------------

type autoFamily struct {
	Name     string // audio | video | dv
	Action   string // scan action
	JobMode  core.JobMode
	Function core.WebhookFunction
	Configs  []autoConfig
}

type autoConfig struct {
	Name  string
	Audio *core.AudioTagsConfig
	Video *core.VideoTagsConfig
	Dv    *core.DvDetailConfig
}

// labels returns every label this config could ever manage, the
// starting tag set of the "fully tagged" library.
func (c autoConfig) labels() []string {
	var m map[string]string
	switch {
	case c.Audio != nil:
		m = engine.AllPossibleAudioTags(core.AudioTagsToEngine(*c.Audio))
	case c.Video != nil:
		m = engine.AllPossibleVideoTags(core.VideoTagsToEngine(*c.Video))
	case c.Dv != nil:
		m = engine.AllPossibleDvDetailTags(core.DvDetailToEngine(*c.Dv))
	}
	var out []string
	for l := range m {
		out = append(out, l)
	}
	sort.Strings(out)
	return append(out, "foreign-tag")
}

var audioConfigs = []autoConfig{
	{Name: "all", Audio: &core.AudioTagsConfig{Audio: core.TagBucket{Enabled: true, Prefix: "audio-"}}},
	{Name: "select-lossless", Audio: &core.AudioTagsConfig{Audio: core.TagBucket{Enabled: true, Prefix: "audio-", SelectMode: "select", AllowedValues: []string{"truehd", "dts-x", "dts-hd-ma", "atmos"}}}},
	{Name: "select-lossless-remove-orphans", Audio: &core.AudioTagsConfig{RemoveOrphanedTags: true, Audio: core.TagBucket{Enabled: true, Prefix: "audio-", SelectMode: "select", AllowedValues: []string{"truehd", "dts-x", "dts-hd-ma", "atmos"}}}},
	{Name: "labels", Audio: &core.AudioTagsConfig{Audio: core.TagBucket{Enabled: true, Prefix: "a-", Labels: map[string]string{"truehd": "thd", "7-1": "71"}}}},
}

var videoConfigs = []autoConfig{
	{Name: "all", Video: &core.VideoTagsConfig{
		Resolution: core.TagBucket{Enabled: true, Prefix: "res-"},
		Codec:      core.TagBucket{Enabled: true, Prefix: "codec-"},
		HDR:        core.TagBucket{Enabled: true, Prefix: "hdr-"},
	}},
	{Name: "codec-select", Video: &core.VideoTagsConfig{
		Codec: core.TagBucket{Enabled: true, Prefix: "codec-", SelectMode: "select", AllowedValues: []string{"h265", "10bit"}},
	}},
	{Name: "hdr-labels", Video: &core.VideoTagsConfig{
		HDR: core.TagBucket{Enabled: true, Prefix: "", Labels: map[string]string{"dv": "dolbyvision", "hdr10plus": "hdr10p"}},
	}},
	{Name: "res-2160-remove-orphans", Video: &core.VideoTagsConfig{RemoveOrphanedTags: true,
		Resolution: core.TagBucket{Enabled: true, Prefix: "res-", SelectMode: "select", AllowedValues: []string{"2160p"}},
	}},
}

var dvConfigs = []autoConfig{
	{Name: "all", Dv: &core.DvDetailConfig{Enabled: true, Prefix: "dv-"}},
	{Name: "select-subprofiles", Dv: &core.DvDetailConfig{Enabled: true, Prefix: "dv-", SelectMode: "select", AllowedValues: []string{"fel", "mel", "dvprofile8-1", "dvprofile8-4", "no-dv"}}},
	{Name: "cm4-only", Dv: &core.DvDetailConfig{Enabled: true, Prefix: "dv-", SelectMode: "select", AllowedValues: []string{"cm4"}}},
	{Name: "cm4-remove-orphans", Dv: &core.DvDetailConfig{Enabled: true, Prefix: "dv-", RemoveOrphanedTags: true, SelectMode: "select", AllowedValues: []string{"cm4"}}},
}

var autoFamilies = []autoFamily{
	{Name: "audio", Action: "audiotags", JobMode: core.JobModeAudioTags, Function: core.WebhookFnTagAudio, Configs: audioConfigs},
	{Name: "video", Action: "videotags", JobMode: core.JobModeVideoTags, Function: core.WebhookFnTagVideo, Configs: videoConfigs},
	{Name: "dv", Action: "dvdetail", JobMode: core.JobModeDvDetail, Function: core.WebhookFnTagDvDetail, Configs: dvConfigs},
}

// decoyAuto is a global config that disagrees with every family's
// snapshots, so a rule-scoped path reading the globals by mistake
// produces different tags (or refuses to run).
func setDecoyAuto(c *core.Config) {
	c.AudioTags = core.AudioTagsConfig{Audio: core.TagBucket{Enabled: true, Prefix: "decoy-", SelectMode: "select", AllowedValues: []string{"aac"}}}
	c.VideoTags = core.VideoTagsConfig{Resolution: core.TagBucket{Enabled: true, Prefix: "decoy-", SelectMode: "select", AllowedValues: []string{"480p"}}}
	c.DvDetail = core.DvDetailConfig{Enabled: true, Prefix: "decoy-", SelectMode: "select", AllowedValues: []string{"no-dv"}}
}

func setGlobalAuto(c *core.Config, ac autoConfig) {
	if ac.Audio != nil {
		c.AudioTags = *ac.Audio
	}
	if ac.Video != nil {
		c.VideoTags = *ac.Video
	}
	if ac.Dv != nil {
		c.DvDetail = *ac.Dv
	}
}

// ---------------------------------------------------------------------
// Harness
// ---------------------------------------------------------------------

type autoEnv struct {
	media, tools string
}

func newAutoEnv(t *testing.T) autoEnv {
	t.Helper()
	e := autoEnv{media: t.TempDir(), tools: t.TempDir()}
	writeMediaFiles(t, e.media)
	writeFakeDvTools(t, e.tools)
	return e
}

func (e autoEnv) server(t *testing.T, f *parityArr, mutate func(*core.Config)) *Server {
	t.Helper()
	s := newParityServer(t, f, engine.DefaultFilterConfig())
	if err := s.App.Config.Update(mutate); err != nil {
		t.Fatalf("config: %v", err)
	}
	s.DvTools = dvdetect.Tools{Dir: e.tools, VersionFn: func(ctx context.Context, bin, flag string) (string, error) {
		return "fake 1.0", nil
	}}
	return s
}

func (e autoEnv) library(t *testing.T, labels []string, tagged bool) *parityArr {
	return newFakeLibrary(t, apiItems(e.media), labels, tagged)
}

// finalTags is movie ID → the sorted tag set the movie ends up with.
type finalTags map[int][]string

func startTags(labels []string, tagged bool, m mediaFacts) map[string]bool {
	out := map[string]bool{}
	if tagged && !m.NoFile {
		for _, l := range labels {
			out[l] = true
		}
	}
	return out
}

func finish(ft finalTags, id int, set map[string]bool) {
	var tags []string
	for l, on := range set {
		if on {
			tags = append(tags, l)
		}
	}
	sort.Strings(tags)
	if len(tags) > 0 {
		ft[id] = tags
	}
}

// finalFromScan applies a scan response's per-item decisions to the
// starting tag set.
func finalFromScan(labels []string, tagged bool, resp *scanResponse) finalTags {
	byID := map[int]scanItem{}
	for _, it := range resp.Items {
		byID[it.ID] = it
	}
	out := finalTags{}
	for _, m := range mediaLibrary {
		set := startTags(labels, tagged, m)
		it := byID[m.ID]
		for _, d := range it.AutoDecisions {
			apply(set, d.Action, d.Tag)
		}
		for _, d := range it.DvDecisions {
			apply(set, d.Action, d.Tag)
		}
		finish(out, m.ID, set)
	}
	return out
}

func apply(set map[string]bool, action, tag string) {
	switch action {
	case "add", "keep":
		set[tag] = true
	case "remove":
		set[tag] = false
	}
}

// finalFromEdits applies what the Arr editor was actually told to do.
func finalFromEdits(labels []string, tagged bool, f *parityArr) finalTags {
	out := finalTags{}
	for _, m := range mediaLibrary {
		set := startTags(labels, tagged, m)
		for key, ids := range f.edits {
			if !ids[m.ID] {
				continue
			}
			action, tag, _ := strings.Cut(key, ":")
			apply(set, action, tag)
		}
		finish(out, m.ID, set)
	}
	return out
}

func detailAddedRemoved(res functionResult) (added, removed []string) {
	switch d := res.Detail.(type) {
	case AudioDetail:
		return d.Added, d.Removed
	case VideoDetail:
		return d.Added, d.Removed
	case DvDetail:
		return d.Added, d.Removed
	}
	return nil, nil
}

func (e autoEnv) fireAll(t *testing.T, s *Server, f *parityArr, fam autoFamily, rule *core.WebhookRule, labels []string, tagged bool) finalTags {
	t.Helper()
	out := finalTags{}
	cfg := s.App.Config.Get()
	f.mu.Lock()
	tags := append([]arr.TagDetail(nil), f.tags...)
	f.mu.Unlock()
	env := &connectEventEnvelope{EventType: string(core.WebhookEventDownload)}
	for _, m := range mediaLibrary {
		set := startTags(labels, tagged, m)
		if !m.NoFile {
			var res functionResult
			body := webhookBody(m, e.media)
			switch fam.Name {
			case "audio":
				res = s.dispatchTagAudio(context.Background(), rule, cfg, tags, env, body)
			case "video":
				res = s.dispatchTagVideo(context.Background(), rule, cfg, tags, env, body)
			case "dv":
				res = s.dispatchTagDvDetail(context.Background(), rule, cfg, tags, env, body)
			}
			if !res.OK {
				t.Fatalf("%s webhook movie %d: %s (%v)", fam.Name, m.ID, res.Summary, res.Err)
			}
			added, removed := detailAddedRemoved(res)
			for _, l := range removed {
				set[l] = false
			}
			for _, l := range added {
				set[l] = true
			}
		}
		finish(out, m.ID, set)
	}
	return out
}

func scheduleResult(t *testing.T, s *Server, job core.ScheduledJob, phase string) *scanResponse {
	t.Helper()
	sum, err := newSchedulerRunner(s).RunSchedule(context.Background(), job)
	if err != nil {
		t.Fatalf("schedule %s: %v", job.ID, err)
	}
	var cr combinedScheduleResult
	switch v := sum.Result.(type) {
	case *scanResponse:
		return v
	case combinedScheduleResult:
		cr = v
	case *combinedScheduleResult:
		cr = *v
	default:
		t.Fatalf("schedule %s: unexpected result %T (%q)", job.ID, sum.Result, sum.Summary)
	}
	var r *scanResponse
	switch phase {
	case "audio":
		r = cr.AudioTags
	case "video":
		r = cr.VideoTags
	case "dv":
		r = cr.DvDetail
	}
	if r == nil {
		t.Fatalf("schedule %s: no %s phase in result (%q)", job.ID, phase, sum.Summary)
	}
	return r
}

func overlayRequest(fam autoFamily, ac autoConfig, mode string) scanRunRequest {
	req := scanRunRequest{InstanceID: "radarr-1", Mode: mode, Action: fam.Action, BypassDvCache: true}
	req.OverlayAudioTags, req.OverlayVideoTags, req.OverlayDvDetail = ac.Audio, ac.Video, ac.Dv
	return req
}

func jobFor(id string, mode core.JobMode, ac autoConfig, combined []core.JobMode) core.ScheduledJob {
	return core.ScheduledJob{
		ID: id, Mode: mode, InstanceID: "radarr-1",
		AudioTags: ac.Audio, VideoTags: ac.Video, DvDetail: ac.Dv,
		Options: core.JobOptions{RunMode: "preview", CombinedModes: combined},
	}
}

func assertFinal(t *testing.T, what string, got, want finalTags) {
	t.Helper()
	if len(got) == 0 && len(want) == 0 {
		return
	}
	if !reflect.DeepEqual(got, want) {
		var lines []string
		for _, m := range mediaLibrary {
			if !reflect.DeepEqual(got[m.ID], want[m.ID]) {
				lines = append(lines, fmt.Sprintf("  movie %d: got %v, want %v", m.ID, got[m.ID], want[m.ID]))
			}
		}
		t.Errorf("%s differs from Library scan:\n%s", what, strings.Join(lines, "\n"))
	}
}

// ---------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------

func TestAutoTagParity(t *testing.T) {
	e := newAutoEnv(t)
	golden := map[string]map[string]finalTags{}

	for _, fam := range autoFamilies {
		golden[fam.Name] = map[string]finalTags{}
		for _, ac := range fam.Configs {
			labels := ac.labels()
			for _, tagged := range []bool{false, true} {
				start := "clean"
				if tagged {
					start = "tagged"
				}
				what := func(path string) string {
					return fmt.Sprintf("%s/%s/%s start: %s", fam.Name, ac.Name, start, path)
				}

				// Reference: Library scan on globals.
				f := e.library(t, labels, tagged)
				s := e.server(t, f, func(c *core.Config) { setGlobalAuto(c, ac) })
				ref := finalFromScan(labels, tagged, postScanRun(t, s, scanRunRequest{InstanceID: "radarr-1", Mode: "preview", Action: fam.Action, BypassDvCache: true}))
				golden[fam.Name][ac.Name+"/"+start] = ref

				// Apply writes what the preview showed.
				f = e.library(t, labels, tagged)
				s = e.server(t, f, func(c *core.Config) { setGlobalAuto(c, ac) })
				postScanRun(t, s, scanRunRequest{InstanceID: "radarr-1", Mode: "apply", Action: fam.Action, BypassDvCache: true})
				assertFinal(t, what("Library scan apply"), finalFromEdits(labels, tagged, f), ref)

				// Quick fix-all overlay over decoy globals.
				f = e.library(t, labels, tagged)
				s = e.server(t, f, setDecoyAuto)
				assertFinal(t, what("Quick fix-all overlay"), finalFromScan(labels, tagged, postScanRun(t, s, overlayRequest(fam, ac, "preview"))), ref)

				// Scheduled single-mode rule.
				f = e.library(t, labels, tagged)
				s = e.server(t, f, setDecoyAuto)
				assertFinal(t, what("Scheduled rule"), finalFromScan(labels, tagged, scheduleResult(t, s, jobFor("job-"+fam.Name, fam.JobMode, ac, nil), fam.Name)), ref)

				// Combined schedule with this phase.
				f = e.library(t, labels, tagged)
				s = e.server(t, f, setDecoyAuto)
				assertFinal(t, what("Combined schedule"), finalFromScan(labels, tagged, scheduleResult(t, s, jobFor("job-combined", core.JobModeCombined, ac, []core.JobMode{fam.JobMode}), fam.Name)), ref)

				// Webhook with the rule snapshot over decoy globals.
				rule := &core.WebhookRule{
					ID: "rule-" + fam.Name, InstanceID: "radarr-1", AppType: "radarr",
					Functions: []core.WebhookFunction{fam.Function},
					AudioTags: ac.Audio, VideoTags: ac.Video, DvDetail: ac.Dv,
				}
				f = e.library(t, labels, tagged)
				s = e.server(t, f, setDecoyAuto)
				assertFinal(t, what("Webhook"), e.fireAll(t, s, f, fam, rule, labels, tagged), ref)

				// Webhook without snapshots uses the globals.
				legacy := &core.WebhookRule{ID: "rule-legacy", InstanceID: "radarr-1", AppType: "radarr", Functions: []core.WebhookFunction{fam.Function}}
				f = e.library(t, labels, tagged)
				s = e.server(t, f, func(c *core.Config) { setGlobalAuto(c, ac) })
				assertFinal(t, what("Webhook (global fallback)"), e.fireAll(t, s, f, fam, legacy, labels, tagged), ref)
			}
		}
	}

	enc := map[string]map[string]map[string][]string{}
	for fam, byCfg := range golden {
		enc[fam] = map[string]map[string][]string{}
		for cfg, ft := range byCfg {
			enc[fam][cfg] = map[string][]string{}
			for id, tags := range ft {
				enc[fam][cfg][strconv.Itoa(id)] = tags
			}
		}
	}
	path := parityGoldenPath("auto_tags.json")
	if *updateParityGolden {
		data, _ := json.MarshalIndent(enc, "", "  ")
		if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %s", path)
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden %s: %v (run with -update-parity-golden to create it)", path, err)
	}
	var want map[string]map[string]map[string][]string
	if err := json.Unmarshal(data, &want); err != nil {
		t.Fatal(err)
	}
	for fam, byCfg := range enc {
		for cfg, got := range byCfg {
			if !reflect.DeepEqual(nonNil(got), nonNil(want[fam][cfg])) {
				t.Errorf("golden auto_tags.json %s/%s:\n got  %v\n want %v", fam, cfg, got, want[fam][cfg])
			}
		}
	}
}

// TestAutoTagParity_EdgeCases pins, for both the Library scan and the
// webhook, the cases where the two used to disagree.
func TestAutoTagParity_EdgeCases(t *testing.T) {
	e := newAutoEnv(t)

	run := func(fam autoFamily, ac autoConfig, tagged bool) (scan, hook finalTags) {
		labels := ac.labels()
		f := e.library(t, labels, tagged)
		s := e.server(t, f, func(c *core.Config) { setGlobalAuto(c, ac) })
		scan = finalFromScan(labels, tagged, postScanRun(t, s, scanRunRequest{InstanceID: "radarr-1", Mode: "preview", Action: fam.Action, BypassDvCache: true}))
		f = e.library(t, labels, tagged)
		s = e.server(t, f, func(c *core.Config) { setGlobalAuto(c, ac) })
		rule := &core.WebhookRule{ID: "r", InstanceID: "radarr-1", AppType: "radarr", Functions: []core.WebhookFunction{fam.Function}}
		hook = e.fireAll(t, s, f, fam, rule, labels, tagged)
		return
	}
	both := func(name string, scan, hook, want []string) {
		t.Helper()
		want = append([]string(nil), want...)
		sort.Strings(want)
		for path, got := range map[string][]string{"Library scan": scan, "webhook": hook} {
			if !reflect.DeepEqual(got, want) && !(len(got) == 0 && len(want) == 0) {
				t.Errorf("%s, %s: got %v, want %v", name, path, got, want)
			}
		}
	}

	// 10-bit SDR: the webhook reads videoBitDepth from the API.
	scan, hook := run(autoFamilies[1], videoConfigs[0], false)
	both("video 10-bit SDR", scan[5], hook[5], []string{"codec-10bit", "codec-h265", "hdr-sdr", "res-1080p"})

	// No mediaInfo: nobody touches the tags, from either start.
	scan, hook = run(autoFamilies[1], videoConfigs[0], false)
	both("video no mediaInfo, clean", scan[11], hook[11], nil)
	all := videoConfigs[0].labels()
	scan, hook = run(autoFamilies[1], videoConfigs[0], true)
	both("video no mediaInfo, tagged", scan[11], hook[11], all)
	scan, hook = run(autoFamilies[0], audioConfigs[0], true)
	both("audio no mediaInfo, tagged", scan[11], hook[11], audioConfigs[0].labels())
	scan, hook = run(autoFamilies[2], dvConfigs[0], true)
	both("dv no mediaInfo, tagged", scan[11], hook[11], dvConfigs[0].labels())

	// Not DV per Radarr: no-dv is added and stale DV detail tags go.
	scan, hook = run(autoFamilies[2], dvConfigs[0], false)
	both("dv HDR10 file, clean", scan[4], hook[4], []string{"dv-no-dv"})
	scan, hook = run(autoFamilies[2], dvConfigs[0], true)
	both("dv HDR10 file, tagged", scan[4], hook[4], []string{"dv-dvprofile8-1", "dv-dvprofile8-4", "dv-no-dv", "foreign-tag"})
	scan, hook = run(autoFamilies[2], dvConfigs[3], true)
	both("dv HDR10 file, cm4 + remove orphans", scan[4], hook[4], []string{"foreign-tag"})
}

// TestAutoTagParity_WebhookFallback: when the API read fails, the
// webhook still runs on the payload's own mediaInfo.
func TestAutoTagParity_WebhookFallback(t *testing.T) {
	e := newAutoEnv(t)
	ac := videoConfigs[0]
	labels := ac.labels()
	f := e.library(t, labels, false)
	f.fileReadFails = true
	s := e.server(t, f, func(c *core.Config) { setGlobalAuto(c, ac) })
	rule := &core.WebhookRule{ID: "r", InstanceID: "radarr-1", AppType: "radarr", Functions: []core.WebhookFunction{core.WebhookFnTagVideo}}
	got := e.fireAll(t, s, f, autoFamilies[1], rule, labels, false)
	// Payload only: no videoBitDepth, so 10-bit SDR misses 10bit, and
	// resolution comes from width/height.
	if want := []string{"codec-h265", "hdr-sdr", "res-1080p"}; !reflect.DeepEqual(got[5], want) {
		t.Errorf("movie 5 on payload fallback: got %v, want %v", got[5], want)
	}
	if want := []string{"codec-10bit", "codec-h265", "hdr-dv", "hdr-hdr10", "res-2160p"}; !reflect.DeepEqual(got[1], want) {
		t.Errorf("movie 1 on payload fallback: got %v, want %v", got[1], want)
	}
}

// TestAutoTagParity_GoldenSanity pins verdicts by hand so the golden
// cannot quietly record a wrong answer.
func TestAutoTagParity_GoldenSanity(t *testing.T) {
	data, err := os.ReadFile(parityGoldenPath("auto_tags.json"))
	if err != nil {
		t.Skip("golden not generated yet")
	}
	var g map[string]map[string]map[string][]string
	if err := json.Unmarshal(data, &g); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		fam, cfg, movie string
		want            []string
		why             string
	}{
		{"audio", "all/clean", "1", []string{"audio-7-1", "audio-atmos", "audio-truehd"}, "TrueHD Atmos 7.1"},
		{"audio", "all/clean", "2", []string{"audio-5-1", "audio-atmos", "audio-eac3"}, "EAC3 Atmos counts as Atmos"},
		{"audio", "all/clean", "13", []string{"audio-5-1", "audio-ac3"}, "6.1 channels fall in the 5.1 bucket"},
		{"audio", "select-lossless/clean", "2", []string{"audio-atmos"}, "only atmos of EAC3 Atmos 5.1 is selected"},
		{"audio", "select-lossless/tagged", "2", []string{"audio-2-0", "audio-4-0", "audio-5-1", "audio-7-1", "audio-aac", "audio-ac3", "audio-atmos", "audio-dts", "audio-dts-es", "audio-dts-hd-hra", "audio-eac3", "audio-flac", "audio-mono", "audio-opus", "audio-pcm", "foreign-tag"}, "without RemoveOrphanedTags unselected values are not touched"},
		{"audio", "select-lossless-remove-orphans/tagged", "2", []string{"audio-atmos", "foreign-tag"}, "RemoveOrphanedTags clears unselected values but never a foreign tag"},
		{"audio", "labels/clean", "1", []string{"a-71", "a-atmos", "a-thd"}, "custom labels"},
		{"video", "all/clean", "1", []string{"codec-10bit", "codec-h265", "hdr-dv", "hdr-hdr10", "res-2160p"}, "letterboxed 2160p DV HDR10"},
		{"video", "all/clean", "3", []string{"codec-h264", "hdr-sdr", "res-1080p"}, "8-bit SDR x264"},
		{"video", "all/clean", "8", []string{"codec-10bit", "codec-h265", "hdr-dv", "hdr-pq", "res-2160p"}, "DV HLG"},
		{"video", "all/clean", "11", nil, "no mediaInfo: left alone"},
		{"dv", "all/clean", "4", []string{"dv-no-dv"}, "HDR10 file is not DV: no-dv"},
		{"video", "hdr-labels/clean", "2", []string{"dolbyvision", "hdr10p"}, "HDR labels"},
		{"dv", "all/clean", "1", []string{"dv-cm4", "dv-dvprofile8"}, "8.1 is opt-in, not in all"},
		{"dv", "all/clean", "7", []string{"dv-cm4", "dv-fel"}, "P7 FEL"},
		{"dv", "all/clean", "10", []string{"dv-no-dv"}, "claims DV, no RPU"},
		{"dv", "all/clean", "3", []string{"dv-no-dv"}, "SDR file is not DV: no-dv"},
		{"dv", "select-subprofiles/clean", "1", []string{"dv-dvprofile8-1"}, "8.1 when ticked"},
		{"dv", "select-subprofiles/clean", "8", []string{"dv-dvprofile8-4"}, "8.4 when ticked"},
		{"dv", "select-subprofiles/clean", "15", []string{"dv-mel"}, "P7 MEL"},
		{"dv", "cm4-only/tagged", "2", []string{"dv-cm2", "dv-dvprofile8", "dv-dvprofile8-1", "dv-dvprofile8-4", "dv-fel", "dv-mel", "dv-no-dv", "foreign-tag"}, "cm4-only does not remove values it does not manage"},
		{"dv", "cm4-remove-orphans/tagged", "2", []string{"foreign-tag"}, "with RemoveOrphanedTags, cm2 file loses every DV tag"},
	}
	for _, c := range cases {
		got := g[c.fam][c.cfg][c.movie]
		if !reflect.DeepEqual(got, c.want) && !(len(got) == 0 && len(c.want) == 0) {
			t.Errorf("%s %s movie %s: got %v, want %v (%s)", c.fam, c.cfg, c.movie, got, c.want, c.why)
		}
	}
}

// TestRefreshFileMedia_Sonarr: on Sonarr the webhook reads the episode
// file, and the API's shape (resolution string, videoBitDepth, nested
// quality) replaces the payload's.
func TestRefreshFileMedia_Sonarr(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		writeJSONTest(w, map[string]any{
			"id": 77, "relativePath": "Season 01/Show.S01E01.mkv", "sceneName": "Show.S01E01.1080p.WEB-DL",
			"quality": map[string]any{"quality": map[string]any{"id": 3, "name": "WEBDL-1080p", "resolution": 1080}},
			"mediaInfo": map[string]any{
				"resolution": "1920x1080", "videoCodec": "h265", "videoBitDepth": 10,
				"videoDynamicRangeType": "", "audioCodec": "EAC3", "audioChannels": 5.1,
			},
		})
	}))
	defer srv.Close()

	s := &Server{App: &core.App{HTTPClient: http.DefaultClient}}
	client := s.arrClientFor(&core.Instance{URL: srv.URL, APIKey: "k", Name: "Sonarr"})
	ed := extractedDownload{OK: true, FileID: 77, HasMediaInfo: true,
		MediaInfo: engine.MediaInfo{Width: 1920, Height: 1080, VideoCodec: "h265", RelativePath: "payload.mkv"}}
	s.refreshFileMedia(context.Background(), client, "sonarr", &ed)

	if gotPath != "/api/v3/episodefile/77" {
		t.Fatalf("read %q, want /api/v3/episodefile/77", gotPath)
	}
	if !ed.HasMediaInfo || ed.MediaInfo.VideoBitDepth != 10 || ed.MediaInfo.VideoResolution != "1920x1080" || ed.QualityResolution != 1080 {
		t.Errorf("API values not applied: %+v (quality %d)", ed.MediaInfo, ed.QualityResolution)
	}
	if ed.MediaInfo.RelativePath != "Season 01/Show.S01E01.mkv" {
		t.Errorf("relativePath = %q, want the API's", ed.MediaInfo.RelativePath)
	}
	got := engine.VideoTagsForFile(ed.MediaInfo, ed.QualityResolution, core.VideoTagsToEngine(core.VideoTagsConfig{Codec: core.TagBucket{Enabled: true}}))
	if want := []string{"h265", "10bit"}; !reflect.DeepEqual(got, want) {
		t.Errorf("codec tags = %v, want %v", got, want)
	}
}
