package apphealth

// What to do about problems we recognise. Anything else shows only the
// app's own words: we never guess at a fix.
const (
	helpUnreachable    = "resolvarr cannot reach the app. Is it running, and is the address under Connections right?"
	helpOdd            = "Something answers, but not the way the app should. Check the address under Connections. A login page in front of the app also gives this."
	helpKeyRefused     = "The API key was refused. Copy it again from the app and save it under Connections."
	helpIndexerPaused  = "Prowlarr tries again by itself. If it keeps coming back, open the indexer in Prowlarr and press Test to see the reason."
	helpIRCDown        = "autobrr cannot reach the server. Check the address and port, and whether the tracker has announced downtime."
	helpIRCLogin       = "The server refused the login. Check the nick, account and password for the network in autobrr. Some trackers need NickServ instead of SASL."
	helpIRCChannel     = "autobrr is on the server but not in the announce channel. Usually an invite is missing: check the invite command and your IRC key at the tracker."
	helpMatrixLogin    = "Log in to the Matrix network again in autobrr."
	helpMatrixDown     = "autobrr cannot reach the Matrix server. If it does not pass by itself, check the address and the login in autobrr."
	helpMatrixRoom     = "Check that your Matrix account is invited to the room, and that the room name in autobrr is right."
	helpMatrixIndexer  = "No indexer in autobrr uses this room. Check the room name, and that its indexer is added."
	helpNoAccess       = "The key works, but has no access to what App health reads. Give it read access in the app under Settings, API keys."
	helpFeed           = "Open the feed in autobrr and press Test to see the error. Often the address or the API key has changed at the tracker."
	helpList           = "Open the list in autobrr and refresh it to try again. Check the address and the API key it uses."
	helpRetired        = "Remove the indexer in autobrr, and from the filters that use it."
	helpQbitOffline    = "qBittorrent cannot listen for connections, so nothing goes up or down. If it runs through a VPN, check the VPN and the network interface set in qBittorrent."
	helpQbitFirewalled = "No one has been able to connect to qBittorrent from outside. Check that the listening port is open, also in the VPN. If you cannot open a port, ignore this."
	helpQuiBackup      = "Check that the backup folder in qui has free space and can be written to, then run a backup by hand."
	helpQuiCrossSeed   = "Often an indexer that does not answer. If the next run fails too, open Cross-seed in qui to see the run."
	helpQuiRSS         = "Open RSS in qui or qBittorrent and refresh the feed. Often the address or the passkey has changed at the tracker."
	helpQuiIndexer     = "Open the indexer in qui and press Test. If it comes from Prowlarr, look there too. This counts the last 7 days, so it can stay here for some days after it is fixed."
	helpQuiScan        = "Check that qui can read the folder. The run in qui shows more."
	helpQuiPassword    = "Enter the password for this qBittorrent again in qui."
	helpQuiDown        = "Check that qBittorrent is running, and that the address and login in qui are right."
)

// quiTexts covers what qui itself warns about.
var quiTexts = map[string]struct{ title, help string }{
	"recording_stopped":             {"qui cannot save its statistics", "Check that the disk with the qui database has free space, and that qui can write to it."},
	"low_disk":                      {"The disk with the qui database is almost full", "Free up space. When the disk is full, qui cannot save anything."},
	"shrink_failed":                 {"qui could not make its database smaller", "qui runs as before. It needs free space of up to two times the size of the database. Close the notice in qui when you have seen it."},
	"pre_migration_copy_failed":     {"qui could not copy its database before an update", "qui runs as before, but you cannot go back to the previous version. Check the free space, and close the notice in qui when you have seen it."},
	"redacted_key_rejected":         {"Redacted refused the API key in qui", helpGazelleKey},
	"orpheus_key_rejected":          {"Orpheus refused the API key in qui", helpGazelleKey},
	"library_scan_schedule_blocked": {"qui cannot start the planned Library Scan", "Open the Library Scan settings in qui. Usually an indexer or an instance it uses is turned off or removed."},
}

const helpGazelleKey = "Make a new API key with the Torrents permission at the site, and save it in qui under Gazelle (OPS/RED). If the site has blocked your IP address, a new key does not help: contact the staff."

type providerText struct {
	severity string
	title    string
	help     string
}

// bazarrTexts covers the reasons Bazarr gives for pausing a provider. An
// error needs something done; a warning usually passes by itself.
var bazarrTexts = map[string]providerText{
	"AuthenticationError":   {SevError, "refused the login", "Check the user name and password for this provider in Bazarr under Settings, Providers."},
	"ConfigurationError":    {SevError, "is not set up right", "Check the settings for this provider in Bazarr under Settings, Providers."},
	"ForbiddenError":        {SevError, "refuses access", "Check your account at the provider, and the login or API key in Bazarr under Settings, Providers."},
	"PaymentRequired":       {SevError, "needs a paid account", "Check your account at the provider, or turn the provider off in Bazarr."},
	"IPAddressBlocked":      {SevError, "has blocked your IP address", "Too many searches can lead to this. Wait for the block to end, and search less often."},
	"TooManyRequests":       {SevWarning, "has had too many requests", helpLimit},
	"APIThrottled":          {SevWarning, "has had too many requests", helpLimit},
	"DownloadLimitExceeded": {SevWarning, "has reached its download limit", helpLimit},
	"SearchLimitReached":    {SevWarning, "has reached its search limit", helpLimit},
	"ServiceUnavailable":    {SevWarning, "does not answer", helpProviderDown},
	"Timeout":               {SevWarning, "does not answer", helpProviderDown},
	"timeout":               {SevWarning, "does not answer", helpProviderDown},
	"TimeoutError":          {SevWarning, "does not answer", helpProviderDown},
	"ConnectTimeout":        {SevWarning, "does not answer", helpProviderDown},
	"ReadTimeout":           {SevWarning, "does not answer", helpProviderDown},
	"ConnectionError":       {SevWarning, "does not answer", helpProviderDown},
}

const (
	helpLimit        = "Bazarr tries again by itself. If it happens every day, search less often or add another provider."
	helpProviderDown = "Usually passes by itself. After several days, check whether the site still exists, and turn the provider off in Bazarr if not."
)

func bazarrText(status string) providerText {
	if t, ok := bazarrTexts[status]; ok {
		return t
	}
	return providerText{SevWarning, "is paused", ""}
}
