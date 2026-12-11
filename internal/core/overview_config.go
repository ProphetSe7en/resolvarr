package core

// OverviewConfig holds the Overview page setup, so it is the same in every
// browser: whether the page is shown, and the cards per app.
type OverviewConfig struct {
	Hidden bool `json:"hidden,omitempty"`
	// Cards per app ("radarr", "sonarr"). An app with no entry uses the
	// ready-made cards the page ships with.
	Cards map[string][]OverviewCard `json:"cards,omitempty"`
	// Numbers marks the apps whose saved cards have had the number cards
	// offered. Cards saved before number cards existed get the ready-made
	// ones once; after that, removing them all sticks.
	Numbers map[string]bool `json:"numbers,omitempty"`
}

// OverviewCard is one card. The page decides what the values mean; the
// server only checks their shape (see api/overview_config.go).
type OverviewCard struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Kind     string   `json:"kind,omitempty"` // "" or "pct": a percentage; "bars": breakdown bars; "num": one number
	Props    []string `json:"props"`
	Tags     []string `json:"tags"`
	NotProps []string `json:"notProps"`
	NotTags  []string `json:"notTags"`
	Match    string   `json:"match,omitempty"`
	Base     string   `json:"base,omitempty"`
	Color    string   `json:"color,omitempty"`
	Detail   string   `json:"detail,omitempty"`
	// DetailTags are the tags a "tags" breakdown counts, in the order
	// picked (up to 8).
	DetailTags []string `json:"detailTags,omitempty"`
	Bars       []string `json:"bars,omitempty"`
	// A number card counts the titles in Set ("all", "file", "missing",
	// "waiting", "unmon") or, with Show "size", adds up their size.
	Set  string `json:"set,omitempty"`
	Show string `json:"show,omitempty"`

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
	if o.Numbers != nil {
		out.Numbers = make(map[string]bool, len(o.Numbers))
		for k, v := range o.Numbers {
			out.Numbers[k] = v
		}
	}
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
			c.DetailTags = cloneList(c.DetailTags)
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
