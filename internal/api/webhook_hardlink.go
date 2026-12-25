package api

// webhook_hardlink.go: the Hardlink check webhook function.
//
// After an import, Radarr and Sonarr send the file's new path (path)
// and the file it came from in the download folder (sourcePath). When
// the import made a hardlink, both paths point at the same file on
// disk. When it copied, they are two files, and the movie or episode
// takes up its space twice while the torrent seeds. Radarr and Sonarr
// copy without saying so when the hardlink fails, so this check is
// the only place the user hears about it.
//
// The check reads only: two stat calls, plus one GET of the Arr's
// media management settings when the file was copied, to say why.
// It never changes a file, a tag or a setting.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"resolvarr/internal/core"
)

// HardlinkDetail is the notification payload for a copied import.
type HardlinkDetail struct {
	File   string // file name in the media folder
	Size   int64  // bytes; 0 when unknown
	Reason string // plain-language likely reason and fix
}

// hardlinkSettingTimeout bounds the media management GET so a slow Arr
// cannot hold the webhook response.
const hardlinkSettingTimeout = 5 * time.Second

func (s *Server) dispatchHardlinkCheck(
	ctx context.Context,
	rule *core.WebhookRule,
	cfg core.Config,
	env *connectEventEnvelope,
	body []byte,
) functionResult {
	fn := core.WebhookFnHardlinkCheck
	if env.EventType != string(core.WebhookEventDownload) {
		return functionResult{Function: fn, OK: true, Summary: "skipped (not a Download event)"}
	}
	var payload downloadEventPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return functionResult{Function: fn, OK: false, Summary: "decode payload failed", Err: err}
	}
	ed := extractDownload(rule.AppType, payload)
	if !ed.OK || ed.FilePath == "" {
		return functionResult{Function: fn, OK: true, Summary: "skipped (no imported file on the event)"}
	}
	if ed.SourcePath == "" {
		return functionResult{Function: fn, OK: true, Summary: "skipped (the event does not say where the file came from, for example a manual import from a folder)"}
	}
	// Usenet clients unpack and delete, so the import is never a
	// hardlink, and their folder is often not mounted in resolvarr.
	if isUsenetClient(payload.DownloadClientType) {
		return functionResult{Function: fn, OK: true, Summary: "skipped (Usenet download, which is never hardlinked)"}
	}
	inst := findInstanceByID(cfg, rule.InstanceID)
	if inst == nil {
		return functionResult{Function: fn, OK: false, Summary: "instance vanished between event receive and dispatch"}
	}

	dst := inst.TranslatePath(ed.FilePath)
	src := inst.TranslatePath(ed.SourcePath)
	verdict, err := compareImportedFile(dst, src)
	switch verdict {
	// No Err on these two: History prints Err instead of Summary, and
	// the Summary says what to do. Other errors than "not found" (for
	// example permission denied) are added to it.
	case hardlinkUnreadable:
		return functionResult{Function: fn, OK: false,
			Summary: "can't read the imported file " + dst + ". Mount the media folder in resolvarr and check the path mappings" + statErrSuffix(err)}
	case hardlinkNoDownloadFolder:
		return functionResult{Function: fn, OK: false,
			Summary: "can't see the download folder for " + src + ". Mount it in resolvarr, the same way as the media folder" + statErrSuffix(err)}
	case hardlinkSourceGone:
		return functionResult{Function: fn, OK: true,
			Summary: "skipped (the downloaded file is gone, so there is nothing to compare: normal for Usenet or a moved download)"}
	case hardlinkLinked:
		return functionResult{Function: fn, OK: true, Summary: "hardlinked (the media file and the download are the same file)"}
	}

	// Copied. A season pack sends one import per episode; only the
	// first copied file of a download is reported.
	if ed.DownloadID != "" && !hardlinkReports.firstReport(inst.ID, ed.DownloadID, time.Now()) {
		return functionResult{Function: fn, OK: true,
			Summary: "skipped (copied too, but the warning was already given for an earlier file of this download)"}
	}

	// Ask the Arr whether hardlinks are on, to name the likely reason.
	// A failed read falls back to naming both reasons.
	arrName := arrDisplayName(rule.AppType)
	var on *bool
	sctx, cancel := context.WithTimeout(ctx, hardlinkSettingTimeout)
	if v, serr := s.arrClientFor(inst).UsesHardlinks(sctx); serr == nil {
		on = &v
	}
	cancel()
	reason := hardlinkReason(arrName, on)

	size := int64(0)
	if st, serr := os.Stat(dst); serr == nil {
		size = st.Size()
	}
	return functionResult{
		Function: fn,
		OK:       true,
		Warning:  true,
		Summary:  "copied, not hardlinked: " + reason,
		Detail: HardlinkDetail{
			File:   path.Base(filepath.ToSlash(ed.FilePath)),
			Size:   size,
			Reason: reason,
		},
	}
}

type hardlinkVerdict int

const (
	hardlinkLinked hardlinkVerdict = iota
	hardlinkCopied
	hardlinkSourceGone
	hardlinkUnreadable       // the imported file can't be read
	hardlinkNoDownloadFolder // nothing of the download folder is visible
)

// compareImportedFile decides whether dst (the imported file) is the
// same file on disk as src (the download it came from). Both are paths
// inside this container.
//
// A missing src has two very different causes. The download may be
// gone (Usenet unpacks and deletes, or the file was moved): then the
// folders above it still exist and there is nothing to report. Or the
// download folder is not mounted in this container at all: then
// nothing between the shared root of the two paths and src exists, and
// the check can never work until the user mounts it.
func compareImportedFile(dst, src string) (hardlinkVerdict, error) {
	dstInfo, err := os.Stat(dst)
	if err != nil {
		return hardlinkUnreadable, err
	}
	srcInfo, err := os.Stat(src)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return hardlinkNoDownloadFolder, err
		}
		if downloadFolderVisible(dst, src) {
			return hardlinkSourceGone, nil
		}
		return hardlinkNoDownloadFolder, err
	}
	if os.SameFile(dstInfo, srcInfo) {
		return hardlinkLinked, nil
	}
	return hardlinkCopied, nil
}

// downloadFolderVisible reports whether any folder above src, below the
// root src shares with dst, exists. "/data/.torrents/movies/x/f.mkv"
// against "/data/media/movies/y/f.mkv" checks /data/.torrents/movies/x,
// /data/.torrents/movies and /data/.torrents.
func downloadFolderVisible(dst, src string) bool {
	dst = filepath.Clean(dst)
	src = filepath.Clean(src)
	shared := sharedRoot(dst, src)
	if filepath.Dir(src) == shared {
		// The download sat in the folder the media file is also under,
		// which exists since the media file does.
		return true
	}
	for dir := filepath.Dir(src); dir != shared && dir != "/" && dir != "."; dir = filepath.Dir(dir) {
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			return true
		}
	}
	return false
}

// sharedRoot is the longest folder both paths start with ("/" at least).
func sharedRoot(a, b string) string {
	as := strings.Split(filepath.Dir(a), string(filepath.Separator))
	bs := strings.Split(filepath.Dir(b), string(filepath.Separator))
	n := 0
	for n < len(as) && n < len(bs) && as[n] == bs[n] {
		n++
	}
	root := strings.Join(as[:n], string(filepath.Separator))
	if root == "" {
		return "/"
	}
	return root
}

// hardlinkReason names the likely reason a hardlink was not made, with
// what to do about it. on is nil when the setting could not be read.
func hardlinkReason(arrName string, on *bool) string {
	switch {
	case on != nil && !*on:
		return fmt.Sprintf("Hardlinks are off in %s. Turn on Use Hardlinks instead of Copy under Settings > Media Management.", arrName)
	case on != nil && *on:
		return fmt.Sprintf("Hardlinks are on in %s, but making the link failed. The download folder and the media folder are probably on different disks, pools or shares, or are mapped into %s as two separate folders.", arrName, arrName)
	default:
		return fmt.Sprintf("Either hardlinks are off in %s (Settings > Media Management), or the download folder and the media folder are on different disks, pools or shares.", arrName)
	}
}

// formatFileSize renders bytes as MiB below 1 GiB, else GiB, with two
// decimals.
func formatFileSize(b int64) string {
	const mib = 1 << 20
	const gib = 1 << 30
	if b < gib {
		return fmt.Sprintf("%.2f MiB", float64(b)/mib)
	}
	return fmt.Sprintf("%.2f GiB", float64(b)/gib)
}

// isUsenetClient reports whether the Arr's download client type names a
// Usenet client (SABnzbd, NZBGet, NzbVortex, Pneumatic, Usenet
// Blackhole, Usenet Download Station). Empty or unknown types are
// treated as torrent clients.
func isUsenetClient(clientType string) bool {
	t := strings.ToLower(clientType)
	for _, k := range []string{"sabnzbd", "nzb", "usenet", "pneumatic"} {
		if strings.Contains(t, k) {
			return true
		}
	}
	return false
}

// statErrSuffix adds the stat error when it is not plain "not found",
// so a permission problem is not mistaken for a missing mount.
func statErrSuffix(err error) string {
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	return " (" + err.Error() + ")"
}

// hardlinkReportWindow is how long a reported download stays quiet. A
// season pack imports all its files within minutes.
const hardlinkReportWindow = 30 * time.Minute

// hardlinkReportLog remembers which downloads already got a copied
// warning, per Arr instance.
type hardlinkReportLog struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

var hardlinkReports = &hardlinkReportLog{}

// firstReport returns true the first time a download is reported within
// the window, false after that. Old entries are dropped as it goes.
func (l *hardlinkReportLog) firstReport(instanceID, downloadID string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.seen == nil {
		l.seen = make(map[string]time.Time)
	}
	for k, t := range l.seen {
		if now.Sub(t) > hardlinkReportWindow {
			delete(l.seen, k)
		}
	}
	key := instanceID + "\x00" + strings.ToLower(downloadID)
	if _, ok := l.seen[key]; ok {
		return false
	}
	l.seen[key] = now
	return true
}
