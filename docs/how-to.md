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

## App health

**What is it?**
One page with the errors and warnings from your apps: Radarr, Sonarr, Prowlarr, Bazarr, autobrr, qui, Clonarr, qBittorrent and Plex.

**Why would I use it?**
You see in one place that an indexer is paused, a subtitle provider refuses your login or a root folder is missing, how long it has lasted, and what to do about it.

**How do I set it up?**

1. Go to **Settings → App health** and tick **Show App health**. It is off until you do.
2. Radarr, Sonarr, qBittorrent and Plex are included when they are already connected.
3. For Prowlarr, Bazarr, autobrr, qui and Clonarr, go to **Connections → Other apps**, click **+ Add app** and fill in the address and the API key. Click **Test**, then **Save**.
   - For autobrr and qui, see [what the API key must be able to read](#what-the-api-key-must-be-able-to-read).
4. Open **App health** under **Library** in the menu.

**How does it work?**

- The apps are read every 15 minutes, and when you click **Check now**. resolvarr only reads; it never changes anything in them.
- Click an app at the top to see only what it reports. Click it again, or **Show all apps**, to see everything. Errors come first in the list, then the newest.
- Click a row to see what to do and the message from the app. For Radarr, Sonarr and Prowlarr there is also a link to their wiki, which explains more.
- The number in the menu counts errors, and warnings that have lasted more than an hour or keep coming back.
- The menu on a row has **Ignore until it is solved** and **Always ignore**. What you ignored is under **Ignored**, where you can take it back.
- To turn off a whole kind of warning for an app, such as updates, use **Turn off** in the same menu. Or click the app at the top and then **Edit warnings**, where you choose what it may tell you about. That an app does not answer, or refuses the API key, is always shown.
- A problem is shown once, also when several apps report it. The row names the other apps, and an ignored row is ignored for all of them. A problem that was solved and comes back is shown as new, at the top. An indexer that fails in Prowlarr is shown under Prowlarr, since that is where you fix it.
- For a paused indexer, App health finds the reason in the Prowlarr log, such as a refused login or a site that is down. When the log does not tell, only the pause is shown.
- A problem that is gone at the next reading moves to **Solved** at once. Some come and go, such as a paused indexer: for a day it is watched, and if it comes back it is shown on the same row. One that has come back three times in a week stays on the list between the times.
- Radarr and Sonarr pause an indexer for a while after an error, also when Prowlarr has no problem with it any more. Such a pause is shown as **Info**: it does not count, and it is not in the summary. After 6 hours it is a warning again, since then something else may be wrong.
- An app that does not answer shows as **Not read** at once. It becomes an error when it has not answered for 10 minutes or more, so a restart is not listed as a problem.
- autobrr does not tell why an RSS feed fails. App health watches whether each feed keeps running, and lists it after several missed runs, an hour at the least. The page must have been on for that long too.
- A lost connection in autobrr or qui is listed at once, but counts in the menu only after 10 minutes. It can be a restart.
- For Radarr and Sonarr, App health also looks in the queue. These are listed with a button to **Stuck downloads**, where you can do something about them:
  - **Not imported:** a download that finished more than an hour ago, with the reason Radarr or Sonarr gives.
  - **Possible grab loop:** a release that is grabbed again and again, see [Loop Guard](#releases-that-keep-looping-loop-guard).
  - **Never sent to the download client:** a release that has waited for more than a day.
- App health also shows your own rules in resolvarr that need attention, under the Radarr or Sonarr they belong to, with a button to **Rules**:
  - **Needs attention:** a step lacks its settings, such as Sync Plex labels without a Plex server. The step is left out until you fill it in, and the other steps keep running.
  - **Failed when it last ran:** with what went wrong. The row goes away when the rule runs without errors.
  - Only rules that run by themselves are included: a webhook rule that is on, and a schedule that is on and has a time. Turn these rows off with **Rules in resolvarr** under **Edit warnings**.
- For Clonarr (v3.6.0 or newer), App health shows profiles that could not be synced, profiles that were deleted in Radarr or Sonarr, and when the TRaSH Guides could not be updated. A failed sync is shown also when the rule is off, because Clonarr can turn a rule off itself when Radarr or Sonarr does not accept the profile. If you turned it off yourself, ignore the row.
- For qBittorrent, App health logs in with the login under **Connections → qBittorrent** and reads its connection state:
  - **Firewalled:** no one from outside has been able to connect, so the listening port is most likely closed, for example in the VPN. qBittorrent says this after every restart until someone connects, so it is only listed when it has lasted at least 30 minutes.
  - **No network connection:** qBittorrent cannot listen at all. Listed when it is still so at the next reading.
  - **resolvarr cannot log in:** the username or password is wrong, or qBittorrent wants a login while none is set. A login qBittorrent refused is not tried again until you change it, since qBittorrent refuses an address after several wrong logins.
  - Turn these off under **Edit warnings** if you cannot open a port. If qui is connected too, qui can report the same thing for its qBittorrent.
- For Plex, resolvarr only checks that it answers.
- Under **Settings → App health** you can leave out apps you do not want on the page, and turn off the logos.

### Get a summary on Discord or another service

App health can send you a message with what is wrong at that moment. It is off until you choose a time.

1. Add Discord, Gotify, ntfy, Pushover or Apprise under **Settings → Notifications** if you have not done so.
2. Go to **Settings → App health → Send a summary** and choose every few hours, every day or every week, and the time.
3. Tick where to send it. **Send now** shows you what the message looks like.

- The apps are read again right before the message is made. What is solved by then is left out, and so is everything you ignored or turned off.
- A problem is in every summary until it is solved or you ignore it.
- When there is nothing to fix, no message is sent, unless you tick **Also when there is nothing to fix**. An app that could not be read is always mentioned.

### What the API key must be able to read

In autobrr and qui you choose what a key may do. Make one for resolvarr with **read access only**:

| App | Read access to | Problems it shows |
|---|---|---|
| **autobrr** | IRC | Networks that are down, channels autobrr is not in |
| | Matrix | Networks that are down or need a new login, rooms autobrr is not in |
| | Feeds | Feeds that have stopped working |
| | Lists | Lists that could not be updated |
| | Indexers | Indexers autobrr no longer supports, but your filters still use |
| **qui** | Instances | qBittorrent that is down, has no network or cannot be reached by other peers, and passwords qui cannot read |
| | System | qui's own warnings, such as a full disk or a refused Redacted or Orpheus key |
| | Backups | The last backup failed |
| | Cross-seed | The last cross-seed run failed |
| | Orphan scan | The last orphan scan failed |
| | Dir Scan | The last Dir Scan failed |
| | RSS | RSS feeds in qBittorrent that could not be updated |
| | Indexers | Indexers where most searches from qui fail, seen over 7 days |

- In qui, the key must at least have Instances. Do not limit it to some instances, or qui refuses parts of this.
- If the key lacks some of this, App health says which. Do not use that part? Choose **Always ignore** on the row. The row comes back if the key loses more.
- What is turned off in qui or autobrr is not checked.
- Older versions do not let you choose. Their keys can do everything, so keep them safe.

Radarr, Sonarr, Prowlarr, Bazarr and Clonarr have one key each, with full access. Nothing to choose there.

**Don't need it?** Leave it off. Nothing is read, and the menu does not show it.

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

**Path mappings** on the instance are only needed for the features that read your files (Dolby Vision tags, FEL/MEL list and Hardlink check), when Radarr or Sonarr sees your media at another path than resolvarr does. **Set up webhook** on the instance gives the address Radarr or Sonarr sends grabs and imports to (see [Webhooks](#webhooks-sonarrradarr-connect)).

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

A rule that runs on a schedule sends one message for each step that changed something, with the step's name in the title. To stop the messages from one step, untick **Notify** on that step's card in the rule. **Send a summary of the whole run**, under the steps, adds one message with the totals from every step. Use it with the step messages or on its own. A failed run always sends a message.

**Sending actions to different channels**

Each notification sends every action by default. To pick, turn off **Send every action to this webhook** under **What to send** and tick the actions you want. Your choice covers the action everywhere: on webhook rules and on scheduled rules. **Run summary** is the totals message of a scheduled rule.

On Discord, one notification can use several channels. Paste a channel's webhook next to an action to send that action there, for example renames to one channel and Discover to another. An action with an empty field uses the main webhook, so you only enter each extra webhook where you want it. **Test** sends a test message to every channel. A scheduled rule that fails always goes to the main webhook.

For Gotify, ntfy, Pushover and Apprise, make one notification per place you want messages to go, and tick the actions for each.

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
4. Under **Filters**, click **Change** to pick what a file must have. A trusted web source and lossless audio are read from the name. **Must have HDR or Dolby Vision** is off unless you turn it on, and is read from the file itself.
5. Click **Preview**. The result lists every movie that would change, the count per group, and the new groups. Click **Apply** to write it. To take only some of the new groups, tick them and click **Add** or **Add and tag**.

**Notes:**
- The one tag always needs the filters. A movie from a Simple group can therefore get its group tag without it.
- To only count groups, untick both tags. Preview then lists the groups and changes nothing.
- Groups you switched off stay off. Names that look like a message are never added on their own.
- The list under **Your groups** shows three numbers for each Radarr, also for groups that are off. **Movies** is every movie from the group, with or without the tag. **Pass filters** is how many of those pass your filters, so only those get the tag. **Tagged** is how many have the group's tag now.
- With more than one Radarr, drag its name in the top row of the table to change the order. **Show first** under **Connections → Radarr & Sonarr** does the same, also for Sonarr. The first one comes first in the lists, and the pages start with it when you open resolvarr. Your rules are not changed.
- When a run copies the tags to another Radarr, the one that gets the copy does not decide for itself. An arrow between the names shows which way the tags go. It shows only **Should have**, the movies it has whose file in the first Radarr gets the tag, and **Tagged**. A `-` means that tag is not copied.
- After a **Preview**, the table shows what **Apply** would add and remove in each Radarr.
- One tag for everything, such as `lossless-web`, has its own row at the top when a rule or a run uses it. **Movies** is then every movie with a file.
- The **On** switch is for release group tags only. One tag for everything goes on every movie that passes the filters, whatever the group and whether it is on or off.
- **Send a notification with the result** sends the same message a rule does.
- **Must have HDR or Dolby Vision** uses what Radarr read from the file on import, because a release name often does not say whether a web release has HDR. Tick the types that count: Dolby Vision, HDR10+, HDR10, PQ and HLG. A file with none of them fails, and so does a file Radarr has not read yet. Use it when the tag decides what you keep, for example to delete a Remux only when the web release is as good. Rules have the same choice on their filter step.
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

## Dolby Vision: FEL/MEL list

**What is it?**
A page that makes a list of the movies in your library with Dolby Vision FEL or MEL, and checks a list someone else made against your library.

**Why would I use it?**
FEL (full enhancement layer) and MEL (minimal enhancement layer) are only found on profile 7, from UHD Blu-ray, and few lists say which movies have them. A shared list shows which of your movies can be upgraded to FEL or MEL, and which movies on the list you don't have yet.

**How do I set it up?**

1. Open **Dolby Vision → FEL/MEL list** (Radarr).
2. To make a list, click **Read library**. It reads your Dolby Vision files the same way the Dolby Vision tags do, using the cache for files already read. Tags are not used, so a tag changed by hand does not affect the list.
3. Pick FEL, MEL or both, how much detail to include, and CSV or JSON, then click **Download list**. Title, year and TMDB id are enough for others to use it. Release group and file name can show where your files came from, so leave them out if you share the list publicly.
4. To check a list, choose the file under **Check a shared list** and click **Compare with my library**. The result has three tabs: **Can be upgraded** (you have the movie, but not with that layer), **Not in Radarr**, and **Already have**. Each tab can be downloaded as CSV.

Only the TMDB id, layer, title and year are read from a shared list. Nothing on this page changes anything in Radarr.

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

**Notifications:** you are told when something moved or failed; quiet otherwise. This needs **Send a notification when this rule changes something** on the rule, and a notification under **Settings → Notifications** that is on, with **Radarr or Sonarr imports a file** ticked. If that notification does not use **Send every action**, tick this action there too.

### Warning when an import was copied instead of hardlinked

**What it does:** after each import, checks that the file in your media folder is a hardlink of the download, not a second copy. When it was copied, you are told which file, how big it is and the likely reason.

**Why:** when a hardlink fails, Radarr and Sonarr copy the file without saying so. The file then takes up its space twice for as long as the torrent seeds, and nobody notices until the disk fills up.

**How to set it up:**

1. On a webhook rule for the instance, add the **Hardlink check** step with **+ Add steps**. It has nothing to set.
2. Resolvarr must see both your media folder and your download folder, at the paths Radarr or Sonarr use, or through a path mapping on the connection. With the TRaSH Guides layout, mount the whole data share (for example `/mnt/user/data`) at `/data`. Read-only is enough.
3. In Sonarr/Radarr → Settings → Connect, enable **On File Import** and **On File Upgrade**.

**The likely reason:** resolvarr reads **Use Hardlinks instead of Copy** under Settings → Media Management in Radarr or Sonarr.

- **Off:** turn it on.
- **On:** making the link failed. A hardlink only works within one disk, pool or share, and within one Docker mount. Usually the download folder and the media folder are on different disks or shares, or are mapped into Radarr or Sonarr as two separate folders (such as `/downloads` and `/movies`) instead of one (`/data`).

**What is left alone:** Usenet downloads, which are never hardlinked, other downloads that are gone after the import, since there is nothing to compare, and manual imports from a folder, where Radarr or Sonarr do not say where the file came from. The check only reads; it never changes a file or a setting.

**Where you see it:** every check shows under **History → Webhook events**. A copied file shows as a warning, and if resolvarr can't see one of the two folders, the event says which one to mount. You get a notification only when a file was copied, once per download, so a copied season pack gives one notification. This needs **Send a notification when this rule changes something** on the rule, and a notification under **Settings → Notifications** that is on, with **Radarr or Sonarr imports a file** ticked. If that notification does not use **Send every action**, tick this action there too.

### Fixing torrents named with the wrong year

**What it does:** the **Has the wrong year** trigger on Grab rename renames a torrent when the year in its name differs from the year in the release name Sonarr/Radarr grabbed, for example `Movie.1989` when the release is `Movie 1988`.

**Why:** some trackers name the torrent with the wrong year. Sonarr/Radarr grab the release by its ID, but when the download finishes they compare the torrent name with the movie or series, see a different year and stop with "Manual Import required". The download sits in the queue, and they may grab the same release again later. Renaming the torrent to the release name lets the import go through on its own.

**How to set it up:** add the **Grab rename** step to a webhook rule and tick **Has the wrong year** on it. Sonarr/Radarr need **On Grab** enabled under Settings → Connect.

**What is left alone:**

- a torrent name with no year at all;
- a title that is itself a year, like the film 1917, when the release year is also in the name;
- any year after the resolution (`2160p`, `1080p`) or the season/episode number.

It only compares the two names. It never looks at the year Sonarr/Radarr have for the movie or series.

### What Grab rename renames on Sonarr

**What it does:** a Sonarr rule can rename the torrent name, the episode files inside a season pack, or both. **The torrent name, and the files in season packs** is the default for new Sonarr rules: the torrent is renamed when a trigger fires, and in a season pack each episode file is renamed to the release name with its own episode number. A single episode keeps its file name.

**Why:** Sonarr finds the show by the torrent name, so a torrent named with a title Sonarr does not know stops in the queue. In a season pack Sonarr scores each episode file by its own name, so files named `web` instead of `WEB-DL`, or without `NF`, score lower than the release that was grabbed. Renaming both covers both cases.

**How to set it up:** open the Grab rename step on the rule and pick it under **Rename**. Rules made before this keep the choice they have. Radarr rules rename the torrent name only.

### Fixing torrents named with a title the Arr does not know

**What it does:** the **Uses a title Radarr/Sonarr does not know** trigger on Grab rename swaps the title part of a torrent name for a title Radarr or Sonarr has for that movie or show, for example a French title when Radarr knows the movie by its English title. For a movie, when the year is wrong too (also in the release name), Radarr's year is tried as well. **Stuck downloads** finds downloads already sitting in the queue for this reason and offers **Fix name**.

**Why:** Radarr and Sonarr grab the release for the right item by its ID, but when the download finishes they read the name, do not recognise the title or year, and stop with "Manual Import required". The download sits in the queue.

**What is left alone:** a new name is only used when Radarr or Sonarr's own parser confirms it points to the same movie or show. Everything after the title and year (resolution, source, audio, release group) is kept as it was.

### Releases that keep looping (Loop Guard)

**What it does:** shows when Sonarr or Radarr keeps grabbing the same release without getting it imported, and lets you stop it. The **Stuck downloads** page marks it as **looping**, and App health lists it as a possible grab loop. **Blocklist** adds the release to the Sonarr or Radarr blocklist and takes it out of the queue, so it is not grabbed again. You choose whether the download in qBittorrent moves to another category or stays where it is.

**Why:** without it, the same broken release can be grabbed again and again, filling qBittorrent and never importing.

**There are two kinds:**

- **The release is grabbed several times,** and never imports.
- **The torrent is already in qBittorrent.** The download finished, was refused by Sonarr or Radarr, and was then moved to another category, so they no longer see it. They find the release again, qBittorrent refuses it because it has the torrent, and they take that for a download client that is down. It waits in the queue and is tried again at every RSS check, which also downloads the torrent file from the tracker each time. The same happens when another tool put the torrent there, such as cross-seed in qui building a season pack from episodes you already have. Then resolvarr knows it by the torrent's name and size, since Sonarr or Radarr never grabbed it. A copy from another tracker can have the same name and size without being the same torrent, so such a row is shown and can be blocklisted by hand, but a rule leaves it alone.

**How:** open **Stuck downloads**, run **Find stuck downloads**, and use **Blocklist** on a looping row, or **Blocklist all looping**. When a new name would fix it (see the section above), **Fix name** is offered instead. **Blocklist** is also offered on a download that would probably be grabbed again after a move, because its name scores higher than the file you have.

**Let a rule do it:** on the **Stuck downloads** step, tick **Blocklist releases that would be grabbed again**. It is off until you do.

- In a rule that runs after an import, it blocklists what the rule moves, when it would be grabbed again. The loop never starts.
- In a scheduled rule, it also blocklists releases that have waited for an hour because qBittorrent already has them.

A rule starts no new search. To undo a blocklist, remove the release under **Activity → Blocklist** in Sonarr or Radarr.

**Your files are safe:** Sonarr and Radarr can delete a blocklisted torrent with its files when it has finished seeding and is stopped. This happens when both **Remove Completed** and **Remove Failed** are on for the download client there. Resolvarr then only blocklists a torrent that is seeding, and tells you why when it says no. It must also know which qBittorrent the torrent is in, so give it the same name as the download client in Sonarr or Radarr.

### One Sonarr/Radarr feeding several qBittorrent clients

If a single Sonarr or Radarr sends downloads to more than one qBittorrent instance (for example you route items to different clients by tag), give each rule its own webhook URL so each one only ever sees its own grabs. That avoids every rule firing on every grab and reporting "not found" for the torrents that live in a different client.

1. In resolvarr, create one rule per qBittorrent instance. On each rule, use the button that gives it its own dedicated webhook URL.
2. In Sonarr/Radarr → Settings → Connect, add one Webhook connection per rule and paste that rule's URL.
3. On each connection, set the **Tags** field to the same tag you use to route items to that download client.

Sonarr/Radarr then sends each grab only to the connection whose tag matches, so each resolvarr rule fires only for the items meant for its qBittorrent instance. A rule that uses its own URL never fires from the shared instance URL, so it never trips over a torrent that lives in a different client.
