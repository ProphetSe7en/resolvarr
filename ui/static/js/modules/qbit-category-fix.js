// resolvarr UI — qBit Category Fix helpers module
//
// Composed into the Alpine root via { ...appQbitCategoryFix() } in app(); methods use
// this = the Alpine component (bound on spread), so peer calls work as before.
function appQbitCategoryFix() {
  return {
    // ---- qBit Category Fix helpers ----
    //
    // Loads the Arr's download-client list on demand so the user picks
    // a download client by name (not ID) and the pre/post category
    // names auto-populate from Sonarr/Radarr's own config. Cached
    // backend-side for 5min; forceRefresh=true invalidates that cache
    // so a user who just edited a category in Sonarr/Radarr UI can
    // see the change immediately.

    arrDownloadClients: [],
    arrDownloadClientsLoading: false,
    arrDownloadClientsError: '',

    async loadArrDownloadClients(arrInstanceId, forceRefresh) {
      if (!arrInstanceId) return;
      this.arrDownloadClientsLoading = true;
      this.arrDownloadClientsError = '';
      try {
        const qs = forceRefresh ? '?refresh=1' : '';
        const r = await this.apiFetch('/api/instances/' + arrInstanceId + '/download-clients' + qs);
        if (!r.ok) throw new Error('HTTP ' + r.status);
        const data = await r.json();
        // Filter to qBit implementations only — other download-client
        // types (sabnzbd, nzbget, deluge) don't use the qBit category
        // pre/post model.
        this.arrDownloadClients = (Array.isArray(data) ? data : [])
          .filter(c => c.implementation && c.implementation.toLowerCase().includes('qbittorrent'));
        // Auto-select when there's exactly one + nothing picked yet,
        // so the typical single-qBit user lands with a working form
        // immediately on entering the step.
        const cf = this.editingRule && this.editingRule.qbitCategoryFix;
        if (cf && this.arrDownloadClients.length === 1 && !cf.arrDownloadClientId) {
          cf.arrDownloadClientId = this.arrDownloadClients[0].id;
          this.autoFillQbitCategories();
        }
      } catch (e) {
        this.arrDownloadClientsError = 'Failed to load download clients: ' + (e.message || e);
        this.arrDownloadClients = [];
      } finally {
        this.arrDownloadClientsLoading = false;
      }
    },

    // Pulls the pre/post category names out of the picked download
    // client and copies them onto the rule's snapshot fields. Called
    // on @change of the select + on auto-select.
    autoFillQbitCategories() {
      const cf = this.editingRule && this.editingRule.qbitCategoryFix;
      if (!cf || !cf.arrDownloadClientId) return;
      const dc = this.arrDownloadClients.find(c => c.id === cf.arrDownloadClientId);
      if (!dc) return;
      cf.preImportCategorySnapshot = dc.qbitPreCat || '';
      cf.postImportCategorySnapshot = dc.qbitPostCat || '';
    },

    // Inline-warning string for the qBit Category Fix step. Empty
    // string means the form is fillable / advancable; non-empty
    // returns a short message the template renders + the Next button
    // uses to gate advance.
    qbitCategoryFixWarning() {
      const cf = this.editingRule && this.editingRule.qbitCategoryFix;
      if (!cf) return '';
      if (!cf.qbitInstanceId) return 'Pick a qBit instance.';
      if (!cf.arrDownloadClientId) return 'Pick a download client from Sonarr/Radarr.';
      if (!cf.preImportCategorySnapshot || !cf.postImportCategorySnapshot) {
        return 'The selected download client doesn\'t have both Pre-import and Post-import categories configured. Set them in Sonarr/Radarr → Settings → Download Clients first.';
      }
      if (cf.preImportCategorySnapshot === cf.postImportCategorySnapshot) {
        return 'Pre-import and post-import categories must differ.';
      }
      return '';
    },

    // ---- Stuck downloads wizard step ----
    // Webhook rules keep the config on editingRule.stuckReconcile,
    // schedule and Quick fix-all rules on editingRule.reconcile (the
    // schedule snapshot). The step and its target rows serve both.
    stuckReconcileCfg() {
      const r = this.editingRule;
      if (!r) return null;
      return this.ruleEditorIsWebhook() ? (r.stuckReconcile || null) : (r.reconcile || null);
    },

    // Schedule / Quick fix-all only: the step adds two choices on top of
    // the client rows, kept on editingRule.reconcileUi (never sent).
    //   move:   move stuck downloads that are safe to move (needs clients)
    //   parked: remove releases parked in the queue after `hours`
    reconcileUi() {
      const r = this.editingRule;
      return (r && r.reconcileUi) || null;
    },

    ruleAffectsReconcile() {
      const r = this.editingRule;
      if (!r) return false;
      if (r.mode === 'reconcile') return true;
      return r.mode === 'combined' && ((r.options && r.options.combinedModes) || []).includes('reconcile');
    },

    // Step gate for both rule kinds.
    ruleShowsStuckStep() {
      return this.ruleEditorIsWebhook() ? this.ruleAffectsStuckReconcile() : this.ruleAffectsReconcile();
    },

    // Sets up editingRule.reconcile + reconcileUi for a schedule rule.
    // An older snapshot with the single-client pair becomes a target row.
    reconcileEnsureScheduleCfg() {
      const r = this.editingRule;
      if (!r || this.ruleEditorIsWebhook()) return;
      const isNew = !r.reconcile;
      if (isNew) r.reconcile = { targets: [], removeWaitingAfterHours: 0 };
      const rc = r.reconcile;
      if (!Array.isArray(rc.targets)) rc.targets = [];
      if (rc.qbitInstanceId && !rc.targets.some(t => t.qbitInstanceId === rc.qbitInstanceId)) {
        rc.targets.push({ qbitInstanceId: rc.qbitInstanceId, postCategory: rc.postCategory || '' });
      }
      delete rc.qbitInstanceId;
      delete rc.postCategory;
      if (!r.reconcileUi) {
        const hours = Number(rc.removeWaitingAfterHours) || 0;
        r.reconcileUi = {
          move: (isNew && (this.qbitInstances || []).length > 0) || rc.targets.some(t => (t.qbitInstanceId || '').trim()),
          parked: hours > 0,
          hours: hours > 0 ? hours : 48,
        };
      }
    },

    // Longest delay profile of the rule's Arr, for the parked-release
    // limit. { minutes, label } once loaded, { error } if it failed.
    async reconcileLoadDelay() {
      const r = this.editingRule;
      this.reconcileDelayInfo = null;
      if (!r || !r.instanceId) return;
      const instanceId = r.instanceId;
      try {
        const res = await this.apiFetch('/api/instances/' + encodeURIComponent(instanceId) + '/delay-profiles');
        const d = await res.json().catch(() => ({}));
        if (this.editingRule !== r || r.instanceId !== instanceId) return;
        this.reconcileDelayInfo = res.ok ? { minutes: d.longestMinutes || 0, label: d.label || '' } : { error: d.error || ('HTTP ' + res.status) };
      } catch (e) {
        if (this.editingRule === r && r.instanceId === instanceId) this.reconcileDelayInfo = { error: String((e && e.message) || e) };
      }
    },

    // Smallest limit the run accepts: longest delay plus one hour.
    reconcileMinHours() {
      const d = this.reconcileDelayInfo;
      if (!d || d.error) return 1;
      return Math.max(1, Math.ceil((d.minutes + 60) / 60));
    },

    // The schedule snapshot to save. Without reconcileUi (step never
    // opened) the stored snapshot goes back unchanged.
    reconcileScheduleBody(rule) {
      const r = rule || this.editingRule;
      if (!r || !r.reconcile) return null;
      const ui = r.reconcileUi;
      if (!ui) return JSON.parse(JSON.stringify(r.reconcile));
      const out = { targets: [], removeWaitingAfterHours: 0, blocklistRegrabs: !!r.reconcile.blocklistRegrabs && !(this.ruleEditor && this.ruleEditor.isQuickFix) };
      if (ui.move) {
        out.targets = (r.reconcile.targets || [])
          .filter(t => (t.qbitInstanceId || '').trim())
          .map(t => ({ qbitInstanceId: t.qbitInstanceId.trim(), postCategory: (t.postCategory || '').trim() }));
      }
      if (ui.parked && !(this.ruleEditor && this.ruleEditor.isQuickFix)) out.removeWaitingAfterHours = Number(ui.hours) || 0;
      return out;
    },

    // Complete client rows of a stored snapshot, the older single-client
    // pair included.
    reconcileRuleTargets(rc) {
      if (!rc) return [];
      const out = (rc.targets || []).filter(t => t.qbitInstanceId && t.postCategory)
        .map(t => ({ qbitInstanceId: t.qbitInstanceId, postCategory: t.postCategory }));
      if (rc.qbitInstanceId && rc.postCategory && !out.some(t => t.qbitInstanceId === rc.qbitInstanceId)) {
        out.unshift({ qbitInstanceId: rc.qbitInstanceId, postCategory: rc.postCategory });
      }
      return out;
    },

    // Review line for schedule / Quick fix-all rules.
    reviewReconcileSummary() {
      const body = this.reconcileScheduleBody();
      if (!body) return 'Not set up yet: open the Stuck downloads step.';
      const parts = [];
      const targets = body.targets || [];
      const opts = (this.editingRule && this.editingRule.options) || {};
      const preview = opts.runMode === 'preview';
      if (targets.length > 0) {
        parts.push((preview ? 'Preview: would move' : 'Moves') + ' stuck downloads that are safe to move: ' +
          targets.map(t => (this.qbitInstanceName(t.qbitInstanceId) || 'client') + ' to category ' + t.postCategory).join(', '));
      } else {
        parts.push('Reports stuck downloads, moves nothing');
      }
      const h = body.removeWaitingAfterHours || 0;
      if (h > 0) parts.push((preview ? 'Preview: would remove' : 'Removes') + ' releases parked in the queue for more than ' + h + ' hour' + (h === 1 ? '' : 's'));
      if (body.blocklistRegrabs) parts.push((preview ? 'Preview: would blocklist' : 'Blocklists') + ' releases that would be grabbed again');
      return parts.join('. ') + '.';
    },

    stuckReconcileTargets() {
      const sr = this.stuckReconcileCfg();
      if (!sr) return [];
      if (!Array.isArray(sr.targets)) sr.targets = [];
      return sr.targets;
    },

    stuckReconcileAddTarget() {
      const sr = this.stuckReconcileCfg();
      if (!sr) return;
      if (!Array.isArray(sr.targets)) sr.targets = [];
      if (sr.targets.length >= 12) return; // mirrors backend maxStuckReconcileTargets
      // One row per client: nothing to add once every client is used.
      const next = this.stuckReconcileNextUnusedQbit();
      if (!next) return;
      sr.targets.push({ qbitInstanceId: next, postCategory: this.stuckReconcileArrCategoryFor(next) });
    },

    // The Arr's post-import category for the given qBit instance, or ''.
    // Arr download clients and resolvarr qBit instances often reach qBit
    // by different addresses (proxy, VPN container), so they're matched
    // by name; with a single enabled qBit client in the Arr, that one is
    // used. No match = '' (the user types it).
    stuckReconcileArrCategoryFor(qbitInstanceId) {
      const clients = (this.stuckReconcileArrClients || []).filter(c => c.enable);
      if (!qbitInstanceId || clients.length === 0) return '';
      const q = (this.qbitInstances || []).find(x => x.id === qbitInstanceId);
      const name = ((q && q.name) || '').trim().toLowerCase();
      const byName = name && clients.find(c => (c.name || '').trim().toLowerCase() === name);
      if (byName) return (byName.qbitPostCat || '').trim();
      if (clients.length === 1) return (clients[0].qbitPostCat || '').trim();
      return '';
    },

    // Picking another client in a row: fill in that client's category.
    stuckReconcileSetTargetQbit(t, qbitInstanceId) {
      t.qbitInstanceId = qbitInstanceId;
      t.postCategory = this.stuckReconcileArrCategoryFor(qbitInstanceId);
    },

    stuckReconcileRemoveTarget(idx) {
      const sr = this.stuckReconcileCfg();
      if (!sr || !Array.isArray(sr.targets)) return;
      sr.targets.splice(idx, 1);
      // Keep one blank row so the form never looks optional.
      if (sr.targets.length === 0) {
        sr.targets.push({ qbitInstanceId: '', postCategory: '' });
      }
    },

    // First qBit instance no row uses yet.
    stuckReconcileNextUnusedQbit() {
      const used = new Set(this.stuckReconcileTargets().map(t => t.qbitInstanceId).filter(Boolean));
      const free = (this.qbitInstances || []).find(q => !used.has(q.id));
      return free ? free.id : '';
    },

    // Pre-selects the first row's client (the Arr's default or the only
    // one) and loads the category hint.
    async stuckReconcileSeedStep() {
      const r = this.editingRule;
      if (r && !this.ruleEditorIsWebhook()) {
        this.reconcileEnsureScheduleCfg();
        if (!this.ruleEditor.isQuickFix) this.reconcileLoadDelay();
      }
      const sr = this.stuckReconcileCfg();
      if (!sr) return;
      if (!Array.isArray(sr.targets) || sr.targets.length === 0) {
        sr.targets = [{ qbitInstanceId: '', postCategory: '' }];
      }
      const first = sr.targets[0];
      if (!first.qbitInstanceId) {
        first.qbitInstanceId = this.defaultQbitForArr(r.instanceId)
          || ((this.qbitInstances || []).length === 1 ? this.qbitInstances[0].id : '');
      }
      // Fill empty category fields with the Arr's own post-import
      // category for each row's client (see stuckReconcileArrCategoryFor).
      // A category the user already set is never overwritten.
      this.stuckReconcileArrClients = [];
      if (!r.instanceId) return;
      try {
        const res = await this.apiFetch('/api/instances/' + encodeURIComponent(r.instanceId) + '/download-clients');
        if (!res.ok) return;
        const d = await res.json();
        if (this.editingRule !== r) return; // left the editor meanwhile
        this.stuckReconcileArrClients = (Array.isArray(d) ? d : [])
          .filter(c => (c.implementation || '').toLowerCase().includes('qbittorrent'));
        for (const t of sr.targets) {
          if (t.qbitInstanceId && !(t.postCategory || '').trim()) {
            t.postCategory = this.stuckReconcileArrCategoryFor(t.qbitInstanceId);
          }
        }
      } catch (e) { /* best effort: the user can still type the category */ }
    },

    // Inline warning for the step; non-empty also blocks Next.
    stuckReconcileWarning() {
      const sr = this.stuckReconcileCfg();
      if (!this.ruleEditorIsWebhook()) {
        if (!sr) return 'Open the Stuck downloads step to set it up.';
        const ui = this.reconcileUi();
        // Step never opened: the stored settings go back unchanged and
        // the server checks them.
        if (!ui) return '';
        {
          const parked = ui.parked && !this.ruleEditor.isQuickFix;
          if (parked) {
            const h = Number(ui.hours);
            if (!Number.isInteger(h) || h < 1 || h > 2160) return 'Enter a whole number of hours between 1 and 2160 (90 days).';
            if (h < this.reconcileMinHours()) {
              return 'Use at least ' + this.reconcileMinHours() + ' hours: your longest delay profile is ' + this.reconcileDelayInfo.label + ', and a release still inside its delay must never be removed.';
            }
          }
          // Not moving: the clients are not needed. With nothing to move
          // and nothing to remove, an apply run would do nothing.
          if (!ui.move) {
            const runMode = ((this.editingRule.options || {}).runMode || '');
            if (!parked && !sr.blocklistRegrabs && runMode !== 'preview') {
              return 'Tick at least one of the choices. To only list stuck downloads, set the rule to Preview.';
            }
            return '';
          }
        }
      }
      if (!sr) return '';
      if ((this.qbitInstances || []).length === 0) {
        return 'Add a qBittorrent instance under Settings first. This action moves downloads inside qBittorrent.';
      }
      const rows = (sr.targets || []).filter(t => (t.qbitInstanceId || '').trim() || (t.postCategory || '').trim());
      if (rows.length === 0) return 'Pick at least one download client and the category redundant downloads should move to.';
      const seen = new Set();
      for (let i = 0; i < rows.length; i++) {
        const t = rows[i];
        if (!(t.qbitInstanceId || '').trim()) return 'Row ' + (i + 1) + ': pick a download client.';
        if (seen.has(t.qbitInstanceId)) return 'The same download client is listed twice (one target category per client).';
        seen.add(t.qbitInstanceId);
        if (!(t.postCategory || '').trim()) return 'Row ' + (i + 1) + ': enter the category redundant downloads should move to.';
      }
      if (!this.ruleEditorIsWebhook()) return '';
      // Same range the backend enforces. Empty = default (60).
      const d = sr.deferSeconds;
      if (d !== '' && d != null && d !== 0) {
        const n = Number(d);
        if (!Number.isInteger(n) || n < 5 || n > 600) return 'Delay must be between 5 and 600 seconds (or empty for the default 60).';
      }
      return '';
    },

    // True when none of the three classifier rules (Episode / Season /
    // Unmatched) is enabled — backend would reject save with "must
    // enable at least one of episodeEnabled / seasonEnabled /
    // unmatchedEnabled". Surfaces inline on Step 3c so the user catches
    // it before clicking Save / Next.
    qbitSeNoRuleEnabled() {
      const q = (this.editingRule && this.editingRule.qbitSe) || {};
      return !q.episodeEnabled && !q.seasonEnabled && !q.unmatchedEnabled;
    },

    // Tag-name regex check — mirrors backend's reTagName pattern
    // (^[a-z0-9][a-z0-9_-]*$). Case-insensitive on input because
    // Radarr's API is strict (all-lowercase) but qBit accepts any
    // casing; backend lowercases the user's input before validating.
    // Empty / whitespace returns true (the validator backfills the
    // default name on save when the field is blank).
    qbitSeTagNameValid(name) {
      const trimmed = String(name || '').trim();
      if (trimmed === '') return true;
      return /^[a-z0-9][a-z0-9_-]*$/i.test(trimmed);
    },
  };
}
