# Resolvarr

![GitHub Release](https://img.shields.io/github/v/release/prophetse7en/resolvarr?label=latest) ![GitHub last commit](https://img.shields.io/github/last-commit/prophetse7en/resolvarr/main?label=last%20commit)

A helper container for Radarr and Sonarr. Tags releases by group, recovers missing release groups from grab history, discovers groups in your library, mirrors tag decisions between instances, and runs scheduled scans — all through a web UI on port 6075.

Resolvarr is the next step for the [tagarr](https://github.com/prophetse7en/tagarr) bash toolkit — same matching and recovery logic, now wrapped in a web UI with scheduling, drill-down inspection, multi-agent notifications, and a wizard for chaining actions together. The bash scripts continue to work and you can run both side by side.

Free, open source, and self-hosted.

> ⚠️ **Status — early access (`:dev` only).** Active development is ongoing — expect occasional bugs, UI quirks, and **changes between dev builds that aren't always backwards-compatible with earlier versions**. Existing rules get auto-converted on first start so you don't lose work, but the wizard controls and the rule shape can shift between versions. A first stable `:latest` lands after a soak period; Community Apps listing follows that. **Please open an [issue](https://github.com/prophetse7en/resolvarr/issues) if you hit anything** — that's the whole point of this stage.

## Features

### Scan and tag
One run through your Radarr library. It can tag each movie with its release group, set one shared tag on everything that passes your filters (`lossless-web` by default), or both. It can also find release groups that are not on your list yet and add them. Preview shows every change first, and nothing is written until you click Apply.

### Recover missing release groups
For movies and series where Radarr/Sonarr lost the release group during import, resolvarr walks the grab history to find which group originally provided the file and writes it back. Results are split into six clear buckets (would-fix / fixed / fix-failed / flagged / no-release-group / no-history / failed-verify) with per-row exclude checkboxes so you can skip individual items before applying.

### Cleanup unused tags
Removes release-group tags from Radarr/Sonarr that no longer match anything in your config. Safety boundary: only iterates tags derived from your configured release groups — quality-profile tags, manually-added tags, and tags from other tools are never touched.

### Multi-instance sync
Mirrors tag decisions from a primary Radarr to a secondary one (e.g. a 4K instance) by matching on TmdbID. Each instance keeps its own tag set; the sync just makes sure they agree. Optional orphan-cleanup pass removes tags from secondary movies the primary no longer tags. Sync can be skipped per-rule when you want one-off scans without touching the secondary.

### Audio tags
Tags movies/series with their audio configuration — codec (TrueHD, DTS-HD MA, DDP, etc.) and channel layout (`5-1`, `7-1`, `mono`, `stereo`) — read from Radarr/Sonarr's mediaInfo data. Per-bucket toggle, optional tag prefix, and per-value allow-list let you opt into only the tags you care about.

### Video tags
Tags movies/series with video format info — codec (h264, h265, AV1) and HDR variant (HDR10, HDR10+, HLG, DV) — read from Radarr/Sonarr's mediaInfo data. Same per-bucket / per-value controls as Audio tags.

### Dolby Vision detail
When the optional `ENABLE_DV_TOOLS=true` env var is set, dovi_tool is installed at container startup and used to extract Dolby Vision specifics — profile (P5 / P7 / P8), layer (FEL / MEL), CM version (CM2 / CM4) — from the file's RPU. These get emitted as additional tags so quality profiles can prefer specific DV variants. Live progress banner shows current file + processed/total during DV scans, with a Cancel button that works mid-scan and from any tab in the UI.

Unlike the other tag types (which read pre-extracted MediaInfo data via the Radarr/Sonarr API), DV detail needs **read access to the actual media files** because dovi_tool inspects the file's first frame directly. That means the container must have your media library mounted, and you need to configure **Path mappings** under Settings → Instances so resolvarr can translate the file paths Radarr/Sonarr report into paths the container can open. Read-only is sufficient — resolvarr never writes to your media files.

### Quick fix-all wizard
Run several actions back-to-back in one configurable chain — Tag library, Recover, Cleanup, Audio/Video/DV scans, sync to secondary — in any combination. Each chain leaves a result panel you can drill into per phase. Re-fire the same chain in apply mode without re-walking the wizard via the Apply button on the result panel.

### Schedules
Save any combination of actions, filters, release groups, and extra-tag rules as a reusable rule. Schedule it on a cron expression or save as Manual-only and trigger on demand. Each rule keeps its own snapshot of filters/groups/extra-tag-config so changing your global defaults doesn't perturb already-saved schedules. Per-rule history with the last 7 runs persisted, viewable in the Activity tab.

### Tag inventory drill-down
Browse every tag known to your Radarr/Sonarr, click any tag to see exactly which movies/series carry it (with file context — release group, scene name, relative path highlighted in each row). Compare two tags side-by-side with a Venn-style diff (in-both / only-A / only-B) — useful for sanity-checking decisions or finding overlap between groups.

### Scan history
Every scan dumps its decisions to a JSON file under `/config/logs/`. Browse them in the Activity tab, filter by action type, click a row to hydrate its result panel for review. The Apply button is automatically disabled when viewing a historical snapshot — run a fresh Preview before applying. Old dumps prune automatically once retention limits are hit.

### Multi-agent notifications
Configure one or more notification agents — Discord, Gotify, NTFY, Pushover, Apprise — and pick which events fire to each. Per-agent test buttons. Discord embeds carry a coloured sidebar matching event severity and auto-chunk long detail messages.

### Plex label sync
Push selected Radarr/Sonarr tags onto matching Plex movies and series as **Labels** or **Collections** (or both). Whitelist-strict by design — manual Plex labels outside the whitelist are never touched. Per-tag display override lets you render Radarr's `atmos` as Plex's `Atmos`. Real-time per-item sync on webhook import / delete events, plus on-demand Run with Preview / Apply mode. Inspired by [DAPS labelarr](https://github.com/Drazzilb08/daps/blob/dev/modules/labelarr.py) — same idea, rewritten in Go with per-event triggers, dual Label/Collection target, and inline webhook integration.

### Multi-instance
Connect any number of Radarr and Sonarr instances. Per-instance feature visibility — Radarr-only features (DV detail, TMDb-based sync) don't show for Sonarr instances and vice-versa, so each picker presents only what's relevant for the selected instance type.

### App health
One page with the errors and warnings from Radarr, Sonarr, Prowlarr, Bazarr, autobrr, qui, Clonarr, qBittorrent and Plex, with how long each has lasted and what to do. It only reads from your apps. Off by default, under Settings → App health. The keys for autobrr and qui need [read access only](docs/how-to.md#what-the-api-key-must-be-able-to-read).

### Authentication
Login required by default. Three modes:

- **Forms** (default) — standard username/password form + session cookie
- **Basic** — HTTP Basic Auth (for upstream reverse-proxy login)
- **None** — disables auth entirely (requires password confirmation to enable, blast radius is catastrophic)

Trusted Networks list lets devices on your LAN skip the login page (Radarr-parity defaults: all RFC1918 + link-local + loopback). Brute-force protection on `/setup`, `/login`, and password-change endpoints (5 attempts/IP/minute → 429 + `Retry-After`). API key for scripts and dashboards (Homepage, Uptime Kuma, etc.).

## Quick Start

Pick the install path that matches your setup:

- **Plain Docker** — copy the `docker run` command below.
- **Docker Compose** — copy the YAML in [Docker Compose](#docker-compose).
- **Unraid** — see the [Unraid](#unraid) section for a one-line `curl` that drops the template onto your boot disk so you can add the container from the Docker tab as usual.

### 1. Run with Docker

```bash
docker run -d \
  --name resolvarr \
  --restart unless-stopped \
  -p 6075:6075 \
  -v /path/to/config:/config \
  -v /path/to/media:/data/media:ro \
  -e PUID=99 -e PGID=100 -e TZ=Etc/UTC \
  ghcr.io/prophetse7en/resolvarr:dev
```

The `/data/media` mount is only needed if you plan to use Dolby Vision detail tagging — the other tag types don't need file access. The container path defaults to `/data/media` to match the standard TRaSH-Guides / Servarr layout — if your Radarr/Sonarr already mount the share at `/data/media`, no Path Mapping is needed inside resolvarr. Add `-e ENABLE_DV_TOOLS=true` to enable DV tagging (see Environment Variables below).

Open the Web UI at `http://your-host:6075`.

### 2. Initial setup

1. Open `http://your-host:6075` — you'll be redirected to `/setup` on first run to create an admin account
2. After login, go to **Settings** and add your Radarr/Sonarr instance (URL + API key)
3. Switch to **Library scan**, configure your **Release Groups** and **Filters** under the relevant sub-tabs
4. Click **Run** in **Preview** mode to see what would happen, then **Apply** when you're satisfied

## Docker

### Environment Variables

| Variable | Required | Default | Description |
|----------|----------|---------|-------------|
| `TZ` | No | `UTC` | Your timezone, for example `Europe/Amsterdam`. Decides when rules run and how dates are written |
| `PUID` | No | `99` | User ID for file ownership |
| `PGID` | No | `100` | Group ID for file ownership |
| `PORT` | No | `6075` | Web UI port (inside container) |
| `CONFIG_DIR` | No | `/config` | Persistent config root. If changed, mount the same path as a volume. |
| `ENABLE_DV_TOOLS` | No | *(unset)* | Set to `true` to install dovi_tool at container startup, enabling Dolby Vision detail tags (profile / layer / CM version). Adds ~50 MB to the runtime image. Leave unset if you don't need DV-detail tagging. |
| `TRUSTED_NETWORKS` | No | *(empty — uses Radarr-parity defaults)* | Lock **Trusted Networks** at host level. Comma-separated IPs/CIDRs. When set, the UI field is disabled and can only be changed by editing the template and restarting. |
| `TRUSTED_PROXIES` | No | *(empty)* | Lock **Trusted Proxies** at host level. Same UI-disabled behavior as `TRUSTED_NETWORKS`. Only needed when resolvarr sits behind a reverse proxy that terminates TLS. |

### Volumes

| Container Path | Purpose |
|---------------|---------|
| `/config` | Configuration, scan history logs, schedule data |
| `/data/media` (default — matches TRaSH/Servarr layout) | **Only required for Dolby Vision detail.** Mount your media library so resolvarr can read files for dovi_tool. Read-only (`:ro`) is sufficient. The default container path `/data/media` matches the standard TRaSH-Guides / Servarr layout, so if your Radarr/Sonarr also mount the share at `/data/media` (the typical case), no Path Mapping is needed inside resolvarr. If your Radarr/Sonarr uses a different in-container path, either change the container path here to match, or keep `/data/media` and add a Path Mapping under Settings → Instances inside the web UI to translate Radarr's path prefix into `/data/media`. Skip this volume entirely if you're not using DV detail tagging. |

### Ports

| Port | Purpose |
|------|---------|
| `6075` | Web UI and API |

### Docker Compose

Save the YAML below as `docker-compose.yml`, then run `docker compose up -d` from the same directory. The relative `./resolvarr-config` path creates a folder next to the compose file the first time the container starts.

```yaml
services:
  resolvarr:
    image: ghcr.io/prophetse7en/resolvarr:dev
    container_name: resolvarr
    restart: unless-stopped
    ports:
      - "6075:6075"
    environment:
      - TZ=Etc/UTC
      - PUID=99
      - PGID=100
      # - ENABLE_DV_TOOLS=true   # Uncomment to enable Dolby Vision detail tagging
    volumes:
      - ./resolvarr-config:/config
      # Only needed for Dolby Vision detail tagging — read-only is fine.
      # Default container path is /data/media (matches TRaSH/Servarr
      # layout). If your Radarr/Sonarr uses a different in-container
      # path, either change /data/media here to match, or add a Path
      # Mapping under Settings → Instances inside the web UI.
      # - /path/to/media:/data/media:ro
```

**Updating** — `docker compose pull && docker compose up -d` pulls the newest `:dev` image and recreates the container. Your config folder persists across updates.

### Building from source

```bash
git clone https://github.com/prophetse7en/resolvarr.git
cd resolvarr
docker build -t resolvarr .
docker run -d --name resolvarr -p 6075:6075 \
  -v ./config:/config resolvarr
```

### Healthcheck

The container includes a built-in healthcheck that verifies the web UI is responsive. Docker (and platforms like Unraid / Portainer) will show the container as healthy when the API responds.

### Unraid

While we're in early access, resolvarr is **not** yet listed in Community Apps. Install the template manually:

1. Open the Unraid terminal (or SSH in as `root`) and run this one-liner — it downloads our template and saves it to the user-templates folder on the persistent boot disk (`/boot/...`), so it survives reboots:

   ```bash
   curl -fsSL https://raw.githubusercontent.com/prophetse7en/resolvarr/main/unraid-template.xml \
     -o /boot/config/plugins/dockerMan/templates-user/my-resolvarr.xml
   ```

2. In the Unraid web UI, go to the **Docker** tab → **Add Container** → open the **Template** dropdown at the top of the form and pick **resolvarr** from the list.
3. The form fills in with the defaults from the template — port `6075`, config path `/mnt/user/appdata/resolvarr`, optional `/data/media` mount (defaults to `/mnt/user/data/media`) for Dolby Vision detail. Most users can leave everything as-is. Click **Apply** to create and start the container.
4. Open the WebUI link Unraid shows for the container (or `http://your-unraid-ip:6075`) to land on the first-run setup wizard.

To update the template later (when we ship a new version with new env vars or paths), just re-run the same `curl` command — it overwrites the file with the latest version. Existing container settings are preserved; only the template definition changes. To pick up a new image, click the resolvarr container icon in the Docker tab and select **Force Update**.

Listing in Community Apps will follow once `:latest` is published and a soak period has confirmed stability.

### qBittorrent behind a VPN

If qBittorrent runs through a VPN container, its "run on add" notification often can't reach resolvarr at the usual address (the plain container name and your LAN IP typically don't work from inside the VPN). Give resolvarr a name qBittorrent can reach on your Docker network:

1. Add `--network-alias resolvarr.internal` to resolvarr's **Extra Parameters** and restart it.
2. Set the qBittorrent webhook address to `http://resolvarr.internal:6075` (or resolvarr's Docker IP).
3. Use the **Test** button in the qBittorrent webhook setup (**Connections → qBittorrent**) to confirm it works. Torrents it reports show under **History → qBit events**.

Everything stays on your Docker network, so no extra ports need to be opened. See [`docs/how-to.md`](docs/how-to.md) for more.

## Coexistence with tagarr scripts

Resolvarr does what `tagarr.sh`, `tagarr_recover.sh`, and the discovery flag together do — plus features the scripts don't have (web UI, multi-agent notifications, scheduling, scan history, drill-down inventory, audio/video/DV auto-tags, multi-instance sync UI, Dolby Vision detail).

The [tagarr bash scripts](https://github.com/prophetse7en/tagarr) continue to be maintained for users who prefer cron-driven, file-based workflows. The two don't share state but target the same tag patterns, so you can run both side by side or migrate from one to the other gradually.

## Acknowledgments

Resolvarr is built on top of:

- **[Radarr](https://radarr.video/) / [Sonarr](https://sonarr.tv/)** — Every read and write goes through their REST API. Tested against Sonarr 4+ and Radarr 5+ (Radarr 6 supported). The audio/video/HDR tag values come from the MediaInfo data Radarr/Sonarr already extract from your files.
- **[MediaInfo](https://mediaarea.net/en/MediaInfo)** — Source of the codec, audio, channel-layout, and HDR information surfaced through Radarr/Sonarr.
- **[dovi_tool](https://github.com/quietvoid/dovi_tool)** — When `ENABLE_DV_TOOLS=true` is set, dovi_tool extracts Dolby Vision RPU details (profile / layer / CM version) from the file. The tagging concept for codec / audio / Dolby Vision detail is inspired by similar community tagging tools.
- **[tagarr (bash)](https://github.com/prophetse7en/tagarr)** — Origin of the matching, recovery, and discovery logic. The Go engine in resolvarr is a direct port of `tagarr.sh` and `tagarr_recover.sh` with byte-for-byte parity on tag decisions.
- **[DAPS](https://github.com/Drazzilb08/daps)** — The Plex label sync feature is inspired by DAPS' `labelarr` module. Resolvarr's implementation is an independent rewrite in Go with the same core idea (Arr tags → Plex labels) plus real-time per-event triggers, dual Label/Collection targets, per-tag display overrides, and inline webhook integration.

## Disclaimer

While resolvarr is tested before each release, it modifies Radarr/Sonarr metadata (tags, release groups) and a successful tag write can trigger Radarr/Sonarr's own renaming workflows depending on your settings. Always run in **Preview** mode first and review the result panel before clicking **Apply**. Keep backups of your Radarr/Sonarr databases.

The authors are not responsible for any unintended changes to your media automation setup. **Use at your own risk.**

## Support

- **GitHub:** [prophetse7en/resolvarr/issues](https://github.com/prophetse7en/resolvarr/issues) — bug reports and feature requests

## Development

Resolvarr is developed with active AI assistance (Claude, Anthropic) under human direction. Architectural decisions, code review, testing against real Radarr/Sonarr instances, and releases are done by ProphetSe7en. Issues and pull requests go through human review.

## Sponsoring

Resolvarr is free and open source. If you like it and want to support its development, you can sponsor it on [GitHub Sponsors](https://github.com/sponsors/ProphetSe7en) or [Ko-fi](https://ko-fi.com/prophetse7en), once or monthly. Thank you either way.

## License

[MIT](LICENSE)
