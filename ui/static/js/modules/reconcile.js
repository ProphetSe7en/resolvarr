// resolvarr UI — reconcile stuck downloads module
//
// Extracted from app.js (Stage 4 split). Composed into the Alpine root
// via { ...appReconcile() } in app(); methods bind `this` to the
// component, so peer calls (this.apiFetch, this.showToast, ...) work.
function appReconcile() {
  return {
    // ===== Reconcile stuck downloads =====
    // Preview reads the Arr queue + classifies each stuck (completed-but-
    // not-imported) item as redundant (already satisfied by an equal/
    // better file) or needs-attention. Apply changes the qBit category of
    // the selected redundant downloads so the user's cleanup removes them.
    // The page holds the settings: the download clients and the category
    // to move to. The Arr is the page's instance (the shared picker);
    // switching it resets the clients and refills the category.
    // Runs when the page opens, the instance changes, or the qBittorrent
    // clients finish loading (so a reload still picks the client).
    rcPageInit() {
      const id = this.pgInstance() && this.pgInstance().type === this.scanAppType ? this.scanInstanceId : '';
      if (this.reconcileWizard.instanceId === id && id === this.reconcileLastInstanceId) {
        // Same instance: keep the user's choices, only fill a blank client.
        // Not when a rule's result set the clients (none means none).
        if (id && !this.reconcileQbitInstanceId && !this._rcRuleTargets) {
          this.reconcileQbitInstanceId = this.defaultQbitForArr(id) || '';
          this.qbitAutoPick(this, 'reconcileQbitInstanceId');
          if (this.reconcileQbitInstanceId) this.fetchReconcileCategories();
        }
        return;
      }
      this.reconcileWizard.instanceId = id;
      if (id) this.reconcileOnInstanceChange();
    },
    async rcRun(mode) {
      if (mode === 'apply' && !await this.confirmDialog({
        title:       'Find and move now?',
        message:     'Every download that is no longer needed is moved to its new category right away. Use Find stuck downloads first if you want to pick which.',
        confirmText: 'Find and move',
      })) return;
      this.reconcileWizard.mode = mode === 'apply' ? 'apply' : 'preview';
      await this.runReconcileWizard();
    },

    // The qBit instance locked to an Arr instance (Settings → Instances →
    // Default qBittorrent instance), if it still points to a real qBit.
    defaultQbitForArr(arrInstanceId) {
      const inst = (this.instances || []).find(i => i.id === arrInstanceId);
      const id = inst && inst.defaultQbitInstanceId;
      if (id && (this.qbitInstances || []).some(q => q.id === id)) return id;
      return '';
    },

    // qbitSole returns the only qBittorrent client when exactly one is
    // set up; the wizard then shows its name instead of a picker.
    qbitSole() {
      const q = this.qbitInstances || [];
      return q.length === 1 ? q[0] : null;
    },

    // qbitAutoPick fills obj[key] with the only qBittorrent client when
    // just one is set up and the saved id is not that client.
    qbitAutoPick(obj, key) {
      const sole = this.qbitSole();
      if (obj && sole && obj[key] !== sole.id) obj[key] = sole.id;
    },

    // Called when the page's instance changes. When
    // the instance actually changed (e.g. Sonarr → Radarr), reset the qBit
    // instance + categories: a different Arr means a different download
    // client + categories. Then re-fetch the categories and auto-pick the
    // qBit instance when there's only one.
    reconcileOnInstanceChange() {
      const id = this.reconcileWizard.instanceId;
      if (id !== this.reconcileLastInstanceId) {
        // A list from another instance must not be moved with this
        // instance's clients and category, and a run still in flight
        // for the old one is dropped when it answers.
        const res = this.reconcileResults;
        if (res && !(res.instance && res.instance.id === id)) {
          this.reconcileResults = null;
          this.reconcileError = '';
        }
        this._reconcileSeq = (this._reconcileSeq || 0) + 1;
        this._rcRuleTargets = false;
        this.reconcilePostCategory = '';
        this.reconcilePreCategory = '';
        // Extra clients belong to the previous Arr's run; clear them.
        this.reconcileExtraTargets = [];
        // Prefer the qBit instance locked to this Arr; else fall through
        // to the single-instance auto-pick below.
        this.reconcileQbitInstanceId = this.defaultQbitForArr(id) || '';
        this.reconcileLastInstanceId = id;
      }
      if (!this.reconcileQbitInstanceId && (this.qbitInstances || []).length === 1) {
        this.reconcileQbitInstanceId = this.qbitInstances[0].id;
      }
      this.fetchReconcileCategories();
    },

    async fetchReconcileCategories() {
      const id = this.reconcileWizard.instanceId;
      if (!id) return;
      try {
        const r = await this.apiFetch('/api/instances/' + encodeURIComponent(id) + '/qbit-categories');
        if (!r.ok) return;
        const d = await r.json();
        this.reconcilePreCategory = d.preImport || '';
        if (!this.reconcilePostCategory.trim() && d.postImport) this.reconcilePostCategory = d.postImport;
      } catch (e) { /* best-effort pre-fill */ }
    },

    // Run from the config modal. Preview opens the result panel (per-row
    // select + Apply selected). Apply recategorises every redundant
    // download immediately using the modal's qBit instance + category.
    async runReconcileWizard() {
      const id = this.reconcileWizard.instanceId;
      if (!id) { this.reconcileWizard.error = 'Pick an instance'; return; }
      const mode = this.reconcileWizard.mode;
      if (mode === 'apply') {
        const terr = this.reconcileTargetsError();
        if (terr) { this.reconcileWizard.error = terr; return; }
      }
      this.reconcileWizard.busy = true;
      this.reconcileWizard.error = '';
      this.reconcileError = '';
      // Newest run wins: a slower earlier request (e.g. a Move still in
      // flight) must not overwrite this result when it finally answers.
      const seq = ++this._reconcileSeq;
      try {
        const body = { instanceId: id, action: 'reconcile', mode };
        if (mode === 'apply') {
          body.reconcileQbitInstanceId = this.reconcileQbitInstanceId;
          body.reconcilePostCategory = this.reconcilePostCategory.trim();
          // All configured clients: one queue mixes downloads from each.
          body.reconcileTargets = this.reconcileTargetsPayload();
          // empty reconcileApplyItems → backend acts on ALL redundant
        }
        const resp = await this.runFetch('/api/scan/run', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(body),
        });
        if (!resp.ok) {
          const t = await resp.text();
          let msg = t; try { msg = JSON.parse(t).error || t; } catch {}
          this.reconcileWizard.error = msg || ('HTTP ' + resp.status);
          return;
        }
        const data = await resp.json();
        if (seq !== this._reconcileSeq) return;
        this._rcRuleTargets = false;
        this.reconcileShowResult(data, id);
        this.historicalRunInfo = null; // a fresh result, not a saved one
        if (mode === 'apply') {
          const n = (this.reconcileResults.totals && this.reconcileResults.totals.reconcileRecategorised) || 0;
          this.showToast('Moved ' + n + ' download' + (n === 1 ? '' : 's') + ' to the new category', 'success');
        }
      } catch (e) {
        this.reconcileWizard.error = e.message || 'Reconcile failed';
      } finally {
        this.reconcileWizard.busy = false;
      }
    },

    // ---- Run reconcile modal: extra download clients (rows 2..N) ----

    reconcileAddExtraTarget() {
      if (!Array.isArray(this.reconcileExtraTargets)) this.reconcileExtraTargets = [];
      const used = new Set([this.reconcileQbitInstanceId, ...this.reconcileExtraTargets.map(t => t.qbitInstanceId)].filter(Boolean));
      const free = (this.qbitInstances || []).find(q => !used.has(q.id));
      // One row per client; no free client, no new row.
      if (!free) return;
      this.reconcileExtraTargets.push({ qbitInstanceId: free.id, postCategory: '' });
    },

    reconcileRemoveExtraTarget(idx) {
      if (!Array.isArray(this.reconcileExtraTargets)) return;
      this.reconcileExtraTargets.splice(idx, 1);
    },

    // At most one row per qBit instance (and 12).
    reconcileCanAddExtraTarget() {
      const rows = 1 + (this.reconcileExtraTargets || []).length;
      return rows < (this.qbitInstances || []).length && rows < 12;
    },

    // reconcileTargets payload: the main pair plus filled-in extra rows.
    reconcileTargetsPayload() {
      const out = [];
      if (this.reconcileQbitInstanceId && this.reconcilePostCategory.trim()) {
        out.push({ qbitInstanceId: this.reconcileQbitInstanceId, postCategory: this.reconcilePostCategory.trim() });
      }
      for (const t of (this.reconcileExtraTargets || [])) {
        const id = (t.qbitInstanceId || '').trim();
        const cat = (t.postCategory || '').trim();
        if (id && cat) out.push({ qbitInstanceId: id, postCategory: cat });
      }
      return out;
    },

    // Shared by Run-apply and Apply selected; '' when valid.
    reconcileTargetsError() {
      if (!this.reconcileQbitInstanceId) return 'Pick the qBittorrent instance';
      if (!this.reconcilePostCategory.trim()) return 'Enter the target category';
      const seen = new Set([this.reconcileQbitInstanceId]);
      for (const t of (this.reconcileExtraTargets || [])) {
        const id = (t.qbitInstanceId || '').trim();
        const cat = (t.postCategory || '').trim();
        if (!id && !cat) continue;
        if (!id) return 'Pick a download client for every extra row (or remove it)';
        if (!cat) return 'Enter a target category for every extra download client';
        if (seen.has(id)) return 'The same download client is listed twice. Use one category per client.';
        seen.add(id);
      }
      return '';
    },

    // Display name for a qBit instance id.
    qbitInstanceName(id) {
      const q = (this.qbitInstances || []).find(x => x.id === id);
      return q ? q.name : '';
    },

    // Pre-tick exactly what the automatic paths would move. The backend
    // decides (autoMoveHold empty = would move) so the rule lives in one
    // place; a download is pre-ticked only when every row of it is clear.
    // The user can still tick the others.
    reconcileDefaultSelection(rows) {
      const allRedundant = {};
      for (const it of (rows || [])) {
        if (!it.downloadId) continue;
        // Stuck on its name: fixing the name is the way out, not a move.
        const ok = it.status === 'redundant' && !it.autoMoveHold && !it.nameMismatch;
        allRedundant[it.downloadId] = (allRedundant[it.downloadId] ?? true) && ok;
      }
      const sel = {};
      for (const [id, ok] of Object.entries(allRedundant)) {
        if (ok) sel[id] = true;
      }
      return sel;
    },

    reconcileRedundantRows() {
      if (!this.reconcileResults) return [];
      return (this.reconcileResults.reconcile || []).filter(it => (it.status === 'redundant' && !it.nameMismatch) || it.status === 'recategorised');
    },
    reconcileNeedsAttentionRows() {
      if (!this.reconcileResults) return [];
      return (this.reconcileResults.reconcile || []).filter(it => (it.status === 'needs-attention' && !it.nameMismatch) || it.status === 'failed');
    },
    // The summary counts, without rows listed under Name does not match.
    reconcileNoLongerNeededCount() {
      const t = (this.reconcileResults && this.reconcileResults.totals) || {};
      const named = ((this.reconcileResults && this.reconcileResults.reconcile) || [])
        .filter(it => it.nameMismatch && it.status === 'redundant').length;
      return Math.max(0, (t.reconcileRedundant || 0) - named);
    },
    reconcileToCheckCount() {
      const t = (this.reconcileResults && this.reconcileResults.totals) || {};
      const named = ((this.reconcileResults && this.reconcileResults.reconcile) || [])
        .filter(it => it.nameMismatch && it.status === 'needs-attention').length;
      return Math.max(0, (t.reconcileNeedsAttention || 0) - named);
    },
    // ===== Name does not match =====
    // Downloads Radarr/Sonarr grabbed for the right item but won't import,
    // because the name's title is not one they know. One line per download.
    reconcileNameRows() {
      const rows = (this.reconcileResults && this.reconcileResults.reconcile) || [];
      const seen = new Set();
      return rows.filter(it => {
        if (!it.nameMismatch || it.status === 'recategorised' || it.status === 'failed' || seen.has(it.downloadId)) return false;
        seen.add(it.downloadId);
        return true;
      });
    },
    reconcileArrName() {
      return (this.reconcileResults && this.reconcileResults.instance && this.reconcileResults.instance.type) === 'sonarr' ? 'Sonarr' : 'Radarr';
    },
    reconcileItemNoun() {
      return this.reconcileArrName() === 'Sonarr' ? 'show' : 'movie';
    },
    reconcileNameFixed(it) { return !!(this.reconcileNameFixResult[it.downloadId] || {}).renamed; },
    reconcileNameFixableRows() {
      return this.reconcileNameRows().filter(it => it.suggestedName && !this.reconcileNameFixed(it));
    },
    reconcileNameNote(it) {
      const arr = this.reconcileArrName(), noun = this.reconcileItemNoun();
      switch (it.nameCheck) {
        case 'found': return '';
        case 'matches': return 'The name already matches. ' + arr + ' imports it at its next check.';
        case 'arr-error': return 'Could not check the name with ' + arr + '. Find stuck downloads again to retry.';
        case 'no-title': return 'The name has no year or episode to find the title by. Rename it by hand in qBittorrent.';
        default: return 'No name found that ' + arr + ' ties to this ' + noun + '. Rename it by hand in qBittorrent, or add the title as an alias in ' + arr + '.';
      }
    },
    async fixReconcileNames(rows) {
      rows = (rows || []).filter(it => it.suggestedName && !this.reconcileNameFixed(it));
      if (rows.length === 0 || !this.reconcileResults || this.reconcileNameFixing) return;
      const arr = this.reconcileArrName();
      const one = rows.length === 1;
      if (!await this.confirmDialog({
        title:       one ? 'Rename this download?' : 'Rename ' + rows.length + ' downloads?',
        message:     (one ? rows[0].title + '\n\nbecomes\n\n' + rows[0].suggestedName + '\n\n' : '')
                     + 'Only the name in qBittorrent changes, not the files. ' + arr + ' imports ' + (one ? 'it' : 'them') + ' at its next check of the queue, usually within a minute.',
        confirmText: 'Rename',
      })) return;
      const instId = (this.reconcileResults.instance && this.reconcileResults.instance.id) || this.reconcileInstanceId;
      this.reconcileNameFixing = true;
      try {
        const r = await this.apiFetch('/api/instances/' + encodeURIComponent(instId) + '/queue/fix-name', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ downloadIds: rows.map(it => it.downloadId) }),
        });
        if (!r.ok) {
          const t = await r.text();
          let msg = t; try { msg = JSON.parse(t).error || t; } catch {}
          this.showToast('Rename failed: ' + (msg || ('HTTP ' + r.status)), 'error');
          return;
        }
        const d = await r.json();
        let ok = 0;
        for (const res of (d.results || [])) {
          this.reconcileNameFixResult[res.downloadId] = { renamed: !!res.renamed, to: res.to || '', error: res.error || '' };
          if (res.renamed) ok++;
        }
        const failed = (d.results || []).length - ok;
        this.showToast('Renamed ' + ok + ' download' + (ok === 1 ? '' : 's') + (failed ? ', ' + failed + ' not renamed' : ''), failed ? 'error' : 'success');
      } catch (e) {
        this.showToast('Rename failed: ' + (e.message || e), 'error');
      } finally {
        this.reconcileNameFixing = false;
      }
    },
    // Releases the Arr parked in its queue instead of downloading.
    reconcileWaitingRows() {
      return (this.reconcileResults && this.reconcileResults.reconcileWaiting) || [];
    },
    // A season pack waiting in Sonarr's queue is one row per episode:
    // show it as one line, and tick or remove all its rows together.
    reconcileWaitingGroups() {
      const groups = [], byKey = {};
      for (const w of this.reconcileWaitingRows()) {
        const key = [w.title, w.added || '', (w.status || '').toLowerCase()].join('|');
        let g = byKey[key];
        if (!g) { g = byKey[key] = { key, title: w.title, status: w.status, added: w.added, indexer: w.indexer, loop: !!w.loop, alsoFinished: !!w.alsoFinished, loopClient: w.loopClient, loopCategory: w.loopCategory, loopByName: !!w.loopByName, ids: [], done: true, blocklisted: false, error: '' }; groups.push(g); }
        g.ids.push(w.queueId);
        // What a rule did with it, when this is the result of one.
        g.done = g.done && !!(w.removed || w.blocklisted);
        g.blocklisted = g.blocklisted || !!w.blocklisted;
        g.error = g.error || w.error || '';
      }
      return groups;
    },
    reconcileWaitingGroupRemoved(g) { return g.done || g.ids.every(id => (this.reconcileWaitingResult[id] || {}).removed); },
    reconcileWaitingGroupBlocklisted(g) { return g.blocklisted || g.ids.some(id => (this.reconcileWaitingResult[id] || {}).blocklisted); },
    reconcileWaitingLoopCount() { return this.reconcileWaitingGroups().filter(g => g.loop && !this.reconcileWaitingGroupRemoved(g)).length; },
    reconcileWaitingGroupError(g) {
      for (const id of g.ids) { const e = (this.reconcileWaitingResult[id] || {}).error; if (e) return e; }
      return g.error;
    },
    reconcileWaitingGroupSelected(g) { return g.ids.some(id => !!this.reconcileWaitingSelected[id]); },
    reconcileWaitingToggle(g) {
      const on = !this.reconcileWaitingGroupSelected(g);
      for (const id of g.ids) this.reconcileWaitingSelected[id] = on;
    },
    reconcileWaitingSelectedGroups() {
      return this.reconcileWaitingGroups().filter(g => this.reconcileWaitingGroupSelected(g) && !this.reconcileWaitingGroupRemoved(g)).length;
    },
    reconcileWaitingStatusLabel(status) {
      switch ((status || '').toLowerCase()) {
        case 'delay': return 'held by the delay profile';
        case 'fallback': return 'waiting for the preferred protocol';
        case 'downloadclientunavailable': return 'download client was unavailable';
        default: return status || 'waiting';
      }
    },
    // "44 days", "5 hours", "12 minutes" since the release was parked.
    reconcileWaitedFor(added) {
      const t = Date.parse(added || '');
      if (!t) return '';
      const mins = Math.max(0, Math.floor((Date.now() - t) / 60000));
      if (mins < 60) return mins + ' minute' + (mins === 1 ? '' : 's');
      const hours = Math.floor(mins / 60);
      if (hours < 48) return hours + ' hour' + (hours === 1 ? '' : 's');
      const days = Math.floor(hours / 24);
      return days + ' day' + (days === 1 ? '' : 's');
    },
    reconcileWaitingSelectedIds() {
      return this.reconcileWaitingRows()
        .filter(w => this.reconcileWaitingSelected[w.queueId] && !(this.reconcileWaitingResult[w.queueId] || {}).removed)
        .map(w => w.queueId);
    },
    // A waiting release qBittorrent already has: removing it is not enough,
    // since the next RSS check finds it again.
    async blocklistReconcileWaiting(g) {
      if (this.reconcileWaitingRemoving || !this.reconcileResults) return;
      const arrName = this.reconcileArrName();
      if (!await this.confirmDialog({
        title:       'Blocklist this release?',
        message:     g.title + '\n\n' + arrName + ' stops trying to grab it, and takes it out of its queue. The torrent in '
                     + (g.loopClient || 'qBittorrent') + ' is not touched. You can undo it in ' + arrName + ' under Activity, Blocklist.',
        confirmText: 'Blocklist',
        kind:        'warning',
      })) return;
      const instId = (this.reconcileResults.instance && this.reconcileResults.instance.id) || this.reconcileInstanceId;
      this.reconcileWaitingRemoving = true;
      try {
        const r = await this.apiFetch('/api/instances/' + encodeURIComponent(instId) + '/queue/blocklist', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ queueIds: g.ids }),
        });
        const d = await r.json().catch(() => ({}));
        if (!r.ok) throw new Error(d.error || 'HTTP ' + r.status);
        for (const res of (d.results || [])) {
          this.reconcileWaitingResult[res.queueId] = { removed: !!res.blocklisted, blocklisted: !!res.blocklisted, error: res.error || '' };
          if (res.blocklisted) this.reconcileWaitingSelected[res.queueId] = false;
        }
        const ok = this.reconcileWaitingGroupRemoved(g);
        this.showToast(ok ? 'Blocklisted. ' + arrName + ' will not grab it again.' : 'Not blocklisted: ' + this.reconcileWaitingGroupError(g), ok ? 'success' : 'error');
      } catch (e) {
        this.showToast('Blocklist failed: ' + (e.message || e), 'error');
      } finally {
        this.reconcileWaitingRemoving = false;
      }
    },
    async removeReconcileWaiting() {
      const ids = this.reconcileWaitingSelectedIds();
      if (ids.length === 0 || !this.reconcileResults) return;
      const arrName = (this.reconcileResults.instance && this.reconcileResults.instance.type) === 'sonarr' ? 'Sonarr' : 'Radarr';
      const n = this.reconcileWaitingSelectedGroups();
      if (!await this.confirmDialog({
        title:       'Remove ' + n + ' waiting release' + (n === 1 ? '' : 's') + '?',
        message:     'They are removed from ' + arrName + '\'s queue only. They were never sent to qBittorrent, so nothing is downloaded, deleted or blocklisted. ' + arrName + ' can still find them again in a later search.',
        confirmText: 'Remove',
        kind:        'warning',
      })) return;
      const instId = (this.reconcileResults.instance && this.reconcileResults.instance.id) || this.reconcileInstanceId;
      this.reconcileWaitingRemoving = true;
      try {
        const r = await this.apiFetch('/api/instances/' + encodeURIComponent(instId) + '/queue/remove-waiting', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ queueIds: ids }),
        });
        if (!r.ok) {
          const t = await r.text();
          let msg = t; try { msg = JSON.parse(t).error || t; } catch {}
          this.showToast('Remove failed: ' + (msg || ('HTTP ' + r.status)), 'error');
          return;
        }
        const d = await r.json();
        for (const res of (d.results || [])) {
          this.reconcileWaitingResult[res.queueId] = { removed: !!res.removed, error: res.error || '' };
          if (res.removed) this.reconcileWaitingSelected[res.queueId] = false;
        }
        // Count releases, not queue rows (a pack has a row per episode).
        const sent = new Set(ids);
        const touched = this.reconcileWaitingGroups().filter(g => g.ids.some(id => sent.has(id)));
        const ok = touched.filter(g => this.reconcileWaitingGroupRemoved(g)).length;
        const failed = touched.length - ok;
        this.showToast('Removed ' + ok + ' waiting release' + (ok === 1 ? '' : 's') + (failed ? ', ' + failed + ' not removed' : ''), failed ? 'error' : 'success');
      } catch (e) {
        this.showToast('Remove failed: ' + (e.message || e), 'error');
      } finally {
        this.reconcileWaitingRemoving = false;
      }
    },
    // ===== Loop Guard =====
    // A stuck row is looping when the same release was grabbed 2+ times
    // without importing (counted by the backend).
    reconcileIsLoop(it) { return (it.loopGrabs || 0) >= 2; },
    // Looping, or would start to after a move. Not when the name is the
    // reason: a new name lets it import.
    reconcileCanBlocklist(it) {
      return (this.reconcileIsLoop(it) || !!it.regrabLikely) && !it.nameMismatch && !it.blocklisted
        && !this.reconcileBlocklistDone(it) && it.status !== 'recategorised';
    },
    reconcileLoopText(it) {
      let since = '';
      if (it.loopSince) {
        const d = new Date(it.loopSince);
        const opts = { ...this.dateFormatOptions(), day: 'numeric', month: 'short' };
        if (d.getFullYear() !== new Date().getFullYear()) opts.year = 'numeric';
        since = ' since ' + d.toLocaleDateString(this.dateWordLocale(), opts);
      }
      return 'Grabbed ' + it.loopGrabs + ' times' + since + ', never imported';
    },
    reconcileBlocklistDone(it) { return !!it.blocklisted || !!(this.reconcileBlocklistResult[it.queueId] || {}).blocklisted; },
    // Puts a reconcile result on the Stuck downloads page (a run from
    // this page, a schedule or Quick fix-all).
    // targets: the clients of the rule that produced the result, so Move
    // and Blocklist on this page use them. A rule without clients leaves
    // the page with none (never another instance's).
    reconcileShowResult(data, instanceId, targets) {
      if (targets !== undefined) {
        // A result from History or a rule: a run still going on this
        // page must not replace it when it answers.
        this._reconcileSeq = (this._reconcileSeq || 0) + 1;
        this._rcRuleTargets = true;
        const t = (targets || []).filter(x => x && x.qbitInstanceId);
        this.reconcileQbitInstanceId = t.length ? t[0].qbitInstanceId : '';
        this.reconcilePostCategory = t.length ? (t[0].postCategory || '') : '';
        this.reconcileExtraTargets = t.slice(1).map(x => ({ qbitInstanceId: x.qbitInstanceId, postCategory: x.postCategory || '' }));
        this.reconcileLastInstanceId = instanceId;
      }
      this.reconcileResults = data;
      this.reconcileInstanceId = instanceId;
      this.reconcileWaitingSelected = {};
      this.reconcileWaitingResult = {};
      this.reconcileBlocklistResult = {};
      this.reconcileNameFixResult = {};
      if (data.reconcilePreCategory) this.reconcilePreCategory = data.reconcilePreCategory;
      if (!this.reconcilePostCategory.trim() && data.reconcilePostCategory) this.reconcilePostCategory = data.reconcilePostCategory;
      // Default-select redundant downloads for the result panel's per-row Apply.
      this.reconcileApplySelected = this.reconcileDefaultSelection(data.reconcile);
    },

    // Looping rows not blocklisted yet (a pack has one row per episode;
    // the backend blocklists the download once).
    // A loop caused by the name (Name does not match) is fixed by
    // renaming, not by blocklisting a release that may be a real upgrade.
    reconcileLoopRows() {
      return (this.reconcileResults && this.reconcileResults.reconcile || [])
        .filter(it => it.queueId && this.reconcileIsLoop(it) && !it.nameMismatch && !this.reconcileBlocklistDone(it) && it.status !== 'recategorised');
    },
    // Looping downloads that can be blocklisted, counted once per download.
    reconcileLoopCount() {
      return new Set(this.reconcileLoopRows().map(it => it.downloadId)).size;
    },
    // Every looping download, including the ones a new name fixes.
    reconcileLoopTotal() {
      const rows = (this.reconcileResults && this.reconcileResults.reconcile || [])
        .filter(it => it.queueId && this.reconcileIsLoop(it) && !this.reconcileBlocklistDone(it) && it.status !== 'recategorised');
      return new Set(rows.map(it => it.downloadId)).size + this.reconcileWaitingLoopCount();
    },
    openReconcileBlocklist(rows) {
      rows = (rows || []).filter(it => it.queueId && !this.reconcileBlocklistDone(it));
      if (rows.length === 0) return;
      const hasTargets = this.reconcileTargetsPayload().length > 0;
      this.reconcileBlocklist = {
        open: true,
        queueIds: rows.map(it => it.queueId),
        // One line per download, not per episode.
        rows: rows.filter((it, i) => rows.findIndex(x => x.downloadId === it.downloadId) === i),
        move: hasTargets ? 'cleanup' : 'none',
        otherCategory: '',
        busy: false,
      };
    },
    closeReconcileBlocklist() { if (!this.reconcileBlocklist.busy) this.reconcileBlocklist.open = false; },
    // The targets the Blocklist request sends: the Stuck downloads
    // targets, the same clients with another category, or none.
    reconcileBlocklistTargets() {
      const b = this.reconcileBlocklist;
      const targets = this.reconcileTargetsPayload();
      if (b.move === 'cleanup') return targets;
      if (b.move === 'other') {
        const cat = (b.otherCategory || '').trim();
        return cat ? targets.map(t => ({ qbitInstanceId: t.qbitInstanceId, postCategory: cat })) : [];
      }
      return [];
    },
    reconcileBlocklistError() {
      const b = this.reconcileBlocklist;
      if (b.move !== 'none' && this.reconcileTargetsPayload().length === 0) return 'Pick a download client on this page first, or choose Don\'t move';
      if (b.move === 'other' && !(b.otherCategory || '').trim()) return 'Enter the category to move to';
      return '';
    },
    async confirmReconcileBlocklist() {
      const b = this.reconcileBlocklist;
      if (b.busy || this.reconcileBlocklistError() || !this.reconcileResults) return;
      const instId = (this.reconcileResults.instance && this.reconcileResults.instance.id) || this.reconcileInstanceId;
      b.busy = true;
      try {
        const r = await this.apiFetch('/api/instances/' + encodeURIComponent(instId) + '/queue/blocklist', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ queueIds: b.queueIds, targets: this.reconcileBlocklistTargets() }),
        });
        if (!r.ok) {
          const t = await r.text();
          let msg = t; try { msg = JSON.parse(t).error || t; } catch {}
          this.showToast('Blocklist failed: ' + (msg || ('HTTP ' + r.status)), 'error');
          return;
        }
        const d = await r.json();
        const rowsById = {};
        for (const it of (this.reconcileResults.reconcile || [])) rowsById[it.queueId] = it;
        const doneDl = new Set(), failedDl = new Set();
        for (const res of (d.results || [])) {
          this.reconcileBlocklistResult[res.queueId] = {
            blocklisted: !!res.blocklisted, moved: !!res.moved, movedTo: res.movedTo || '',
            sameDownload: !!res.sameDownload, error: res.error || '',
          };
          const it = rowsById[res.queueId];
          if (!it) continue;
          if (res.blocklisted) { doneDl.add(it.downloadId); this.reconcileApplySelected[it.downloadId] = false; }
          else failedDl.add(it.downloadId);
        }
        // A pack is blocklisted once: mark its other episode rows too.
        for (const it of (this.reconcileResults.reconcile || [])) {
          if (doneDl.has(it.downloadId) && !this.reconcileBlocklistDone(it)) {
            this.reconcileBlocklistResult[it.queueId] = { blocklisted: true, sameDownload: true };
          }
        }
        const ok = doneDl.size, failed = [...failedDl].filter(x => !doneDl.has(x)).length;
        this.showToast('Blocklisted ' + ok + ' download' + (ok === 1 ? '' : 's') + (failed ? ', ' + failed + ' not blocklisted' : ''), failed ? 'error' : 'success');
        b.open = false;
      } catch (e) {
        this.showToast('Blocklist failed: ' + (e.message || e), 'error');
      } finally {
        b.busy = false;
      }
    },

    reconcileSelectedCount() {
      return Object.keys(this.reconcileApplySelected).filter(k => !!this.reconcileApplySelected[k]).length;
    },

    async applyReconcile() {
      if (!this.reconcileResults) return;
      const terr = this.reconcileTargetsError();
      if (terr) { this.showToast(terr + '. Set it on this page above the list.', 'error'); return; }
      const ids = Object.keys(this.reconcileApplySelected).filter(k => !!this.reconcileApplySelected[k]);
      if (ids.length === 0) { this.showToast('Tick at least one download to move', 'error'); return; }
      this.reconcileApplying = true;
      this.reconcileError = '';
      const seq = ++this._reconcileSeq;
      try {
        const resp = await this.runFetch('/api/scan/run', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({
            instanceId: this.reconcileInstanceId || this.scanInstanceId,
            action: 'reconcile',
            mode: 'apply',
            reconcileQbitInstanceId: this.reconcileQbitInstanceId,
            reconcilePostCategory: this.reconcilePostCategory.trim(),
            reconcileTargets: this.reconcileTargetsPayload(),
            reconcileApplyItems: ids,
          }),
        });
        if (!resp.ok) {
          const body = await resp.text();
          let msg = body; try { msg = JSON.parse(body).error || body; } catch {}
          this.reconcileError = msg || ('HTTP ' + resp.status);
          this.showToast('Moving the downloads failed: ' + this.reconcileError, 'error');
          return;
        }
        const data = await resp.json();
        const n = (data.totals && data.totals.reconcileRecategorised) || 0;
        // The move happened either way; only show its result if no newer
        // run has replaced the panel meanwhile.
        if (seq !== this._reconcileSeq) {
          this.showToast('Moved ' + n + ' download' + (n === 1 ? '' : 's') + ' to the new category', 'success');
          return;
        }
        this.reconcileResults = data;
        // Keep only "blocklisted" marks; old errors would show on the new rows.
        for (const k of Object.keys(this.reconcileBlocklistResult)) {
          if (!this.reconcileBlocklistResult[k].blocklisted) delete this.reconcileBlocklistResult[k];
        }
        this.showToast('Moved ' + n + ' download' + (n === 1 ? '' : 's') + ' to the new category', 'success');
        this.reconcileApplySelected = this.reconcileDefaultSelection(this.reconcileResults.reconcile);
      } catch (e) {
        this.reconcileError = e.message || 'Reconcile apply failed';
        this.showToast(this.reconcileError, 'error');
      } finally {
        this.reconcileApplying = false;
      }
    },

    async runRecoverApply() {
      if (!this.recoverResults) return;
      // Function-boundary re-entry guard — same rationale as
      // confirmScanApply.
      if (this.recoverApplying) return;
      // Defense in depth — the partial's Apply button is :disabled when
      // viewing a snapshot, but a programmatic call (keyboard shortcut,
      // future code path, replayed event) could otherwise bypass that
      // and write apply mutations against the snapshot's selection set.
      // Refuse at the function boundary too.
      if (this.isHistoricalForAction('recover')) {
        this.showToast('This is a saved result. Run Recover again before you fix.', 'error');
        return;
      }
      // Drop any selected id whose row is now excluded — excluding after
      // ticking must never apply that row (belt-and-braces; the backend
      // also re-checks exclusions on the apply scan).
      const excludedIds = new Set(
        (this.recoverResults.recover || [])
          .filter(it => this.isRecoverItemExcluded(it))
          .map(it => it.id)
      );
      const ids = Object.keys(this.recoverApplySelected)
        .filter(k => !!this.recoverApplySelected[k])
        .map(k => parseInt(k, 10))
        .filter(id => !excludedIds.has(id));
      if (ids.length === 0) return;
      // Apply against the SAME instance the preview ran on, not the
      // Library-scan-global selector. The result panel can be opened by
      // the standalone Run Recover button, the wizard chain, or a
      // History replay — only the wizard path is guaranteed to have a
      // matching scanInstanceId. Reading the id off the response object
      // makes apply correct regardless of trigger.
      const applyInstanceId = (this.recoverResults.instance && this.recoverResults.instance.id) || this.scanInstanceId;
      this.recoverApplying = true;
      this.recoverError = '';
      try {
        const resp = await this.runFetch('/api/scan/run', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({
            instanceId: applyInstanceId,
            action: 'recover',
            mode: 'apply',
            recoverRename: this.recoverRename,
            recoverApplyItems: ids,
          }),
        });
        if (!resp.ok) {
          const body = await resp.text();
          let msg = body;
          try { msg = JSON.parse(body).error || body; } catch {}
          this.recoverError = msg || ('HTTP ' + resp.status);
          // Toast too — the inline error banner is hidden behind the
          // modal overlay; without a toast the user sees nothing happen.
          this.showToast('Fix failed: ' + this.recoverError, 'error');
          return;
        }
        // Replace the result wholesale — apply-mode response includes the
        // full updated state (fixed rows, fix-failed errors, rename status).
        this.recoverResults = await resp.json();
        // Selection retention rules:
        //  - fixed rows: drop from selection (already done, retry pointless)
        //  - fix-failed rows: KEEP in selection so the user can re-Apply
        //    after fixing the underlying issue (PUT error / fetch error)
        //    without manually re-checking each row
        //  - would-fix rows that the user excluded earlier: keep their
        //    selection state intact
        const remaining = {};
        for (const it of (this.recoverResults.recover || [])) {
          if (this.recoverApplySelected[it.id] && (it.status === 'would-fix' || it.status === 'fix-failed')) {
            remaining[it.id] = true;
          }
        }
        this.recoverApplySelected = remaining;
        const t = this.recoverResults.totals;
        const fixed = t.recoverFixed || 0;
        const failed = t.recoverFixFailed || 0;
        if (failed > 0) {
          this.showToast('Recovered ' + fixed + ', ' + failed + ' failed', 'error');
        } else {
          this.showToast('Recovered ' + fixed + ' release group' + (fixed === 1 ? '' : 's'), 'success');
        }
        // Re-default the filter chip post-apply to whichever bucket needs
        // attention most. fix-failed wins (user needs to retry / investigate),
        // then would-fix (still pending), then fixed (confirm result), then all.
        if (failed > 0) this.recoverFilter = 'fix-failed';
        else if (t.recoverWouldFix > 0) this.recoverFilter = 'would-fix';
        else if (fixed > 0) this.recoverFilter = 'fixed';
        else this.recoverFilter = 'all';
      } catch (e) {
        this.recoverError = e.message || 'Recover apply failed';
        this.showToast('Fix failed: ' + this.recoverError, 'error');
      } finally {
        this.recoverApplying = false;
      }
    },

    toggleRecoverExpanded(id) {
      const next = { ...this.recoverExpanded };
      if (next[id]) delete next[id];
      else next[id] = true;
      this.recoverExpanded = next;
    },
    toggleRecoverSeriesExpanded(seriesId) {
      const next = { ...this.recoverSeriesExpanded };
      if (next[seriesId]) delete next[seriesId];
      else next[seriesId] = true;
      this.recoverSeriesExpanded = next;
    },
    toggleRecoverSeasonExpanded(seriesId, seasonNumber) {
      const key = seriesId + '-' + seasonNumber;
      const next = { ...this.recoverSeasonExpanded };
      if (next[key]) delete next[key];
      else next[key] = true;
      this.recoverSeasonExpanded = next;
    },
    recoverSeasonExpandedKey(seriesId, seasonNumber) {
      return !!this.recoverSeasonExpanded[seriesId + '-' + seasonNumber];
    },

    // recoverSonarrGroupedItems builds Series → Season → Episodes from the
    // flat filteredRecoverItems list. Used by the Sonarr-only result tree
    // (Radarr keeps the flat layout — there's no series/season hierarchy
    // to fold movies into). Status-counts roll up at each level so series
    // and season cards can render at-a-glance pills like "Would fix: 12 ·
    // Flagged: 3" without re-scanning the children.
    //
    // Filtering through filteredRecoverItems means a chip-narrowed view
    // (e.g. recoverFilter='fix-failed') hides series/seasons with no
    // matching episodes — totals on cards then reflect what's actually
    // shown, not the full population.
    recoverSonarrGroupedItems() {
      const list = this.filteredRecoverItems();
      const seriesMap = new Map();
      for (const it of list) {
        if (!it.seriesId) continue;
        let series = seriesMap.get(it.seriesId);
        if (!series) {
          series = {
            seriesId:    it.seriesId,
            seriesTitle: it.seriesTitle || (it.title || '').split(' — ')[0],
            year:        it.year,
            tvdbId:      it.tvdbId,
            seasons:     new Map(),
            statusCounts: {},
            total: 0,
          };
          seriesMap.set(it.seriesId, series);
        }
        // Distinguish "Specials" (Sonarr's real season 0) from "Unknown
        // season" (shape issue: seasonNumber missing/null/undefined). Both
        // are bucket-of-last-resort but mean different things — collapsing
        // them under one label loses signal. seasonKey uses string sentinel
        // 'unknown' so it can't collide with any real numeric season; the
        // sort below treats it as last.
        const hasSeason = typeof it.seasonNumber === 'number';
        const seasonKey = hasSeason ? it.seasonNumber : 'unknown';
        let season = series.seasons.get(seasonKey);
        if (!season) {
          season = {
            seasonNumber: hasSeason ? it.seasonNumber : null,
            episodes: [],
            statusCounts: {},
          };
          series.seasons.set(seasonKey, season);
        }
        season.episodes.push(it);
        season.statusCounts[it.status] = (season.statusCounts[it.status] || 0) + 1;
        series.statusCounts[it.status] = (series.statusCounts[it.status] || 0) + 1;
        series.total += 1;
      }
      return Array.from(seriesMap.values())
        .map(s => ({
          ...s,
          seasons: Array.from(s.seasons.values())
            .sort((a, b) => {
              // "Unknown" (null seasonNumber) always sorts last; otherwise
              // ascending numeric. Sonarr's Specials (season 0) ends up
              // first naturally.
              if (a.seasonNumber === null && b.seasonNumber === null) return 0;
              if (a.seasonNumber === null) return 1;
              if (b.seasonNumber === null) return -1;
              return a.seasonNumber - b.seasonNumber;
            })
            .map(sn => ({
              ...sn,
              episodes: sn.episodes.slice().sort((a, b) => {
                const la = this.episodeLabelFromItem(a);
                const lb = this.episodeLabelFromItem(b);
                return la.localeCompare(lb);
              }),
            })),
        }))
        .sort((a, b) => (a.seriesTitle || '').toLowerCase().localeCompare((b.seriesTitle || '').toLowerCase()));
    },
    // episodeLabelFromItem extracts the "S01E05" part out of the row's
    // composite title ("Series — S01E05") so the per-episode row inside a
    // season card doesn't repeat the series name. Falls back to a regex
    // pull from relativePath, then to season-only "S01" if everything
    // else fails.
    episodeLabelFromItem(it) {
      if (!it) return '';
      if (it.seriesTitle && it.title) {
        const sep = it.seriesTitle + ' — ';
        if (it.title.startsWith(sep)) return it.title.substring(sep.length);
      }
      const m = (it.relativePath || it.title || '').match(/S\d+E\d+(?:[E-]\d+)*/i);
      if (m) return m[0].toUpperCase();
      if (typeof it.seasonNumber === 'number') return 'S' + String(it.seasonNumber).padStart(2, '0');
      return it.title || '';
    },

    toggleRecoverApply(id) {
      const next = { ...this.recoverApplySelected };
      if (next[id]) delete next[id];
      else next[id] = true;
      this.recoverApplySelected = next;
    },

    // Applyable rows = would-fix (pending) + fix-failed (eligible for retry).
    // Used by the apply-controls strip wording, Select-all behavior, and
    // the disabled-state gates on those buttons.
    recoverApplyableCount() {
      if (!this.recoverResults) return 0;
      return (this.recoverResults.recover || [])
        .filter(it => !this.isRecoverItemExcluded(it))
        .filter(it => it.status === 'would-fix' || it.status === 'fix-failed')
        .length;
    },

    recoverApplySelectedCount() {
      return Object.keys(this.recoverApplySelected).filter(k => !!this.recoverApplySelected[k]).length;
    },

    // Show "(incl. N retry)" hint when some of the selected rows are
    // fix-failed retries — disambiguates the count when the user is
    // selectively re-applying after a partial-failure run.
    recoverFixFailedSelectedCount() {
      if (!this.recoverResults) return 0;
      const idSet = new Set(
        (this.recoverResults.recover || [])
          .filter(it => it.status === 'fix-failed')
          .map(it => it.id)
      );
      return Object.keys(this.recoverApplySelected)
        .filter(k => !!this.recoverApplySelected[k] && idSet.has(parseInt(k, 10)))
        .length;
    },

    recoverSelectAllApply() {
      const next = {};
      for (const it of (this.recoverResults?.recover || [])) {
        if (this.isRecoverItemExcluded(it)) continue;
        if (it.status === 'would-fix' || it.status === 'fix-failed') next[it.id] = true;
      }
      this.recoverApplySelected = next;
    },

    recoverDeselectAllApply() {
      this.recoverApplySelected = {};
    },

    // filteredRecoverItems narrows the per-row list by the chip filter.
    // Each status maps to its own chip (a review split
    // the previous "would-fix / fixed" merged chip — they have different
    // colors and meanings, so merging broke the chip↔badge color story).
    filteredRecoverItems() {
      if (!this.recoverResults) return [];
      // Excluded chip is its own render branch (handled in the partial
      // via recoverExcludedDisplay()) — return [] here so the regular
      // chip render path doesn't double-show anything.
      if (this.recoverFilter === 'excluded') return [];
      // Drop currently-excluded rows from the active view — they move to
      // the "Show excluded" panel the moment Exclude is clicked, so the
      // user gets immediate feedback (the row disappears here).
      const list = (this.recoverResults.recover || []).filter(it => !this.isRecoverItemExcluded(it));
      if (this.recoverFilter === 'all') return list;
      return list.filter(it => it.status === this.recoverFilter);
    },

    // recoverExcludedDisplay returns the excluded items in render-
    // ready shape — same fields the regular result rows expect so
    // the partial can reuse the existing card markup. Each entry
    // carries a kind ('movie' | 'series' | 'season') + identity +
    // title (best-effort from the API enrichment, with "Movie #ID"
    // / "Series #ID" fallback when Arr was unreachable when GET
    // fired).
    //
    // Sorted by title (case-insensitive) so the list is stable
    // across opens. Empty array when nothing is excluded — partial
    // shows the standard empty-filter message in that case.
    recoverExcludedDisplay() {
      const e = this.recoverExclusions || {};
      const out = [];
      for (const m of (e.movies || [])) {
        out.push({
          kind: 'movie',
          id: m.id,
          title: m.title || ('Movie #' + m.id),
          year: m.year || 0,
        });
      }
      for (const s of (e.series || [])) {
        out.push({
          kind: 'series',
          id: s.id,
          seriesId: s.id,
          title: s.title || ('Series #' + s.id),
          year: s.year || 0,
          tvdbId: s.tvdbId || 0,
        });
      }
      for (const s of (e.seasons || [])) {
        const lbl = s.seasonNumber === 0 ? 'Specials' : ('Season ' + s.seasonNumber);
        const baseTitle = s.seriesTitle || ('Series #' + s.seriesId);
        out.push({
          kind: 'season',
          id: 'season-' + s.seriesId + ':' + s.seasonNumber,
          seriesId: s.seriesId,
          seasonNumber: s.seasonNumber,
          seriesTitle: baseTitle,
          title: baseTitle + ' — ' + lbl,
          year: s.year || 0,
        });
      }
      out.sort((a, b) => a.title.localeCompare(b.title));
      return out;
    },

    // recoverStatusLabel + recoverStatusStyle render the per-row badge.
    // Kept as JS helpers (not a CSS class) so the badge color tracks the
    // status string verbatim — easier to add new buckets later.
    recoverStatusLabel(status) {
      switch (status) {
        case 'would-fix':     return 'can fix';
        case 'fixed':         return 'fixed';
        case 'fix-failed':    return 'fix failed';
        case 'flagged':       return 'check by hand';
        case 'no-history':    return 'no history';
        case 'no-rls-group':  return 'grab has no group';
        case 'failed-verify': return 'grab not matched';
        default:              return status || '?';
      }
    },
    // recoverStatusExplain says in plain words what a Recover status
    // means; used as the tooltip on the chips and the row status.
    recoverStatusExplain(status) {
      switch (status) {
        case 'would-fix':     return 'The grab was found and it names the release group. Fix writes it.';
        case 'fixed':         return 'The release group was written.';
        case 'fix-failed':    return 'Something went wrong while checking or writing this item. Open the row to see the error.';
        case 'flagged':       return 'The file name has a group, but the release group field is empty. Check it by hand.';
        case 'no-history':    return 'There is no grab or import in the history for it.';
        case 'no-rls-group':  return 'The grab was found, but it has no release group either.';
        case 'failed-verify': return 'No grab in the history matches the latest import.';
        default:              return '';
      }
    },
    // recoverStatusTextClass colours a status as text in the result list.
    recoverStatusTextClass(status) {
      switch (status) {
        case 'fixed':      return 'v-add';
        case 'fix-failed': return 'v-rem';
        case 'would-fix':  return 'rs-ok';
        case 'flagged':    return 'wz-warn-inline';
        default:           return 'rs-muted';
      }
    },
    // Per-row status badges. Reuse the existing .btn .btn-sm class so they
    // pick up the EXACT same visual tokens as the filter chips above (same
    // border, same padding, same font, same hover-resistant base look).
    // The wrapper template applies a font-size + padding override to scale
    // them down for in-row use, plus pointer-events:none + cursor:default
    // so they don't read as interactive.
    //
    // Per-status mapping so each row badge color matches its filter chip's
    // left-border accent, so a quick glance from "all No-RlsGroup chip"
    // to a row badge tells the same color story:
    //   fixed         → btn-primary (filled green)   bash "fixed"
    //   would-fix     → btn-blue    (filled blue)    pending fix
    //   fix-failed    → btn-danger  (filled red)     apply error
    //   flagged       → btn-warn    (filled amber)   manual review
    //   no-rls-group  → btn-purple  (filled purple)   limitation
    //   failed-verify → btn-teal    (filled teal)    limitation
    //   no-history    → '' (neutral grey, no accent)   pure no-data
    //   fallback      → '' neutral
    recoverStatusBtnClass(status) {
      switch (status) {
        case 'fixed':         return 'btn-primary';
        case 'would-fix':     return 'btn-blue';
        case 'fix-failed':    return 'btn-danger';
        case 'flagged':       return 'btn-warn';
        case 'no-rls-group':  return 'btn-purple';
        case 'failed-verify': return 'btn-teal';
        default:              return ''; // no-history + fallback: neutral grey
      }
    },

    // recoverFilenameRejectLabel maps the engine's rejection-reason enum
    // to a plain-language explanation surfaced in the drill-down. Helps
    // users understand "why didn't the engine just read the group from
    // the filename?" without learning the engine's internal vocabulary.
    recoverFilenameRejectLabel(reason) {
      switch (reason) {
        case 'no-hyphen':
          return 'no hyphen in filename, so no group separator to split on';
        case 'empty':
          return 'filename ends with a hyphen but nothing after it';
        case 'multi-token':
          return 'text after the last hyphen has dots or spaces (looks like a codec/audio fragment, not a clean group name)';
        case 'codec':
          return 'filename ends with a codec (h265/x264/etc.), not a group name';
        case 'split-fragment':
          return 'filename ends with "DL" or "HD" (leftover from WEB-DL / DTS-HD splits)';
        case 'resolution':
          return 'filename ends with a resolution (1080p/2160p), not a group name';
        default:
          return reason;
      }
    },
  };
}
