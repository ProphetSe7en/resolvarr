# resolvarr: how to use it

This guide grows with every release. Each section answers three questions:

- **What is it?** In one sentence.
- **Why would I use it?** Who benefits and what problem it solves.
- **How do I set it up?** Step by step.

Every page that changes something has a **Preview** button: it shows what would change and writes nothing. **Apply** writes the changes. Start with Preview.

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

## Connections → Radarr & Sonarr

**What is it?**
The list of Radarr and Sonarr servers resolvarr works on.

**Why would I use it?**
Every other feature needs to know where your Radarr and Sonarr are. You add each one here once.

**How do I set it up?**

1. Open resolvarr at `http://<your-server>:6075`.
2. In the sidebar, go to **Connections → Radarr & Sonarr**.
3. Click **+ Add instance** and fill in:
   - **Name:** a label only you see, for example "Radarr" or "Radarr 4K".
   - **Type:** Radarr or Sonarr.
   - **URL:** where Radarr or Sonarr runs, for example `http://radarr:7878` on the same Docker network, or `http://192.168.1.50:7878` on your LAN.
   - **API key:** in Radarr or Sonarr under **Settings → General → Security**.
4. Click **Test**, then **Save**.

The instance shows as connected when resolvarr can reach it, and resolvarr checks again every minute. If it fails, **Edit** and **Test** show the exact error.

**Path mappings** on the instance are only needed for the Dolby Vision scan, when Radarr sees your media at another path than resolvarr does. **Set up webhook** on the instance gives the address Radarr or Sonarr sends grabs and imports to (see [Webhooks](#webhooks-sonarrradarr-connect)).

With two Radarr instances (for example one for 4K), the page explains **primary** and **secondary**: rules run on the primary, and the secondary can be kept in step with it.

---

## Settings → Notifications

**What is it?**
Messages to Discord, Gotify, ntfy, Pushover or Apprise when resolvarr changes something or something fails.

**Why would I use it?**
So you know what happened without watching resolvarr. Optional.

**How do I set it up?**

1. Go to **Settings → Notifications** and click **+ Add notification**.
2. Pick the service and fill in its address or token. For Discord, that is a webhook URL from the channel's **Integrations → Webhooks**.
3. Tick the events it should send.
4. Click **Test** to get a test message, then save.

A rule only sends a message when it changes something or fails, and only when **Send a notification when this rule changes something** is on for that rule.

---

## Settings → Display

**What is it?**
How big the text is, and whether the Overview page shows.

**How do I set it up?**
Go to **Settings → Display** and pick **Compact**, **Default** or **Large**. The page resizes straight away, and the choice is saved in resolvarr, so every browser sees the same size.

---

## Tag inventory

**What is it?**
Every tag on a chosen Radarr or Sonarr, with how many items carry it.

**Why would I use it?**
To see what is tagged with what, find the items behind a tag, and tidy up tags you no longer need.

**How do I use it?**
The page has three tabs:

- **Tags:** every tag with its count and what set it (**Set by**, for example a resolvarr page, a rule or something else). Click a tag to list its items. Search and the Set by filter narrow the list, and **Save as filter** keeps a search you use often as a button.
- **Find movies** (or **Find series**): search the items by their tags, for example `flux nbcu` for items with both, or `rg-*` for every tag that starts with `rg-`.
- **Compare instances:** with two Radarr or two Sonarr, which items have a tag on one instance and not the other.

**Rename a tag:** open the menu at the end of the row and pick **Rename**. The preview lists every item it affects. Renaming to a name that already exists merges the two. Every item keeps the tag, only with the new name. Tick **Keep the old tag** to keep the old name as an empty tag.

**Delete a tag:** pick **Delete** in the row menu, or tick several tags and click **Delete selected**. The preview lists every item that has the tag. The tag is taken off those items and removed from Radarr or Sonarr.

---

## Release groups: Scan and tag

**What is it?**
One run through your Radarr library that tags your movies, finds release groups that are not on your list yet, or both.

**Why would I use it?**
With the release group as a tag you can filter in Radarr, and see which groups your movies come from. Groups you did not know about are found for you.

**How do I use it?**

1. Open **Release groups** and click **Scan and tag**.
2. Pick what to tag, one or both:
   - **Release group tags:** each group that is on gets its own tag, for example `flux`. A **Filtered** group tags only files that pass your filters. A **Simple** group tags every file.
   - **One tag for everything that passes the filters:** the release group does not matter. The name is `lossless-web` unless you change it.
3. Pick what happens to groups that are not on your list: add them and tag their movies, add them switched off, or don't look for them.
4. Click **Preview**. The result lists every movie that would change, the count per group, and the new groups. Click **Apply** to write it. To take only some of the new groups, tick them and click **Add** or **Add and tag**.

**Notes:**
- The one tag always needs the filters. A movie from a Simple group can therefore get its group tag without it.
- To only count groups, untick both tags. Preview then lists the groups and changes nothing.
- Groups you switched off stay off. Names that look like a message are never added on their own.
- The list under **Your groups** shows three numbers for each Radarr, also for groups that are off. **Movies** is every movie from the group, with or without the tag. **Pass filters** is how many of those pass your quality and audio filters, so only those get the tag. **Tagged** is how many have the group's tag now.
- With more than one Radarr, drag its name in the top row of the table to change the order. **Show first** under **Connections → Radarr & Sonarr** does the same, also for Sonarr. The first one comes first in the lists, and the pages start with it when you open resolvarr. Your rules are not changed.
- When a run copies the tags to another Radarr, the one that gets the copy does not decide for itself. An arrow between the names shows which way the tags go. It shows only **Should have**, the movies it has whose file in the first Radarr gets the tag, and **Tagged**. A `-` means that tag is not copied.
- After a **Preview**, the table shows what **Apply** would add and remove in each Radarr.
- One tag for everything, such as `lossless-web`, has its own row at the top when a rule or a run uses it. **Movies** is then every movie with a file.
- The **On** switch is for release group tags only. One tag for everything goes on every movie that passes the filters, whatever the group and whether it is on or off.
- **Send a notification with the result** sends the same message a rule does.
- A rule can tag both ways too: open its release group step and tick what you want.

### Change several groups at once

Tick the groups under **Your groups**, or tick the box at the top to pick every group shown. Then click **Switch on**, **Pause** or **Delete**. Search or a filter such as **Paused** narrows the list first. Deleting a group leaves its tag on your movies in Radarr.

---

## Dolby Vision: Profile 8.1 and 8.4

**What is it?**
Two extra Dolby Vision tags that tell Profile 8 files apart by their base layer: `dvprofile8-1` for 8.1 (HDR10 base) and `dvprofile8-4` for 8.4 (HLG base). `dvprofile8` is still tagged on every Profile 8 file.

**Why would I use it?**
An 8.1 file plays as normal HDR10 on a screen without Dolby Vision. An 8.4 file falls back to HLG, which some TVs and players handle poorly. With separate tags a custom format can score them differently, for example to prefer 8.1 over 8.4.

**How do I set it up?**

1. Open the **Dolby Vision** page (Radarr) and tick `dvprofile8-1` and/or `dvprofile8-4`. The page saves your choice straight away. In a rule, tick them on the rule's Dolby Vision step instead.
2. Click **Preview** to see which movies would get the tags, then **Tag Dolby Vision**.

Both are off until you tick them. A rule set to "all values" keeps tagging what it tagged before and does not pick these up on its own.

The Dolby Vision scan reads the files themselves, so resolvarr needs your media mounted (see the README). Files already read are kept in a cache; tick **Read every file again instead of using the cache** to read them all again.

---

## Profile switcher

**What is it?**
Moves a movie or series to another quality profile based on the tags it carries in Radarr or Sonarr.

**Why would I use it?**
If you tag items (by hand, by an import list, by Radarr or Sonarr auto-tagging, or with resolvarr), the tags can decide the quality profile instead of you changing each item by hand.

**How do I set it up?**

1. Open **Profile switcher** in the sidebar.
2. Build one or more rules. Each rule is **When it has these tags** plus **Move them to this profile**. Combine tags with AND or OR (AND is checked first, so "A AND B OR C" means "(A AND B) OR C"), and click a tag to require that the item does **not** have it. Examples: "anime OR cartoon" goes to the Anime profile; "anime AND uhd" goes to Anime UHD; "anime AND NOT remux" goes to Anime only when the item is not a remux.
3. Click **Preview**. The result lists every switch (from which profile to which, and which rule matched). Click **Apply** to write them.

**Notes:**
- If an item matches two rules that point to different profiles, it is shown as a conflict and left unchanged.
- Switching the profile does not start a search. Radarr or Sonarr pick up upgrades at their next search if the new profile allows a better release.
- The rules are kept in your browser, one set per instance.

---

## Rules

**What is it?**
A rule is a set of steps, for example **Tag audio** and **Tag video**, that runs on its own. Each rule keeps its own settings, so changing your defaults later does not change a saved rule.

**Why would I use it?**
To keep your library tagged and tidy without opening resolvarr.

**How do I set it up?**

1. Go to **Automation → Rules** and click **New rule**.
2. Pick the kind:
   - **On a schedule or by hand:** runs over the whole library at the times you pick, or only when you click **Run now**.
   - **When Radarr or Sonarr grabs or imports:** runs for that one movie or episode each time the instance sends a webhook. Set up the webhook under **Connections** first (see below).
3. Pick the instance, then **+ Add steps** and tick the steps you want. The steps run in a fixed order, shown on the page. **Edit** on a step opens its settings.
4. Choose **Preview** (lists what would change, writes nothing) or **Apply**. Rules that run on grab or import always apply.
5. Save. **History** shows each run and what every step did.

**Run once** on the Rules page uses the same page to run a set of steps one time without saving a rule.

---

## qBittorrent Season/Episode tagging

**What it does:** tags each qBittorrent download as Season, Episode, or leaves it untagged, so you can sort or filter your TV downloads in qBittorrent.

**Why:** the tag tells you at a glance whether a download is a single episode or a full season pack, without opening it.

**How it decides:** instead of guessing only from the release name, resolvarr looks at the download's actual contents:

- A download with several episode files is a **Season** pack.
- A download with one video file is an **Episode** (this also catches single episodes whose name only has an absolute number, like `Show - 10`, which a name-only check would miss).
- Subtitles, `.nfo` files, and sample clips are not counted, so a 24-episode pack reads as 24 video files, not 48.
- If your Radarr/Sonarr instances are set up, resolvarr also reads the categories they assign in qBittorrent to tell a movie from a series, so a movie is never tagged as a season.

**Where it runs:** the **qBit Season/Episode** page, a rule, the Sonarr grab, and qBittorrent's own "run on add" hook (which also covers cross-seed and manual downloads). The page's preview shows the video-file count, total size, and a short reason for each decision.

### If qBittorrent runs through a VPN

When qBittorrent runs behind a VPN container, it often can't reach resolvarr at resolvarr's usual address, so qBittorrent's "run on add" notification never arrives. Give qBittorrent an address it can reach on your Docker network:

1. Add `--network-alias resolvarr.internal` to resolvarr's **Extra Parameters** (in your container settings), then restart resolvarr.
2. In resolvarr, go to **Connections → qBittorrent**, click **Set up webhook** and set the address to `http://resolvarr.internal:6075`.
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

**What it does:** after each import, checks the same movie or series for downloads that finished but never imported, and moves the redundant ones to a category your own qBittorrent cleanup handles. It is the check on the **Stuck downloads** page, run for you.

**How to set it up:**

1. On a webhook rule for the instance, add the **Stuck downloads** step with **+ Add steps**.
2. On that step, add a row per qBittorrent client this Sonarr/Radarr uses, with the category redundant downloads should go to. Type it exactly as in qBittorrent. The field starts empty. When resolvarr can read the category Sonarr/Radarr uses, it shows it next to the field with a **Use it** button.
3. In Sonarr/Radarr → Settings → Connect, enable **On File Import** and **On File Upgrade**.

**What gets moved:** a download is moved only when the episode or movie already has a file scoring as good or better. It is left alone when:

- it is a season pack that is still the only copy of an episode;
- a score couldn't be read;
- the same torrent is in two clients.

Everything left alone shows on the Stuck downloads page. **Nothing is ever deleted;** only the category changes.

**When it runs:** in the background about a minute after the import (adjustable). Imports of the same item arriving meanwhile share one check, which waits for the last of them. A download still downloading at that point is picked up by the next import, by **Find stuck downloads** on the Stuck downloads page, or by a scheduled rule with the Stuck downloads step.

**Notifications:** you are told when something moved or failed; quiet otherwise. This needs **Send a notification when this rule changes something** on the rule, and a notification under **Settings → Notifications** that is on, with **Radarr or Sonarr imports a file** ticked. If that notification uses **Only some actions**, tick this action there too.

### Fixing torrents named with the wrong year

**What it does:** the **Has the wrong year** trigger on Grab rename renames a torrent when the year in its name differs from the year in the release name Sonarr/Radarr grabbed, for example `Movie.1989` when the release is `Movie 1988`.

**Why:** some trackers name the torrent with the wrong year. Sonarr/Radarr grab the release by its ID, but when the download finishes they compare the torrent name with the movie or series, see a different year and stop with "Manual Import required". The download sits in the queue, and they may grab the same release again later. Renaming the torrent to the release name lets the import go through on its own.

**How to set it up:** add the **Grab rename** step to a webhook rule and tick **Has the wrong year** on it. Sonarr/Radarr need **On Grab** enabled under Settings → Connect.

**What is left alone:**

- a torrent name with no year at all;
- a title that is itself a year, like the film 1917, when the release year is also in the name;
- any year after the resolution (`2160p`, `1080p`) or the season/episode number.

It only compares the two names. It never looks at the year Sonarr/Radarr have for the movie or series.

### Fixing torrents named with a title the Arr does not know

**What it does:** the **Uses a title Radarr/Sonarr does not know** trigger on Grab rename swaps the title part of a torrent name for a title Radarr or Sonarr has for that movie or show, for example a French title when Radarr knows the movie by its English title. For a movie, when the year is wrong too (also in the release name), Radarr's year is tried as well. **Stuck downloads** finds downloads already sitting in the queue for this reason and offers **Fix name**.

**Why:** Radarr and Sonarr grab the release for the right item by its ID, but when the download finishes they read the name, do not recognise the title or year, and stop with "Manual Import required". The download sits in the queue.

**What is left alone:** a new name is only used when Radarr or Sonarr's own parser confirms it points to the same movie or show. Everything after the title and year (resolution, source, audio, release group) is kept as it was.

### Releases that keep looping (Loop Guard)

**What it does:** the **Stuck downloads** page shows when Sonarr or Radarr keeps grabbing the same release and it fails each time, and marks it as **looping**. **Blocklist** adds the release to the Sonarr or Radarr blocklist and takes it out of the queue, so it is not grabbed again. You choose whether the download in qBittorrent moves to another category or stays where it is.

**Why:** without it, the same broken release can be grabbed again and again, filling qBittorrent and never importing.

**How:** open **Stuck downloads**, run **Find stuck downloads**, and use **Blocklist** on a looping row, or **Blocklist all looping**. When a new name would fix it (see the section above), **Fix name** is offered instead.

**Your files are safe:** Sonarr and Radarr can delete a blocklisted torrent with its files when it has finished seeding and is stopped. This happens when both **Remove Completed** and **Remove Failed** are on for the download client there. Resolvarr then only blocklists a torrent that is seeding, and tells you why when it says no. It must also know which qBittorrent the torrent is in, so give it the same name as the download client in Sonarr or Radarr.

### One Sonarr/Radarr feeding several qBittorrent clients

If a single Sonarr or Radarr sends downloads to more than one qBittorrent instance (for example you route items to different clients by tag), give each rule its own webhook URL so each one only ever sees its own grabs. That avoids every rule firing on every grab and reporting "not found" for the torrents that live in a different client.

1. In resolvarr, create one rule per qBittorrent instance. On each rule, use the button that gives it its own dedicated webhook URL.
2. In Sonarr/Radarr → Settings → Connect, add one Webhook connection per rule and paste that rule's URL.
3. On each connection, set the **Tags** field to the same tag you use to route items to that download client.

Sonarr/Radarr then sends each grab only to the connection whose tag matches, so each resolvarr rule fires only for the items meant for its qBittorrent instance. A rule that uses its own URL never fires from the shared instance URL, so it never trips over a torrent that lives in a different client.
