package api

import (
	"context"
	"errors"

	"resolvarr/internal/arr"
	"resolvarr/internal/core/engine"
)

// titleFixArr is the part of the Arr client the title fix uses: the
// item's titles and the Arr's own parser.
type titleFixArr interface {
	GetItemTitles(ctx context.Context, arrType string, itemID int) (arr.ItemTitles, error)
	ParseTitle(ctx context.Context, arrType, title string) (arr.ParseMatch, error)
}

// Title fix outcomes.
const (
	titleFixMatches  = "matches"   // the name already points to the item
	titleFixFound    = "found"     // Suggested points to the item
	titleFixNone     = "none"      // no candidate the Arr confirms
	titleFixNoTitle  = "no-title"  // the name has no title part to swap
	titleFixNoItem   = "no-item"   // the item is gone from the Arr
	titleFixArrError = "arr-error" // the Arr could not be asked
)

// titleFixResult is what suggestMatchingName found for one name.
type titleFixResult struct {
	Outcome   string `json:"outcome"`
	Current   string `json:"current"`
	Suggested string `json:"suggested,omitempty"`
	// ParsedTitle is the title the Arr reads from the current name, for
	// showing why it does not match.
	ParsedTitle string `json:"parsedTitle,omitempty"`
	// YearFixed is set when Suggested also carries Radarr's year in place
	// of the name's year.
	YearFixed bool   `json:"yearFixed,omitempty"`
	Err       string `json:"error,omitempty"`
}

// suggestMatchingName finds a name the Arr will tie to itemID: the
// current name with its title part swapped for one of the item's
// titles, and for a movie, failing that, with Radarr's year in place of
// the name's year. A candidate is only returned when the Arr's parser maps it to
// the same item, so nothing here guesses. Read only.
func suggestMatchingName(ctx context.Context, client titleFixArr, appType string, itemID int, name string) titleFixResult {
	res := titleFixResult{Current: name}
	if itemID <= 0 || name == "" {
		res.Outcome = titleFixNoItem
		return res
	}
	cur, err := client.ParseTitle(ctx, appType, name)
	if err != nil {
		res.Outcome, res.Err = titleFixArrError, err.Error()
		return res
	}
	res.ParsedTitle = cur.ParsedTitle
	if cur.ItemID == itemID {
		res.Outcome = titleFixMatches
		return res
	}
	titles, err := client.GetItemTitles(ctx, appType, itemID)
	if err != nil {
		if errors.Is(err, arr.ErrItemNotFound) {
			res.Outcome = titleFixNoItem
		} else {
			res.Outcome, res.Err = titleFixArrError, err.Error()
		}
		return res
	}
	candidates, ok := engine.TitleFixCandidates(name, appType == "sonarr", titles.Title, titles.Alternates, titles.Year)
	if !ok {
		res.Outcome = titleFixNoTitle
		return res
	}
	tried := map[string]bool{}
	try := func(cands []string) (bool, error) {
		for _, c := range cands {
			if tried[c] {
				continue
			}
			tried[c] = true
			m, err := client.ParseTitle(ctx, appType, c)
			if err != nil {
				return false, err
			}
			if m.ItemID == itemID {
				res.Outcome, res.Suggested = titleFixFound, c
				return true, nil
			}
		}
		return false, nil
	}
	if found, err := try(candidates); err != nil || found {
		if err != nil {
			res.Outcome, res.Err = titleFixArrError, err.Error()
		}
		return res
	}
	// The title alone was not enough: for a movie, try Radarr's year in
	// place of the name's year, first with the name's own title, then with
	// each of the movie's titles. Some trackers and indexers both carry
	// the wrong year, so the name never matches as it is.
	if appType != "sonarr" {
		if yearName, ok := engine.YearFixName(name, titles.Year); ok {
			more, _ := engine.TitleFixCandidates(yearName, false, titles.Title, titles.Alternates, titles.Year)
			if found, err := try(append([]string{yearName}, more...)); err != nil || found {
				if err != nil {
					res.Outcome, res.Err = titleFixArrError, err.Error()
				}
				res.YearFixed = found
				return res
			}
		}
	}
	res.Outcome = titleFixNone
	return res
}
