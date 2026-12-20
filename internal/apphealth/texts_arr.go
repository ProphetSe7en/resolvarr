package apphealth

import "strings"

// arrHelp says what to do about what Radarr, Sonarr and Prowlarr report.
// One check can report several things, told apart by the part after # in its
// wiki address. Messages cannot be used: they follow the language of the app.
func arrHelp(source, wikiURL string) string {
	if _, at, ok := strings.Cut(wikiURL, "#"); ok && arrByWiki[at] != "" {
		return arrByWiki[at]
	}
	return arrByCheck[source]
}

const (
	arrPaused      = "It is tried again by itself, but the wait gets longer each time. To try now, open it in the app and press Test, which also shows the reason. Not in use any more? Turn it off."
	arrRemotePath  = "The app cannot find the downloads where the download client says they are. Use the same paths in both containers, or add a Remote Path Mapping under Settings, Download Clients."
	arrRootMissing = "Check that the disk or share is mounted and that the container can see the folder. If you have moved the library, give what still uses the old folder the new one."
	arrListRoot    = "Check first that the disk or share is mounted and that the container can see the folder. Have you moved the library? Then open the list under Settings, Import Lists, and choose the new folder."
	arrSiteLogin   = "Check the settings for login with OIDC under Settings, General, and that the login server answers."
	arrUpdatePerm  = "The app may not write to its own program folder. In Docker, update by pulling a new image instead."
)

// arrByWiki is for checks that report more than one thing.
var arrByWiki = map[string]string{
	"series-removed-from-thetvdb": "Usually the series was a duplicate, or is now part of another one. Remove it without deleting the files, search for the right series and add that one. Then bring the files in with Manual Import, and check the season numbers: they can be different.",
	"movie-was-removed-from-tmdb": "Usually the movie was a duplicate or has a new ID. Remove it without deleting the files, then search for it and add it again. Not found? It can be a miniseries, so try Sonarr.",

	"no-download-client-is-available":            "Add a download client under Settings, Download Clients, or turn on the one you have.",
	"unable-to-communicate-with-download-client": "Check that the download client is running. Then open it under Settings, Download Clients, check address, port and login, and press Test.",

	"missing-root-folder": arrRootMissing,
	"empty-root-folder":   "The folder is there but has nothing in it. If it should have files, check that the disk or share is mounted.",

	"docker-bad-remote-path-mapping": arrRemotePath,
	"bad-remote-path-mapping":        "Check the Remote Path Mapping under Settings, Download Clients. The folder it points to must exist inside the container.",
	"bad-download-client-settings":   "Check the download folder set in the download client. It must be a path this app can also open.",
	"permissions-error":              "The app may not open the download folder. Check the permissions on the folder, and that both containers run with the same user and group.",
	"remote-path-file-removed":       "A download was removed before it was imported. Check whether another program cleans up in the download folder.",
	"remote-path-import-failed":      "Look in Activity, Queue for the download that could not be imported. It shows the reason.",

	"no-indexers-available-with-rss-sync-enabled-sonarr-will-not-grab-new-releases-automatically":              "Turn on RSS for at least one indexer under Settings, Indexers.",
	"no-indexers-available-with-rss-sync-enabled-radarr-will-not-grab-new-releases-automatically":              "Turn on RSS for at least one indexer under Settings, Indexers.",
	"no-indexers-available-with-automatic-search-enabled-sonarr-will-not-provide-any-automatic-search-results": "Turn on Automatic Search for at least one indexer under Settings, Indexers.",
	"no-indexers-available-with-automatic-search-enabled-radarr-will-not-provide-any-automatic-search-results": "Turn on Automatic Search for at least one indexer under Settings, Indexers.",
	"no-indexers-available-with-interactive-search-enabled":                                                    "Turn on Interactive Search for at least one indexer under Settings, Indexers.",

	"new-update-is-available": "Update when it suits you. In Docker, pull a new image.",
	"cannot-install-update-because-startup-folder-is-not-writable-by-the-user": arrUpdatePerm,
	"cannot-install-update-because-ui-folder-is-not-writable-by-the-user":      arrUpdatePerm,
}

// arrByCheck is for checks that report one thing.
var arrByCheck = map[string]string{ // #nosec G101 -- help texts for health checks, no credentials
	"RemovedSeriesCheck": "Remove the series without deleting the files, search for the right one and add that instead.",
	"RemovedMovieCheck":  "Remove the movie without deleting the files, then search for it and add it again.",

	"RootFolderCheck":                arrRootMissing,
	"MovieCollectionRootFolderCheck": "Check first that the disk or share is mounted and that the container can see the folder. Have you moved the library? Then open the collection under Collections and choose the new folder.",
	"ImportListRootFolderCheck":      arrListRoot,
	"MountCheck":                     "The app can read the library but not change it. Check that the disk or share is not mounted as read only, also in the Docker settings.",
	"RecyclingBinCheck":              "Check the permissions on the recycling bin folder, or choose another one under Settings, Media Management.",

	"DownloadClientStatusCheck":                    arrPaused,
	"DownloadClientRootFolderCheck":                "The download client saves into your library. Give it a folder of its own, outside the root folder, or files can be lost.",
	"DownloadClientSortingCheck":                   "Turn off sorting in the download client for this category. It moves files before they can be imported.",
	"DownloadClientRemovesCompletedDownloadsCheck": "Set the download client to keep finished downloads for at least 14 days, or they can be gone before they are imported.",
	"RemotePathMappingCheck":                       arrRemotePath,
	"ImportMechanismCheck":                         "Turn on Completed Download Handling under Settings, Download Clients. Without it, finished downloads are not imported.",

	"IndexerStatusCheck":         arrPaused,
	"IndexerRssCheck":            arrPaused, // all of them paused; the rest is in arrByWiki
	"IndexerSearchCheck":         arrPaused,
	"IndexerLongTermStatusCheck": "Open the indexer in the app and press Test to see the reason. Often the site is down, or the login or API key has changed.",
	"IndexerDownloadClientCheck": "The indexer is tied to a download client that is turned off or gone. Open the indexer and choose another one, or none.",
	"IndexerJackettAllCheck":     "Add each tracker from Jackett as its own indexer instead of using the one for all.",
	"PTPOldSettingsCheck":        "Open the PassThePopcorn indexer and enter the ApiUser and ApiKey from your profile at the site.",

	"IndexerCheck":                   "Add an indexer in Prowlarr, or turn on one you have.",
	"IndexerNoDefinitionCheck":       "Prowlarr no longer supports this indexer. Remove it, and look for it again under Add Indexer in case it has a new name.",
	"OutdatedDefinitionCheck":        "Remove the indexer in Prowlarr and add it again. If you cannot find it there, the site is no longer supported.",
	"IndexerVIPCheck":                "Renew VIP at the site if you want to keep it, and enter the new date on the indexer in Prowlarr.",
	"IndexerVIPExpiredCheck":         "Renew VIP at the site and enter the new date on the indexer in Prowlarr. If you do not want VIP any more, remove the date there.",
	"IndexerProxyStatusCheck":        "Check that the proxy is running, for example FlareSolverr. Then press Test on it in Prowlarr under Settings, Indexers.",
	"ApplicationStatusCheck":         "Prowlarr cannot send indexers to this app. Check that the app is running, then press Test on it in Prowlarr under Settings, Apps.",
	"ApplicationLongTermStatusCheck": "Prowlarr has not reached this app for over 6 hours. Check the address and the API key in Prowlarr under Settings, Apps, and press Test.",

	"ImportListStatusCheck":   "Usually the site behind the list is down, and it passes by itself. If not, open the list under Settings, Import Lists, and press Test.",
	"NotificationStatusCheck": "Open the notification and press Test to see the reason. Not in use any more? Turn it off.",
	"SlackUrlCheck":           "Set the notification up again as Discord instead of Slack.",

	"AllowedHostsCheck":      "Under Settings, General, fill in Allowed Hosts with the names and IP addresses you use to open the app, including those other apps use. Or set Authentication Required to Enabled.",
	"ApiKeyValidationCheck":  "The API key is too short. Make a new one under Settings, General, and change it in the apps that use it.",
	"ProxyCheck":             "Check the proxy under Settings, General, and that it is running.",
	"SystemTimeCheck":        "Set the clock on the server right, and turn on automatic time (NTP).",
	"OidcConfigurationCheck": arrSiteLogin,
	"ReleaseBranchCheck":     "Choose a valid branch under Settings, General, or the app gets no updates.",
	"AppDataLocationCheck":   "The settings are stored in the program folder and can be lost in an update. Move them out before you update.",
	"NamingConfigCheck":      "Remove the old tokens from the folder format under Settings, Media Management.",
	"MetadataCheck":          "Turn off Kometa under Settings, Metadata.",
}
