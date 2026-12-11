package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"unicode/utf8"

	"resolvarr/internal/core"
)

// Limits on what the Overview page may store. Generous for real use,
// small enough that the config file cannot be filled with junk.
const (
	overviewMaxBody    = 256 << 10
	overviewMaxCards   = 60
	overviewMaxNameLen = 80
	overviewMaxListLen = 100
	overviewMaxTagLen  = 120
	overviewMaxIDLen   = 64
)

var (
	overviewKeyRe = regexp.MustCompile(`^[a-z0-9]{1,32}$`)
	overviewIDRe  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// overviewMaxDetailTags is how many tags a card's breakdown can pick.
const overviewMaxDetailTags = 8

func overviewApp(r *http.Request) (string, bool) {
	switch app := r.PathValue("app"); app {
	case "radarr", "sonarr":
		return app, true
	}
	return "", false
}

func oneOf(v string, allowed ...string) bool {
	for _, a := range allowed {
		if v == a {
			return true
		}
	}
	return false
}

// validateOverviewCards checks the shape of the cards. It does not judge
// which picks make sense; the page does that.
func validateOverviewCards(cards []core.OverviewCard) error {
	if len(cards) > overviewMaxCards {
		return fmt.Errorf("at most %d cards", overviewMaxCards)
	}
	seen := map[string]bool{}
	keys := func(what string, list []string) error {
		if len(list) > overviewMaxListLen {
			return fmt.Errorf("%s: too many entries", what)
		}
		for _, k := range list {
			if !overviewKeyRe.MatchString(k) {
				return fmt.Errorf("%s: %q is not a valid value", what, k)
			}
		}
		return nil
	}
	tags := func(what string, list []string) error {
		if len(list) > overviewMaxListLen {
			return fmt.Errorf("%s: too many entries", what)
		}
		for _, t := range list {
			if t == "" || utf8.RuneCountInString(t) > overviewMaxTagLen {
				return fmt.Errorf("%s: a tag is empty or too long", what)
			}
		}
		return nil
	}
	for i, c := range cards {
		where := fmt.Sprintf("card %d", i+1)
		if !overviewIDRe.MatchString(c.ID) {
			return fmt.Errorf("%s: id is missing or not valid", where)
		}
		if seen[c.ID] {
			return fmt.Errorf("%s: id %q is used twice", where, c.ID)
		}
		seen[c.ID] = true
		if !oneOf(c.Kind, "", "pct", "bars", "num") {
			return fmt.Errorf("%s: kind must be pct, bars or num", where)
		}
		if !oneOf(c.Set, "", "all", "file", "missing", "waiting", "unmon") || !oneOf(c.Show, "", "count", "size") {
			return fmt.Errorf("%s: number settings are not valid", where)
		}
		if !oneOf(c.Match, "", "all", "any") {
			return fmt.Errorf("%s: match must be all or any", where)
		}
		if !oneOf(c.Base, "", "all", "disk", "uhd") {
			return fmt.Errorf("%s: base must be all, disk or uhd", where)
		}
		if !oneOf(c.Detail, "", "dvprofile", "audio", "video", "resolution", "source", "group", "tags") {
			return fmt.Errorf("%s: detail is not a breakdown", where)
		}
		if len(c.DetailTags) > overviewMaxDetailTags {
			return fmt.Errorf("%s: a breakdown takes at most %d tags", where, overviewMaxDetailTags)
		}
		if c.Color != "" && !overviewKeyRe.MatchString(c.Color) {
			return fmt.Errorf("%s: color is not valid", where)
		}
		if c.Logo != "" && !overviewLogoIDRe.MatchString(c.Logo) {
			return fmt.Errorf("%s: logo is not valid", where)
		}
		if !oneOf(c.LogoPlace, "", "side") || !oneOf(c.LogoBg, "", "keep") || !oneOf(c.LogoColors, "", "asis") || !oneOf(c.LogoTone, "", "dark", "light") {
			return fmt.Errorf("%s: logo settings are not valid", where)
		}
		for _, b := range c.Bars {
			if !oneOf(b, "audio", "video", "resolution", "source") {
				return fmt.Errorf("%s: bars: %q is not a bar", where, b)
			}
		}
		for _, err := range []error{
			keys(where+": props", c.Props), keys(where+": notProps", c.NotProps),
			tags(where+": tags", c.Tags), tags(where+": notTags", c.NotTags),
			tags(where+": detailTags", c.DetailTags),
		} {
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// handleSetOverviewCards stores the cards of one app.
func (s *Server) handleSetOverviewCards(w http.ResponseWriter, r *http.Request) {
	app, ok := overviewApp(r)
	if !ok {
		writeError(w, 400, "app must be radarr or sonarr")
		return
	}
	var cards []core.OverviewCard
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, overviewMaxBody)).Decode(&cards); err != nil {
		writeError(w, 400, "invalid body")
		return
	}
	if cards == nil {
		cards = []core.OverviewCard{}
	}
	// A name made from the picks can run long; keep the start of it.
	// Missing lists are stored as empty ones.
	for i := range cards {
		for _, l := range []*[]string{&cards[i].Props, &cards[i].Tags, &cards[i].NotProps, &cards[i].NotTags} {
			if *l == nil {
				*l = []string{}
			}
		}
		if r := []rune(cards[i].Name); len(r) > overviewMaxNameLen {
			cards[i].Name = string(r[:overviewMaxNameLen])
		}
	}
	if err := validateOverviewCards(cards); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	for _, card := range cards {
		if card.Logo == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(s.overviewLogoDir(), card.Logo+".png")); err != nil {
			writeError(w, 400, "the logo on card \""+card.Name+"\" is gone; upload it again")
			return
		}
	}
	if err := s.App.Config.Update(func(c *core.Config) {
		if c.Overview.Cards == nil {
			c.Overview.Cards = map[string][]core.OverviewCard{}
		}
		c.Overview.Cards[app] = cards
		if c.Overview.Numbers == nil {
			c.Overview.Numbers = map[string]bool{}
		}
		c.Overview.Numbers[app] = true
	}); err != nil {
		writeError(w, 500, err.Error())
		return
	}
	s.pruneOverviewLogos()
	writeJSON(w, map[string]string{"status": "ok"})
}

// handleSetOverviewShown turns the Overview page on or off.
func (s *Server) handleSetOverviewShown(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Hidden bool `json:"hidden"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req); err != nil {
		writeError(w, 400, "invalid body")
		return
	}
	if err := s.App.Config.Update(func(c *core.Config) { c.Overview.Hidden = req.Hidden }); err != nil {
		writeError(w, 500, err.Error())
		return
	}
	writeJSON(w, map[string]string{"status": "ok"})
}
