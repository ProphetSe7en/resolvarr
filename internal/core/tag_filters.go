package core

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// TagFilter is a saved filter on the Tag inventory page: a name, the
// text typed in the tag search and the "Set by" choice. Filters are
// shared by every instance of one app type; the counts are worked out
// in the browser for the instance on screen.
type TagFilter struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Search string `json:"search,omitempty"`
	SetBy  string `json:"setBy,omitempty"`
}

const (
	TagFilterNameMaxLen   = 40
	TagFilterSearchMaxLen = 200
	TagFiltersMax         = 30
)

// TagFilterSetByValues are the "Set by" choices the page offers.
var TagFilterSetByValues = map[string]bool{
	"resolvarr": true, "groups": true, "audio": true, "video": true, "dv": true, "other": true,
}

var tagFilterIDRe = regexp.MustCompile(`^[a-z0-9]{1,32}$`)

// NormalizeTagFilters trims and checks a full list of filters before it
// is stored. It returns the cleaned list or a message for the user.
func NormalizeTagFilters(in []TagFilter) ([]TagFilter, error) {
	if len(in) > TagFiltersMax {
		return nil, fmt.Errorf("at most %d saved filters", TagFiltersMax)
	}
	out := make([]TagFilter, 0, len(in))
	seenID := map[string]bool{}
	seenName := map[string]bool{}
	for _, f := range in {
		f.ID = strings.TrimSpace(f.ID)
		f.Name = strings.TrimSpace(f.Name)
		f.Search = strings.TrimSpace(f.Search)
		f.SetBy = strings.TrimSpace(f.SetBy)
		if !tagFilterIDRe.MatchString(f.ID) {
			return nil, fmt.Errorf("filter %q has an invalid id", f.Name)
		}
		if seenID[f.ID] {
			return nil, fmt.Errorf("two filters share the id %q", f.ID)
		}
		seenID[f.ID] = true
		if f.Name == "" {
			return nil, fmt.Errorf("a filter needs a name")
		}
		if utf8.RuneCountInString(f.Name) > TagFilterNameMaxLen {
			return nil, fmt.Errorf("the name %q is too long (at most %d characters)", f.Name, TagFilterNameMaxLen)
		}
		key := strings.ToLower(f.Name)
		if seenName[key] {
			return nil, fmt.Errorf("there is already a filter called %q", f.Name)
		}
		seenName[key] = true
		if utf8.RuneCountInString(f.Search) > TagFilterSearchMaxLen {
			return nil, fmt.Errorf("the search in %q is too long", f.Name)
		}
		if f.SetBy != "" && !TagFilterSetByValues[f.SetBy] {
			return nil, fmt.Errorf("filter %q has an unknown Set by value", f.Name)
		}
		if f.Search == "" && f.SetBy == "" {
			return nil, fmt.Errorf("filter %q has no search and no Set by", f.Name)
		}
		out = append(out, f)
	}
	return out, nil
}
