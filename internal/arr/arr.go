// Package arr is a thin client for Radarr/Sonarr v3 REST APIs.
// Both apps share the same endpoint shape for the functionality tagarr
// needs (system status, tag CRUD, item listing, editor tag-apply), so a
// single client serves both — the Type field on a config.Instance tells
// callers which path collection to hit.
package arr

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Client talks to a Radarr or Sonarr instance.
type Client struct {
	URL    string
	APIKey string
	HTTP   *http.Client

	// InstanceName is included in debug-log lines so multi-instance setups
	// (radarr + radarr4k + sonarr) can be told apart in runs.log. Optional —
	// empty falls back to the URL's host portion in the log line.
	InstanceName string

	// DebugLog, when non-nil, is invoked once per HTTP call with method,
	// path, status (or 0 on transport error), latency, and a short
	// summary string. Lets the api layer route Arr-API traffic into the
	// runs.log debug stream when the user toggles debug from Settings.
	// Nil = no logging (zero overhead).
	DebugLog func(method, path string, status int, latency time.Duration, summary string)
}

// SystemStatus is the subset of /api/v3/system/status we care about.
type SystemStatus struct {
	Version      string `json:"version"`
	AppName      string `json:"appName"`
	InstanceName string `json:"instanceName"`
}

// Tag is a label-only view of a tag definition.
type Tag struct {
	ID    int    `json:"id"`
	Label string `json:"label"`
}

// TagDetail is /api/v3/tag/detail — a tag plus the IDs of items that use it.
// Radarr populates MovieIDs; Sonarr populates SeriesIDs.
type TagDetail struct {
	ID        int    `json:"id"`
	Label     string `json:"label"`
	MovieIDs  []int  `json:"movieIds,omitempty"`
	SeriesIDs []int  `json:"seriesIds,omitempty"`
	// Non-item references — populated by Radarr/Sonarr's
	// /api/v3/tag/detail. Radarr/Sonarr refuse to delete a tag that
	// has any of these set; surfacing them lets the frontend warn
	// the user BEFORE they hit Delete and get a cryptic API error.
	// Different Arr types expose different subsets — we just
	// deserialize whatever's present and ignore the rest.
	NotificationIDs    []int `json:"notificationIds,omitempty"`
	RestrictionIDs     []int `json:"restrictionIds,omitempty"`
	IndexerIDs         []int `json:"indexerIds,omitempty"`
	ImportListIDs      []int `json:"importListIds,omitempty"`
	DownloadClientIDs  []int `json:"downloadClientIds,omitempty"`
	AutoTaggingIDs     []int `json:"autoTagIds,omitempty"`
	ReleaseProfileIDs  []int `json:"releaseProfileIds,omitempty"`
	DelayProfileIDs    []int `json:"delayProfileIds,omitempty"`
	RootFolderIDs      []int `json:"rootFolderIds,omitempty"` // Radarr only
}

// UsageCount returns the number of items (movies or series) that use the tag.
func (d TagDetail) UsageCount() int {
	if len(d.MovieIDs) > 0 {
		return len(d.MovieIDs)
	}
	return len(d.SeriesIDs)
}

// NonItemUsage returns a label → count map for every non-item
// reference the tag carries (Lists, Custom Formats, Notifications,
// etc.). Empty map means the tag is only attached to items and is
// safe to delete. Tags with non-item references would otherwise
// cause Radarr/Sonarr's DELETE /tag/{id} call to fail with a
// cryptic error — this helper lets the UI warn the user first.
func (d TagDetail) NonItemUsage() map[string]int {
	out := make(map[string]int)
	if n := len(d.NotificationIDs); n > 0 {
		out["Notifications"] = n
	}
	if n := len(d.RestrictionIDs); n > 0 {
		out["Restrictions"] = n
	}
	if n := len(d.IndexerIDs); n > 0 {
		out["Indexers"] = n
	}
	if n := len(d.ImportListIDs); n > 0 {
		out["Lists"] = n
	}
	if n := len(d.DownloadClientIDs); n > 0 {
		out["Download Clients"] = n
	}
	if n := len(d.AutoTaggingIDs); n > 0 {
		out["Auto-Tagging rules"] = n
	}
	if n := len(d.ReleaseProfileIDs); n > 0 {
		out["Release Profiles"] = n
	}
	if n := len(d.DelayProfileIDs); n > 0 {
		out["Delay Profiles"] = n
	}
	if n := len(d.RootFolderIDs); n > 0 {
		out["Root Folders"] = n
	}
	return out
}

// HasNonItemReferences reports whether deleting this tag will fail
// because Radarr/Sonarr considers it in-use somewhere outside the
// item list (Lists, CFs, etc.).
func (d TagDetail) HasNonItemReferences() bool {
	return len(d.NotificationIDs) > 0 ||
		len(d.RestrictionIDs) > 0 ||
		len(d.IndexerIDs) > 0 ||
		len(d.ImportListIDs) > 0 ||
		len(d.DownloadClientIDs) > 0 ||
		len(d.AutoTaggingIDs) > 0 ||
		len(d.ReleaseProfileIDs) > 0 ||
		len(d.DelayProfileIDs) > 0 ||
		len(d.RootFolderIDs) > 0
}

// UsageIDs returns the item IDs (movies or series) that use the tag, whichever is non-empty.
func (d TagDetail) UsageIDs() []int {
	if len(d.MovieIDs) > 0 {
		return d.MovieIDs
	}
	return d.SeriesIDs
}

// do builds and executes a request against the Arr instance.
// body may be nil. Returns the response (caller closes body) and the status code.
func (c *Client) do(ctx context.Context, method, path string, body any) (*http.Response, error) {
	endpoint := strings.TrimRight(c.URL, "/") + path
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("marshal body: %w", err)
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, rdr)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("X-Api-Key", c.APIKey)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	start := time.Now()
	resp, err := c.HTTP.Do(req)
	if c.DebugLog != nil {
		latency := time.Since(start)
		status := 0
		summary := ""
		if err != nil {
			summary = "transport_error: " + err.Error()
		} else if resp != nil {
			status = resp.StatusCode
		}
		c.DebugLog(method, path, status, latency, summary)
	}
	return resp, err
}

// unwrap reads and discards a response body, returning an error for non-2xx.
func unwrap(resp *http.Response) error {
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	if resp.StatusCode == 401 {
		return fmt.Errorf("unauthorized (check API key)")
	}
	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	snippet := strings.TrimSpace(string(bodyBytes))
	if snippet == "" {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return fmt.Errorf("HTTP %d: %s", resp.StatusCode, snippet)
}

// TestConnection hits /api/v3/system/status. Returns the version string.
func (c *Client) TestConnection() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	resp, err := c.do(ctx, "GET", "/api/v3/system/status", nil)
	if err != nil {
		return "", fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == 401 {
		return "", fmt.Errorf("unauthorized (check API key)")
	}
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var s SystemStatus
	if err := json.NewDecoder(resp.Body).Decode(&s); err != nil {
		return "", fmt.Errorf("parse response: %w", err)
	}
	if s.Version == "" {
		return "", fmt.Errorf("empty version in response; URL may not be an Arr instance")
	}
	return s.Version, nil
}

// ListTagDetails returns every tag along with the IDs of items that use it.
func (c *Client) ListTagDetails(ctx context.Context) ([]TagDetail, error) {
	resp, err := c.do(ctx, "GET", "/api/v3/tag/detail", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var tags []TagDetail
	if err := json.NewDecoder(resp.Body).Decode(&tags); err != nil {
		return nil, fmt.Errorf("parse tags: %w", err)
	}
	return tags, nil
}

// CreateTag creates a new tag definition and returns the saved record (with ID).
func (c *Client) CreateTag(ctx context.Context, label string) (Tag, error) {
	resp, err := c.do(ctx, "POST", "/api/v3/tag", map[string]string{"label": label})
	if err != nil {
		return Tag{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Tag{}, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var t Tag
	if err := json.NewDecoder(resp.Body).Decode(&t); err != nil {
		return Tag{}, fmt.Errorf("parse created tag: %w", err)
	}
	return t, nil
}

// DeleteTag removes a tag definition. Arr returns 200/204 on success, 404 if missing.
func (c *Client) DeleteTag(ctx context.Context, id int) error {
	resp, err := c.do(ctx, "DELETE", fmt.Sprintf("/api/v3/tag/%d", id), nil)
	if err != nil {
		return err
	}
	return unwrap(resp)
}

// Item is a movie (Radarr) or series (Sonarr) — the fields we need for
// tag previews and scan decisions. We unmarshal both endpoints into the
// same struct; Radarr populates MovieFile, Sonarr leaves it nil (series
// don't carry a single file — episodeFile lookup is per-episode and not
// needed for v1 scan, which is Radarr-first).
type Item struct {
	ID        int        `json:"id"`
	Title     string     `json:"title"`
	Year      int        `json:"year,omitempty"`    // release year — used for UI display, not decisions
	TmdbID    int        `json:"tmdbId,omitempty"`  // for cross-instance matching (M3e Secondary sync, Tag inventory cross-compare)
	TvdbID    int        `json:"tvdbId,omitempty"`  // Sonarr equivalent of TmdbID — same role for cross-Sonarr compares
	// ImdbID is the optional IMDb identifier ("tt1234567"). Both
	// Radarr and Sonarr return it when their metadata source has it.
	// Used by the Plex label-sync engine's 4-tier match strategy
	// (compound TMDB+IMDB / TVDB+IMDB keys for high-confidence
	// matches, plus single-ID IMDB fallback). Empty string when the
	// Arr's metadata source didn't supply one.
	ImdbID    string     `json:"imdbId,omitempty"`
	// Path is the on-disk folder Radarr/Sonarr manages for this item
	// (e.g. "/data/media/tv/hd/Show (2016) {tvdb-307837}"). Both
	// /api/v3/movie and /api/v3/series report it. Used by the Plex
	// label-sync engine's tier-5 path match: a Plex item whose media
	// file lives under this folder is the same release, even when the
	// two systems share no external ID (Sonarr is TVDB-primary, a Plex
	// item matched by the TMDB agent carries only a tmdb:// GUID) and
	// the titles differ (localised Plex title vs Arr title).
	Path      string     `json:"path,omitempty"`
	Tags      []int      `json:"tags"`
	// Monitored: the Arr looks for this movie or series. IsAvailable
	// (Radarr): the movie is out by the minimum availability it is set
	// to. Read for the Overview counts (missing, not available yet).
	Monitored   bool `json:"monitored"`
	IsAvailable bool `json:"isAvailable,omitempty"`
	// QualityProfileID is the quality profile the item is assigned to. Both
	// /api/v3/movie and /api/v3/series report it. Used by the Profile-by-tag
	// feature to detect whether a move is needed and to skip no-ops.
	QualityProfileID int       `json:"qualityProfileId,omitempty"`
	MovieFile        *MovieFile `json:"movieFile,omitempty"`
	// Sonarr-only — series statistics. Used by M-Sonarr Audio/Video
	// scan handlers to skip series with episodeFileCount==0 before
	// firing the per-series /api/v3/episodefile call (saves N requests
	// against an empty library). Nil on Radarr.
	Statistics *SeriesStatistics `json:"statistics,omitempty"`
}

// SeriesStatistics is the subset of Sonarr's series.statistics we read.
// Sonarr fills this in on every /api/v3/series response.
type SeriesStatistics struct {
	EpisodeFileCount int `json:"episodeFileCount,omitempty"`
	EpisodeCount     int `json:"episodeCount,omitempty"`
}

// MovieFile is the subset of Radarr's movieFile we need to identify a
// release for tag decisions. All three string fields can be empty —
// an un-imported movie has no file at all (MovieFile == nil), and an
// imported one may have relativePath + sceneName but blank releaseGroup
// when the release didn't carry one in the filename. Matches the
// inputs `engine.DecideTag` expects via `engine.MovieFile`.
//
// ID is needed for M3c Recover (PUT /api/v3/moviefile/{id}) and for the
// RenameFiles command. Kept omitempty for forward compat — endpoints
// not returning the field (none today, but possible in mocks) won't
// fail to parse.
type MovieFile struct {
	ID           int        `json:"id,omitempty"`
	RelativePath string     `json:"relativePath"`
	SceneName    string     `json:"sceneName"`
	ReleaseGroup string     `json:"releaseGroup"`
	// Path is the absolute path Radarr reports for this file (e.g.
	// "/movies/Foo (2024)/foo.mkv"). The value is from Radarr's
	// container's perspective — the tagarr DV-detail extraction
	// translates it through Instance.PathMappings before opening.
	// Always emitted by Radarr's API; absent on the older Sonarr
	// episodeFile shape (Sonarr scan-handler is deferred anyway).
	Path string `json:"path,omitempty"`
	// SourcePath is where the file was imported from (the file in the
	// download folder). Only the import webhook carries it; the API
	// file endpoints leave it empty. The hardlink check compares it
	// with Path.
	SourcePath string `json:"sourcePath,omitempty"`
	// Size is the file size in bytes. Used together with ID as the
	// dvdetect cache key — same ID can reuse after re-import, but
	// the size will differ and self-invalidate the stale entry.
	Size      int64      `json:"size,omitempty"`
	MediaInfo *MediaInfo `json:"mediaInfo,omitempty"`
	Quality   *Quality   `json:"quality,omitempty"`
	// CustomFormatScore is the CF score Radarr assigned to this file on
	// disk. Used by the reconcile-stuck-downloads check to compare what's
	// imported against a stuck queue item's score.
	CustomFormatScore int `json:"customFormatScore,omitempty"`
}

// MediaInfo is the subset of Radarr/Sonarr's mediaInfo struct that
// extra-tags consumes. The Arr already runs ffprobe at import-time
// and exposes the structured fields here — we never re-probe. Fields
// not relevant to the four extra-tag buckets (resolution, codec,
// audio, HDR) are omitted to keep the wire payload small.
//
// Some fields are absent for files imported before mediaInfo became
// reliable (Radarr v3 era). Callers must guard nil and individual
// zero-values; engine.ExtraTagsForFile handles missing data via the
// Quality.Quality.Resolution top-level fallback.
type MediaInfo struct {
	// Video
	// Resolvarr accepts two divergent mediaInfo shapes Arr ships:
	//  - GET /api/v3/movie + /api/v3/episodefile: single "resolution"
	//    string ("3840x2160"). No width / height ints.
	//  - Connect webhook payloads (Download / Import / Grab): separate
	//    "width" + "height" int fields. No "resolution" string.
	// All three are populated where Arr provides them; resolutionBucket
	// picks the strongest available signal at fire-time.
	Width                   int    `json:"width,omitempty"`                   // Webhook-path int. 3840 / 1920 / 1280 / 720 — the canonical per-tier dimension. Immune to letterbox crops (which shrink HEIGHT, not WIDTH). Empty on the API path.
	VideoResolution         string `json:"resolution,omitempty"`              // API-path "WxH" string. Verified live against Radarr 6.x + Sonarr; do NOT rename the json tag (silent decode-drop). Empty on the webhook path.
	Height                  int    `json:"height,omitempty"`                  // Webhook-path int. Cropped height for letterboxed releases (a 4K cinema 2.40:1 cut reports 1600 here). Last-resort signal when neither Width nor VideoResolution is set.
	VideoCodec              string `json:"videoCodec,omitempty"`              // "x264" | "x265" | "AV1" | "MPEG2" | "VC1"
	VideoBitDepth           int    `json:"videoBitDepth,omitempty"`           // 8 or 10
	VideoDynamicRangeType   string `json:"videoDynamicRangeType,omitempty"`   // "" | "HDR10" | "HDR10Plus" | "DV" | "DV HDR10" | "PQ"
	// Audio
	AudioCodec              string  `json:"audioCodec,omitempty"`              // "TrueHD" | "DTS-X" | "EAC3" | etc
	AudioChannels           float64 `json:"audioChannels,omitempty"`           // 2.0 | 5.1 | 7.1
	AudioAdditionalFeatures string  `json:"audioAdditionalFeatures,omitempty"` // contains "Atmos" when the track is Atmos-encoded
}

// Quality is the top-level quality envelope Radarr/Sonarr wraps around
// the file. We read .Quality.Resolution as a fallback when mediaInfo
// is missing — it's populated even on legacy imports.
//
// Two wire shapes exist on the same field name:
//
//   1. Arr API responses (GET /api/v3/moviefile/{id}) wrap the value
//      in a nested struct: { "quality": { "id": 7, "name":
//      "WEBDL-2160p", "resolution": 2160 } }.
//
//   2. Connect webhook events flatten it to a bare string: "quality":
//      "WEBDL-2160p". Resolution is absent — callers fall back to
//      mediaInfo.height for the numeric width.
//
// UnmarshalJSON below accepts both. String form unwraps into
// QualityValue{Name: <s>}; struct form decodes the standard way.
// Without this, every Download/Import event with the flat string
// fails JSON-decode and the whole rule errors out.
type Quality struct {
	Quality QualityValue `json:"quality"`
}

// UnmarshalJSON handles Quality coming in as either:
//   - struct form (Arr API responses) → standard decode
//   - string form (Webhook Connect events) → wrap into QualityValue.Name
//   - null / missing → zero value (Quality{})
func (q *Quality) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*q = Quality{}
		return nil
	}
	// String form — webhook Connect events flatten quality to a bare
	// label like "WEBDL-2160p". Wrap into QualityValue{Name}.
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		*q = Quality{Quality: QualityValue{Name: s}}
		return nil
	}
	// Struct form — use a type alias to bypass this UnmarshalJSON
	// (avoids infinite recursion).
	type qualityAlias Quality
	var alias qualityAlias
	if err := json.Unmarshal(trimmed, &alias); err != nil {
		return err
	}
	*q = Quality(alias)
	return nil
}

// QualityValue carries the integer resolution alongside the quality
// label ("HDTV-1080p", "WEBDL-2160p" etc). Only Resolution is read.
type QualityValue struct {
	ID         int    `json:"id,omitempty"`
	Name       string `json:"name,omitempty"`
	Resolution int    `json:"resolution,omitempty"` // 480 | 720 | 1080 | 2160 | 0
}

// ListItems returns all movies (Radarr) or series (Sonarr), with their tag IDs.
// Used to build tag-operation previews without asking per-item.
func (c *Client) ListItems(ctx context.Context, arrType string) ([]Item, error) {
	var path string
	switch arrType {
	case "radarr":
		path = "/api/v3/movie"
	case "sonarr":
		path = "/api/v3/series"
	default:
		return nil, fmt.Errorf("unknown arr type: %s", arrType)
	}
	resp, err := c.do(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var items []Item
	if err := json.NewDecoder(resp.Body).Decode(&items); err != nil {
		return nil, fmt.Errorf("parse items: %w", err)
	}
	return items, nil
}

// GetItemTags reads just the tag-IDs of one movie/series. Used by the
// M-Webhook single-item adapters where ListItems would be O(library)
// per fire — a Sonarr whole-season pack triggers 24 events back-to-
// back, so a single 1500-row library walk per event scales poorly.
//
// Returns an empty slice when the item exists but carries no tags
// (Arr's API is consistent here — the Tags array is always present,
// just possibly empty). Returns a wrapped HTTP error on 4xx/5xx and
// a domain "not found" sentinel on 404 so callers can distinguish
// "item gone, nothing to do" from real server errors.
//
// arrType must be "radarr" or "sonarr"; itemID is the movie or series
// ID returned by the Arr's own listing endpoints.
func (c *Client) GetItemTags(ctx context.Context, arrType string, itemID int) ([]int, error) {
	var path string
	switch arrType {
	case "radarr":
		path = fmt.Sprintf("/api/v3/movie/%d", itemID)
	case "sonarr":
		path = fmt.Sprintf("/api/v3/series/%d", itemID)
	default:
		return nil, fmt.Errorf("unknown arr type: %s", arrType)
	}
	resp, err := c.do(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		return nil, ErrItemNotFound
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	// Decode into the small subset we need — the full /api/v3/movie/{id}
	// payload includes ~50 fields (statistics, alternative titles,
	// addOptions, etc.) we don't care about here. Anonymous struct
	// keeps the API tight; full Item shape stays in ListItems.
	var row struct {
		Tags []int `json:"tags"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&row); err != nil {
		return nil, fmt.Errorf("parse tags: %w", err)
	}
	if row.Tags == nil {
		row.Tags = []int{}
	}
	return row.Tags, nil
}

// GetItem fetches the full Item by ID. Used by the Plex label-sync
// webhook adapter (and other per-item flows) that need the item's
// current tag set + cross-reference IDs (TMDB/TVDB/IMDB/Year/Title)
// without paying for a full /movie or /series listing. Returns
// ErrItemNotFound on 404 so callers can distinguish "gone" from
// real server errors.
func (c *Client) GetItem(ctx context.Context, arrType string, itemID int) (Item, error) {
	var path string
	switch arrType {
	case "radarr":
		path = fmt.Sprintf("/api/v3/movie/%d", itemID)
	case "sonarr":
		path = fmt.Sprintf("/api/v3/series/%d", itemID)
	default:
		return Item{}, fmt.Errorf("unknown arr type: %s", arrType)
	}
	resp, err := c.do(ctx, "GET", path, nil)
	if err != nil {
		return Item{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		return Item{}, ErrItemNotFound
	}
	if resp.StatusCode != 200 {
		return Item{}, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var it Item
	if err := json.NewDecoder(resp.Body).Decode(&it); err != nil {
		return Item{}, fmt.Errorf("parse item: %w", err)
	}
	if it.Tags == nil {
		it.Tags = []int{}
	}
	return it, nil
}

// ErrItemNotFound is returned by GetItemTags when the Arr returns 404
// for the requested ID — typically because the user deleted the
// movie/series between Connect-event receive and dispatcher fire. The
// adapter that gets this error should treat the rule fire as a clean
// skip ("item no longer in library"), not an error.
var ErrItemNotFound = fmt.Errorf("arr: item not found")

// GetMovieByTmdbID looks up a Radarr movie by TMDb ID. Used by the
// M-Webhook Sync-to-secondary adapter to find the matching movie on
// the secondary instance without walking ListItems (O(library) → O(1)
// network round-trip). Radarr's `/api/v3/movie?tmdbId=N` returns a
// JSON array (one element on hit, empty on miss).
//
// Returns (item, true, nil) on hit, (zero, false, nil) on miss
// (movie not in this Radarr's library), and (zero, false, err) on
// network / 5xx errors.
func (c *Client) GetMovieByTmdbID(ctx context.Context, tmdbID int) (Item, bool, error) {
	if tmdbID == 0 {
		return Item{}, false, nil
	}
	path := fmt.Sprintf("/api/v3/movie?tmdbId=%d", tmdbID)
	resp, err := c.do(ctx, "GET", path, nil)
	if err != nil {
		return Item{}, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return Item{}, false, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var items []Item
	if err := json.NewDecoder(resp.Body).Decode(&items); err != nil {
		return Item{}, false, fmt.Errorf("parse items: %w", err)
	}
	if len(items) == 0 {
		return Item{}, false, nil
	}
	// Radarr never returns multiple movies for one TmdbID (TmdbID is
	// unique per library). If the array has more than one, pick the
	// first defensively + log to stderr — happens-never territory.
	return items[0], true, nil
}

// EditorApplyTags calls /api/v3/{movie|series}/editor with applyTags add/remove.
// arrType must be "radarr" or "sonarr"; action must be "add" or "remove".
// itemIDs are movie or series IDs depending on type.
func (c *Client) EditorApplyTags(ctx context.Context, arrType string, itemIDs []int, tagIDs []int, action string) error {
	if len(itemIDs) == 0 {
		return nil
	}
	var path, idField string
	switch arrType {
	case "radarr":
		path = "/api/v3/movie/editor"
		idField = "movieIds"
	case "sonarr":
		path = "/api/v3/series/editor"
		idField = "seriesIds"
	default:
		return fmt.Errorf("unknown arr type: %s", arrType)
	}
	if action != "add" && action != "remove" {
		return fmt.Errorf("action must be add or remove, got %q", action)
	}
	body := map[string]any{
		idField:     itemIDs,
		"tags":      tagIDs,
		"applyTags": action,
	}
	resp, err := c.do(ctx, "PUT", path, body)
	if err != nil {
		return err
	}
	return unwrap(resp)
}

// QualityProfile is the subset of /api/v3/qualityprofile we need: the id to
// assign and the name to show in the picker / result. Radarr and Sonarr both
// expose this endpoint with the same {id, name} shape.
type QualityProfile struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// ListQualityProfiles fetches the instance's quality profiles. arrType must be
// "radarr" or "sonarr" (both use /api/v3/qualityprofile). Used by Profile-by-tag
// to populate the profile picker and to render id -> name in results.
func (c *Client) ListQualityProfiles(ctx context.Context, arrType string) ([]QualityProfile, error) {
	switch arrType {
	case "radarr", "sonarr":
	default:
		return nil, fmt.Errorf("unknown arr type: %s", arrType)
	}
	resp, err := c.do(ctx, "GET", "/api/v3/qualityprofile", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var profiles []QualityProfile
	if err := json.NewDecoder(resp.Body).Decode(&profiles); err != nil {
		return nil, fmt.Errorf("parse quality profiles: %w", err)
	}
	return profiles, nil
}

// EditorApplyProfile calls /api/v3/{movie|series}/editor to set qualityProfileId
// on a batch of items. arrType must be "radarr" or "sonarr"; itemIDs are movie
// or series IDs. Used by Profile-by-tag to move matched items to a profile.
func (c *Client) EditorApplyProfile(ctx context.Context, arrType string, itemIDs []int, profileID int) error {
	if len(itemIDs) == 0 {
		return nil
	}
	if profileID <= 0 {
		return fmt.Errorf("profileID must be positive, got %d", profileID)
	}
	var path, idField string
	switch arrType {
	case "radarr":
		path = "/api/v3/movie/editor"
		idField = "movieIds"
	case "sonarr":
		path = "/api/v3/series/editor"
		idField = "seriesIds"
	default:
		return fmt.Errorf("unknown arr type: %s", arrType)
	}
	body := map[string]any{
		idField:            itemIDs,
		"qualityProfileId": profileID,
	}
	resp, err := c.do(ctx, "PUT", path, body)
	if err != nil {
		return err
	}
	return unwrap(resp)
}

// ============================================================================
// M3c Recover support — history walking + movieFile patching + rename command
// ============================================================================

// HistoryRecord is the subset of /api/v3/history/movie events the recover
// engine needs. The Radarr endpoint returns a richer object (per-event
// quality, languages, etc.); we capture only the fields engine.FindImportedGrabGroup
// reads, plus Date for sorting.
//
// Matches `engine.HistoryRecord` shape — caller converts at the boundary.
// Keeping arr-side and engine-side as separate types preserves the
// "engine has no I/O / no http" contract.
type HistoryRecord struct {
	EventType    string    `json:"eventType"`
	Date         time.Time `json:"date"`
	SourceTitle  string    `json:"sourceTitle"`
	DownloadID   string    `json:"downloadId"`
	// EpisodeID is Sonarr-only — present on history events that target a
	// specific episode (the typical case). Used by the per-epfile recover
	// flow to filter series-level history down to events that belong to
	// the file being patched.
	EpisodeID    int       `json:"episodeId,omitempty"`
	// SeriesID / MovieID: the item the event belongs to. Used to tie a
	// queue row the Arr lists as unknown back to what it was grabbed for.
	SeriesID int `json:"seriesId,omitempty"`
	MovieID  int `json:"movieId,omitempty"`
	// Data is decoded once with both casings of releaseGroup since Radarr's
	// API has been seen returning either `releaseGroup` or `ReleaseGroup`
	// depending on event source. We coalesce in ReleaseGroup() below.
	Data struct {
		ReleaseGroupLower string `json:"releaseGroup"`
		ReleaseGroupTitle string `json:"ReleaseGroup"`
		// FileID is the movieFile / episodeFile id this import event created.
		// Radarr/Sonarr send it as a STRING on import events
		// (downloadFolderImported / movieFileImported / episodeFileImported);
		// absent on grab and delete events. Recover anchors on it to link the
		// file currently on disk to the import (and thus grab) that produced
		// it — see ImportedFileID().
		FileID string `json:"fileId"`
		// ReleaseType is Sonarr v4's grab-time release classification
		// ("seasonPack" / "singleEpisode" / "multiEpisode"). Populated on
		// grab events from a v4 indexer; EMPTY on pre-v4 grabs (the release
		// type must then be inferred from SourceTitle). Tier 1 of the
		// release-type recovery cascade.
		ReleaseType string `json:"releaseType"`
		// Indexer is the indexer a grab came from.
		Indexer string `json:"indexer"`
	} `json:"data"`
}

// GrabReleaseType returns the grab event's stored releaseType, or "" when
// the grab predates Sonarr v4's release-type tracking (the caller then
// falls back to SourceTitle inference).
func (h HistoryRecord) GrabReleaseType() string { return h.Data.ReleaseType }

// ImportedFileID returns data.fileId parsed to an int — the movieFile /
// episodeFile id an import event created. Returns 0 when the field is absent
// (grab/delete events) or unparseable. Bash: `(.data.fileId // "")`.
func (h HistoryRecord) ImportedFileID() int {
	if h.Data.FileID == "" {
		return 0
	}
	n, err := strconv.Atoi(h.Data.FileID)
	if err != nil {
		return 0
	}
	return n
}

// ReleaseGroup returns the data.releaseGroup field, falling back to
// data.ReleaseGroup if the lowercase form is missing. Bash:
// `(.data.releaseGroup // .data.ReleaseGroup // "")`.
func (h HistoryRecord) ReleaseGroup() string {
	if h.Data.ReleaseGroupLower != "" {
		return h.Data.ReleaseGroupLower
	}
	return h.Data.ReleaseGroupTitle
}

// historyResponse handles both Radarr response shapes:
//   1. Bare array: `[ {...}, {...} ]`
//   2. Paginated object: `{ "records": [ {...} ], "page": 1, ... }`
// Bash uses jq's ternary `if type == "object" then .records else . end`.
// We do the same in Go: try paginated first, fall back to bare-array.
type historyResponse struct {
	Records []HistoryRecord `json:"records"`
}

// ListHistoryForMovie fetches grab + import history for a Radarr movie.
// Used by the recover engine to find the grab that produced the current
// file. Returns events in whatever order Radarr served — caller sorts.
//
// The endpoint accepts pagination; we don't pass it (Radarr defaults to
// returning everything for the movie, which is bounded — typically <50
// events even for a much-replaced library). If a future user hits a
// massive history we can add pageSize, but Radarr internally caps at 1000.
func (c *Client) ListHistoryForMovie(ctx context.Context, movieID int) ([]HistoryRecord, error) {
	path := fmt.Sprintf("/api/v3/history/movie?movieId=%d", movieID)
	resp, err := c.do(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	// Read body once so we can attempt both decode paths.
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read history: %w", err)
	}
	// Try paginated shape first. If records is non-nil OR the JSON is
	// shaped as an object, we keep that result. Otherwise fall through
	// to bare-array decode.
	trimmed := bytes.TrimLeft(body, " \t\r\n")
	if len(trimmed) > 0 && trimmed[0] == '{' {
		var paged historyResponse
		if err := json.Unmarshal(body, &paged); err != nil {
			return nil, fmt.Errorf("parse history (paginated): %w", err)
		}
		return paged.Records, nil
	}
	var records []HistoryRecord
	if err := json.Unmarshal(body, &records); err != nil {
		return nil, fmt.Errorf("parse history (array): %w", err)
	}
	return records, nil
}

// GetMovieFile fetches the full movieFile JSON. Radarr requires the
// complete object on PUT (sparse PATCH not supported), so recover-apply
// fetches → patches → PUTs.
//
// Returns the raw bytes; the caller patches the releaseGroup field via
// json.RawMessage manipulation, preserving every field Radarr expects to
// echo back unchanged.
func (c *Client) GetMovieFile(ctx context.Context, movieFileID int) ([]byte, error) {
	path := fmt.Sprintf("/api/v3/moviefile/%d", movieFileID)
	resp, err := c.do(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read movieFile: %w", err)
	}
	return body, nil
}

// FileMedia is the part of a movie or episode file the auto-tag
// functions read, in the shape the API returns it.
type FileMedia struct {
	RelativePath string     `json:"relativePath"`
	SceneName    string     `json:"sceneName"`
	MediaInfo    *MediaInfo `json:"mediaInfo,omitempty"`
	Quality      *Quality   `json:"quality,omitempty"`
}

// GetFileMedia reads one file's mediaInfo and quality from the API
// (/api/v3/moviefile/{id} on Radarr, /api/v3/episodefile/{id} on
// Sonarr). Connect events carry a smaller mediaInfo than the API (no
// videoBitDepth, quality as a bare name), so the webhook reads the
// file here to see what the Library scan sees.
func (c *Client) GetFileMedia(ctx context.Context, arrType string, fileID int) (FileMedia, error) {
	var path string
	switch arrType {
	case "radarr":
		path = fmt.Sprintf("/api/v3/moviefile/%d", fileID)
	case "sonarr":
		path = fmt.Sprintf("/api/v3/episodefile/%d", fileID)
	default:
		return FileMedia{}, fmt.Errorf("unknown arr type: %s", arrType)
	}
	resp, err := c.do(ctx, "GET", path, nil)
	if err != nil {
		return FileMedia{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return FileMedia{}, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var out FileMedia
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return FileMedia{}, fmt.Errorf("parse file: %w", err)
	}
	return out, nil
}

// UpdateMovieFileReleaseGroup patches the releaseGroup field on a
// movieFile and PUTs it back. Bash equivalent: jq update + curl PUT.
// Accepts the raw JSON from GetMovieFile and the new release-group string;
// returns nil on 200/202, an error otherwise.
//
// We use map[string]any for the patch instead of a typed struct so we
// preserve every field Radarr included in the response (audio/video
// streams, language tags, edition info, mediaInfo block, etc.). Sparse
// PUT would drop them.
func (c *Client) UpdateMovieFileReleaseGroup(ctx context.Context, movieFileID int, currentJSON []byte, newReleaseGroup string) error {
	var obj map[string]any
	if err := json.Unmarshal(currentJSON, &obj); err != nil {
		return fmt.Errorf("decode movieFile for patch: %w", err)
	}
	obj["releaseGroup"] = newReleaseGroup
	path := fmt.Sprintf("/api/v3/moviefile/%d", movieFileID)
	resp, err := c.do(ctx, "PUT", path, obj)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	// Radarr returns 200 (preferred) or 202 on success.
	if resp.StatusCode == 200 || resp.StatusCode == 202 {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	snippet := strings.TrimSpace(string(bodyBytes))
	if snippet == "" {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return fmt.Errorf("HTTP %d: %s", resp.StatusCode, snippet)
}

// ============================================================================
// Sonarr Recover support — episodefile listing/patching + per-series history
// ============================================================================

// EpisodeFile is the subset of /api/v3/episodefile/{id} we need for the
// Sonarr recover flow. Mirrors arr.MovieFile shape so the engine layer
// can treat both the same way (releaseGroup-driven recovery). Episodes
// is the list of episode IDs this file covers — Sonarr can have one
// file per episode (typical) or one file covering several (multi-ep
// releases like S01E05E06). Used to filter series-level history down
// to events relevant to THIS specific file when recovering.
type EpisodeFile struct {
	ID           int          `json:"id"`
	SeriesID     int          `json:"seriesId"`
	SeasonNumber int          `json:"seasonNumber"`
	RelativePath string       `json:"relativePath"`
	SceneName    string       `json:"sceneName"`
	ReleaseGroup string       `json:"releaseGroup"`
	Episodes     []EpisodeRef `json:"episodes,omitempty"`
	// Path is the absolute container-side path Sonarr reports for this
	// file. Mirrors MovieFile.Path; populated on every modern Sonarr.
	Path string `json:"path,omitempty"`
	// Size in bytes — same role as MovieFile.Size (cache-key candidate
	// if DV-detail ever lands for Sonarr; harmless to carry today).
	Size int64 `json:"size,omitempty"`
	// MediaInfo + Quality drive the M-Sonarr Audio/Video tag pipeline.
	// Same shape as MovieFile (Sonarr returns identical JSON keys); the
	// engine reads codec / channels / resolution / HDR per-episode and
	// AggregateForSeries collapses to series-level tags. Quality.Quality
	// .Resolution is the legacy-import fallback when MediaInfo is absent
	// — onedr0p's tag-resolution.sh uses it for the same reason.
	MediaInfo *MediaInfo `json:"mediaInfo,omitempty"`
	Quality   *Quality   `json:"quality,omitempty"`
	// CustomFormatScore is the CF score Sonarr assigned to this episode
	// file on disk. Used by reconcile-stuck-downloads to compare the
	// imported file against a stuck queue item's score.
	CustomFormatScore int `json:"customFormatScore,omitempty"`
	// ReleaseType is Sonarr v4's stored classification of how the file was
	// grabbed: "singleEpisode" / "multiEpisode" / "seasonPack" / "unknown".
	// Drives the Release Type Overview scan. Note: this field is read-only
	// over the API — PUT episodefile ignores it; only ManualImport sets it.
	ReleaseType string `json:"releaseType,omitempty"`
}

// EpisodeRef is just the ID — that's all the Sonarr recover flow needs
// to filter series-history down to per-epfile events.
type EpisodeRef struct {
	ID int `json:"id"`
}

// ListEpisodefiles fetches every episodefile for the given Sonarr series.
// The endpoint accepts ?seriesId=N — Sonarr returns a flat array regardless
// of season/episode count.
func (c *Client) ListEpisodefiles(ctx context.Context, seriesID int) ([]EpisodeFile, error) {
	path := fmt.Sprintf("/api/v3/episodefile?seriesId=%d", seriesID)
	resp, err := c.do(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var out []EpisodeFile
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("parse episodefiles: %w", err)
	}
	return out, nil
}

// Episode is the minimal /api/v3/episode shape the recover flow needs to
// join episodefiles back to episode IDs. Sonarr's /episodefile endpoint
// omits the episode link (its episodes field is always null), but /episode
// carries episodeFileId per episode — so this is the join that lets recover
// match series history by episodeId. Without it the per-episode filter never
// fires and recover falls back to fragile sourceTitle matching, which a
// season-pack grab (named "Show.S02", no episode number) can never satisfy.
type Episode struct {
	ID            int `json:"id"`
	EpisodeFileID int `json:"episodeFileId"`
	SeasonNumber  int `json:"seasonNumber"`
	EpisodeNumber int `json:"episodeNumber"`
}

// ListEpisodes fetches every episode for a Sonarr series (GET
// /api/v3/episode?seriesId=N). Used to build the episodeFileId → []episodeId
// map the recover flow attaches to each EpisodeFile.Episodes.
func (c *Client) ListEpisodes(ctx context.Context, seriesID int) ([]Episode, error) {
	path := fmt.Sprintf("/api/v3/episode?seriesId=%d", seriesID)
	resp, err := c.do(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var out []Episode
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("parse episodes: %w", err)
	}
	return out, nil
}

// ============================================================================
// Queue — reconcile-stuck-downloads support (Radarr + Sonarr)
// ============================================================================

// QueueItem is the subset of /api/v3/queue the reconcile-stuck-downloads
// check needs. The Arr queue is the authoritative list of grabbed
// downloads that haven't imported yet, and carries the stuck release's
// customFormatScore + the target item id + the download hash in one call
// (history's grab events often omit the CF score). Sonarr items carry
// seriesId+episodeId; Radarr items carry movieId.
type QueueItem struct {
	// ID is the queue row id, used to remove the row. For a release the
	// Arr is holding back (status delay / fallback /
	// downloadClientUnavailable) it identifies the pending release.
	ID         int    `json:"id"`
	DownloadID string `json:"downloadId"`
	Title      string `json:"title"`
	// Status is the download-client state: "completed" once the download
	// finished. TrackedDownloadState is the Arr's import state:
	// "importPending" / "importBlocked" when finished-but-not-imported
	// (the stuck case), "imported" when done, "downloading" when in flight.
	Status               string `json:"status"`
	// Size is the release size in bytes as the indexer gave it, or the
	// download's size. Sonarr and Radarr send it as a number with a
	// fraction.
	Size float64 `json:"size,omitempty"`
	TrackedDownloadState string `json:"trackedDownloadState"`
	CustomFormatScore    int    `json:"customFormatScore"`
	SeriesID             int    `json:"seriesId,omitempty"`
	EpisodeID            int    `json:"episodeId,omitempty"`
	MovieID              int    `json:"movieId,omitempty"`
	StatusMessages       []struct {
		Title    string   `json:"title"`
		Messages []string `json:"messages,omitempty"`
	} `json:"statusMessages,omitempty"`
	// Protocol is "torrent" or "usenet".
	Protocol string `json:"protocol,omitempty"`
	// Added is when the row entered the queue (RFC 3339). For a held-back
	// release it is when the Arr parked it.
	Added   string `json:"added,omitempty"`
	Indexer string `json:"indexer,omitempty"`
	// DownloadClient is the Arr's own name for the client.
	DownloadClient string `json:"downloadClient,omitempty"`
}

// MatchedByID reports whether the Arr refuses the import because the
// release name's title is not one it knows for the item: it found the
// movie or series through the grab, by ID ("Found matching series via
// grab history, but release was matched to series by ID").
func (q QueueItem) MatchedByID() bool {
	for _, m := range q.StatusMessages {
		for _, t := range append([]string{m.Title}, m.Messages...) {
			l := strings.ToLower(t)
			if strings.Contains(l, "matched to") && strings.Contains(l, "by id") {
				return true
			}
		}
	}
	return false
}

// IsWaitingInQueue reports whether a queue row is a release the Arr is
// holding back instead of a download: it was never sent to a download
// client, so removing it deletes nothing.
func (q QueueItem) IsWaitingInQueue() bool {
	switch strings.ToLower(q.Status) {
	case "delay", "fallback", "downloadclientunavailable":
		return true
	}
	return false
}

// RemoveQueueItem removes one queue row (DELETE /api/v3/queue/{id}),
// never from the download client and never blocklisted. Callers must
// only pass rows that IsWaitingInQueue, so nothing on disk or in a
// download client is touched.
func (c *Client) RemoveQueueItem(ctx context.Context, id int) error {
	path := fmt.Sprintf("/api/v3/queue/%d?removeFromClient=false&blocklist=false", id)
	resp, err := c.do(ctx, "DELETE", path, nil)
	if err != nil {
		return err
	}
	return unwrap(resp)
}

// BlocklistQueueItem removes one queue row and adds its release to the
// Arr's blocklist (DELETE /api/v3/queue/{id}?blocklist=true), so the Arr
// stops grabbing it. With search it may look for another release, when its
// Redownload Failed setting is on. A release that only waits in the queue is
// blocklisted the same way.
//
// removeFromClient=false is not enough to keep the download: the Arr takes a
// blocklisted download for a failed one, and deletes a failed one that has
// finished seeding when it is set to. See ClientsThatRemove.
func (c *Client) BlocklistQueueItem(ctx context.Context, id int, search bool) error {
	path := fmt.Sprintf("/api/v3/queue/%d?removeFromClient=false&blocklist=true", id)
	if !search {
		path += "&skipRedownload=true"
	}
	resp, err := c.do(ctx, "DELETE", path, nil)
	if err != nil {
		return err
	}
	return unwrap(resp)
}

// ClientRemoval is what the Arr does with a failed download in one of its
// download clients.
type ClientRemoval struct {
	// Removes: it deletes the download with its files. Both Remove Completed
	// and Remove Failed must be on: without Remove Completed, the Arr never
	// sees a torrent as ready to be removed.
	Removes bool
	Address string // host:port as the Arr knows it
	Only    bool   // the only torrent client that is on
}

// ClientsThatRemove returns the Arr's download clients by name.
func (c *Client) ClientsThatRemove(ctx context.Context) (map[string]ClientRemoval, error) {
	resp, err := c.do(ctx, "GET", "/api/v3/downloadclient", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var clients []struct {
		ArrDownloadClient
		Completed *bool `json:"removeCompletedDownloads"`
		Failed    *bool `json:"removeFailedDownloads"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&clients); err != nil {
		return nil, fmt.Errorf("parse download clients: %w", err)
	}
	torrent := 0
	for _, cl := range clients {
		if cl.Enable && cl.Protocol == "torrent" {
			torrent++
		}
	}
	out := map[string]ClientRemoval{}
	for _, cl := range clients {
		off := (cl.Completed != nil && !*cl.Completed) || (cl.Failed != nil && !*cl.Failed)
		out[cl.Name] = ClientRemoval{
			Removes: !off || out[cl.Name].Removes,
			Address: cl.StringField("host") + ":" + cl.StringField("port"),
			Only:    cl.Enable && cl.Protocol == "torrent" && torrent == 1,
		}
	}
	return out, nil
}

// RefreshDownloads makes the Arr read its download clients now, and waits for
// it. It does so itself every minute.
func (c *Client) RefreshDownloads(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var cmd struct {
		ID     int    `json:"id"`
		Status string `json:"status"`
	}
	read := func(method, path string, body any) error {
		resp, err := c.do(ctx, method, path, body)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 300 {
			return fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		return json.NewDecoder(resp.Body).Decode(&cmd)
	}
	if err := read("POST", "/api/v3/command", map[string]string{"name": "RefreshMonitoredDownloads"}); err != nil {
		return err
	}
	for {
		switch cmd.Status {
		case "completed":
			return nil
		case "queued", "started":
		default:
			return fmt.Errorf("the refresh ended as %q", cmd.Status)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
		if err := read("GET", fmt.Sprintf("/api/v3/command/%d", cmd.ID), nil); err != nil {
			return err
		}
	}
}

// QueuePageSize is the single page ListQueue reads. A queue that
// fills it may have more rows than were returned.
const QueuePageSize = 1000

// ListQueue fetches the Arr download queue (GET /api/v3/queue). The
// include* params are accepted by whichever Arr applies (Sonarr:
// series/episode; Radarr: movie) and ignored by the other. pageSize is
// generous (1000) — a homelab queue is a handful of items; bounded so a
// compromised endpoint can't stream forever.
func (c *Client) ListQueue(ctx context.Context) ([]QueueItem, error) {
	path := fmt.Sprintf("/api/v3/queue?pageSize=%d&includeSeries=true&includeEpisode=true&includeMovie=true", QueuePageSize)
	resp, err := c.do(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var page struct {
		Records []QueueItem `json:"records"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&page); err != nil {
		return nil, fmt.Errorf("parse queue: %w", err)
	}
	return page.Records, nil
}

// LongestDelayMinutes returns the longest Usenet or torrent delay across
// all delay profiles (GET /api/v3/delayprofile), in minutes. A release
// waiting in the queue for longer than this is not waiting on a delay.
func (c *Client) LongestDelayMinutes(ctx context.Context) (int, error) {
	resp, err := c.do(ctx, "GET", "/api/v3/delayprofile", nil)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return 0, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var profiles []struct {
		UsenetDelay  int `json:"usenetDelay"`
		TorrentDelay int `json:"torrentDelay"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&profiles); err != nil {
		return 0, fmt.Errorf("parse delay profiles: %w", err)
	}
	longest := 0
	for _, p := range profiles {
		longest = max(longest, p.UsenetDelay, p.TorrentDelay)
	}
	return longest, nil
}

// ManualImportItem is the subset of /api/v3/manualimport we need: the
// per-file IMPORT-time custom-format score (often the real reason a
// download is stuck — e.g. a scene-stripped file scores far below the
// release title) + the rejection reason(s), which spell out the New-vs-
// Existing comparison in plain English. Episodes lets us match an item
// to a specific stuck queue row (Sonarr packs return one item per file).
type ManualImportItem struct {
	CustomFormatScore int `json:"customFormatScore"`
	Episodes          []struct {
		ID int `json:"id"`
	} `json:"episodes"`
	Rejections []struct {
		Reason string `json:"reason"`
	} `json:"rejections"`
}

// ManualImportForDownload returns Arr's per-file import evaluation for a
// download (GET /api/v3/manualimport?downloadId=<hash>): the import-time
// custom-format score + why each file was rejected. Used by reconcile to
// show the import score (distinct from the grab score) and the stuck
// reason. downloadId is the full qBit hash.
func (c *Client) ManualImportForDownload(ctx context.Context, downloadID string) ([]ManualImportItem, error) {
	if downloadID == "" {
		return nil, fmt.Errorf("downloadId is required")
	}
	path := fmt.Sprintf("/api/v3/manualimport?downloadId=%s", downloadID)
	resp, err := c.do(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var out []ManualImportItem
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("parse manualimport: %w", err)
	}
	return out, nil
}

// MovieFilesForMovie fetches a movie's file record(s) (GET
// /api/v3/moviefile?movieId=N). Radarr's /movie list embeds a movieFile
// but OMITS its customFormatScore, so the reconcile check reads the
// imported file's score from here instead of the list object.
func (c *Client) MovieFilesForMovie(ctx context.Context, movieID int) ([]MovieFile, error) {
	path := fmt.Sprintf("/api/v3/moviefile?movieId=%d", movieID)
	resp, err := c.do(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var out []MovieFile
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("parse moviefiles: %w", err)
	}
	return out, nil
}

// QbitImportCategories returns the pre-import + post-import categories
// configured on the Arr's enabled qBittorrent download client. Sonarr
// uses tvCategory / tvImportedCategory; Radarr uses movieCategory /
// movieImportedCategory. Empty strings when there's no qBittorrent client
// or the field is unset. Best-effort: the reconcile UI uses these to
// pre-fill the target category so the user doesn't retype it.
func (c *Client) QbitImportCategories(ctx context.Context) (preImport, postImport string, err error) {
	resp, err := c.do(ctx, "GET", "/api/v3/downloadclient", nil)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var clients []struct {
		Implementation string `json:"implementation"`
		Enable         bool   `json:"enable"`
		Fields         []struct {
			Name  string `json:"name"`
			Value any    `json:"value"`
		} `json:"fields"`
	}
	if derr := json.NewDecoder(resp.Body).Decode(&clients); derr != nil {
		return "", "", fmt.Errorf("parse download clients: %w", derr)
	}
	var fbPre, fbPost string // fallback from a disabled qBit client
	haveFb := false
	for _, cl := range clients {
		if !strings.EqualFold(cl.Implementation, "QBittorrent") {
			continue
		}
		var pre, post string
		for _, f := range cl.Fields {
			s, _ := f.Value.(string)
			switch f.Name {
			case "tvCategory", "movieCategory":
				pre = s
			case "tvImportedCategory", "movieImportedCategory":
				post = s
			}
		}
		if cl.Enable {
			return pre, post, nil // prefer the enabled client
		}
		if !haveFb {
			fbPre, fbPost, haveFb = pre, post, true
		}
	}
	return fbPre, fbPost, nil
}

// UsesHardlinks reports the "Use Hardlinks instead of Copy" setting
// under Settings > Media Management (copyUsingHardlinks). Radarr and
// Sonarr share the endpoint and the field. Read only.
func (c *Client) UsesHardlinks(ctx context.Context) (bool, error) {
	resp, err := c.do(ctx, "GET", "/api/v3/config/mediamanagement", nil)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return false, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var mm struct {
		CopyUsingHardlinks *bool `json:"copyUsingHardlinks"`
	}
	if derr := json.NewDecoder(resp.Body).Decode(&mm); derr != nil {
		return false, fmt.Errorf("parse media management settings: %w", derr)
	}
	if mm.CopyUsingHardlinks == nil {
		return false, fmt.Errorf("media management settings have no copyUsingHardlinks field")
	}
	return *mm.CopyUsingHardlinks, nil
}

// SonarrRenameRecord is the subset of /api/v3/rename we need. Sonarr
// returns ONLY files whose on-disk name differs from what the series'
// naming pattern would produce. That's exactly the TBA-refresh signal:
// a file imported as "...- TBA.mkv" whose episode now has a real title
// shows up (existingPath has TBA, newPath has the real title), while a
// file that is still genuinely TBA does NOT (target == current, so
// Sonarr omits it). No separate episode-title fetch needed.
type SonarrRenameRecord struct {
	SeriesID       int    `json:"seriesId"`
	SeasonNumber   int    `json:"seasonNumber"`
	EpisodeNumbers []int  `json:"episodeNumbers"`
	EpisodeFileID  int    `json:"episodeFileId"`
	ExistingPath   string `json:"existingPath"`
	NewPath        string `json:"newPath"`
}

// GetSonarrRenamePreview returns Sonarr's pending-rename list for one
// series (GET /api/v3/rename?seriesId=N). The TBA-refresh detector
// filters the result to records whose existingPath carries a TBA token.
func (c *Client) GetSonarrRenamePreview(ctx context.Context, seriesID int) ([]SonarrRenameRecord, error) {
	path := fmt.Sprintf("/api/v3/rename?seriesId=%d", seriesID)
	resp, err := c.do(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var out []SonarrRenameRecord
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("parse rename preview: %w", err)
	}
	return out, nil
}

// GetEpisodefile fetches one episodefile in full, used as the read leg of
// the read-modify-write recover patch. Same Radarr-parity reasoning as
// GetMovieFile — Sonarr requires the complete object on PUT, so we fetch
// → patch → PUT to preserve every field Sonarr expects.
func (c *Client) GetEpisodefile(ctx context.Context, episodefileID int) ([]byte, error) {
	path := fmt.Sprintf("/api/v3/episodefile/%d", episodefileID)
	resp, err := c.do(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

// UpdateEpisodefileReleaseGroup mirrors UpdateMovieFileReleaseGroup but
// against Sonarr's /api/v3/episodefile/{id}. Same map[string]any patch
// pattern preserves every field (mediaInfo, language, custom-format
// matches) Sonarr included in the response.
func (c *Client) UpdateEpisodefileReleaseGroup(ctx context.Context, episodefileID int, currentJSON []byte, newReleaseGroup string) error {
	var obj map[string]any
	if err := json.Unmarshal(currentJSON, &obj); err != nil {
		return fmt.Errorf("decode episodefile for patch: %w", err)
	}
	obj["releaseGroup"] = newReleaseGroup
	path := fmt.Sprintf("/api/v3/episodefile/%d", episodefileID)
	resp, err := c.do(ctx, "PUT", path, obj)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 200 || resp.StatusCode == 202 {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	snippet := strings.TrimSpace(string(bodyBytes))
	if snippet == "" {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return fmt.Errorf("HTTP %d: %s", resp.StatusCode, snippet)
}

// ListHistoryForSeries fetches grab + import events for a Sonarr series.
// One call covers the whole series — the bash _process_sonarr flow does
// the same and filters per-episode client-side. Same pagination handling
// as ListHistoryForMovie since Sonarr returns the same dual-shape
// response (bare array OR paginated `{records:[...]}` object).
func (c *Client) ListHistoryForSeries(ctx context.Context, seriesID int) ([]HistoryRecord, error) {
	path := fmt.Sprintf("/api/v3/history/series?seriesId=%d", seriesID)
	resp, err := c.do(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read history: %w", err)
	}
	trimmed := bytes.TrimLeft(body, " \t\r\n")
	if len(trimmed) > 0 && trimmed[0] == '{' {
		var paged historyResponse
		if err := json.Unmarshal(body, &paged); err != nil {
			return nil, fmt.Errorf("parse history (paginated): %w", err)
		}
		return paged.Records, nil
	}
	var records []HistoryRecord
	if err := json.Unmarshal(body, &records); err != nil {
		return nil, fmt.Errorf("parse history (array): %w", err)
	}
	return records, nil
}

// SetEpisodeFileReleaseType re-imports a Sonarr episode file with a corrected
// release type. The field is WRITE-ONLY via ManualImport (PUT /episodefile
// ignores releaseType, verified), so this is the only way to set it. The file
// is already on disk, so importMode "move" is effectively a re-link + rename
// to the naming-format path (it creates a new episodeFileId).
//
// currentJSON is the existing /episodefile/{id} record (carries the path,
// seriesId, quality, languages, releaseGroup we must echo back so Sonarr
// re-imports it identically apart from the release type). episodeIDs are the
// episodes the file covers (the caller's episode-ID join, since /episodefile
// returns episodes:null). releaseType is the canonical value
// (singleEpisode / multiEpisode / seasonPack).
func (c *Client) SetEpisodeFileReleaseType(ctx context.Context, currentJSON []byte, episodeIDs []int, releaseType string) error {
	var ef map[string]any
	if err := json.Unmarshal(currentJSON, &ef); err != nil {
		return fmt.Errorf("decode episodefile: %w", err)
	}
	path, _ := ef["path"].(string)
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("episodefile has no path")
	}
	if len(episodeIDs) == 0 {
		return fmt.Errorf("no episode ids for this file")
	}
	file := map[string]any{
		"path":        path,
		"seriesId":    ef["seriesId"],
		"episodeIds":  episodeIDs,
		"releaseType": releaseType,
	}
	// Echo back what Sonarr already knows so the re-import doesn't drop
	// quality / languages / group / flags. Only set keys that exist.
	for _, k := range []string{"quality", "languages", "releaseGroup", "indexerFlags"} {
		if val, ok := ef[k]; ok {
			file[k] = val
		}
	}
	body := map[string]any{
		"name":       "ManualImport",
		"importMode": "move",
		"files":      []any{file},
	}
	resp, err := c.do(ctx, "POST", "/api/v3/command", body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 200 || resp.StatusCode == 201 {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	snippet := strings.TrimSpace(string(bodyBytes))
	if snippet == "" {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return fmt.Errorf("HTTP %d: %s", resp.StatusCode, snippet)
}

// TriggerSonarrRenameFiles is the Sonarr equivalent of TriggerRadarrRenameFiles.
// Sonarr's command name is the same ("RenameFiles") but the body uses
// seriesId + files (an array of episodefile IDs) instead of movieId.
func (c *Client) TriggerSonarrRenameFiles(ctx context.Context, seriesID int, fileIDs []int) error {
	if len(fileIDs) == 0 {
		return nil
	}
	body := map[string]any{
		"name":     "RenameFiles",
		"seriesId": seriesID,
		"files":    fileIDs,
	}
	resp, err := c.do(ctx, "POST", "/api/v3/command", body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 200 || resp.StatusCode == 201 {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	snippet := strings.TrimSpace(string(bodyBytes))
	if snippet == "" {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return fmt.Errorf("HTTP %d: %s", resp.StatusCode, snippet)
}

// TriggerRadarrRenameFiles posts the RenameFiles command for a movie's
// files. Bash: curl POST /command with {"name":"RenameFiles","movieId":X,"files":[Y]}.
//
// The command is async on Radarr's side — Radarr queues a job and returns
// 200/201 immediately. Caller doesn't wait for completion.
func (c *Client) TriggerRadarrRenameFiles(ctx context.Context, movieID int, fileIDs []int) error {
	if len(fileIDs) == 0 {
		return nil
	}
	body := map[string]any{
		"name":    "RenameFiles",
		"movieId": movieID,
		"files":   fileIDs,
	}
	resp, err := c.do(ctx, "POST", "/api/v3/command", body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 200 || resp.StatusCode == 201 {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	snippet := strings.TrimSpace(string(bodyBytes))
	if snippet == "" {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return fmt.Errorf("HTTP %d: %s", resp.StatusCode, snippet)
}
