# Tagarr — How to use it

This guide grows with every release. Each section answers three questions:

- **What is it?** — in one sentence
- **Why would I use it?** — who benefits and what problem it solves
- **How do I set it up?** — step-by-step

---

## Overview

**What is it?**
A page that shows what your library holds: how many movies or episodes are Dolby Vision, have lossless audio or Atmos, are Remux, or carry a tag you pick.

**Why would I use it?**
To see your library at a glance, and to find the titles behind a number. Click a card to list them.

**How does it work?**

- Overview sits at the top of the menu. It only reads from Radarr and Sonarr; it never changes anything there.
- Files are judged by the same rules the Audio and Video tags use, so the numbers match what tagging would do.
- The numbers along the top are cards too: how many movies or series, how many on disk, the size on disk, and how many in 4K. Change them, or add others such as **Missing**, **Not available yet** and **Not monitored**. **Missing** gives the same count as Wanted, Missing in Radarr and Sonarr: monitored and no file (in Sonarr, episodes that have aired). Not available yet is the part of the missing movies that is not out. With all Radarr instances shown, a movie counts as missing only when no instance has a file.
- The page comes set up with ready-made cards: Dolby Vision, Lossless audio, Atmos, DV and lossless, Remux, 4K, and bars for the movies or episodes on disk. Keep them, change them, remove them, or replace them with your own.
- With more than one Radarr or Sonarr, pick one instance or all of them with the buttons at the top. With all Radarr instances, a movie in more than one counts once, as its best file. A series in more than one Sonarr counts in each.
- The Dolby Vision profile (7 FEL, 7 MEL, 8) is known only for files that Dolby Vision tags has read. A Preview run there is enough.
- The numbers are kept for 30 minutes. **Refresh** reads the library again. A big Sonarr library takes a while, because every series is read for its episode files.

**How do I pick the cards?**

1. Click **Customize**.
2. Drag a card to move it, or use the arrows. **Edit** changes a card, ✕ removes it.
3. **Add card** lists the ready-made cards, also the ones you removed. **Make your own** opens the card editor.
4. A card is a **Percentage**, a **Number** or **Breakdown bars**. For bars, pick which to show: audio, video, resolution, source.
   For a number, pick what to count (for example All in Radarr, With a file, Missing) and whether it shows **How many** or **Size on disk**. The picks below narrow it down, so a card can show for example the size of your Remux files or the missing movies with a given tag. Number cards sit in the row along the top.
5. For a percentage, pick what the file is (Dolby Vision, Lossless audio, 4K and so on), tags, or both. Tags open with a click; with many tags, **Find a tag** narrows the list.
   In Radarr you can also pick a Dolby Vision profile (P7 FEL, P7 MEL, P8). Profiles come from Dolby Vision tags, so only files it has read count; the card says how many that is.
6. With more than one pick, choose whether a title needs **All of them** or **Any of them**.
7. Under **Leave out titles**, pick what should not be counted.
8. Choose what the card is compared with: the whole library, files on disk, or 4K only.
9. Optional: **Upload a logo** for the card, a PNG, JPEG or WebP image of your own up to 2 MB. resolvarr comes with no logos. It cuts away the empty edge and removes a plain background, so the logo sits on the card.
   - **Large, on top** or **Next to the numbers** places it.
   - **Keep the background** shows the image as it was, for logos that need theirs.
   - **Match the theme** shows a dark logo light on the dark theme and the other way round; **As uploaded** leaves the colours alone.
   - **Hide the name** drops the card name when the logo says it already.

The cards are saved in resolvarr, one set for Radarr and one for Sonarr, so they are the same in every browser. Cards saved in a browser by an older version move to resolvarr the first time you open the page there.

**Don't need it?** Turn it off under **Settings → Display → Show the Overview page**.

---

## Settings → Instances

**What is it?**
The list of Radarr and Sonarr servers that Tagarr will eventually act on.

**Why would I use it?**
Every other feature in Tagarr needs to know where your Radarr and Sonarr live. You'll add each one here once, then use them everywhere.

**How do I set it up?**

1. Open Tagarr at `http://<your-server>:6075`
2. Go to **Settings → Instances**
3. Click **+ Add Instance**
4. Fill in the form:
   - **Name** — a label only you see (e.g. "Radarr HD", "Sonarr 4K")
   - **Type** — Radarr or Sonarr
   - **Icon** — Standard or 4K (matches your setup visually)
   - **URL** — where your Radarr/Sonarr runs. Examples:
     - `http://radarr:7878` — if Tagarr and Radarr are on the same Docker network
     - `http://192.168.1.50:7878` — direct IP on your LAN
   - **API Key** — find it in Radarr/Sonarr under **Settings → General → Security → API Key**
5. Click **Test** — you should see "OK — v<version>"
6. Click **Save**

After saving, the instance row shows **Connected** (green) if Tagarr can reach it. Tagarr rechecks every minute.

If it says **Failed**, hover the message or click **Edit** → **Test** to see the exact error.

---

## Settings → Notifications

**What is it?**
A Discord webhook that will get a message when Tagarr does something (tags added, recovery runs, errors).

**Why would I use it?**
So you know when something happens without having to watch logs. Optional — leave it empty if you don't use Discord.

**How do I set it up?**

1. In Discord, open the channel you want messages in
2. Channel settings → **Integrations → Webhooks → New Webhook**
3. Copy the webhook URL
4. In Tagarr, go to **Settings → Notifications**
5. Paste the URL into **Webhook URL**
6. Click **Test** — a blue embed should appear in your channel
7. Check **Enable** to turn notifications on

**Note:** v0.1 doesn't send any automated notifications yet — this is just the connection. Automation arrives as tagging features are added.

---

## Settings → Display

**What is it?**
Lets you pick how big the UI text is.

**Why would I use it?**
On a big monitor or from across the room, **Large** is easier to read. On a laptop, **Compact** fits more on screen.

**How do I set it up?**

1. Go to **Settings → Display**
2. Pick **Compact**, **Default**, or **Large**
3. The UI resizes immediately — no save button, no reload

Your choice is saved server-side, so every browser that connects to this Tagarr sees the same scale.

---

## Tags

**What is it?**
A list of every tag on a chosen Radarr or Sonarr, with how many items use each one. You can rename a tag (and all items using it get the new name) or delete a tag (and it's removed from every item).

**Why would I use it?**
Tags pile up over time — old release groups you don't care about anymore, typos, naming changes. This section is the fastest way to tidy up without clicking through every movie.

**How do I set it up?**

1. Go to the **Tags** tab (top of the page)
2. Pick the instance you want to clean up (e.g. "Radarr HD")
3. The list shows every tag, sorted by how many items use it (most-used first). Click a column header to sort by name or by count instead.

**Rename a tag:**

1. Click **Rename** on a row
2. Type the new label — fix a typo, change casing, or merge two tags by renaming to an existing name
3. The preview table shows every movie or series affected, with the old and new tag side by side
4. Optional: check **Keep the old tag after renaming** if you want to keep the old name as an empty tag
5. Click **Rename** — or **Merge** if the new name is already a tag

**Merging:** if the new name matches a tag that already exists, Tagarr won't create a duplicate. The items get the existing tag instead, and the old one is removed. The button says "Merge" so you know this is what's happening.

Every movie or series that had the old tag keeps the tag — just with the new name. You don't have to retag anything manually.

(Behind the scenes Radarr and Sonarr can't actually edit a tag's label, so Tagarr makes a new tag, moves items over, and deletes the old one. That's what you'd see if you were watching the API calls, but from the UI it's just a rename.)

**Delete a tag:**

1. Click **Delete** on a row
2. The preview table shows every movie or series that has the tag
3. Optional: check **Keep the tag definition** if you want to clear the tag off every item but keep the tag in Radarr/Sonarr for later use
4. Click **Delete** — the tag is removed from every item and (unless you kept it) from Radarr/Sonarr entirely

**Bulk delete:**

1. Check the boxes for the tags you want gone
2. Click **Delete selected**
3. Confirm — Tagarr goes through them one by one

**Coexistence:** This replaces the bash scripts `tagarr_remove.sh` and `tagarr_rename.sh`. You can stop using those if all you needed was cleanup.

---

## Library scan → Tag DV Details: Profile 8.1 and 8.4

**What is it?**
Two extra Dolby Vision tags that tell Profile 8 files apart by their base layer: `dvprofile8-1` for 8.1 (HDR10 base) and `dvprofile8-4` for 8.4 (HLG base). `dvprofile8` is still tagged on every Profile 8 file.

**Why would I use it?**
An 8.1 file plays as normal HDR10 on a screen without Dolby Vision. An 8.4 file falls back to HLG, which some TVs and players handle poorly. With separate tags a custom format can score them differently, for example to prefer 8.1 over 8.4.

**How do I set it up?**

1. Open **Library scan → Tag DV Details** and click **Run Tag DV Details** (or open the DV detail step of a webhook or scheduled rule).
2. On the DV detail step, tick `dvprofile8-1` and/or `dvprofile8-4`.
3. Run the scan in Preview first to see which movies would get the tags, then Apply.

Both are off until you tick them. A rule set to "all values" keeps tagging what it tagged before and does not pick these up on its own.

Files that were scanned before this version are read again on the next DV scan, so the first scan after updating takes longer than usual.

---

## Library scan → Profile switcher

**What it does:** automatically switches a movie or series to a different quality profile based on the tags it already carries in Radarr or Sonarr.

**Why:** if you tag items (by hand, by an import list, by Radarr/Sonarr auto-tagging, or by resolvarr's own tagging), you can let those tags decide the quality profile, instead of changing each item by hand.

**How:**

1. Open Library scan and pick the **Profile switcher** tab, then "Configure and run".
2. **Step 1**: choose the instance and a run mode: Preview (show what would change) or Apply (write the changes).
3. **Step 2**: build one or more rules. Each rule is a set of tags plus the quality profile matching items should use. Combine tags with AND / OR (AND binds first, so "A AND B OR C" means "(A AND B) OR C"), and flip a tag to NOT to require that the item does not have it. Examples: "anime OR cartoon" goes to the Anime profile; "anime AND uhd" goes to the Anime UHD profile; "anime AND NOT remux" goes to the Anime profile only when the item is not a remux.
4. **Step 3**: review your rules, then run.
5. The result shows every switch (which profile to which, and which rule matched). On a Preview you can hit Apply to write them.

**Notes:**
- If an item's tags match two rules that point to different profiles, it is shown as a conflict and left unchanged, so nothing switches ambiguously.
- Switching the profile does not start a search. Radarr or Sonarr will pick up upgrades on their own next search if the new profile allows a better release.
- Running it on a schedule, and when items are added or imported, is on the way.

---

## qBittorrent Season/Episode tagging

**What it does:** tags each qBittorrent download as Season, Episode, or leaves it untagged, so you can sort or filter your TV downloads in qBittorrent.

**Why:** the tag tells you at a glance whether a download is a single episode or a full season pack, without opening it.

**How it decides:** instead of guessing only from the release name, resolvarr looks at the download's actual contents:

- A download with several episode files is a **Season** pack.
- A download with one video file is an **Episode** (this also catches single episodes whose name only has an absolute number, like `Show - 10`, which a name-only check would miss).
- Subtitles, `.nfo` files, and sample clips are not counted, so a 24-episode pack reads as 24 video files, not 48.
- If your Radarr/Sonarr instances are set up, resolvarr also reads the categories they assign in qBittorrent to tell a movie from a series, so a movie is never tagged as a season.

**Where it runs:** a one-off or scheduled Library scan, the Sonarr grab, and qBittorrent's own "run on add" hook (which also covers cross-seed and manual downloads). The backlog scan's preview shows the video-file count, total size, and a short reason for each decision.

### If qBittorrent runs through a VPN

When qBittorrent runs behind a VPN container, it often can't reach resolvarr at resolvarr's usual address, so qBittorrent's "run on add" notification never arrives. Give qBittorrent an address it can reach on your Docker network:

1. Add `--network-alias resolvarr.internal` to resolvarr's **Extra Parameters** (in your container settings), then restart resolvarr.
2. In resolvarr, set the qBittorrent webhook address to `http://resolvarr.internal:6075`.
3. Press **Test**. A green result means it works. If it stays red, use resolvarr's Docker IP instead (for example `http://172.19.0.35:6075`) and Test again.

Everything stays on your Docker network, so nothing extra needs to be opened up.

---

## Webhooks (Sonarr/Radarr Connect)

**What it does:** lets Sonarr and Radarr tell resolvarr the moment something happens (a grab, an import, a file delete), so your rules run automatically on that event instead of only on a manual or scheduled scan.

**Why:** the action happens right when the release arrives, while the data you want to fix (release group, language tag, season/episode) is still known.

**How to set it up:**

1. Under **Connections → Radarr & Sonarr**, click **Set up webhook** on the instance to get the URL.
2. In Sonarr/Radarr → Settings → Connect, add a Webhook connection and paste that URL.
3. Add one or more webhook rules under **Automation → Rules** to pick which functions fire (tag, grab rename, recover, season/episode tag, and so on).

Turn on **Keep a log of events** on the instance to see each event under **History → Webhook events**, with what each rule did. **History → qBit events** shows torrents qBittorrent reported directly (cross-seed and manual adds).

### Clearing stuck downloads automatically

**What it does:** after each import, checks the same movie or series for downloads that finished but never imported, and moves the redundant ones to a category your own qBittorrent cleanup handles. It is the **Library scan -> Stuck downloads** check, run for you.

**How to set it up:**

1. On a webhook rule for the instance, tick **Clear stuck downloads after import**.
2. On the **Stuck downloads** step, add a row per qBittorrent client this Sonarr/Radarr uses, with the category redundant downloads should go to. Type it exactly as in qBittorrent. The placeholder suggests Sonarr/Radarr's post-import category, but nothing is filled in for you.
3. In Sonarr/Radarr -> Settings -> Connect, enable **On File Import** and **On File Upgrade**.

**What gets moved:** a download is moved only when the episode or movie already has a file scoring as good or better. It is left alone when:

- it is a season pack that is still the only copy of an episode;
- a score couldn't be read;
- the same torrent is in two clients.

Everything left alone shows on the Stuck downloads page. **Nothing is ever deleted;** only the category changes.

**When it runs:** in the background about a minute after the import (adjustable). Imports of the same item arriving meanwhile share one check, which waits for the last of them. A download still downloading at that point is picked up by the next import, a manual run, or a `reconcile` schedule.

**Notifications:** you are told when something moved or failed; quiet otherwise. This needs **Send a notification when this rule changes something** on the rule, and a notification under **Settings -> Notifications** that is on, with **Radarr or Sonarr imports a file** ticked. If that notification uses **Only some actions**, tick this action there too.

### Fixing torrents named with the wrong year

**What it does:** the **Year mismatch** trigger on Grab Rename renames a torrent when the year in its name differs from the year in the release name Sonarr/Radarr grabbed, for example `Young.Guns.1989` when the release is `Young Guns 1988`.

**Why:** some trackers name the torrent with the wrong year. Sonarr/Radarr grab the release by its ID, but when the download finishes they compare the torrent name with the movie or series, see a different year and stop with "Manual Import required". The download sits in the queue, and they may grab the same release again later. Renaming the torrent to the release name lets the import go through on its own.

**How to set it up:** on a webhook rule with **Grab Rename** ticked, tick **Year mismatch** on the Grab Rename step. Sonarr/Radarr need **On Grab** enabled under Settings -> Connect.

**What is left alone:**

- a torrent name with no year at all;
- a title that is itself a year, like the film 1917, when the release year is also in the name;
- any year after the resolution (`2160p`, `1080p`) or the season/episode number.

It only compares the two names. It never looks at the year Sonarr/Radarr have for the movie or series.

### Fixing torrents named with a title the Arr does not know

**What it does:** the **Uses a title Radarr/Sonarr does not know** trigger on Grab Rename swaps the title part of a torrent name for a title Radarr or Sonarr has for that movie or show, for example a Norwegian title when Radarr knows the movie by its English title. For a movie, when the year is wrong too (also in the release name), Radarr's year is tried as well. **Stuck downloads** finds downloads already sitting in the queue for this reason and offers **Fix name**.

**Why:** Radarr and Sonarr grab the release for the right item by its ID, but when the download finishes they read the name, do not recognise the title or year, and stop with "Manual Import required". The download sits in the queue.

**What is left alone:** a new name is only used when Radarr or Sonarr's own parser confirms it points to the same movie or show. Everything after the title and year (resolution, source, audio, release group) is kept as it was.

### One Sonarr/Radarr feeding several qBittorrent clients

If a single Sonarr or Radarr sends downloads to more than one qBittorrent instance (for example you route items to different clients by tag), give each rule its own webhook URL so each one only ever sees its own grabs. That avoids every rule firing on every grab and reporting "not found" for the torrents that live in a different client.

1. In resolvarr, create one rule per qBittorrent instance. On each rule, use the button that gives it its own dedicated webhook URL.
2. In Sonarr/Radarr → Settings → Connect, add one Webhook connection per rule and paste that rule's URL.
3. On each connection, set the **Tags** field to the same tag you use to route items to that download client.

Sonarr/Radarr then sends each grab only to the connection whose tag matches, so each resolvarr rule fires only for the items meant for its qBittorrent instance. A rule that uses its own URL never fires from the shared instance URL, so it never trips over a torrent that lives in a different client.

---

## Coming later

These sections will be added as the feature ships:

- **Release Groups** — add/edit/enable which release groups get tagged
- **Filters** — pick which quality sources and audio codecs count as "good"
- **Discovery** — see new release groups Tagarr finds and approve them
- **Recovery** — batch-fix missing release groups from grab history
- **Tags** — overview of all tags on each instance, remove/rename in bulk
- **History** — searchable log of everything Tagarr did
- **Scheduling** — run scans/recovery on an interval

Each new feature will also arrive with a coexistence note: does it replace one of the bash scripts, or does it run alongside them?
