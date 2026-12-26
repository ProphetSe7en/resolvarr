package api

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"resolvarr/internal/arr"
	"resolvarr/internal/core"
	"resolvarr/internal/core/dvdetect"
)

// dv_list.go: the FEL/MEL list.
//
// Export reads the Dolby Vision files of one Radarr instance and returns
// every movie whose file is profile 7 with a full (FEL) or minimal (MEL)
// enhancement layer. The browser turns that into a CSV or JSON file with
// the details the user picks, so the file can be shared.
//
// Compare takes a list someone else exported and sorts its movies into
// what this library already has in FEL or MEL, what it has without it
// (an upgrade to look for), and what Radarr does not have at all.
//
// Both only read. Nothing here sets or removes a tag or changes anything
// in Radarr. The layer always comes from the file itself (through the DV
// cache, which is keyed on the file's id, size and change time, so a
// replaced file is read again), never from tags, which can be edited by
// hand.

const (
	dvListOpExport  = "export"
	dvListOpCompare = "compare"

	// dvListMaxEntries caps how many movies an imported list may hold.
	dvListMaxEntries = 20000
	// dvListMaxTitle caps the length of a title kept from an imported
	// list. Titles are only shown, never used for anything else.
	dvListMaxTitle = 200
	// dvListMaxBody caps the request: the same as a run started through
	// /api/runs, so the direct endpoint can't be sent more.
	dvListMaxBody = 1 << 20
)

type dvListRequest struct {
	InstanceID string `json:"instanceId"`
	Op         string `json:"op"`
	// ReadAgain ignores the DV cache and reads every file again. What
	// it finds still refreshes the cache.
	ReadAgain bool `json:"readAgain"`
	// List is the text of the file to compare against (CSV or JSON).
	List string `json:"list,omitempty"`
}

// dvListMovie is one movie of an export.
type dvListMovie struct {
	TmdbID       int    `json:"tmdbId"`
	Title        string `json:"title"`
	Year         int    `json:"year,omitempty"`
	Layer        string `json:"layer"` // "fel" | "mel"
	ReleaseGroup string `json:"releaseGroup,omitempty"`
	File         string `json:"file,omitempty"`
}

// dvListEntry is one movie read from an imported list. Only these
// fields are kept: anything else in the file (file names, release
// groups) is ignored.
type dvListEntry struct {
	TmdbID int    `json:"tmdbId"`
	Title  string `json:"title,omitempty"`
	Year   int    `json:"year,omitempty"`
	Layer  string `json:"layer"`
}

// dvListCompareRow is one movie in a compare result.
type dvListCompareRow struct {
	TmdbID    int    `json:"tmdbId"`
	Title     string `json:"title"`
	Year      int    `json:"year,omitempty"`
	ListLayer string `json:"listLayer"`
	// Current describes what this library has: "FEL", "MEL",
	// "Profile 8.1", "No Dolby Vision", "No file", ... Empty for
	// movies Radarr does not have.
	Current string `json:"current,omitempty"`
	// RadarrID is set when Radarr has the movie.
	RadarrID int `json:"radarrId,omitempty"`
}

type dvListUnread struct {
	Title  string `json:"title"`
	Year   int    `json:"year,omitempty"`
	Reason string `json:"reason"`
}

type dvListResponse struct {
	Op       string           `json:"op"`
	Instance scanInstanceInfo `json:"instance"`
	// Checked is how many files were looked at (read or from the cache).
	Checked int `json:"checked"`
	// Unread lists files that could not be read; they are left out of
	// the result rather than guessed.
	Unread []dvListUnread `json:"unread,omitempty"`

	// Export
	Movies []dvListMovie `json:"movies,omitempty"`

	// Compare
	ListCount int                `json:"listCount,omitempty"`
	Upgrade   []dvListCompareRow `json:"upgrade,omitempty"`
	Missing   []dvListCompareRow `json:"missing,omitempty"`
	Have      []dvListCompareRow `json:"have,omitempty"`
}

func (s *Server) handleDvListRun(w http.ResponseWriter, r *http.Request) {
	var req dvListRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, dvListMaxBody)).Decode(&req); err != nil {
		writeError(w, 400, "invalid body or list too large")
		return
	}
	if req.Op != dvListOpExport && req.Op != dvListOpCompare {
		writeError(w, 400, "op must be export or compare")
		return
	}
	if req.InstanceID == "" {
		writeError(w, 400, "instanceId is required")
		return
	}
	inst := findInstanceByID(s.App.Config.Get(), req.InstanceID)
	if inst == nil {
		writeError(w, 404, "instance not found")
		return
	}
	if inst.Type != "radarr" {
		writeError(w, 400, "The FEL/MEL list works with Radarr only. Pick a Radarr instance")
		return
	}
	var list []dvListEntry
	if req.Op == dvListOpCompare {
		var err error
		list, err = parseDvList(req.List)
		if err != nil {
			writeError(w, 400, err.Error())
			return
		}
	}
	resp, apiErr := s.runDvList(r.Context(), s.App.Config.Get(), inst, req, list)
	if apiErr != nil {
		if apiErr.Status == 429 {
			w.Header().Set("Retry-After", "60")
		}
		writeError(w, apiErr.Status, apiErr.Message)
		return
	}
	writeJSON(w, resp)
}

// runDvList reads the files the request needs and builds the export or
// the compare result. It takes the DV scan slot, so it never runs at the
// same time as a Dolby Vision scan (both use ffmpeg and dovi_tool).
func (s *Server) runDvList(parentCtx context.Context, cfg core.Config, inst *core.Instance, req dvListRequest, list []dvListEntry) (*dvListResponse, *apiError) {
	if s.DvTools.Dir == "" {
		return nil, newAPIError(400, "DV detail tools not configured; re-deploy with /config writeable")
	}
	toolsCtx, toolsCancel := context.WithTimeout(parentCtx, 5*time.Second)
	state := s.DvTools.Status(toolsCtx)
	toolsCancel()
	if !state.Installed {
		return nil, newAPIError(400, "The Dolby Vision tools (ffmpeg and dovi_tool) are not reachable, so files can't be read. Check the container log.")
	}

	ctx, cancel := context.WithTimeout(parentCtx, DvDetailScanTimeout)
	st := &DvScanState{StartedAt: time.Now(), cancel: cancel}
	s.dvScanMu.Lock()
	if s.DvScanState != nil {
		s.dvScanMu.Unlock()
		cancel()
		return nil, newAPIError(429, "a Dolby Vision scan or list is already running; wait for it to finish or cancel it")
	}
	s.DvScanState = st
	s.dvScanMu.Unlock()
	defer func() {
		s.dvScanMu.Lock()
		s.DvScanState = nil
		s.dvScanMu.Unlock()
		cancel()
	}()

	items, err := s.arrClientFor(inst).ListItems(ctx, "radarr")
	if err != nil {
		if ctx.Err() != nil {
			return nil, dvListStopped(ctx)
		}
		return nil, newAPIError(502, "arr list items: "+err.Error())
	}

	// Which movies to read: every Dolby Vision file for an export; for a
	// compare only the movies on the list, so a short list is quick.
	var onList map[int]bool
	if req.Op == dvListOpCompare {
		onList = make(map[int]bool, len(list))
		for _, e := range list {
			onList[e.TmdbID] = true
		}
	}
	readAll := cfg.DvDetail.ReadAllFiles
	var toRead []int
	for idx, it := range items {
		if onList != nil && !onList[it.TmdbID] {
			continue
		}
		if isDvCandidate(it, readAll) {
			toRead = append(toRead, idx)
		}
	}

	runner := dvdetect.Runner{DvBin: s.DvTools.ResolveDvBin(), FfBin: s.DvTools.ResolveFfBin()}
	outcomes := s.dvListReadFiles(ctx, st, inst, items, toRead, runner, state.DvVersion, req.ReadAgain)

	if s.DvCache != nil {
		if err := s.DvCache.Save(); err != nil {
			fmt.Fprintf(os.Stderr, "resolvarr: dv cache save failed: %v\n", err)
		}
	}
	// A cancel or the time limit leaves files unread. Return an error
	// instead of a list that silently misses movies.
	if ctx.Err() != nil {
		return nil, dvListStopped(ctx)
	}

	resp := &dvListResponse{
		Op:       req.Op,
		Instance: scanInstanceInfo{ID: inst.ID, Name: inst.Name, Type: inst.Type},
		Checked:  len(outcomes),
	}
	for _, idx := range toRead {
		if o, ok := outcomes[idx]; ok && !dvOutcomeRead(o) {
			resp.Unread = append(resp.Unread, dvListUnread{Title: items[idx].Title, Year: items[idx].Year, Reason: o.reason})
		}
	}
	if req.Op == dvListOpExport {
		resp.Movies = dvListBuildExport(items, outcomes)
	} else {
		resp.ListCount = len(list)
		var notAnalysed []dvListUnread
		resp.Upgrade, resp.Missing, resp.Have, notAnalysed = dvListCompare(list, items, outcomes, readAll)
		resp.Unread = append(resp.Unread, notAnalysed...)
	}
	if s.App != nil && s.App.RunLog != nil {
		s.App.RunLog.Audit("dvlist", req.Op, "instance="+kvEscape(inst.Name),
			"checked="+itoa(resp.Checked), "unread="+itoa(len(resp.Unread)))
	}
	return resp, nil
}

// dvListStopped is the error for a run that a cancel or the time limit
// stopped before it was done.
func dvListStopped(ctx context.Context) *apiError {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return newAPIError(504, "the list took too long and was stopped; run it again to continue from the cache")
	}
	return newAPIError(499, "cancelled")
}

// dvListReadFiles finds the DV detail of the given items' files, from
// the cache when the file is unchanged, otherwise by reading it. Same
// steps as the per-file read in runDvDetail, kept separate so the tag
// scan is not touched by this feature.
func (s *Server) dvListReadFiles(ctx context.Context, st *DvScanState, inst *core.Instance, items []arr.Item, toRead []int, runner dvdetect.Runner, dvVersion string, readAgain bool) map[int]dvOutcome {
	s.dvScanMu.Lock()
	st.Total = len(toRead)
	s.dvScanMu.Unlock()
	reportRunTotal(ctx, len(toRead))

	read := func(item arr.Item) dvOutcome {
		s.dvScanMu.Lock()
		st.CurrentTitle = item.Title
		processed := st.Processed
		s.dvScanMu.Unlock()
		reportRunItem(ctx, processed, item.Title)

		var out dvOutcome
		fileID, size := item.MovieFile.ID, item.MovieFile.Size
		containerPath := inst.TranslatePath(item.MovieFile.Path)
		if containerPath == "" {
			out = dvOutcome{status: "failed", reason: "Radarr returned no path for this file", pathIssue: true}
		} else if info, statErr := os.Stat(containerPath); statErr != nil {
			out = dvOutcome{status: "failed", reason: "file not reachable: " + containerPath + " (check path mappings)", pathIssue: true, unreachable: true}
		} else {
			mtime := info.ModTime().Unix()
			var hit bool
			var entry dvdetect.Entry
			if !readAgain && s.DvCache != nil {
				entry, hit = s.DvCache.Get(fileID, size, mtime, dvVersion)
			}
			if hit {
				out = dvOutcome{detail: entry.Detail, found: entry.Found, status: "cached"}
			} else {
				d, found, runErr := runner.Detect(ctx, containerPath)
				switch {
				case errors.Is(runErr, dvdetect.ErrToolsMissing):
					out = dvOutcome{status: "tools-missing", reason: runErr.Error()}
				case runErr != nil:
					out = dvOutcome{status: "failed", reason: runErr.Error()}
				case !found:
					out = dvOutcome{detail: d, status: "no-rpu"}
					if s.DvCache != nil {
						s.DvCache.Put(fileID, size, mtime, dvVersion, d, false)
					}
				default:
					out = dvOutcome{detail: d, found: true, status: "extracted"}
					if s.DvCache != nil {
						s.DvCache.Put(fileID, size, mtime, dvVersion, d, true)
					}
				}
			}
		}

		s.dvScanMu.Lock()
		st.Processed++
		switch out.status {
		case "cached":
			st.CacheHits++
		case "extracted", "no-rpu":
			st.Extracted++
		default:
			st.Failed++
		}
		counts := []runCount{{"cached", st.CacheHits}, {"read", st.Extracted}, {"failed", st.Failed}}
		s.dvScanMu.Unlock()
		reportRunCounts(ctx, counts...)
		return out
	}

	outcomes := make(map[int]dvOutcome, len(toRead))
	var mu sync.Mutex
	jobs := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < dvScanWorkers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				out := read(items[idx])
				if ctx.Err() != nil && out.status == "failed" && !out.pathIssue {
					continue // cut short by a cancel; says nothing about the file
				}
				mu.Lock()
				outcomes[idx] = out
				mu.Unlock()
			}
		}()
	}
feed:
	for _, idx := range toRead {
		select {
		case <-ctx.Done():
			break feed
		case jobs <- idx:
		}
	}
	close(jobs)
	wg.Wait()
	return outcomes
}

// dvOutcomeRead reports whether the file was read (or found in the
// cache), so its result can be trusted either way.
func dvOutcomeRead(o dvOutcome) bool {
	switch o.status {
	case "cached", "extracted", "no-rpu":
		return true
	}
	return false
}

// dvLayerOf returns "fel" or "mel" when the outcome is a profile 7 file
// with a known layer, else "".
func dvLayerOf(o dvOutcome) string {
	if !dvOutcomeRead(o) || !o.found || o.detail.Profile != 7 {
		return ""
	}
	switch o.detail.Layer {
	case "fel", "mel":
		return o.detail.Layer
	}
	return ""
}

// dvListBuildExport collects every movie whose file was read as FEL or
// MEL, sorted by title then year.
func dvListBuildExport(items []arr.Item, outcomes map[int]dvOutcome) []dvListMovie {
	out := []dvListMovie{}
	for idx, it := range items {
		o, ok := outcomes[idx]
		if !ok || it.MovieFile == nil {
			continue
		}
		layer := dvLayerOf(o)
		if layer == "" {
			continue
		}
		out = append(out, dvListMovie{
			TmdbID:       it.TmdbID,
			Title:        it.Title,
			Year:         it.Year,
			Layer:        layer,
			ReleaseGroup: it.MovieFile.ReleaseGroup,
			File:         path.Base(strings.ReplaceAll(it.MovieFile.RelativePath, "\\", "/")),
		})
	}
	sortDvListRows(out, func(m dvListMovie) (string, int) { return m.Title, m.Year })
	return out
}

// dvListCompare sorts the list's movies by what this library has.
// notAnalysed holds movies whose file Radarr has not analysed, so it is
// unknown whether the file is Dolby Vision. Files that could not be read
// are left out here; runDvList lists them from the read outcomes.
func dvListCompare(list []dvListEntry, items []arr.Item, outcomes map[int]dvOutcome, readAll bool) (upgrade, missing, have []dvListCompareRow, notAnalysed []dvListUnread) {
	byTmdb := make(map[int]int, len(items))
	for idx, it := range items {
		if it.TmdbID > 0 {
			byTmdb[it.TmdbID] = idx
		}
	}
	upgrade, missing, have = []dvListCompareRow{}, []dvListCompareRow{}, []dvListCompareRow{}
	for _, e := range list {
		idx, inRadarr := byTmdb[e.TmdbID]
		if !inRadarr {
			missing = append(missing, dvListCompareRow{TmdbID: e.TmdbID, Title: e.Title, Year: e.Year, ListLayer: e.Layer})
			continue
		}
		it := items[idx]
		row := dvListCompareRow{TmdbID: e.TmdbID, Title: it.Title, Year: it.Year, ListLayer: e.Layer, RadarrID: it.ID}
		if it.MovieFile == nil {
			row.Current = "No file"
			upgrade = append(upgrade, row)
			continue
		}
		if it.MovieFile.MediaInfo == nil {
			notAnalysed = append(notAnalysed, dvListUnread{Title: it.Title, Year: it.Year, Reason: "Radarr has not analysed the file yet"})
			continue
		}
		if !isDvCandidate(it, readAll) {
			row.Current = "No Dolby Vision"
			upgrade = append(upgrade, row)
			continue
		}
		o, ok := outcomes[idx]
		if !ok || !dvOutcomeRead(o) {
			continue // listed under Unread instead
		}
		if o.found && o.detail.Profile == 7 && dvLayerOf(o) == "" {
			// Profile 7 whose layer could not be told: it may already be
			// FEL, so don't call it an upgrade.
			notAnalysed = append(notAnalysed, dvListUnread{Title: it.Title, Year: it.Year, Reason: "Profile 7, but the layer could not be read"})
			continue
		}
		layer := dvLayerOf(o)
		row.Current = dvListCurrent(o)
		// Have: the same layer as the list, or FEL when the list says MEL.
		if layer == "fel" || (layer == "mel" && e.Layer == "mel") {
			have = append(have, row)
			continue
		}
		upgrade = append(upgrade, row)
	}
	key := func(r dvListCompareRow) (string, int) { return r.Title, r.Year }
	sortDvListRows(upgrade, key)
	sortDvListRows(missing, key)
	sortDvListRows(have, key)
	return upgrade, missing, have, notAnalysed
}

// dvListCurrent describes a read file in a few words.
func dvListCurrent(o dvOutcome) string {
	if !o.found || o.detail.Profile == 0 {
		return "No Dolby Vision"
	}
	if o.detail.Profile == 7 {
		switch o.detail.Layer {
		case "fel":
			return "FEL"
		case "mel":
			return "MEL"
		}
		return "Profile 7"
	}
	if sp := o.detail.SubProfile(); sp != "" {
		return "Profile " + sp
	}
	return "Profile " + strconv.Itoa(o.detail.Profile)
}

func sortDvListRows[T any](rows []T, key func(T) (string, int)) {
	sort.SliceStable(rows, func(a, b int) bool {
		ta, ya := key(rows[a])
		tb, yb := key(rows[b])
		la, lb := strings.ToLower(ta), strings.ToLower(tb)
		if la != lb {
			return la < lb
		}
		return ya < yb
	})
}

// parseDvList reads an imported list: the JSON or CSV file an export
// made, or a plain JSON array of movies. Only the TMDB id, layer, title
// and year are kept, and each is checked. A movie listed twice keeps
// FEL over MEL.
func parseDvList(text string) ([]dvListEntry, error) {
	text = strings.TrimSpace(strings.TrimPrefix(text, "\ufeff"))
	if text == "" {
		return nil, errors.New("the list is empty")
	}
	var raw []dvListEntry
	var err error
	if text[0] == '{' || text[0] == '[' {
		raw, err = parseDvListJSON(text)
	} else {
		raw, err = parseDvListCSV(text)
	}
	if err != nil {
		return nil, err
	}
	seen := make(map[int]int, len(raw))
	out := make([]dvListEntry, 0, len(raw))
	for _, e := range raw {
		if i, dup := seen[e.TmdbID]; dup {
			if e.Layer == "fel" {
				out[i].Layer = "fel"
			}
			continue
		}
		seen[e.TmdbID] = len(out)
		out = append(out, e)
	}
	if len(out) == 0 {
		return nil, errors.New("the list has no movies with a TMDB id and a layer (fel or mel)")
	}
	if len(out) > dvListMaxEntries {
		return nil, fmt.Errorf("the list has %d movies; the most it can hold is %d", len(out), dvListMaxEntries)
	}
	return out, nil
}

func parseDvListJSON(text string) ([]dvListEntry, error) {
	type rawMovie struct {
		TmdbID json.RawMessage `json:"tmdbId"`
		Title  json.RawMessage `json:"title"`
		Year   json.RawMessage `json:"year"`
		Layer  string          `json:"layer"`
	}
	var movies []rawMovie
	dec := json.NewDecoder(strings.NewReader(text))
	if text[0] == '[' {
		if err := dec.Decode(&movies); err != nil {
			return nil, errors.New("the file is not a valid list: " + err.Error())
		}
	} else {
		var doc struct {
			Movies []rawMovie `json:"movies"`
		}
		if err := dec.Decode(&doc); err != nil {
			return nil, errors.New("the file is not a valid list: " + err.Error())
		}
		movies = doc.Movies
	}
	out := make([]dvListEntry, 0, len(movies))
	for _, m := range movies {
		var title string
		_ = json.Unmarshal(m.Title, &title) // a title that is not a string is left empty
		if e, ok := cleanDvListEntry(rawNumber(m.TmdbID), title, rawNumber(m.Year), m.Layer); ok {
			out = append(out, e)
		}
	}
	return out, nil
}

// rawNumber turns a JSON number or a quoted number into its text.
func rawNumber(b json.RawMessage) string {
	return strings.Trim(strings.TrimSpace(string(b)), `"`)
}

func parseDvListCSV(text string) ([]dvListEntry, error) {
	r := csv.NewReader(strings.NewReader(text))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	header, err := r.Read()
	if err != nil {
		return nil, errors.New("the file is not a valid CSV list")
	}
	col := map[string]int{}
	for i, h := range header {
		k := strings.ToLower(strings.TrimSpace(h))
		k = strings.NewReplacer("_", "", " ", "").Replace(k)
		if _, dup := col[k]; !dup {
			col[k] = i
		}
	}
	tmdbCol, okT := col["tmdbid"]
	layerCol, okL := col["layer"]
	if !okT || !okL {
		return nil, errors.New("the CSV list needs a tmdb_id and a layer column")
	}
	get := func(rec []string, name string) string {
		if i, ok := col[name]; ok && i < len(rec) {
			return rec[i]
		}
		return ""
	}
	var out []dvListEntry
	for n := 0; ; n++ {
		if n > dvListMaxEntries*2 {
			return nil, fmt.Errorf("the list has more than %d rows", dvListMaxEntries*2)
		}
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, errors.New("the CSV list could not be read: " + err.Error())
		}
		if tmdbCol >= len(rec) || layerCol >= len(rec) {
			continue
		}
		if e, ok := cleanDvListEntry(rec[tmdbCol], get(rec, "title"), get(rec, "year"), rec[layerCol]); ok {
			out = append(out, e)
		}
	}
	return out, nil
}

// cleanDvListEntry checks one imported movie. Rows without a valid TMDB
// id or layer are dropped. Titles lose control and format characters
// (such as right-to-left overrides that could disguise a name) and are
// cut to dvListMaxTitle.
func cleanDvListEntry(tmdb, title, year, layer string) (dvListEntry, bool) {
	id, err := strconv.Atoi(strings.TrimSpace(tmdb))
	if err != nil || id <= 0 || id > 100000000 {
		return dvListEntry{}, false
	}
	l := strings.ToLower(strings.TrimSpace(layer))
	if l != "fel" && l != "mel" {
		return dvListEntry{}, false
	}
	e := dvListEntry{TmdbID: id, Layer: l}
	if y, err := strconv.Atoi(strings.TrimSpace(year)); err == nil && y >= 1870 && y <= 2200 {
		e.Year = y
	}
	var b bytes.Buffer
	for _, r := range strings.TrimSpace(title) {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		b.WriteRune(r)
		if b.Len() >= dvListMaxTitle {
			break
		}
	}
	e.Title = b.String()
	return e, true
}
