package core

// OverviewConfig holds the Overview page setup, so it is the same in every
// browser: whether the page is shown, and the cards per app.
type OverviewConfig struct {
	Hidden bool `json:"hidden,omitempty"`
	// Cards per app ("radarr", "sonarr"). An app with no entry uses the
	// ready-made cards the page ships with.
	Cards map[string][]OverviewCard `json:"cards,omitempty"`
}

// OverviewCard is one card. The page decides what the values mean; the
// server only checks their shape (see api/overview_config.go).
type OverviewCard struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Kind     string   `json:"kind,omitempty"` // "" or "pct": a percentage; "bars": breakdown bars
	Props    []string `json:"props"`
	Tags     []string `json:"tags"`
	NotProps []string `json:"notProps"`
	NotTags  []string `json:"notTags"`
	Match    string   `json:"match,omitempty"`
	Base     string   `json:"base,omitempty"`
	Color    string   `json:"color,omitempty"`
	Detail   string   `json:"detail,omitempty"`
	Bars     []string `json:"bars,omitempty"`

	// An optional logo the user uploaded, shown on the card. Logo is the
	// file id; the rest say how it is shown.
	Logo       string `json:"logo,omitempty"`
	LogoPlace  string `json:"logoPlace,omitempty"`  // "" (large, on top) or "side"
	LogoBg     string `json:"logoBg,omitempty"`     // "" (background removed) or "keep"
	LogoColors string `json:"logoColors,omitempty"` // "" (follow the theme) or "asis"
	LogoTone   string `json:"logoTone,omitempty"`   // "dark" or "light", found at upload
	LogoHasBg  bool   `json:"logoHasBg,omitempty"`  // the upload had a solid background
	HideName   bool   `json:"hideName,omitempty"`
}

func cloneOverview(o OverviewConfig) OverviewConfig {
	out := OverviewConfig{Hidden: o.Hidden}
	if o.Cards == nil {
		return out
	}
	out.Cards = make(map[string][]OverviewCard, len(o.Cards))
	for app, cards := range o.Cards {
		cp := make([]OverviewCard, len(cards))
		for i, c := range cards {
			c.Props = cloneList(c.Props)
			c.Tags = cloneList(c.Tags)
			c.NotProps = cloneList(c.NotProps)
			c.NotTags = cloneList(c.NotTags)
			c.Bars = cloneList(c.Bars)
			cp[i] = c
		}
		out.Cards[app] = cp
	}
	return out
}

// cloneList keeps an empty list empty rather than nil, so it goes back to
// the page as [] and not null.
func cloneList(in []string) []string {
	if in == nil {
		return nil
	}
	return append(make([]string, 0, len(in)), in...)
}
