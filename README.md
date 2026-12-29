# Resolvarr

![GitHub Release](https://img.shields.io/github/v/release/prophetse7en/resolvarr?label=latest) ![GitHub last commit](https://img.shields.io/github/last-commit/prophetse7en/resolvarr/main?label=last%20commit)

A helper app for Radarr and Sonarr with a web UI. It tags your movies and series by release group, audio, video and Dolby Vision, fills in missing release groups, copies tags to Plex, and fixes the downloads and names that Radarr and Sonarr get stuck on.

Resolvarr is free and open source. If you like it, you can support it on [GitHub Sponsors](https://github.com/sponsors/ProphetSe7en) or [Ko-fi](https://ko-fi.com/prophetse7en).

## Features

Everything can run by hand with a **Preview** first (nothing changes until you click **Apply**), on a schedule, or straight away when Radarr, Sonarr or qBittorrent reports a grab or an import.

### Library
- **Overview:** what your library holds at a glance, as cards you pick yourself: how much is Dolby Vision, lossless audio, Atmos, Remux or 4K, how many movies are missing, or anything you can describe with tags. Click a card to list the titles behind it.

### Tagging
- **Release groups (Radarr):** **Scan and tag** tags movies with the group that released them, sets one tag on everything that passes your filters (such as `lossless-web`), or both. Which movies pass is up to your filters on quality, audio and, if you want, HDR or Dolby Vision. It can also find groups in your library that are not on your list yet. **Clean up** removes group tags that no longer match anything. Other tags are never touched.
- **Recover missing release groups:** when Radarr or Sonarr lost the release group on import, Resolvarr finds it in the grab history and writes it back.
- **Audio and Video:** tag codecs, channel layouts, resolution and HDR formats, read from the media information Radarr and Sonarr already have. Pick which values you want, with an optional prefix.
- **Dolby Vision (Radarr):** read the Dolby Vision details from the file itself (profile, FEL or MEL, CM version, Profile 8.1 or 8.4), so custom formats can prefer one over another.
- **qBittorrent Season/Episode tags (Sonarr):** tag each download in qBittorrent as a season pack or an episode, judged by what the torrent holds.
- **Plex labels:** copy chosen Radarr and Sonarr tags to Plex as labels or collections. Labels you set in Plex yourself are left alone.
- **Tag inventory:** every tag with how many items carry it. Find items by tag, see what set each tag, save filters you use often, compare tags between two instances, and rename or delete tags.
- **Sync to a second Radarr:** keep the tags on a second instance (for example a 4K one) in step with the first.

### Library fixes
- **Stuck downloads:** find downloads that finished but never imported, move the ones you no longer need to a cleanup category, and remove releases parked in the Radarr or Sonarr queue. **Loop Guard** spots a release that keeps getting grabbed again, or waits because qBittorrent already has it, and can blocklist it. Nothing is ever deleted from disk.
- **Grab rename:** rename a torrent right after the grab when its name would stop the import, for example a wrong year or a title Radarr or Sonarr does not know. On Sonarr it can also rename the episode files inside a season pack.
- **Hardlink check:** after an import, tells you when Radarr or Sonarr copied the file instead of hardlinking it, so it takes up the space twice, with the likely reason.
- **Profile switcher:** move movies or series to another quality profile based on the tags they carry.
- **Missing episodes, TBA titles and Release types (Sonarr):** find episodes you are missing, rename files imported with a TBA title, and correct the season pack or single episode type Sonarr stored.

### Automation
- **Rules:** combine any of the steps above into a rule that runs on a schedule, by hand, or from a Radarr, Sonarr or qBittorrent webhook. Each rule keeps its own settings.
- **History:** every run, webhook event and qBittorrent event, with what each step did.
- **Notifications** to Discord, Gotify, ntfy, Pushover and Apprise.
- **Login** with a password by default, with trusted networks, a reverse proxy mode and an API key for scripts and dashboards.

### App health
- One page with the errors and warnings from Radarr, Sonarr, Prowlarr, Bazarr, autobrr, qui, Clonarr, qBittorrent and Plex, with how long each has lasted and what to do about it. It only reads from your apps. Off by default, under **Settings → App health**. The keys for autobrr and qui need [read access only](docs/how-to.md#what-the-api-key-must-be-able-to-read).

See [`docs/how-to.md`](docs/how-to.md) for how to set up each part.

## Quick start

### Unraid

Search for **resolvarr** in Community Apps and install it. Most users can keep the defaults: port `6075` and config in `/mnt/user/appdata/resolvarr`. The data path is only needed for the Dolby Vision scan, the FEL/MEL list and Hardlink check (see [Volumes](#volumes)).

### Docker

```bash
docker run -d \
  --name resolvarr \
  --restart unless-stopped \
  -p 6075:6075 \
  -v /path/to/config:/config \
  -v /path/to/data:/data:ro \
  -e PUID=99 -e PGID=100 -e TZ=Etc/UTC \
  ghcr.io/prophetse7en/resolvarr:latest
```

### Docker Compose

```yaml
services:
  resolvarr:
    image: ghcr.io/prophetse7en/resolvarr:latest
    container_name: resolvarr
    restart: unless-stopped
    ports:
      - "6075:6075"
    environment:
      - TZ=Etc/UTC
      - PUID=99
      - PGID=100
    volumes:
      - ./resolvarr-config:/config
      # Only for the Dolby Vision scan, the FEL/MEL list and Hardlink check.
      # Read-only is enough.
      # - /path/to/data:/data:ro
```

Run `docker compose up -d` in the same folder. To update, run `docker compose pull && docker compose up -d`; your config folder is kept.

### First start

1. Open `http://your-server:6075`. The first time, you create a username and password.
2. Under **Connections → Radarr & Sonarr**, add each instance with its URL and API key, and click **Test**.
3. Pick a page in the sidebar, for example **Audio**, choose what to tag, and click **Preview**. When the result looks right, click **Apply**.
4. To keep things up to date on their own, add a rule under **Automation → Rules**.

## Configuration

### Environment variables

| Variable | Default | Description |
|----------|---------|-------------|
| `TZ` | `UTC` | Time zone, used for schedules and times in the UI |
| `PUID` | `99` | User ID that owns the files in `/config` |
| `PGID` | `100` | Group ID that owns the files in `/config` |
| `PORT` | `6075` | Web UI port inside the container |
| `CONFIG_DIR` | `/config` | Where settings and history are kept. Leave it at `/config` unless you have a reason to change it; file ownership (PUID/PGID) is only set on `/config`. |
| `TRUSTED_NETWORKS` | *(empty)* | Lock **Trusted networks** here instead of in the UI. Comma-separated IPs or CIDRs. When set, the field in the UI can't be changed. |
| `TRUSTED_PROXIES` | *(empty)* | Lock **Trusted proxies** the same way. Only needed behind a reverse proxy such as SWAG or Traefik. |

### Volumes

| Container path | What it is for |
|----------------|----------------|
| `/config` | Settings, rules, history and logs |
| `/data` | **Only for the Dolby Vision scan and the FEL/MEL list (Radarr), and for Hardlink check.** Your data share with both your media and your downloads, read-only is enough. Hardlink check needs to see both folders; the Dolby Vision scan only reads the media. Every other feature reads through the Radarr and Sonarr API and needs no files. If Radarr and Sonarr see the same share at `/data` (the TRaSH Guides layout), nothing else is needed. If they use other paths, such as `/movies` and `/downloads`, mount each folder at the same path they use, or add a path mapping on the connection under **Connections → Radarr & Sonarr**. An older setup with only the media mounted at `/data/media` keeps working for the Dolby Vision scan. |

### Ports

| Port | What it is for |
|------|----------------|
| `6075` | Web UI and API |

The container has a built-in health check, so Docker, Unraid and Portainer show it as healthy when the web UI answers.

## qBittorrent behind a VPN

If qBittorrent runs through a VPN container, its "run on add" message often can't reach Resolvarr at the usual address. Give Resolvarr a name qBittorrent can reach on your Docker network:

1. Add `--network-alias resolvarr.internal` to Resolvarr's **Extra Parameters** and restart it.
2. Set the qBittorrent webhook address to `http://resolvarr.internal:6075` (or Resolvarr's Docker IP).
3. Click **Test** in the qBittorrent webhook setup under **Connections → qBittorrent**. Torrents it reports show under **History → qBit events**.

Everything stays on your Docker network, so no ports need to be opened.

## Using it with the tagarr scripts

Resolvarr grew out of the [tagarr](https://github.com/prophetse7en/tagarr) bash scripts and makes the same tag decisions, with a web UI and much more on top. The scripts still work, but new features only come to Resolvarr; the scripts get a fix if something breaks. The two don't share settings but use the same tags, so you can run both side by side or move over gradually.

## Disclaimer

Resolvarr changes tags, release groups, quality profiles and qBittorrent categories, and a change can start Radarr's or Sonarr's own renaming depending on your settings. Run a **Preview** first and check the result before you click **Apply**, and keep backups of your Radarr and Sonarr databases. Use at your own risk.

## Support

Report bugs and ask for features in [GitHub issues](https://github.com/prophetse7en/resolvarr/issues).

## Support the project

Resolvarr is free and open source. If you like it and want to support its development, you can sponsor it on [GitHub Sponsors](https://github.com/sponsors/ProphetSe7en) or [Ko-fi](https://ko-fi.com/prophetse7en), once or monthly. Thank you either way.

## Acknowledgments

- **[Radarr](https://radarr.video/) and [Sonarr](https://sonarr.tv/):** every read and write goes through their API. Tested with Sonarr 4 and Radarr 5 and 6. Audio, video and HDR values come from the media information they already read from your files with [MediaInfo](https://mediaarea.net/en/MediaInfo).
- **[dovi_tool](https://github.com/quietvoid/dovi_tool):** reads the Dolby Vision details for the Dolby Vision scan.
- **[tagarr](https://github.com/prophetse7en/tagarr):** where the release group matching, recovery and discovery come from.
- **[DAPS](https://github.com/Drazzilb08/daps):** the Plex labels feature is inspired by its `labelarr` module and written anew in Go.

Resolvarr is developed with AI assistance (Claude, Anthropic) under human direction. Design decisions, review, testing against real Radarr and Sonarr instances, and releases are done by ProphetSe7en, and issues and pull requests are reviewed by a person.

## License

[MIT](LICENSE)
