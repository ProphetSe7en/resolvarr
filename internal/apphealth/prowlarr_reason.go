package apphealth

import (
	"context"
	"encoding/json"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Prowlarr does not say why an indexer is paused, but it writes it in its
// log at the same moment. The lines also hold addresses with passkeys, so a
// line is never shown: only what kind of failure it was, and the short
// error text of the site when there is one.

type prowlarrLog struct {
	Time    time.Time `json:"time"`
	Logger  string    `json:"logger"`
	Message string    `json:"message"`
}

type prowlarrIndexer struct {
	ID             int      `json:"id"`
	Name           string   `json:"name"`
	Enable         bool     `json:"enable"`
	Implementation string   `json:"implementation"`
	URLs           []string `json:"indexerUrls"`
	Fields         []struct {
		Name  string `json:"name"`
		Value any    `json:"value"`
	} `json:"fields"`
}

// urls returns the addresses of the site. One the user filled in is only
// among the settings.
func (ix prowlarrIndexer) urls() []string {
	out := slices.Clone(ix.URLs)
	for _, f := range ix.Fields {
		if v, _ := f.Value.(string); f.Name == "baseUrl" && v != "" {
			out = append(out, v)
		}
	}
	return out
}

type pauseReason struct {
	severity string
	title    string // follows "is paused"
	help     string
	message  string
}

var (
	reStatus = regexp.MustCompile(`(?:: |\[)(\d{3})[.:]\w`)
	reTags   = regexp.MustCompile(`<[^>]*>`)
	// reAddress takes all of an address, also the parts Prowlarr has hidden.
	reAddress = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://\S+`)
	reHost    = regexp.MustCompile(`\(([A-Za-z0-9_.-]+):\d+\)`)

	reLoginText = regexp.MustCompile(`(?i)passkey|api.?key|password|user ?name|credential|log ?in|token`)
	reBadLogin  = regexp.MustCompile(`log ?in failed|(invalid|wrong|incorrect|bad|not match).{0,40}(user ?name|password|passkey|api.?key|log ?in)|(user ?name|password|passkey|api.?key|log ?in).{0,40}(invalid|wrong|incorrect|not match)`)

	// What a site writes can hold a name, a key or anything else, so it is
	// only shown when all of it is words from this list.
	reWord     = regexp.MustCompile(`[\p{L}\p{N}]+`)
	knownWords = map[string]bool{}
)

func init() {
	for _, w := range strings.Fields(`a account an and api are at auth authentication authorization authorized bad banned be been
		blocked by cannot check client could credentials daily denied disabled does download error exceeded exist expired failed
		forbidden from generate get has have in inactive incorrect internal invalid ip is it key later limit limited log login
		maintenance many match missing must need new no not of on or our page parameter parked passkey password per permission
		please provided rate reached reason refused request requests required reset seedbox server service session site slow
		suspended temporarily the this to token too torrent try unauthorized unavailable under unknown up use used user username
		valid wait was went with wrong you your access again down allowed only vip`) {
		knownWords[w] = true
	}
}

// prowlarrLogs reads the newest warnings and errors. Each also holds a long
// technical part, so only what is needed is kept. Without the log the pause
// is still shown, only without the reason.
func prowlarrLogs(ctx context.Context, c *client) (logs []prowlarrLog) {
	_ = c.stream(ctx, "/api/v1/log?page=1&pageSize=200&sortKey=time&sortDirection=descending&level=warn", func(d *json.Decoder) error {
		if t, err := d.Token(); err != nil || t != json.Delim('{') {
			return errOddAnswer()
		}
		for d.More() {
			name, err := d.Token()
			if err != nil {
				return err
			}
			if name != "records" {
				var skip json.RawMessage
				if err := d.Decode(&skip); err != nil {
					return err
				}
				continue
			}
			if t, err := d.Token(); err != nil || t != json.Delim('[') {
				return err
			}
			for d.More() {
				var l prowlarrLog
				if err := d.Decode(&l); err != nil {
					return err
				}
				logs = append(logs, l)
			}
			return nil
		}
		return nil
	})
	return logs
}

// hosts returns the sites in the first line. The rest is what the site
// answered, and can link to anything.
func (l prowlarrLog) hosts() (out []string) {
	first, _, _ := strings.Cut(l.Message, "\n")
	for _, raw := range reURL.FindAllString(first, -1) {
		if u, err := url.Parse(strings.TrimRight(raw, ".,;:!")); err == nil && u.Hostname() != "" {
			out = append(out, strings.ToLower(u.Hostname()))
		}
	}
	for _, m := range reHost.FindAllStringSubmatch(first, -1) {
		out = append(out, strings.ToLower(m[1]))
	}
	return out
}

func (ix prowlarrIndexer) owns(host string) bool {
	return slices.ContainsFunc(ix.urls(), func(own string) bool {
		u, err := url.Parse(own)
		return err == nil && u.Hostname() != "" && strings.EqualFold(u.Hostname(), host)
	})
}

// isLocal says whether a host is on the user's own network, such as a proxy.
func isLocal(host string) bool {
	if ip := net.ParseIP(host); ip != nil {
		v4 := ip.To4() // 100.64.0.0/10 is what Tailscale gives out
		return ip.IsPrivate() || ip.IsLoopback() || (v4 != nil && v4[0] == 100 && v4[1]&0xc0 == 64)
	}
	return !strings.Contains(host, ".") ||
		slices.ContainsFunc([]string{".local", ".lan", ".internal", ".home.arpa"}, func(end string) bool { return strings.HasSuffix(host, end) })
}

// about says whether a log line is about this indexer. The name of the
// logger is only used when no other indexer shares it.
func (l prowlarrLog) about(ix prowlarrIndexer, all []prowlarrIndexer) bool {
	if slices.ContainsFunc(l.hosts(), ix.owns) {
		return true
	}
	return l.Logger != "" && l.Logger == ix.Implementation &&
		!slices.ContainsFunc(all, func(o prowlarrIndexer) bool { return o.ID != ix.ID && o.Implementation == ix.Implementation })
}

// lastLogged is when the log last said something about the indexer, within
// the longest time Prowlarr pauses one.
func lastLogged(ix prowlarrIndexer, all []prowlarrIndexer, logs []prowlarrLog, now time.Time) *time.Time {
	for _, l := range logs { // the newest first
		if now.Sub(l.Time) > 24*time.Hour {
			return nil
		}
		if l.about(ix, all) {
			return &l.Time
		}
	}
	return nil
}

// whyPaused finds the reason in the lines from when the indexer last
// failed. ok is false when the log does not tell.
func whyPaused(ix prowlarrIndexer, all []prowlarrIndexer, failed time.Time, logs []prowlarrLog) (r pauseReason, ok bool) {
	var text, site, status string
	proxy := false
	for _, l := range logs {
		if d := l.Time.Sub(failed); d < -15*time.Second || d > 5*time.Second || !l.about(ix, all) {
			continue
		}
		first, body, _ := strings.Cut(l.Message, "\n")
		plain := reAddress.ReplaceAllStringFunc(first, func(u string) string {
			if strings.HasSuffix(u, ":") {
				return ":"
			}
			return ""
		})
		proxy = proxy || len(ix.urls()) > 0 && slices.ContainsFunc(l.hosts(), func(h string) bool { return isLocal(h) && !ix.owns(h) })
		text += " " + strings.ToLower(plain)
		if m := reStatus.FindStringSubmatch(plain); m != nil && status == "" {
			status = m[1]
		}
		if site == "" {
			site = siteError(body)
		}
	}
	has := func(words ...string) bool {
		return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(text, w) })
	}
	if proxy {
		return pauseReason{SevWarning, "its proxy failed", "The proxy this indexer uses, such as FlareSolverr, does not run or could not get past the site. Check that it runs and is up to date, and press Test for it in Prowlarr under Settings, Indexers.", ""}, true
	}
	switch {
	case has("cloudflare"):
		r = pauseReason{SevWarning, "the site is behind Cloudflare", "Prowlarr needs FlareSolverr to get past it. Set it up in Prowlarr under Settings, Indexers, and give the indexer the same tag.", ""}
	case status == "429" || has("limit reached", "toomanyrequests"):
		r = pauseReason{SevWarning, "too many requests", "Prowlarr tries again by itself. If it happens often, let fewer apps use this indexer, or search less often.", ""}
	case status == "401" || has("credentials", "status unauthorized") || (status == "403" && reLoginText.MatchString(site)) ||
		(has("processing indexer feed") && reBadLogin.MatchString(text)):
		r = pauseReason{SevError, "the site refused the login", "Check the user name, password, passkey or API key for this indexer in Prowlarr, and press Test.", ""}
	case status == "403" || has("status forbidden"):
		r = pauseReason{SevWarning, "the site refused access", "Often the login has expired, or your IP address is blocked. Check that you can log in at the site, then open the indexer in Prowlarr and press Test.", ""}
	case strings.HasPrefix(status, "5") || has("server is unavailable"):
		r = pauseReason{SevWarning, "the site does not work right now", "Usually passes by itself. After several days, check whether the site still exists.", ""}
	case has("timed out", "timeout", "dns/ssl", "currently unavailable", "unable to connect"):
		r = pauseReason{SevWarning, "the site does not answer", "Usually passes by itself. If many indexers fail at once, check the network, DNS and VPN that Prowlarr uses.", ""}
	default:
		return r, false
	}
	site = safeText(site)
	switch {
	case site != "" && status != "":
		r.message = "The site answered with HTTP " + status + ": " + site
	case site != "":
		r.message = "The site answered: " + site
	case status != "":
		r.message = "The site answered with HTTP " + status + "."
	}
	return r, true
}

// siteError takes the error text out of a JSON answer. It can hold personal
// things: see safeText.
func siteError(body string) string {
	var d map[string]any
	if json.Unmarshal([]byte(strings.TrimSpace(body)), &d) != nil {
		return ""
	}
	for _, k := range []string{"error", "message", "detail"} {
		if s, _ := d[k].(string); strings.TrimSpace(s) != "" {
			return strings.Join(strings.Fields(reTags.ReplaceAllString(s, " ")), " ")
		}
	}
	return ""
}

// safeText returns s when every word in it is a common one, and else nothing.
func safeText(s string) string {
	if len(s) > 200 {
		return ""
	}
	for _, w := range reWord.FindAllString(strings.ToLower(s), -1) {
		if !knownWords[w] {
			return ""
		}
	}
	return s
}
