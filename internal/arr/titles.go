package arr

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
)

// ItemTitles is a movie's or series' title plus the alternative titles
// the Arr knows for it.
type ItemTitles struct {
	Title      string
	Year       int
	Alternates []string
}

// GetItemTitles reads a movie (Radarr) or series (Sonarr) with its
// alternative titles. Both Arrs return them as alternateTitles[].title.
func (c *Client) GetItemTitles(ctx context.Context, arrType string, itemID int) (ItemTitles, error) {
	var path string
	switch arrType {
	case "radarr":
		path = fmt.Sprintf("/api/v3/movie/%d", itemID)
	case "sonarr":
		path = fmt.Sprintf("/api/v3/series/%d", itemID)
	default:
		return ItemTitles{}, fmt.Errorf("unknown arr type: %s", arrType)
	}
	resp, err := c.do(ctx, "GET", path, nil)
	if err != nil {
		return ItemTitles{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		return ItemTitles{}, ErrItemNotFound
	}
	if resp.StatusCode != 200 {
		return ItemTitles{}, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var raw struct {
		Title           string `json:"title"`
		Year            int    `json:"year"`
		AlternateTitles []struct {
			Title string `json:"title"`
		} `json:"alternateTitles"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return ItemTitles{}, fmt.Errorf("parse item: %w", err)
	}
	out := ItemTitles{Title: raw.Title, Year: raw.Year}
	for _, a := range raw.AlternateTitles {
		if a.Title != "" {
			out.Alternates = append(out.Alternates, a.Title)
		}
	}
	return out, nil
}

// ParseMatch is what the Arr makes of a release name: the movie or
// series it maps to (0 when none) and the title it read from the name.
type ParseMatch struct {
	ItemID      int
	ParsedTitle string
}

// ParseTitle asks the Arr which movie or series a release name points
// to (GET /api/v3/parse?title=). It is the Arr's own parser and title
// matching, so a name it maps to the right item is a name it will
// import. Read only.
func (c *Client) ParseTitle(ctx context.Context, arrType, title string) (ParseMatch, error) {
	if arrType != "radarr" && arrType != "sonarr" {
		return ParseMatch{}, fmt.Errorf("unknown arr type: %s", arrType)
	}
	resp, err := c.do(ctx, "GET", "/api/v3/parse?title="+url.QueryEscape(title), nil)
	if err != nil {
		return ParseMatch{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return ParseMatch{}, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var raw struct {
		Movie *struct {
			ID int `json:"id"`
		} `json:"movie"`
		Series *struct {
			ID int `json:"id"`
		} `json:"series"`
		ParsedMovieInfo *struct {
			MovieTitle string `json:"movieTitle"`
		} `json:"parsedMovieInfo"`
		ParsedEpisodeInfo *struct {
			SeriesTitle string `json:"seriesTitle"`
		} `json:"parsedEpisodeInfo"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return ParseMatch{}, fmt.Errorf("parse response: %w", err)
	}
	var m ParseMatch
	switch arrType {
	case "radarr":
		if raw.Movie != nil {
			m.ItemID = raw.Movie.ID
		}
		if raw.ParsedMovieInfo != nil {
			m.ParsedTitle = raw.ParsedMovieInfo.MovieTitle
		}
	case "sonarr":
		if raw.Series != nil {
			m.ItemID = raw.Series.ID
		}
		if raw.ParsedEpisodeInfo != nil {
			m.ParsedTitle = raw.ParsedEpisodeInfo.SeriesTitle
		}
	}
	return m, nil
}

// ListQueueWithUnknown is ListQueue plus the rows the Arr could not tie
// to a movie or series by name (includeUnknown*Items). A download that
// was grabbed for the right item but whose name uses another title is
// such a row in Sonarr; the default queue leaves it out.
func (c *Client) ListQueueWithUnknown(ctx context.Context) ([]QueueItem, error) {
	path := fmt.Sprintf("/api/v3/queue?pageSize=%d&includeSeries=true&includeEpisode=true&includeMovie=true&includeUnknownSeriesItems=true&includeUnknownMovieItems=true", QueuePageSize)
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
