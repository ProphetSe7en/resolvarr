package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"resolvarr/internal/core"
)

// hardlinkTree builds a download folder and a media folder under one
// root, like /data/.torrents and /data/media on a real server.
func hardlinkTree(t *testing.T) (root, src, dst string) {
	t.Helper()
	root = t.TempDir()
	srcDir := filepath.Join(root, ".torrents", "movies", "Movie.2024.2160p-GRP")
	dstDir := filepath.Join(root, "media", "movies", "Movie (2024)")
	for _, d := range []string{srcDir, dstDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	src = filepath.Join(srcDir, "Movie.2024.2160p-GRP.mkv")
	dst = filepath.Join(dstDir, "Movie (2024).mkv")
	if err := os.WriteFile(src, []byte("video bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root, src, dst
}

func TestCompareImportedFile(t *testing.T) {
	t.Run("hardlinked", func(t *testing.T) {
		_, src, dst := hardlinkTree(t)
		if err := os.Link(src, dst); err != nil {
			t.Fatal(err)
		}
		if v, _ := compareImportedFile(dst, src); v != hardlinkLinked {
			t.Errorf("verdict = %v, want linked", v)
		}
	})
	t.Run("copied", func(t *testing.T) {
		_, src, dst := hardlinkTree(t)
		if err := os.WriteFile(dst, []byte("video bytes"), 0o644); err != nil {
			t.Fatal(err)
		}
		if v, _ := compareImportedFile(dst, src); v != hardlinkCopied {
			t.Errorf("verdict = %v, want copied", v)
		}
	})
	t.Run("download gone, folders still there", func(t *testing.T) {
		_, src, dst := hardlinkTree(t)
		if err := os.WriteFile(dst, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(filepath.Dir(src)); err != nil {
			t.Fatal(err)
		}
		if v, _ := compareImportedFile(dst, src); v != hardlinkSourceGone {
			t.Errorf("verdict = %v, want source gone", v)
		}
	})
	t.Run("download folder not mounted", func(t *testing.T) {
		root, src, dst := hardlinkTree(t)
		if err := os.WriteFile(dst, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(filepath.Join(root, ".torrents")); err != nil {
			t.Fatal(err)
		}
		if v, _ := compareImportedFile(dst, src); v != hardlinkNoDownloadFolder {
			t.Errorf("verdict = %v, want no download folder", v)
		}
	})
	t.Run("imported file unreadable", func(t *testing.T) {
		_, src, dst := hardlinkTree(t)
		if v, _ := compareImportedFile(dst, src); v != hardlinkUnreadable {
			t.Errorf("verdict = %v, want unreadable", v)
		}
	})
}

func TestSharedRoot(t *testing.T) {
	cases := []struct{ a, b, want string }{
		{"/data/media/movies/x/f.mkv", "/data/.torrents/movies/y/f.mkv", "/data"},
		{"/movies/x/f.mkv", "/downloads/y/f.mkv", "/"},
		{"/data/media/x/f.mkv", "/data/media/y/f.mkv", "/data/media"},
	}
	for _, c := range cases {
		if got := sharedRoot(c.a, c.b); got != c.want {
			t.Errorf("sharedRoot(%q, %q) = %q, want %q", c.a, c.b, got, c.want)
		}
	}
}

// hardlinkSetup is a server with one Radarr whose media management
// endpoint answers with the given body (empty: HTTP 500). The Radarr
// paths are /data/...; the path mapping points them at root.
func hardlinkSetup(t *testing.T, root, settingsBody string) (*Server, *core.WebhookRule, *int) {
	t.Helper()
	calls := new(int)
	arrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v3/config/mediamanagement" {
			t.Errorf("unexpected Arr call %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
			return
		}
		*calls++
		if settingsBody == "" {
			w.WriteHeader(500)
			return
		}
		_, _ = w.Write([]byte(settingsBody))
	}))
	t.Cleanup(arrSrv.Close)

	store := core.NewConfigStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *core.Config) {
		c.Instances = []core.Instance{{
			ID: "r1", Name: "Radarr", Type: "radarr", URL: arrSrv.URL, APIKey: "k",
			PathMappings: []core.PathMapping{{From: "/data", To: root}},
		}}
	}); err != nil {
		t.Fatal(err)
	}
	s := &Server{App: &core.App{Config: store, HTTPClient: arrSrv.Client()}}
	rule := &core.WebhookRule{ID: "w1", AppType: "radarr", InstanceID: "r1"}
	return s, rule, calls
}

func hardlinkEvent(t *testing.T, path, sourcePath string) []byte {
	t.Helper()
	file := map[string]any{"id": 7, "path": path, "relativePath": "Movie (2024).mkv"}
	if sourcePath != "" {
		file["sourcePath"] = sourcePath
	}
	b, err := json.Marshal(map[string]any{
		"eventType": "Download",
		"movie":     map[string]any{"id": 42, "title": "Movie", "year": 2024},
		"movieFile": file,
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

const (
	hlDst = "/data/media/movies/Movie (2024)/Movie (2024).mkv"
	hlSrc = "/data/.torrents/movies/Movie.2024.2160p-GRP/Movie.2024.2160p-GRP.mkv"
)

func TestDispatchHardlinkCheck_Hardlinked(t *testing.T) {
	root, src, dst := hardlinkTree(t)
	if err := os.Link(src, dst); err != nil {
		t.Fatal(err)
	}
	s, rule, calls := hardlinkSetup(t, root, `{"copyUsingHardlinks":true}`)
	env := &connectEventEnvelope{EventType: "Download"}
	res := s.dispatchHardlinkCheck(context.Background(), rule, s.App.Config.Get(), env, hardlinkEvent(t, hlDst, hlSrc))
	if !res.OK || res.Changed || res.Warning {
		t.Fatalf("want OK, no change, no warning, got %+v", res)
	}
	if !strings.HasPrefix(res.Summary, "hardlinked") {
		t.Errorf("Summary = %q", res.Summary)
	}
	if *calls != 0 {
		t.Errorf("a hardlinked import must not ask Radarr anything, got %d calls", *calls)
	}
}

func TestDispatchHardlinkCheck_CopiedReasons(t *testing.T) {
	cases := []struct {
		name     string
		settings string
		want     string
	}{
		{"hardlinks off", `{"copyUsingHardlinks":false}`, "Hardlinks are off in Radarr"},
		{"hardlinks on", `{"copyUsingHardlinks":true}`, "Hardlinks are on in Radarr, but making the link failed"},
		{"setting unreadable", "", "Either hardlinks are off in Radarr"},
		{"field missing", `{}`, "Either hardlinks are off in Radarr"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root, _, dst := hardlinkTree(t)
			if err := os.WriteFile(dst, []byte("video bytes"), 0o644); err != nil {
				t.Fatal(err)
			}
			s, rule, _ := hardlinkSetup(t, root, c.settings)
			env := &connectEventEnvelope{EventType: "Download"}
			res := s.dispatchHardlinkCheck(context.Background(), rule, s.App.Config.Get(), env, hardlinkEvent(t, hlDst, hlSrc))
			if !res.OK || !res.Warning || res.Changed {
				t.Fatalf("want OK and a warning, not a change, got %+v", res)
			}
			d, ok := res.Detail.(HardlinkDetail)
			if !ok {
				t.Fatalf("Detail = %T, want HardlinkDetail", res.Detail)
			}
			if !strings.HasPrefix(d.Reason, c.want) {
				t.Errorf("Reason = %q, want prefix %q", d.Reason, c.want)
			}
			if d.File != "Movie (2024).mkv" || d.Size != int64(len("video bytes")) {
				t.Errorf("File/Size = %q/%d", d.File, d.Size)
			}
		})
	}
}

func TestDispatchHardlinkCheck_Skips(t *testing.T) {
	root, src, dst := hardlinkTree(t)
	if err := os.WriteFile(dst, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, rule, calls := hardlinkSetup(t, root, `{"copyUsingHardlinks":true}`)
	cfg := s.App.Config.Get()

	res := s.dispatchHardlinkCheck(context.Background(), rule, cfg, &connectEventEnvelope{EventType: "Grab"}, hardlinkEvent(t, hlDst, hlSrc))
	if !res.OK || res.Warning || res.Summary != "skipped (not a Download event)" {
		t.Errorf("Grab: %+v", res)
	}
	env := &connectEventEnvelope{EventType: "Download"}
	res = s.dispatchHardlinkCheck(context.Background(), rule, cfg, env, hardlinkEvent(t, hlDst, ""))
	if !res.OK || res.Warning || !strings.Contains(res.Summary, "does not say where the file came from") {
		t.Errorf("no sourcePath: %+v", res)
	}
	// Usenet: the download is unpacked and deleted.
	if err := os.Remove(src); err != nil {
		t.Fatal(err)
	}
	res = s.dispatchHardlinkCheck(context.Background(), rule, cfg, env, hardlinkEvent(t, hlDst, hlSrc))
	if !res.OK || res.Warning || !strings.Contains(res.Summary, "downloaded file is gone") {
		t.Errorf("source gone: %+v", res)
	}
	if *calls != 0 {
		t.Errorf("skips must not ask Radarr anything, got %d calls", *calls)
	}
}

func TestDispatchHardlinkCheck_MissingMounts(t *testing.T) {
	t.Run("media folder", func(t *testing.T) {
		root, _, _ := hardlinkTree(t)
		s, rule, _ := hardlinkSetup(t, root, `{"copyUsingHardlinks":true}`)
		env := &connectEventEnvelope{EventType: "Download"}
		res := s.dispatchHardlinkCheck(context.Background(), rule, s.App.Config.Get(), env, hardlinkEvent(t, hlDst, hlSrc))
		if res.OK || !strings.Contains(res.Summary, "Mount the media folder") {
			t.Errorf("got %+v", res)
		}
	})
	t.Run("download folder", func(t *testing.T) {
		root, _, dst := hardlinkTree(t)
		if err := os.WriteFile(dst, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(filepath.Join(root, ".torrents")); err != nil {
			t.Fatal(err)
		}
		s, rule, _ := hardlinkSetup(t, root, `{"copyUsingHardlinks":true}`)
		env := &connectEventEnvelope{EventType: "Download"}
		res := s.dispatchHardlinkCheck(context.Background(), rule, s.App.Config.Get(), env, hardlinkEvent(t, hlDst, hlSrc))
		if res.OK || !strings.Contains(res.Summary, "can't see the download folder") {
			t.Errorf("got %+v", res)
		}
	})
}

func TestHardlinkNotification(t *testing.T) {
	results := []functionResult{{
		Function: core.WebhookFnHardlinkCheck, OK: true, Warning: true,
		Detail: HardlinkDetail{File: "Movie (2024).mkv", Size: 3 << 30, Reason: "Hardlinks are off in Radarr."},
	}}
	title := composeTitle(core.WebhookEventDownload, results, "Movie", "2024", nil)
	if !strings.Contains(title, "Copied, not hardlinked") {
		t.Errorf("title = %q", title)
	}
	fields := composeFields(core.WebhookEventDownload, results, nil, "Radarr", "", "", "")
	var names []string
	for _, f := range fields {
		names = append(names, f.Name+"="+f.Value)
	}
	joined := strings.Join(names, "\n")
	for _, want := range []string{"Copied file=Movie (2024).mkv", "Size=3.00 GiB", "Why=Hardlinks are off in Radarr."} {
		if !strings.Contains(joined, want) {
			t.Errorf("fields missing %q:\n%s", want, joined)
		}
	}
	// A hardlinked import is no warning and sends nothing.
	results[0].Warning = false
	if f := composeFields(core.WebhookEventDownload, results, nil, "Radarr", "", "", ""); len(f) != 0 {
		t.Errorf("hardlinked import produced fields: %+v", f)
	}
}

func hardlinkEventFrom(t *testing.T, client, downloadID string) []byte {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(hardlinkEvent(t, hlDst, hlSrc), &m); err != nil {
		t.Fatal(err)
	}
	m["downloadClientType"] = client
	m["downloadId"] = downloadID
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestDispatchHardlinkCheck_UsenetSkipped(t *testing.T) {
	// Only the torrent folder exists in this tree; a Usenet import must
	// not turn into a "mount the download folder" error.
	root, _, dst := hardlinkTree(t)
	if err := os.WriteFile(dst, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, rule, calls := hardlinkSetup(t, root, `{"copyUsingHardlinks":true}`)
	env := &connectEventEnvelope{EventType: "Download"}
	for _, client := range []string{"SABnzbd", "NZBGet", "UsenetBlackhole"} {
		res := s.dispatchHardlinkCheck(context.Background(), rule, s.App.Config.Get(), env, hardlinkEventFrom(t, client, "SABnzbd_nzo_1"))
		if !res.OK || res.Warning || !strings.Contains(res.Summary, "Usenet") {
			t.Errorf("%s: %+v", client, res)
		}
	}
	if *calls != 0 {
		t.Errorf("Usenet skips must not ask Radarr anything, got %d calls", *calls)
	}
}

func TestDispatchHardlinkCheck_OneWarningPerDownload(t *testing.T) {
	hardlinkReports = &hardlinkReportLog{}
	t.Cleanup(func() { hardlinkReports = &hardlinkReportLog{} })
	root, _, dst := hardlinkTree(t)
	if err := os.WriteFile(dst, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, rule, calls := hardlinkSetup(t, root, `{"copyUsingHardlinks":false}`)
	env := &connectEventEnvelope{EventType: "Download"}
	cfg := s.App.Config.Get()
	first := s.dispatchHardlinkCheck(context.Background(), rule, cfg, env, hardlinkEventFrom(t, "qBittorrent", "ABC123"))
	second := s.dispatchHardlinkCheck(context.Background(), rule, cfg, env, hardlinkEventFrom(t, "qBittorrent", "abc123"))
	other := s.dispatchHardlinkCheck(context.Background(), rule, cfg, env, hardlinkEventFrom(t, "qBittorrent", "DEF456"))
	if !first.Warning || second.Warning || !other.Warning {
		t.Errorf("warnings: first=%v second=%v other=%v", first.Warning, second.Warning, other.Warning)
	}
	if !strings.HasPrefix(second.Summary, "skipped") || !strings.Contains(second.Summary, "already given") {
		t.Errorf("second Summary = %q", second.Summary)
	}
	if *calls != 2 {
		t.Errorf("Radarr asked %d times, want 2 (once per reported download)", *calls)
	}
	// After the window the same download is reported again.
	if !hardlinkReports.firstReport("r1", "ABC123", time.Now().Add(hardlinkReportWindow+time.Minute)) {
		t.Error("an old report should not keep a download quiet forever")
	}
}

func TestDownloadFolderVisible_SourceInSharedRoot(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "media", "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(root, "media", "x", "f.mkv")
	src := filepath.Join(root, "media", "f.mkv") // gone, sat next to the media folders
	if !downloadFolderVisible(dst, src) {
		t.Error("a download that sat in the shared folder is gone, not unmounted")
	}
}

func TestHardlinkMountErrorReachesHistory(t *testing.T) {
	root, _, _ := hardlinkTree(t)
	s, rule, _ := hardlinkSetup(t, root, `{"copyUsingHardlinks":true}`)
	env := &connectEventEnvelope{EventType: "Download"}
	res := s.dispatchHardlinkCheck(context.Background(), rule, s.App.Config.Get(), env, hardlinkEvent(t, hlDst, hlSrc))
	run := buildWebhookRuleRun(env, nil, time.Now(), []functionResult{res})
	if !strings.Contains(run.Summary, "Mount the media folder") {
		t.Errorf("History summary hides the advice: %q", run.Summary)
	}
}

func TestHardlinkWarningOnRuleRun(t *testing.T) {
	env := &connectEventEnvelope{EventType: "Download"}
	run := buildWebhookRuleRun(env, nil, time.Now(), []functionResult{{Function: core.WebhookFnHardlinkCheck, OK: true, Warning: true, Summary: "copied, not hardlinked: x"}})
	if !run.Warning || run.Changed || run.Status != "ok" {
		t.Errorf("run = %+v", run)
	}
}
