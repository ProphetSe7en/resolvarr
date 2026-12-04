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

    // ---- Stuck downloads wizard step (editingRule.stuckReconcile.targets) ----

    stuckReconcileTargets() {
      const sr = this.editingRule && this.editingRule.stuckReconcile;
      if (!sr) return [];
      if (!Array.isArray(sr.targets)) sr.targets = [];
      return sr.targets;
    },

    stuckReconcileAddTarget() {
      const sr = this.editingRule && this.editingRule.stuckReconcile;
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
      const sr = this.editingRule && this.editingRule.stuckReconcile;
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
      const sr = r && r.stuckReconcile;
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
      const sr = this.editingRule && this.editingRule.stuckReconcile;
      if (!sr) return '';
      if ((this.qbitInstances || []).length === 0) {
        return 'Add a qBittorrent instance under Settings first — this action moves downloads inside qBittorrent.';
      }
      const rows = (sr.targets || []).filter(t => (t.qbitInstanceId || '').trim() || (t.postCategory || '').trim());
      if (rows.length === 0) return 'Pick at least one download client and the category redundant downloads should move to.';
      const seen = new Set();
      for (let i = 0; i < rows.length; i++) {
        const t = rows[i];
        if (!(t.qbitInstanceId || '').trim()) return 'Row ' + (i + 1) + ': pick a download client.';
        if (seen.has(t.qbitInstanceId)) return 'The same download client is listed twice — one target category per client.';
        seen.add(t.qbitInstanceId);
        if (!(t.postCategory || '').trim()) return 'Row ' + (i + 1) + ': enter the category redundant downloads should move to.';
      }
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
