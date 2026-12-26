package apphealth

import (
	"slices"
	"strings"
)

// WarningKind is one kind of warning an app can give, which the user can
// turn off for that app.
type WarningKind struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// kindRule finds the kind from the key of a problem. The first that fits
// wins.
type kindRule struct {
	WarningKind
	starts []string
}

// servarrKinds is for the checks Radarr, Sonarr and Prowlarr have. Names
// that begin the same belong together, also checks that come later.
var servarrKinds = []kindRule{
	{WarningKind{"movies", "Movies removed from TMDb"}, []string{"health:RemovedMovie"}},
	{WarningKind{"series", "Series removed from TheTVDB"}, []string{"health:RemovedSeries"}},
	{WarningKind{"lists", "Import lists"}, []string{"health:ImportList"}},
	{WarningKind{"indexers", "Indexers"}, []string{"indexer:", "health:Indexer", "health:PTPOldSettings", "health:OutdatedDefinition"}},
	{WarningKind{"clients", "Download clients"}, []string{"health:DownloadClient", "health:ImportMechanism", "health:RemotePathMapping"}},
	{WarningKind{"folders", "Folders and mounts"}, []string{"health:RootFolder", "health:MovieCollectionRootFolder", "health:Mount", "health:Recycl"}},
	{WarningKind{"notifications", "Notifications"}, []string{"health:Notification", "health:SlackUrl"}},
	{WarningKind{"updates", "Updates"}, []string{"health:Update", "health:ReleaseBranch"}},
	{WarningKind{"stuck", "Downloads that are not imported"}, []string{"stuck:"}},
	{WarningKind{KindLoops, "Possible grab loops"}, []string{"loop:"}},
	{WarningKind{"waiting", "Never sent to the download client"}, []string{"waiting:"}},
	{WarningKind{"apps", "Connected apps"}, []string{"health:Application"}},
	{WarningKind{"rules", "Rules in resolvarr"}, []string{"rule:"}},
	{WarningKind{"other", "Everything else"}, []string{"health:"}},
}

func servarr(ids ...string) (out []kindRule) {
	for _, r := range servarrKinds {
		if slices.Contains(ids, r.ID) {
			out = append(out, r)
		}
	}
	return out
}

var warningKinds = map[string][]kindRule{
	KindRadarr:   servarr("movies", "lists", "indexers", "clients", "folders", "notifications", "updates", "stuck", "loops", "waiting", "rules", "other"),
	KindSonarr:   servarr("series", "lists", "indexers", "clients", "folders", "notifications", "updates", "stuck", "loops", "waiting", "rules", "other"),
	KindProwlarr: servarr("indexers", "clients", "notifications", "updates", "apps", "other"),
	KindBazarr: {
		{WarningKind{"providers", "Subtitle providers"}, []string{"provider:"}},
		{WarningKind{"other", "Everything else"}, []string{"health:"}},
	},
	KindAutobrr: {
		{WarningKind{"irc", "IRC"}, []string{"irc:"}},
		{WarningKind{"matrix", "Matrix"}, []string{"matrix:"}},
		{WarningKind{"feeds", "Feeds"}, []string{"feed:"}},
		{WarningKind{"lists", "Lists"}, []string{"list:"}},
		{WarningKind{"retired", "Indexers no longer supported"}, []string{"retired:"}},
	},
	KindClonarr: {
		{WarningKind{"sync", "Profiles that could not be synced"}, []string{"sync:"}},
		{WarningKind{"gone", "Profiles that are gone"}, []string{"gone:"}},
		{WarningKind{"guides", "TRaSH Guides"}, []string{"guides"}},
	},
	KindQbit: {
		{WarningKind{"connection", "Firewalled or no connection"}, []string{"connection:"}},
		{WarningKind{"login", "resolvarr cannot log in"}, []string{"login"}},
	},
	KindQui: {
		{WarningKind{"instances", "qBittorrent instances"}, []string{"instance:"}},
		{WarningKind{"notices", "Warnings from qui itself"}, []string{"notice:"}},
		{WarningKind{"backups", "Backups"}, []string{"backup:"}},
		{WarningKind{"cross-seed", "Cross-seed"}, []string{"cross-seed"}},
		{WarningKind{"orphan-scan", "Orphan scan"}, []string{"orphan-scan:"}},
		{WarningKind{"dir-scan", "Dir Scan"}, []string{"dir-scan:"}},
		{WarningKind{"rss", "RSS"}, []string{"rss:"}},
		{WarningKind{"indexers", "Indexers"}, []string{"indexer:"}},
	},
}

// WarningKinds lists what the user can turn off for a kind of app. That an
// app does not answer, or refuses the key, is not one of them: then nothing
// else from it can be trusted.
func WarningKinds(app string) []WarningKind {
	out := []WarningKind{}
	for _, r := range warningKinds[app] {
		out = append(out, r.WarningKind)
	}
	return out
}

// kindOf returns the kind of one problem, or empty when it cannot be turned
// off.
func kindOf(app, key string) string {
	for _, r := range warningKinds[app] {
		if slices.ContainsFunc(r.starts, func(s string) bool { return strings.HasPrefix(key, s) }) {
			return r.ID
		}
	}
	return ""
}

// KindLoops is the kind of a possible grab loop. A download that is stuck
// can be one, and keeps its key.
const KindLoops = "loops"

func (r *record) kind() string {
	if r.Kind != "" {
		return r.Kind
	}
	app, _, _ := strings.Cut(r.App, ":")
	return kindOf(app, r.Key)
}

// choices is what the user wants to see.
type choices struct {
	shown map[string]bool
	muted map[string][]string
}

func choicesOf(apps []App) choices {
	c := choices{map[string]bool{}, map[string][]string{}}
	for _, a := range apps {
		c.shown[a.ID], c.muted[a.ID] = !a.Off, a.Muted
	}
	return c
}

func (c choices) off(r *record) bool {
	k := r.kind()
	return k != "" && slices.Contains(c.muted[r.App], k)
}

// takesPart says whether r can have a row or share one. An indexer in
// Prowlarr does, also when the user turned that off there: the warnings in
// Radarr and Sonarr about the same indexer must then not take its place.
func (c choices) takesPart(r *record) bool {
	return c.shown[r.App] && (!c.off(r) || (isProwlarr(r) && len(r.Indexers) > 0))
}
