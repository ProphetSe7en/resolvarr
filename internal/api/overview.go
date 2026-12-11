package api

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"resolvarr/internal/arr"
	"resolvarr/internal/core"
	"resolvarr/internal/core/dvdetect"
	"resolvarr/internal/core/engine"
)

// overview.go: the data behind the Overview page. For one instance it
// lists every movie (Radarr) or every series split into groups of
// alike episode files (Sonarr), with what each file is: resolution,
// HDR, Dolby Vision, audio, source, and the item's tags. The page
// counts and filters in the browser.
//
// Read-only: only GET calls go to Radarr and Sonarr. Files are
// classified with the same helpers the Audio and Video tags use, so a
// number on the page matches what tagging would decide. The Dolby
// Vision profile comes from earlier DV checks (the DV cache) and is
// only known for files a check has read.
//
// Results are kept in memory for overviewTTL; ?refresh=1 reads again.

const overviewTTL = 30 * time.Minute

// overviewRow is one movie, or one group of alike episode files of a
// series. N is the number of files in the row (0 for an item with no
// file). Field names are short: a large Sonarr library sends many rows.
type overviewRow struct {
	Item      int      `json:"item"`
	Key       string   `json:"key,omitempty"` // "tmdb:603" / "tvdb:81189": the same title in another instance
	Title     string   `json:"title"`
	Year      int      `json:"year,omitempty"`
	Tags      []string `json:"tags,omitempty"`
	N         int      `json:"n"`
	Size      int64    `json:"size,omitempty"`
	Res       int      `json:"res,omitempty"`   // 2160 / 1440 / 1080 / 720 / 480, 0 unknown
	Range     string   `json:"range,omitempty"` // sdr / pq / hdr10 / hdr10plus
	DV        bool     `json:"dv,omitempty"`
	DVProfile string   `json:"dvProfile,omitempty"` // "7 FEL", "7 MEL", "8", "5"; empty when no DV check has read the file
	DVChecked bool     `json:"dvChecked,omitempty"`
	Audio     string   `json:"audio,omitempty"` // truehd / dts-hd-ma / dts-x / eac3 / ...
	Channels  string   `json:"channels,omitempty"`
	Atmos     bool     `json:"atmos,omitempty"`
	Source    string   `json:"source,omitempty"` // remux / bluray / web / tv / dvd / other
	RG        string   `json:"rg,omitempty"`     // Radarr: release group of the file
	Mon       bool     `json:"mon,omitempty"`    // the Arr looks for it
	Avail     bool     `json:"avail,omitempty"`  // Radarr: out by its minimum availability
	Miss      int      `json:"miss,omitempty"`   // Sonarr: monitored episodes that have aired with no file, on the series' first row only
}

type overviewResult struct {
	InstanceID string        `json:"instanceId"`
	AppType    string        `json:"appType"`
	FetchedAt  time.Time     `json:"fetchedAt"`
	Rows       []overviewRow `json:"rows"`
	// Failed counts series whose files could not be read (Sonarr).
	Failed int `json:"failed,omitempty"`
}

type overviewCache struct {
	mu      sync.Mutex
	results map[string]*overviewResult
	locks   map[string]chan struct{} // one read at a time per instance; a channel so a wait can give up
}

var ovCache = &overviewCache{results: map[string]*overviewResult{}, locks: map[string]chan struct{}{}}

func (c *overviewCache) lockFor(id string) chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.locks[id] == nil {
		c.locks[id] = make(chan struct{}, 1)
	}
	return c.locks[id]
}

func (c *overviewCache) get(id string) *overviewResult {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.results[id]
}

func (c *overviewCache) put(id string, r *overviewResult) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.results[id] = r
}

// handleOverview: GET /api/overview/{id}[?refresh=1]
func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	inst := s.instanceByID(w, r.PathValue("id"))
	if inst == nil {
		return
	}
	refresh := r.URL.Query().Get("refresh") == "1"

	l := ovCache.lockFor(inst.ID)
	select {
	case l <- struct{}{}:
	case <-r.Context().Done():
		return // the page went away while waiting
	}
	defer func() { <-l }()
	// A read that finished while this request waited for the lock is
	// fresh enough, also on refresh.
	if cached := ovCache.get(inst.ID); cached != nil {
		age := time.Since(cached.FetchedAt)
		// Dolby Vision details read after this copy was made (a DV scan
		// or an import) are not in it, so read again.
		dvNewer := inst.Type == "radarr" && s.DvCache != nil && s.DvCache.ChangedAt().After(cached.FetchedAt)
		if (!refresh && !dvNewer && age < overviewTTL) || age < 10*time.Second {
			writeJSON(w, cached)
			return
		}
	}

	// The read does not follow the request: a page reload during a long
	// Sonarr read would otherwise cut it short for everyone waiting.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	res, err := s.readOverview(ctx, inst)
	if err != nil {
		writeError(w, 502, "could not read "+inst.Name+": "+err.Error())
		return
	}
	// A partial read is shown but not kept, so the next visit tries again.
	if res.Failed == 0 {
		ovCache.put(inst.ID, res)
	}
	writeJSON(w, res)
}

func (s *Server) readOverview(ctx context.Context, inst *core.Instance) (*overviewResult, error) {
	client := s.arrClientFor(inst)
	tagDetails, err := client.ListTagDetails(ctx)
	if err != nil {
		return nil, fmt.Errorf("tags: %w", err)
	}
	labels := make(map[int]string, len(tagDetails))
	for _, t := range tagDetails {
		labels[t.ID] = t.Label
	}
	items, err := client.ListItems(ctx, inst.Type)
	if err != nil {
		return nil, fmt.Errorf("library: %w", err)
	}
	res := &overviewResult{InstanceID: inst.ID, AppType: inst.Type}
	if inst.Type == "sonarr" {
		res.Rows, res.Failed = s.overviewSonarrRows(ctx, client, items, labels)
		if ctx.Err() != nil {
			return nil, fmt.Errorf("took too long: %w", ctx.Err())
		}
	} else {
		res.Rows = overviewRadarrRows(items, labels, s.DvCache.DetailsByFile())
	}
	res.FetchedAt = time.Now().UTC()
	return res, nil
}

func overviewTagLabels(ids []int, labels map[int]string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if l, ok := labels[id]; ok {
			out = append(out, l)
		}
	}
	sort.Strings(out)
	return out
}

// overviewFile fills the file fields of a row from one file's
// mediaInfo and quality.
func overviewFile(row *overviewRow, mi *arr.MediaInfo, q *arr.Quality, relativePath, sceneName string) {
	emi, _ := engineMediaInfo(mi, relativePath, sceneName)
	qRes, qName := 0, ""
	if q != nil {
		qRes, qName = q.Quality.Resolution, q.Quality.Name
	}
	sum := engine.SummariseMediaInfo(emi, qRes)
	row.Res = overviewResInt(sum.Resolution)
	row.Range = sum.HDR
	row.DV = engine.HdrTypeIndicatesDv(emi.VideoDynamicRangeType)
	row.Audio = sum.AudioCodec
	row.Channels = sum.AudioChannels
	row.Atmos = sum.HasAtmos
	row.Source = overviewSource(qName)
}

// overviewResInt turns a resolution label ("2160p", "sd") into its number.
func overviewResInt(label string) int {
	l := strings.ToLower(label)
	if l == "sd" {
		return 480
	}
	n, _ := strconv.Atoi(strings.TrimSuffix(l, "p"))
	return n
}

// overviewSource reads the source from the quality name Radarr and
// Sonarr give the file ("Remux-2160p", "WEBDL-1080p", "Bluray-720p").
func overviewSource(name string) string {
	n := strings.ToLower(name)
	switch {
	case n == "":
		return ""
	case strings.Contains(n, "remux"):
		return "remux"
	case strings.Contains(n, "bluray"), strings.Contains(n, "brdisk"), strings.Contains(n, "raw-hd"):
		return "bluray"
	case strings.Contains(n, "web"):
		return "web"
	case strings.Contains(n, "hdtv"), strings.Contains(n, "sdtv"):
		return "tv"
	case strings.Contains(n, "dvd"):
		return "dvd"
	}
	return "other"
}

// overviewDvProfile names the profile a DV check found: "7 FEL",
// "7 MEL", "8", "5". Empty when the check found no profile.
func overviewDvProfile(d engine.DvDetail) string {
	switch d.Profile {
	case 7:
		if d.Layer == "fel" {
			return "7 FEL"
		}
		return "7 MEL"
	case 0:
		return ""
	}
	return strconv.Itoa(d.Profile)
}

func overviewRadarrRows(items []arr.Item, labels map[int]string, dv map[string]dvdetect.Entry) []overviewRow {
	rows := make([]overviewRow, 0, len(items))
	for _, it := range items {
		row := overviewRow{Item: it.ID, Title: it.Title, Year: it.Year, Tags: overviewTagLabels(it.Tags, labels), Mon: it.Monitored, Avail: it.IsAvailable}
		if it.TmdbID > 0 {
			row.Key = "tmdb:" + strconv.Itoa(it.TmdbID)
		}
		if f := it.MovieFile; f != nil {
			row.N = 1
			row.Size = f.Size
			row.RG = f.ReleaseGroup
			overviewFile(&row, f.MediaInfo, f.Quality, f.RelativePath, f.SceneName)
			if row.DV {
				// Only a check that found a profile counts as known; "tried,
				// no RPU" leaves the profile unknown.
				if e, ok := dv[dvdetect.FileKey(f.ID, f.Size)]; ok && e.Found {
					row.DVProfile = overviewDvProfile(e.Detail)
					row.DVChecked = row.DVProfile != ""
				}
			}
		}
		rows = append(rows, row)
	}
	return rows
}

// overviewMissingEpisodes is what Sonarr shows as missing for a series:
// its statistics count monitored episodes that have aired plus every
// episode with a file, so the difference is the monitored, aired episodes
// with no file. A series Sonarr does not monitor has none missing.
func overviewMissingEpisodes(ser arr.Item) int {
	if !ser.Monitored || ser.Statistics == nil {
		return 0
	}
	if n := ser.Statistics.EpisodeCount - ser.Statistics.EpisodeFileCount; n > 0 {
		return n
	}
	return 0
}

// overviewSonarrRows reads the episode files of every series that has
// any, and folds alike files of a series into one row. Series without
// files get one row with N 0, so tag counts still see them. A series
// whose files could not be read is left out and counted in failed.
func (s *Server) overviewSonarrRows(ctx context.Context, client *arr.Client, series []arr.Item, labels map[int]string) ([]overviewRow, int) {
	files := make([][]arr.EpisodeFile, len(series))
	errs := make([]error, len(series))
	sem := make(chan struct{}, sonarrEpisodeWorkerCount)
	var wg sync.WaitGroup
	for i, ser := range series {
		if ser.Statistics != nil && ser.Statistics.EpisodeFileCount == 0 {
			continue
		}
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			errs[i] = ctx.Err()
			continue
		}
		wg.Add(1)
		go func(i, id int) {
			defer wg.Done()
			defer func() { <-sem }()
			sub, cancel := context.WithTimeout(ctx, sonarrEpisodefilesTimeout)
			defer cancel()
			files[i], errs[i] = client.ListEpisodefiles(sub, id)
		}(i, ser.ID)
	}
	wg.Wait()

	var rows []overviewRow
	failed := 0
	for i, ser := range series {
		base := overviewRow{Item: ser.ID, Title: ser.Title, Year: ser.Year, Tags: overviewTagLabels(ser.Tags, labels), Mon: ser.Monitored}
		if ser.TvdbID > 0 {
			base.Key = "tvdb:" + strconv.Itoa(ser.TvdbID)
		}
		base.Miss = overviewMissingEpisodes(ser)
		if errs[i] != nil {
			failed++
			continue
		}
		if len(files[i]) == 0 {
			rows = append(rows, base)
			continue
		}
		groups := map[string]*overviewRow{}
		var order []string
		for _, ef := range files[i] {
			row := base
			overviewFile(&row, ef.MediaInfo, ef.Quality, ef.RelativePath, ef.SceneName)
			k := fmt.Sprintf("%d|%s|%t|%s|%s|%t|%s", row.Res, row.Range, row.DV, row.Audio, row.Channels, row.Atmos, row.Source)
			g := groups[k]
			if g == nil {
				g = &row
				groups[k] = g
				order = append(order, k)
			}
			g.N++
			g.Size += ef.Size
		}
		for n, k := range order {
			if n > 0 {
				groups[k].Miss = 0 // counted once per series
			}
			rows = append(rows, *groups[k])
		}
	}
	return rows, failed
}
