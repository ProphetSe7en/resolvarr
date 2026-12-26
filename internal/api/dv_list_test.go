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

	"resolvarr/internal/arr"
	"resolvarr/internal/core"
	"resolvarr/internal/core/dvdetect"
	"resolvarr/internal/core/engine"
)

func TestParseDvList_ExportJSON(t *testing.T) {
	in := `{"type":"resolvarr-dv-list","version":1,"movies":[
		{"tmdbId":603,"title":"Movie A","year":1999,"layer":"fel","releaseGroup":"GRP","file":"a.mkv"},
		{"tmdbId":"604","title":"Movie B","year":"2003","layer":"MEL"}]}`
	got, err := parseDvList(in)
	if err != nil {
		t.Fatal(err)
	}
	want := []dvListEntry{
		{TmdbID: 603, Title: "Movie A", Year: 1999, Layer: "fel"},
		{TmdbID: 604, Title: "Movie B", Year: 2003, Layer: "mel"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row %d: got %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestParseDvList_PlainArray(t *testing.T) {
	got, err := parseDvList(`[{"tmdbId":1,"layer":"fel"}]`)
	if err != nil || len(got) != 1 || got[0].TmdbID != 1 {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestParseDvList_CSV(t *testing.T) {
	in := "\ufefftmdb_id,title,year,layer,release_group,file\r\n" +
		"603,\"Movie, With Comma\",1999,FEL,GRP,a.mkv\r\n" +
		"bad,Junk,2000,fel,,\r\n" +
		"605,No layer,2001,dv,,\r\n" +
		"606,Short row\r\n" +
		"607,Mel one,2002,mel,,\r\n"
	got, err := parseDvList(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("want 2 valid rows, got %+v", got)
	}
	if got[0].Title != "Movie, With Comma" || got[0].Layer != "fel" || got[1].TmdbID != 607 {
		t.Errorf("got %+v", got)
	}
}

func TestParseDvList_CSVHeaderVariants(t *testing.T) {
	got, err := parseDvList("Layer,TMDB ID\nmel,42\n")
	if err != nil || len(got) != 1 || got[0].TmdbID != 42 || got[0].Layer != "mel" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestParseDvList_Errors(t *testing.T) {
	for name, in := range map[string]string{
		"empty":        "  ",
		"bad json":     `{"movies":[`,
		"no columns":   "title,year\nA,2000\n",
		"no valid row": "tmdb_id,layer\n0,fel\n5,hdr\n",
	} {
		if _, err := parseDvList(in); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

func TestParseDvList_DuplicateKeepsFEL(t *testing.T) {
	got, err := parseDvList("tmdb_id,layer\n9,mel\n9,fel\n9,mel\n")
	if err != nil || len(got) != 1 || got[0].Layer != "fel" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestParseDvList_TitleCleaned(t *testing.T) {
	long := strings.Repeat("x", 500)
	got, err := parseDvList(`[{"tmdbId":1,"layer":"fel","title":"a\u0000b\nc` + long + `"}]`)
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(got[0].Title, "\x00\n") {
		t.Errorf("control characters kept: %q", got[0].Title)
	}
	if len(got[0].Title) > dvListMaxTitle {
		t.Errorf("title not cut: %d chars", len(got[0].Title))
	}
}

// dvItem builds a Radarr movie. hdr "" means a file Radarr reports
// without Dolby Vision; noFile leaves the movie without a file.
func dvItem(id, tmdb int, title, hdr string, noFile bool) arr.Item {
	it := arr.Item{ID: id, TmdbID: tmdb, Title: title, Year: 2000 + id}
	if noFile {
		return it
	}
	it.MovieFile = &arr.MovieFile{ID: id * 10, RelativePath: title + ".mkv", ReleaseGroup: "GRP",
		MediaInfo: &arr.MediaInfo{VideoDynamicRangeType: hdr, VideoCodec: "x265"}}
	return it
}

func fel() dvOutcome {
	return dvOutcome{found: true, status: "cached", detail: engine.DvDetail{Profile: 7, Layer: "fel"}}
}
func mel() dvOutcome {
	return dvOutcome{found: true, status: "extracted", detail: engine.DvDetail{Profile: 7, Layer: "mel"}}
}
func p81() dvOutcome {
	return dvOutcome{found: true, status: "cached", detail: engine.DvDetail{Profile: 8, CompatID: 1}}
}

func TestDvListBuildExport(t *testing.T) {
	items := []arr.Item{
		dvItem(1, 101, "Zeta", "DV HDR10", false),
		dvItem(2, 102, "alpha", "DV HDR10", false),
		dvItem(3, 103, "Beta", "DV HDR10", false),
		dvItem(4, 104, "Gamma", "DV HDR10", false),
		dvItem(5, 105, "Delta", "DV", false),
	}
	items[0].MovieFile.RelativePath = "Sub/Zeta.mkv"
	outcomes := map[int]dvOutcome{
		0: fel(),
		1: mel(),
		2: p81(),
		3: {status: "failed", reason: "boom"},
		4: {found: true, status: "cached", detail: engine.DvDetail{Profile: 7}}, // layer unknown
	}
	got := dvListBuildExport(items, outcomes)
	if len(got) != 2 {
		t.Fatalf("want FEL and MEL only, got %+v", got)
	}
	if got[0].Title != "alpha" || got[0].Layer != "mel" || got[1].Title != "Zeta" || got[1].Layer != "fel" {
		t.Errorf("order or layers wrong: %+v", got)
	}
	if got[1].File != "Zeta.mkv" || got[1].ReleaseGroup != "GRP" || got[1].TmdbID != 101 {
		t.Errorf("details wrong: %+v", got[1])
	}
}

func TestDvListCompare(t *testing.T) {
	items := []arr.Item{
		dvItem(1, 201, "Has FEL", "DV HDR10", false),
		dvItem(2, 202, "Has MEL, list FEL", "DV HDR10", false),
		dvItem(3, 203, "Has MEL, list MEL", "DV HDR10", false),
		dvItem(4, 204, "Profile 8", "DV HDR10", false),
		dvItem(5, 205, "No DV", "HDR10", false),
		dvItem(6, 206, "No file", "", true),
		dvItem(7, 207, "Unreadable", "DV HDR10", false),
		dvItem(8, 208, "Has FEL, list MEL", "DV HDR10", false),
		dvItem(9, 209, "Not analysed", "", false),
		dvItem(10, 999, "Not on list", "DV HDR10", false),
	}
	items[8].MovieFile.MediaInfo = nil
	outcomes := map[int]dvOutcome{
		0: fel(), 1: mel(), 2: mel(), 3: p81(),
		6: {status: "failed", reason: "unreachable"},
		7: fel(),
	}
	list := []dvListEntry{
		{TmdbID: 201, Layer: "fel"}, {TmdbID: 202, Layer: "fel"}, {TmdbID: 203, Layer: "mel"},
		{TmdbID: 204, Layer: "fel"}, {TmdbID: 205, Layer: "mel"}, {TmdbID: 206, Layer: "fel"},
		{TmdbID: 207, Layer: "fel"}, {TmdbID: 208, Layer: "mel"}, {TmdbID: 209, Layer: "fel"},
		{TmdbID: 300, Title: "Not in Radarr", Year: 2010, Layer: "fel"},
	}
	up, miss, have, na := dvListCompare(list, items, outcomes, false)

	titles := func(rows []dvListCompareRow) map[string]string {
		m := map[string]string{}
		for _, r := range rows {
			m[r.Title] = r.Current
		}
		return m
	}
	wantUp := map[string]string{
		"Has MEL, list FEL": "MEL", "Profile 8": "Profile 8.1",
		"No DV": "No Dolby Vision", "No file": "No file",
	}
	gotUp := titles(up)
	if len(gotUp) != len(wantUp) {
		t.Errorf("upgrade = %v, want %v", gotUp, wantUp)
	}
	for k, v := range wantUp {
		if gotUp[k] != v {
			t.Errorf("upgrade[%q] = %q, want %q", k, gotUp[k], v)
		}
	}
	gotHave := titles(have)
	if len(gotHave) != 3 || gotHave["Has FEL"] != "FEL" || gotHave["Has MEL, list MEL"] != "MEL" || gotHave["Has FEL, list MEL"] != "FEL" {
		t.Errorf("have = %v", gotHave)
	}
	if len(miss) != 1 || miss[0].Title != "Not in Radarr" || miss[0].RadarrID != 0 || miss[0].Year != 2010 {
		t.Errorf("missing = %+v", miss)
	}
	if len(na) != 1 || na[0].Title != "Not analysed" {
		t.Errorf("not analysed = %+v", na)
	}
	for _, r := range up {
		if r.RadarrID == 0 {
			t.Errorf("upgrade row without Radarr id: %+v", r)
		}
	}
}

// TestRunDvList_EndToEnd runs export and compare against a fake Radarr,
// with every file in the DV cache so no tool runs, and checks that
// nothing but the movie list is requested from Radarr (read-only).
func TestRunDvList_EndToEnd(t *testing.T) {
	dir := t.TempDir()
	mkFile := func(name string) (string, int64, int64) {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
		info, _ := os.Stat(p)
		return p, info.Size(), info.ModTime().Unix()
	}
	type file struct {
		id    int
		path  string
		size  int64
		mtime int64
	}
	var files []file
	for i, n := range []string{"a.mkv", "b.mkv", "c.mkv"} {
		p, sz, mt := mkFile(n)
		files = append(files, file{id: 100 + i, path: p, size: sz, mtime: mt})
	}

	movies := []map[string]any{}
	for i, f := range files {
		movies = append(movies, map[string]any{
			"id": i + 1, "tmdbId": 500 + i, "title": []string{"Alpha", "Beta", "Gamma"}[i], "year": 2001 + i,
			"movieFile": map[string]any{
				"id": f.id, "relativePath": filepath.Base(f.path), "path": f.path, "size": f.size,
				"releaseGroup": "GRP", "mediaInfo": map[string]any{"videoDynamicRangeType": "DV HDR10", "videoCodec": "x265"},
			},
		})
	}
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		if r.Method == http.MethodGet && r.URL.Path == "/api/v3/movie" {
			_ = json.NewEncoder(w).Encode(movies)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)

	toolsDir := t.TempDir()
	for _, n := range []string{"dovi_tool", "ffmpeg"} {
		if err := os.WriteFile(filepath.Join(toolsDir, n), []byte("x"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	cache, err := dvdetect.LoadCache(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cache.Put(files[0].id, files[0].size, files[0].mtime, "1.0", engine.DvDetail{Profile: 7, Layer: "fel"}, true)
	cache.Put(files[1].id, files[1].size, files[1].mtime, "1.0", engine.DvDetail{Profile: 7, Layer: "mel"}, true)
	cache.Put(files[2].id, files[2].size, files[2].mtime, "1.0", engine.DvDetail{Profile: 8, CompatID: 1}, true)

	s := &Server{App: &core.App{HTTPClient: srv.Client()}, DvCache: cache}
	s.DvTools = dvdetect.Tools{Dir: toolsDir, VersionFn: func(ctx context.Context, bin, flag string) (string, error) { return "1.0", nil }}
	inst := &core.Instance{ID: "r", Name: "Radarr", Type: "radarr", URL: srv.URL, APIKey: "k"}

	exp, apiErr := s.runDvList(context.Background(), core.Config{}, inst, dvListRequest{Op: dvListOpExport}, nil)
	if apiErr != nil {
		t.Fatalf("export: %v", apiErr.Message)
	}
	if exp.Checked != 3 || len(exp.Movies) != 2 || exp.Movies[0].Title != "Alpha" || exp.Movies[1].Layer != "mel" {
		t.Errorf("export = %+v", exp)
	}

	list := []dvListEntry{{TmdbID: 500, Layer: "fel"}, {TmdbID: 501, Layer: "fel"}, {TmdbID: 900, Title: "Elsewhere", Layer: "fel"}}
	cmp, apiErr := s.runDvList(context.Background(), core.Config{}, inst, dvListRequest{Op: dvListOpCompare}, list)
	if apiErr != nil {
		t.Fatalf("compare: %v", apiErr.Message)
	}
	// Only the two movies on the list are looked at.
	if cmp.Checked != 2 || len(cmp.Have) != 1 || len(cmp.Upgrade) != 1 || len(cmp.Missing) != 1 {
		t.Errorf("compare = %+v", cmp)
	}
	if cmp.Upgrade[0].Current != "MEL" || cmp.Missing[0].Title != "Elsewhere" {
		t.Errorf("compare rows = %+v / %+v", cmp.Upgrade, cmp.Missing)
	}

	for _, p := range paths {
		if p != "GET /api/v3/movie" {
			t.Errorf("unexpected Radarr request %s; the list must only read", p)
		}
	}
	if s.DvScanState != nil {
		t.Error("DV slot not released")
	}
}

func TestRunDvList_SlotBusy(t *testing.T) {
	toolsDir := t.TempDir()
	for _, n := range []string{"dovi_tool", "ffmpeg"} {
		_ = os.WriteFile(filepath.Join(toolsDir, n), []byte("x"), 0o700)
	}
	s := &Server{App: &core.App{}}
	s.DvTools = dvdetect.Tools{Dir: toolsDir, VersionFn: func(ctx context.Context, bin, flag string) (string, error) { return "1.0", nil }}
	s.DvScanState = &DvScanState{}
	_, apiErr := s.runDvList(context.Background(), core.Config{}, &core.Instance{Type: "radarr"}, dvListRequest{Op: dvListOpExport}, nil)
	if apiErr == nil || apiErr.Status != 429 {
		t.Fatalf("want 429, got %+v", apiErr)
	}
}

// The files the page builds (dv-list.js) must read back in: the CSV
// with every detail column, and the JSON document.
func TestParseDvList_RoundTripFromPage(t *testing.T) {
	csvOut := "tmdb_id,title,year,layer,release_group,file\r\n" +
		"1,\"'=Evil, \"\"quoted\"\"\",2000,fel,G,a.mkv\r\n" +
		"2,B,,mel,,\r\n"
	got, err := parseDvList(csvOut)
	if err != nil || len(got) != 2 || got[0].TmdbID != 1 || got[0].Layer != "fel" || got[1].Year != 0 {
		t.Fatalf("csv: %+v, %v", got, err)
	}
	jsonOut := `{
  "type": "resolvarr-dv-list",
  "version": 1,
  "created": "2026-01-02",
  "movies": [
    { "tmdbId": 1, "title": "A", "year": 2000, "layer": "fel", "releaseGroup": "G", "file": "a.mkv" }
  ]
}`
	got, err = parseDvList(jsonOut)
	if err != nil || len(got) != 1 || got[0].Title != "A" {
		t.Fatalf("json: %+v, %v", got, err)
	}
}

// A cancelled run returns an error, never a partial list.
func TestRunDvList_Cancelled(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{})
	}))
	t.Cleanup(srv.Close)
	toolsDir := t.TempDir()
	for _, n := range []string{"dovi_tool", "ffmpeg"} {
		_ = os.WriteFile(filepath.Join(toolsDir, n), []byte("x"), 0o700)
	}
	s := &Server{App: &core.App{HTTPClient: srv.Client()}}
	s.DvTools = dvdetect.Tools{Dir: toolsDir, VersionFn: func(ctx context.Context, bin, flag string) (string, error) { return "1.0", nil }}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	resp, apiErr := s.runDvList(ctx, core.Config{}, &core.Instance{Type: "radarr", URL: srv.URL}, dvListRequest{Op: dvListOpExport}, nil)
	if resp != nil || apiErr == nil || apiErr.Status != 499 {
		t.Fatalf("want 499 and no result, got %+v / %+v", resp, apiErr)
	}
	if s.DvScanState != nil {
		t.Error("DV slot not released")
	}
}

func TestDvListCompare_Profile7UnknownLayer(t *testing.T) {
	items := []arr.Item{dvItem(1, 1, "P7", "DV HDR10", false)}
	out := map[int]dvOutcome{0: {found: true, status: "cached", detail: engine.DvDetail{Profile: 7}}}
	up, _, have, na := dvListCompare([]dvListEntry{{TmdbID: 1, Layer: "fel"}}, items, out, false)
	if len(up) != 0 || len(have) != 0 || len(na) != 1 {
		t.Fatalf("want it under could not be checked: up=%v have=%v na=%v", up, have, na)
	}
}

func TestParseDvList_OddJSONTypes(t *testing.T) {
	got, err := parseDvList(`[{"tmdbId":1,"layer":"fel","title":42},{"tmdbId":2,"layer":"mel","title":"A‮B"}]`)
	if err != nil || len(got) != 2 {
		t.Fatalf("got %+v, %v", got, err)
	}
	if got[0].Title != "" || got[1].Title != "AB" {
		t.Errorf("titles = %q, %q", got[0].Title, got[1].Title)
	}
}
