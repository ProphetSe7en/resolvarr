package engine

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// Title fix: swap the title part of a release name for a title the Arr
// knows, keeping everything after it (year or episode, quality, source,
// language, audio, release group) exactly as it was. Used when Radarr or
// Sonarr grabbed a release for the right item by ID but will not import
// it because the name's title is not one of the item's titles.
//
// These helpers only build candidate names. Whether a candidate is good
// is decided by the Arr's own parser, never here.

var (
	titleFixYearRE       = regexp.MustCompile(`[ ._\-(\[](?:19|20)\d{2}`)
	titleFixResolutionRE = regexp.MustCompile(`(?i)[ ._\-\[(](?:\d{3,4}[pi]|4k|uhd)(?:[ ._\-)\]]|$)`)
	// Source words mark the end of the title area when a name has no
	// resolution, so a group named like a year ("x264-2020") is never
	// read as the year.
	titleFixSourceRE = regexp.MustCompile(`(?i)[ ._\-\[(](?:blu-?ray|bdrip|brrip|dvdrip|dvd|web-?dl|webrip|web|hdtv|remux|hdrip)(?:[ ._\-)\]]|$)`)
	// A leading "[Group]" or "[site]" stays in front of the new title.
	titleFixPrefixRE  = regexp.MustCompile(`^\[[^\]]*\][ ._\-]*`)
	titleFixEpisodeRE = regexp.MustCompile(`(?i)[ ._\-](?:S\d{1,3}(?:[ ._\-]?E\d{1,4})*|\d{1,2}x\d{2,3})(?:[ ._\-]|$)`)
)

// TitlePartEnd returns where the title part of a release name ends: the
// index of the separator in front of the year (movies) or the season
// and episode (series). ok is false when no such marker follows a
// non-empty title, for example daily or anime naming.
//
// Movies use the last year before the resolution, so a title that is
// itself a year ("1917.2019...", "Blade.Runner.2049.2017...") keeps it.
func TitlePartEnd(name string, series bool) (int, bool) {
	start, end, ok := titlePart(name, series)
	if !ok || start != 0 {
		return 0, false
	}
	return end, true
}

// titlePart returns the title part as name[start:end]. start is past a
// leading "[Group]" prefix, which is not part of the title.
func titlePart(name string, series bool) (int, int, bool) {
	start := 0
	if loc := titleFixPrefixRE.FindStringIndex(name); loc != nil {
		start = loc[1]
	}
	end, ok := titlePartEnd(name[start:], series)
	if !ok {
		return 0, 0, false
	}
	return start, start + end, true
}

func titlePartEnd(name string, series bool) (int, bool) {
	if series {
		loc := titleFixEpisodeRE.FindStringIndex(name)
		if loc == nil || loc[0] == 0 {
			return 0, false
		}
		return loc[0], true
	}
	limit := len(name)
	if loc := titleFixResolutionRE.FindStringIndex(name); loc != nil {
		limit = loc[0] + 1
	} else if loc := titleFixSourceRE.FindStringIndex(name); loc != nil {
		limit = loc[0] + 1
	}
	end := -1
	// Scan every position (matches can share a separator, as in
	// "2049.2017"), keeping years that end at a separator or the end.
	for i := 1; i < limit; i++ {
		m := titleFixYearRE.FindStringIndex(name[i-1:])
		if m == nil {
			break
		}
		start, stop := i-1+m[0], i-1+m[1]
		if start >= limit {
			break
		}
		if stop == len(name) || strings.ContainsRune(" ._-)]", rune(name[stop])) {
			if start > 0 {
				end = start
			}
		}
		i = start + 1
	}
	// Leave the separators (and an opening bracket) before the year with
	// the rest of the name.
	for end > 0 && strings.ContainsRune(" ._-([", rune(name[end-1])) {
		end--
	}
	if end <= 0 {
		return 0, false
	}
	return end, true
}

// nameSeparator is the word separator a release name uses: a dot unless
// the title part has spaces and no dots.
func nameSeparator(titlePart string) string {
	if strings.Contains(titlePart, " ") && !strings.Contains(titlePart, ".") {
		return " "
	}
	return "."
}

var asciiFold = strings.NewReplacer(
	"æ", "ae", "Æ", "Ae", "ø", "o", "Ø", "O", "å", "a", "Å", "A",
	"ä", "a", "Ä", "A", "ö", "o", "Ö", "O", "ü", "u", "Ü", "U", "ß", "ss",
	"é", "e", "É", "E", "è", "e", "È", "E", "ê", "e", "á", "a", "à", "a",
	"í", "i", "ó", "o", "ú", "u", "ñ", "n", "ç", "c",
)

var parenGroupRE = regexp.MustCompile(`\s*[(\[][^)\]]*[)\]]`)

// titleWords splits a title into words: letters and digits only, so
// punctuation, dashes and brackets become breaks and apostrophes vanish
// ("Ocean's Eleven" -> Oceans Eleven).
func titleWords(title string) []string {
	title = strings.NewReplacer("'", "", "’", "", "`", "").Replace(title)
	return strings.FieldsFunc(title, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// TitleCandidates turns an item's titles into title parts to try, in
// order: each title as it is, without a bracketed suffix like "(NO)",
// and with special letters folded to plain ASCII. A trailing year equal
// to the item's year is dropped (the name carries the year already).
// Duplicates are removed; the list is capped so a title with many
// alternatives costs a bounded number of parse calls.
func TitleCandidates(title string, alternates []string, year int, sep string) []string {
	const maxCandidates = 12
	yearStr := ""
	if year > 0 {
		yearStr = strconv.Itoa(year)
	}
	seen := map[string]bool{}
	var out []string
	add := func(t string) {
		words := titleWords(t)
		if len(words) > 1 && yearStr != "" && words[len(words)-1] == yearStr {
			words = words[:len(words)-1]
		}
		if len(words) == 0 {
			return
		}
		c := strings.Join(words, sep)
		key := strings.ToLower(c)
		if seen[key] || len(out) >= maxCandidates {
			return
		}
		seen[key] = true
		out = append(out, c)
	}
	for _, t := range append([]string{title}, alternates...) {
		add(t)
		add(parenGroupRE.ReplaceAllString(t, ""))
		add(asciiFold.Replace(t))
		add(asciiFold.Replace(parenGroupRE.ReplaceAllString(t, "")))
	}
	return out
}

// replaceTitlePart returns name with name[start:end] replaced by title.
func replaceTitlePart(name string, start, end int, title string) string {
	if start < 0 || end <= start || end > len(name) {
		return name
	}
	return name[:start] + title + name[end:]
}

// TitleFixCandidates lists the names to try for a release name: each
// candidate title in place of the current title part. Names equal to
// the current one are left out. ok is false when the name has no title
// part to replace.
func TitleFixCandidates(name string, series bool, title string, alternates []string, year int) ([]string, bool) {
	start, end, ok := titlePart(name, series)
	if !ok {
		return nil, false
	}
	sep := nameSeparator(name[start:end])
	// Series names carry no separate year, so a year in the show's title
	// ("Doctor Who (2005)") must stay in the candidate.
	if series {
		year = 0
	}
	var out []string
	for _, t := range TitleCandidates(title, alternates, year, sep) {
		if n := replaceTitlePart(name, start, end, t); n != name {
			out = append(out, n)
		}
	}
	return out, true
}

// YearFixName returns a movie release name with its year (the one right
// after the title part) replaced by year, keeping every other character.
// Some trackers and indexers carry the wrong year (a festival or local
// release year), and Radarr then will not tie the name to the movie.
// ok is false when the name has no year there or already has this one.
// Whether the new name is right is decided by Radarr's parser, never here.
func YearFixName(name string, year int) (string, bool) {
	if year < 1900 || year > 2099 {
		return name, false
	}
	_, end, ok := titlePart(name, false)
	if !ok {
		return name, false
	}
	i := end
	for i < len(name) && strings.ContainsRune(" ._-([", rune(name[i])) {
		i++
	}
	if i+4 > len(name) {
		return name, false
	}
	cur := name[i : i+4]
	if _, err := strconv.Atoi(cur); err != nil || (i+4 < len(name) && name[i+4] >= '0' && name[i+4] <= '9') {
		return name, false
	}
	want := strconv.Itoa(year)
	if cur == want {
		return name, false
	}
	return name[:i] + want + name[i+4:], true
}
