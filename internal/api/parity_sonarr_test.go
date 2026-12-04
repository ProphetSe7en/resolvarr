package api

// Sonarr audio/video parity. Tags on Sonarr live on the series, and
// the Library scan builds them from every episode with the bucket's
// aggregation (all-occurring, strict or highest). This test runs the
// same series through:
//
//   - Library scan (the reference),
//   - Quick fix-all overlay and a scheduled rule (must equal the scan),
//   - the webhook, importing the episodes one by one as Sonarr would.
//
// The series cover the cases aggregation exists for: uniform, mixed
// resolution, mixed HDR, mixed audio, an episode Sonarr has not
// analysed, and a series with no analysed episode at all.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"resolvarr/internal/arr"
	"resolvarr/internal/core"
)

type sonarrEp struct {
	ID          int
	W, H, QRes  int
	VCodec, HDR string
	Bit         int
	ACodec      string
	Ch          float64
	NoMediaInfo bool
}

type sonarrSeries struct {
	ID   int
	Name string
	Eps  []sonarrEp
}

var (
	ep1080   = sonarrEp{W: 1920, H: 1080, QRes: 1080, VCodec: "x264", Bit: 8, ACodec: "EAC3", Ch: 5.1}
	ep2160DV = sonarrEp{W: 3840, H: 2160, QRes: 2160, VCodec: "x265", Bit: 10, HDR: "DV HDR10", ACodec: "TrueHD Atmos", Ch: 7.1}
	ep2160H  = sonarrEp{W: 3840, H: 2160, QRes: 2160, VCodec: "x265", Bit: 10, HDR: "HDR10", ACodec: "EAC3", Ch: 5.1}
	ep720    = sonarrEp{W: 1280, H: 720, QRes: 720, VCodec: "x264", Bit: 8, ACodec: "AAC", Ch: 2}
	epNoMI   = sonarrEp{QRes: 1080, NoMediaInfo: true}
)

func withID(e sonarrEp, id int) sonarrEp { e.ID = id; return e }

var sonarrLibrary = []sonarrSeries{
	{1, "uniform", []sonarrEp{withID(ep1080, 101), withID(ep1080, 102), withID(ep1080, 103)}},
	{2, "mixed-resolution", []sonarrEp{withID(ep1080, 201), withID(ep2160H, 202), withID(ep720, 203)}},
	{3, "mixed-hdr", []sonarrEp{withID(ep2160DV, 301), withID(ep2160H, 302)}},
	{4, "upgrade-last", []sonarrEp{withID(ep2160DV, 401), withID(ep2160DV, 402), withID(ep720, 403)}},
	{5, "one-unanalysed", []sonarrEp{withID(ep2160H, 501), withID(epNoMI, 502)}},
	{6, "none-analysed", []sonarrEp{withID(epNoMI, 601), withID(epNoMI, 602)}},
}

func (e sonarrEp) apiFile(seriesID int) arr.EpisodeFile {
	f := arr.EpisodeFile{ID: e.ID, SeriesID: seriesID, SeasonNumber: 1,
		RelativePath: fmt.Sprintf("Season 01/Show.S01E%02d.mkv", e.ID%100),
		Quality:      &arr.Quality{Quality: arr.QualityValue{Resolution: e.QRes}}}
	if !e.NoMediaInfo {
		f.MediaInfo = &arr.MediaInfo{VideoResolution: fmt.Sprintf("%dx%d", e.W, e.H), VideoCodec: e.VCodec,
			VideoBitDepth: e.Bit, VideoDynamicRangeType: e.HDR, AudioCodec: e.ACodec, AudioChannels: e.Ch}
	}
	return f
}

// fakeSonarr serves sonarrLibrary.
type fakeSonarr struct {
	srv    *httptest.Server
	mu     sync.Mutex
	tags   []arr.TagDetail
	series map[int][]int // series ID → tag IDs
	nextID int
	// listFails makes GET /api/v3/episodefile?seriesId= answer 500.
	listFails bool
	// hideFile leaves this episode file out of the series list, as
	// when the list lags the import.
	hideFile int
}

func newFakeSonarr(t *testing.T, labels []string, tagged bool) *fakeSonarr {
	t.Helper()
	f := &fakeSonarr{series: map[int][]int{}}
	var all []int
	for _, l := range labels {
		f.nextID++
		f.tags = append(f.tags, arr.TagDetail{ID: f.nextID, Label: l})
		all = append(all, f.nextID)
	}
	for _, s := range sonarrLibrary {
		f.series[s.ID] = []int{}
		if tagged {
			f.series[s.ID] = append([]int(nil), all...)
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v3/tag/detail", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		writeJSONTest(w, f.tags)
	})
	mux.HandleFunc("/api/v3/tag", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.Method == http.MethodPost {
			var body struct {
				Label string `json:"label"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.nextID++
			f.tags = append(f.tags, arr.TagDetail{ID: f.nextID, Label: body.Label})
			writeJSONTest(w, arr.Tag{ID: f.nextID, Label: body.Label})
			return
		}
		out := []arr.Tag{}
		for _, tg := range f.tags {
			out = append(out, arr.Tag{ID: tg.ID, Label: tg.Label})
		}
		writeJSONTest(w, out)
	})
	mux.HandleFunc("/api/v3/series", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		out := []arr.Item{}
		for _, s := range sonarrLibrary {
			out = append(out, arr.Item{ID: s.ID, Title: s.Name, Tags: append([]int(nil), f.series[s.ID]...),
				Statistics: &arr.SeriesStatistics{EpisodeFileCount: len(s.Eps)}})
		}
		writeJSONTest(w, out)
	})
	mux.HandleFunc("/api/v3/series/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "/editor") {
			var body struct {
				SeriesIDs []int  `json:"seriesIds"`
				Tags      []int  `json:"tags"`
				ApplyTags string `json:"applyTags"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			for _, sid := range body.SeriesIDs {
				cur := map[int]bool{}
				for _, id := range f.series[sid] {
					cur[id] = true
				}
				for _, id := range body.Tags {
					cur[id] = body.ApplyTags == "add"
				}
				f.series[sid] = []int{}
				for id, on := range cur {
					if on {
						f.series[sid] = append(f.series[sid], id)
					}
				}
			}
			w.WriteHeader(http.StatusAccepted)
			return
		}
		id, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/api/v3/series/"))
		for _, s := range sonarrLibrary {
			if s.ID == id {
				writeJSONTest(w, arr.Item{ID: s.ID, Title: s.Name, Tags: append([]int(nil), f.series[s.ID]...)})
				return
			}
		}
		http.NotFound(w, r)
	})
	mux.HandleFunc("/api/v3/episodefile", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		fails := f.listFails
		f.mu.Unlock()
		if fails {
			http.Error(w, "unavailable", http.StatusInternalServerError)
			return
		}
		sid, _ := strconv.Atoi(r.URL.Query().Get("seriesId"))
		out := []arr.EpisodeFile{}
		for _, s := range sonarrLibrary {
			if s.ID == sid {
				for _, e := range s.Eps {
					if e.ID != f.hideFile {
						out = append(out, e.apiFile(s.ID))
					}
				}
			}
		}
		writeJSONTest(w, out)
	})
	mux.HandleFunc("/api/v3/episodefile/", func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/api/v3/episodefile/"))
		for _, s := range sonarrLibrary {
			for _, e := range s.Eps {
				if e.ID == id {
					writeJSONTest(w, e.apiFile(s.ID))
					return
				}
			}
		}
		http.NotFound(w, r)
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

// final returns each series' tags, sorted.
func (f *fakeSonarr) final() map[int][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	label := map[int]string{}
	for _, tg := range f.tags {
		label[tg.ID] = tg.Label
	}
	out := map[int][]string{}
	for sid, ids := range f.series {
		tags := []string{}
		for _, id := range ids {
			tags = append(tags, label[id])
		}
		sort.Strings(tags)
		out[sid] = tags
	}
	return out
}

func newSonarrServer(t *testing.T, f *fakeSonarr) *Server {
	t.Helper()
	store := core.NewConfigStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *core.Config) {
		c.Instances = []core.Instance{{ID: "sonarr-1", Type: "sonarr", Name: "Sonarr", URL: f.srv.URL, APIKey: "k"}}
	}); err != nil {
		t.Fatal(err)
	}
	return &Server{App: &core.App{Config: store, HTTPClient: http.DefaultClient}}
}

// sonarrImport sends the Download event for one episode.
func sonarrImport(t *testing.T, s *Server, rule *core.WebhookRule, f *fakeSonarr, ser sonarrSeries, e sonarrEp) {
	t.Helper()
	file := map[string]any{"id": e.ID, "relativePath": fmt.Sprintf("Season 01/Show.S01E%02d.mkv", e.ID%100), "quality": "WEBDL"}
	if !e.NoMediaInfo {
		file["mediaInfo"] = map[string]any{"width": e.W, "height": e.H, "videoCodec": e.VCodec,
			"videoDynamicRangeType": e.HDR, "audioCodec": e.ACodec, "audioChannels": e.Ch}
	}
	body, _ := json.Marshal(map[string]any{
		"eventType": "Download", "downloadClientType": "qBittorrent",
		"series": map[string]any{"id": ser.ID, "title": ser.Name}, "episodeFile": file,
	})
	client := s.arrClientFor(&s.App.Config.Get().Instances[0])
	tagDetails, err := client.ListTagDetails(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	env := &connectEventEnvelope{EventType: string(core.WebhookEventDownload)}
	cfg := s.App.Config.Get()
	for _, fn := range rule.Functions {
		var res functionResult
		switch fn {
		case core.WebhookFnTagAudio:
			res = s.dispatchTagAudio(context.Background(), rule, cfg, tagDetails, env, body)
		case core.WebhookFnTagVideo:
			res = s.dispatchTagVideo(context.Background(), rule, cfg, tagDetails, env, body)
		}
		if !res.OK {
			t.Fatalf("import %s ep %d: %s (%v)", ser.Name, e.ID, res.Summary, res.Err)
		}
	}
}

type sonarrAgg struct {
	Name  string
	Audio *core.AudioTagsConfig
	Video *core.VideoTagsConfig
}

func sonarrAggs() []sonarrAgg {
	b := func(agg string) core.TagBucket { return core.TagBucket{Enabled: true, SonarrAggregation: agg} }
	var out []sonarrAgg
	for _, agg := range []string{"all-occurring", "strict", "highest"} {
		out = append(out, sonarrAgg{Name: agg,
			Audio: &core.AudioTagsConfig{Audio: b(agg), RemoveOrphanedTags: true},
			Video: &core.VideoTagsConfig{Resolution: b(agg), Codec: b(agg), HDR: b(agg), RemoveOrphanedTags: true}})
	}
	return out
}

func sonarrLabels() []string {
	return []string{"1080p", "2160p", "720p", "h264", "h265", "10bit", "sdr", "hdr10", "dv", "eac3", "truehd", "aac", "5-1", "7-1", "2-0", "atmos", "foreign-tag"}
}

func TestSonarrParity(t *testing.T) {
	type outcome map[int][]string
	report := map[string][]string{}
	for _, ag := range sonarrAggs() {
		for _, fam := range []string{"audio", "video"} {
			action, fn, mode := "audiotags", core.WebhookFnTagAudio, core.JobModeAudioTags
			if fam == "video" {
				action, fn, mode = "videotags", core.WebhookFnTagVideo, core.JobModeVideoTags
			}
			for _, tagged := range []bool{false, true} {
				start := map[bool]string{false: "clean", true: "tagged"}[tagged]
				name := ag.Name + "/" + fam + "/" + start
				ac := autoConfig{Audio: ag.Audio, Video: ag.Video}
				if fam == "audio" {
					ac.Video = nil
				} else {
					ac.Audio = nil
				}

				// Reference: Library scan apply with the overlay.
				f := newFakeSonarr(t, sonarrLabels(), tagged)
				s := newSonarrServer(t, f)
				req := scanRunRequest{InstanceID: "sonarr-1", Mode: "apply", Action: action, OverlayAudioTags: ac.Audio, OverlayVideoTags: ac.Video}
				postScanRun(t, s, req)
				ref := outcome(f.final())

				// Scheduled rule.
				f = newFakeSonarr(t, sonarrLabels(), tagged)
				s = newSonarrServer(t, f)
				job := core.ScheduledJob{ID: "job-s", Mode: mode, InstanceID: "sonarr-1", AudioTags: ac.Audio, VideoTags: ac.Video,
					Options: core.JobOptions{RunMode: "apply"}}
				if _, err := newSchedulerRunner(s).RunSchedule(context.Background(), job); err != nil {
					t.Fatalf("%s schedule: %v", name, err)
				}
				if got := outcome(f.final()); fmt.Sprint(got) != fmt.Sprint(ref) {
					t.Errorf("%s: scheduled rule %v, Library scan %v", name, got, ref)
				}

				// Webhook: every episode imported in order.
				f = newFakeSonarr(t, sonarrLabels(), tagged)
				s = newSonarrServer(t, f)
				rule := &core.WebhookRule{ID: "rule-s", InstanceID: "sonarr-1", AppType: "sonarr",
					Functions: []core.WebhookFunction{fn}, AudioTags: ac.Audio, VideoTags: ac.Video}
				for _, ser := range sonarrLibrary {
					for _, e := range ser.Eps {
						sonarrImport(t, s, rule, f, ser, e)
					}
				}
				hook := outcome(f.final())
				for _, ser := range sonarrLibrary {
					if fmt.Sprint(hook[ser.ID]) != fmt.Sprint(ref[ser.ID]) {
						report[name] = append(report[name], fmt.Sprintf("%s: webhook %v, scan %v", ser.Name, hook[ser.ID], ref[ser.ID]))
					}
				}
			}
		}
	}
	keys := make([]string, 0, len(report))
	for k := range report {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		for _, line := range report[k] {
			t.Errorf("%s %s", k, line)
		}
	}
}

// When the series' episode files can't be read, an import leaves the
// series' tags exactly as they were instead of tagging from one episode.
func TestSonarrParity_EpisodeReadFails(t *testing.T) {
	for _, tagged := range []bool{false, true} {
		f := newFakeSonarr(t, sonarrLabels(), tagged)
		f.listFails = true
		s := newSonarrServer(t, f)
		before := fmt.Sprint(f.final())
		ag := sonarrAggs()[0]
		rule := &core.WebhookRule{ID: "rule-s", InstanceID: "sonarr-1", AppType: "sonarr",
			Functions: []core.WebhookFunction{core.WebhookFnTagAudio, core.WebhookFnTagVideo}, AudioTags: ag.Audio, VideoTags: ag.Video}
		for _, ser := range sonarrLibrary {
			for _, e := range ser.Eps {
				sonarrImport(t, s, rule, f, ser, e)
			}
		}
		if after := fmt.Sprint(f.final()); after != before {
			t.Errorf("tagged=%v: tags changed without episode data:\n before %s\n after  %s", tagged, before, after)
		}
	}
}

// The series list can lag the import. The imported episode then counts
// from the event, so a 720p import into a 1080p/4K series adds 720p.
func TestSonarrParity_ListLagsImport(t *testing.T) {
	f := newFakeSonarr(t, sonarrLabels(), false)
	f.hideFile = 203
	s := newSonarrServer(t, f)
	ag := sonarrAggs()[0] // all-occurring
	rule := &core.WebhookRule{ID: "rule-s", InstanceID: "sonarr-1", AppType: "sonarr",
		Functions: []core.WebhookFunction{core.WebhookFnTagVideo}, VideoTags: ag.Video}
	ser := sonarrLibrary[1] // mixed-resolution: 201 1080p, 202 4K HDR10, 203 720p
	sonarrImport(t, s, rule, f, ser, ser.Eps[2])
	got := f.final()[ser.ID]
	for _, want := range []string{"720p", "1080p", "2160p"} {
		if !contains(got, want) {
			t.Errorf("series tags %v, missing %q", got, want)
		}
	}
}
