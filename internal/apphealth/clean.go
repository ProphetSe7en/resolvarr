package apphealth

import (
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"
)

const maxText = 1000

var (
	reURL    = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://[^\s"'<>()\[\]]+`)
	reSecret = regexp.MustCompile(`(?i)\b((?:api[_-]?key|pass(?:key|word|wd)?|token|auth(?:key)?|rss(?:key)?|torrent_pass|secret)\s*[=:]\s*)[^\s&,;"']+`)
	reLong   = regexp.MustCompile(`[A-Za-z0-9_-]{20,}`)
)

// Clean makes a message from an app safe to save and show. Trackers put
// personal keys in their addresses, so an address loses everything after ?
// and every long key in its path, and so do loose keys in the text.
func Clean(s string) string {
	s = strings.TrimSpace(s)
	s = reURL.ReplaceAllStringFunc(s, func(raw string) string {
		tail := ""
		for len(raw) > 0 && strings.ContainsRune(".,;:!", rune(raw[len(raw)-1])) {
			tail = raw[len(raw)-1:] + tail
			raw = raw[:len(raw)-1]
		}
		u, err := url.Parse(raw)
		if err != nil {
			return "[address]" + tail
		}
		return u.Scheme + "://" + u.Host + hideLong(u.EscapedPath()) + tail
	})
	s = reSecret.ReplaceAllString(s, "${1}[hidden]")
	s = hideLong(s)
	if utf8.RuneCountInString(s) > maxText {
		s = string([]rune(s)[:maxText]) + "..."
	}
	return s
}

// hideLong replaces runs that look like a key: long, and with both letters
// and digits. A long word or file name with separators is left alone.
func hideLong(s string) string {
	return reLong.ReplaceAllStringFunc(s, func(w string) string {
		digits, letters, seps := 0, 0, 0
		for _, r := range w {
			switch {
			case r >= '0' && r <= '9':
				digits++
			case r == '-' || r == '_':
				seps++
			default:
				letters++
			}
		}
		if digits < 4 || letters == 0 || seps > 5 {
			return w
		}
		return "[hidden]"
	})
}

// cleanLink returns link only when it is a normal web address.
func cleanLink(link string) string {
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return ""
	}
	return u.String()
}
