package apphealth

import (
	"slices"
	"strings"
)

// The page shows a problem once, also when several apps report it. Two apps
// with the same message share one row, which names them both. And one
// failing indexer in Prowlarr also gives a warning in every Radarr and
// Sonarr that uses it: then the row is the one in Prowlarr, since
// that is where it is fixed. Radarr and Sonarr can go on about it for a while
// after that, and then they share one row. The history still holds them all.

// fromProwlarr ends the name of every indexer Prowlarr adds to an app.
const fromProwlarr = " (Prowlarr)"

// ownIndexer marks an indexer that does not come from Prowlarr, so it is not
// mistaken for one there with the same name.
const ownIndexer = "own: "

// indexerNames returns the indexers a health message from Radarr or Sonarr
// is about, those from Prowlarr named as there. It is nil for other messages
// and for one without names.
func indexerNames(source, msg string) []string {
	if source != "IndexerStatusCheck" && source != "IndexerLongTermStatusCheck" {
		return nil
	}
	_, list, ok := strings.Cut(msg, ": ")
	if !ok {
		return nil
	}
	var names []string
	for _, n := range strings.Split(list, ", ") {
		n = strings.TrimSpace(n)
		if n == "" {
			continue
		}
		if name, ok := strings.CutSuffix(n, fromProwlarr); ok && name != "" {
			names = append(names, Clean(name))
		} else {
			names = append(names, ownIndexer+Clean(n))
		}
	}
	return names
}

func isProwlarr(r *record) bool { return strings.HasPrefix(r.App, KindProwlarr+":") }

// newIndexer says whether i is about an indexer that r was not about. Radarr
// and Sonarr have one message for all of them, so it can look the same.
func (r *record) newIndexer(i Issue) bool {
	if isProwlarr(r) || len(r.Indexers) == 0 {
		return false
	}
	return len(i.Indexers) == 0 || slices.ContainsFunc(i.Indexers, func(n string) bool { return !slices.Contains(r.Indexers, n) })
}

// sameProblem finds the records that only repeat another one, and the
// records each of them repeats. A record is only left to Prowlarr when that
// covers all of it, and is still open if this one is.
func (h *history) sameProblem(want choices) map[*record][]*record {
	source := map[string][]*record{}
	for _, r := range h.Records {
		if want.takesPart(r) && isProwlarr(r) {
			for _, n := range r.Indexers {
				source[n] = append(source[n], r)
			}
		}
	}
	out := map[*record][]*record{}
	var rest []*record
	for _, r := range h.Records {
		if !want.takesPart(r) {
			continue
		}
		if len(r.Indexers) == 0 {
			rest = append(rest, r)
			continue
		}
		if isProwlarr(r) {
			continue // always a row of its own
		}
		var from []*record
		for _, n := range r.Indexers {
			var best *record
			for _, p := range source[n] {
				outlived := r.SolvedAt == nil && (p.SolvedAt != nil || (p.Gone && !r.Gone))
				if p.Ignored != IgnoreAlways && (!r.overlaps(p) || (outlived && !want.off(p))) {
					continue // it outlived that one, or was another time
				}
				// With more than one Prowlarr: the one that needs a look.
				if best == nil || (best.Ignored != "" && p.Ignored == "") || (best.SolvedAt != nil && p.SolvedAt == nil) {
					best = p
				}
			}
			if best == nil {
				from = nil
				break
			}
			from = append(from, best)
		}
		if from != nil {
			out[r] = from
		} else {
			rest = append(rest, r)
		}
	}

	// What is left can still be the same in several apps. The one that
	// started first gets the row, after those in apps that can be read.
	unread := func(r *record) bool { return h.Apps[r.App] != nil && h.Apps[r.App].Fails > 0 }
	slices.SortStableFunc(rest, func(a, b *record) int {
		if unread(a) != unread(b) {
			if unread(b) {
				return -1
			}
			return 1
		}
		return a.Since.Compare(b.Since)
	})
	var rows []*record
	for _, r := range rest {
		i := slices.IndexFunc(rows, func(p *record) bool {
			return p.App != r.App && sameCheck(p.Key, r.Key) && p.Gone == r.Gone && p.Severity == r.Severity && p.Title == r.Title && p.Message == r.Message &&
				slices.Equal(p.Indexers, r.Indexers) && (p.Ignored == "") == (r.Ignored == "") &&
				(p.SolvedAt == nil) == (r.SolvedAt == nil) && r.overlaps(p)
		})
		if i < 0 {
			rows = append(rows, r)
		} else {
			out[r] = []*record{rows[i]}
		}
	}
	return out
}

// overlaps says whether both problems were there at the same time.
func (r *record) overlaps(p *record) bool {
	return (r.SolvedAt == nil || !r.SolvedAt.Before(p.Since)) && (p.SolvedAt == nil || !p.SolvedAt.Before(r.Since))
}

// sameCheck compares keys without the number a second message from the same
// check gets.
func sameCheck(a, b string) bool {
	a, _, _ = strings.Cut(a, "#")
	b, _, _ = strings.Cut(b, "#")
	return a == b
}

// repeats returns the records that share the row of p because the message is
// the same, so a choice for the row goes for them too. What only repeats
// Prowlarr keeps its own choice: Radarr has one message for all indexers,
// and the next one can be about another.
func (h *history) repeats(p *record, want choices) (out []*record) {
	if isProwlarr(p) && len(p.Indexers) > 0 {
		return nil
	}
	for r, from := range h.sameProblem(want) {
		if slices.Contains(from, p) {
			out = append(out, r)
		}
	}
	return out
}
