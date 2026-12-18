// resolvarr UI: "Scan and tag" on the Release groups page, and the
// "what to tag" choice in the rule editor.
// Composed via { ...appTagQualityWizard() } in app(); methods bind `this` to the Alpine component.
function appTagQualityWizard() {
  return {
    // ===== Scan and tag =====
    //
    // One run (POST /api/scan/release-groups) that can look for new
    // release groups, add them, and set the release group tags and / or
    // the one tag for everything that passes the filters. Preview and
    // Apply are the same request, so Apply from a preview repeats the
    // choices the preview was made with (result._req).

    openScanTag() {
      const pool = this.scanAvailableInstances();
      if (pool.length === 0) {
        this.showToast('Add a Radarr instance under Connections → Radarr & Sonarr first', 'error');
        return;
      }
      if (!this.scanInstanceId || !pool.some(i => i.id === this.scanInstanceId)) this.scanInstanceId = pool[0].id;
      let last = {};
      try { last = JSON.parse(localStorage.getItem('resolvarr-scan-tag') || '{}') || {}; } catch (e) { /* private mode */ }
      this.scanTag = {
        open: true,
        busy: '',
        groupTags: last.groupTags !== false,
        filterOn: !!last.filterOn,
        filterTag: last.filterTag || 'lossless-web',
        newGroups: ['', 'off', 'tag'].includes(last.newGroups) ? last.newGroups : 'tag',
        sync: !!last.sync,
        notify: !!last.notify,
        // Deletes tags, so it is never carried over from an earlier run.
        cleanup: false,
        filtersOpen: false,
      };
    },
    closeScanTag() {
      if (this.scanTag.busy) return;
      this.scanTag.open = false;
    },

    // The filter ticks are the page's own filters and save right away.
    // A run waits for the save, so it never uses the old ones.
    scanTagSaveFilters() {
      this._scanTagSaving = this.saveFilters();
      this._scanTagSaving.then(() => this.rgLoadMatches(), () => {});
    },
    scanTagFilterText() {
      const f = this.filters || {};
      const q = f.quality ? [f.maWebDL && 'MA', f.playWebDL && 'Play'].filter(Boolean) : null;
      const a = f.audio ? [f.trueHD && 'TrueHD', f.trueHDAtmos && 'TrueHD Atmos', f.dtsX && 'DTS:X', f.dtsHDMA && 'DTS-HD MA'].filter(Boolean) : null;
      const parts = [];
      if (q) parts.push('Source: ' + (q.join(', ') || 'none picked'));
      if (a) parts.push('Audio: ' + (a.join(', ') || 'none picked'));
      if (f.video) parts.push('Video: ' + (VIDEO_TYPES.filter(v => f[v.lower]).map(v => v.label).join(', ') || 'none picked'));
      return parts.join(' · ') || 'No filters on';
    },
    scanTagCollides() {
      const t = (this.scanTag.filterTag || '').toLowerCase().trim();
      return !!t && (this.groups || []).some(g => (g.type || 'radarr') === 'radarr' && (g.tag || '').toLowerCase() === t);
    },
    // What stops the run, or ''.
    scanTagProblem() {
      const w = this.scanTag;
      if (!this.scanInstanceId) return 'Pick an instance.';
      if (!w.groupTags && !w.filterOn && !w.newGroups) return 'Pick what to tag, or look for new groups.';
      if (w.filterOn) {
        if (!/^[a-z0-9][a-z0-9-]*$/.test((w.filterTag || '').trim())) return 'The tag name can have lowercase letters, digits and dashes.';
        if (this.scanTagCollides()) return 'A release group already uses the tag ' + w.filterTag.trim() + '. Pick another name.';
      }
      const needsFilter = w.filterOn || w.newGroups || this.groupsFilteredByInstanceType().some(g => g.enabled && g.mode !== 'simple');
      if (needsFilter && !(this.filters.quality || this.filters.audio || this.filters.video)) return 'Turn on at least one filter first.';
      if (w.groupTags && !w.filterOn && w.newGroups !== 'tag' && !this.groupsFilteredByInstanceType().some(g => g.enabled)) {
        return 'No release group is switched on, so there is nothing to tag. Find new groups and tag them, or switch one on.';
      }
      return '';
    },
    scanTagRequest(mode) {
      const w = this.scanTag;
      const tags = w.groupTags || w.filterOn;
      const req = {
        instanceId: this.scanInstanceId,
        mode,
        groupTags: !!w.groupTags,
        filterTag: w.filterOn ? w.filterTag.trim() : '',
        newGroups: w.newGroups,
        notify: !!w.notify,
      };
      if (tags && w.sync && this.scanTagSyncTarget()) req.syncToInstanceId = this.scanTagSyncTarget().id;
      // Only when the group list is fixed for this run.
      if (w.groupTags && w.cleanup && !w.newGroups) req.cleanupUnusedTags = true;
      return req;
    },
    scanTagSyncPool() {
      return this.instances.filter(i => i.type === 'radarr' && i.id !== this.scanInstanceId);
    },
    scanTagSyncTarget() {
      const pool = this.scanTagSyncPool();
      return pool.find(i => i.id === this.scanSyncTargetId) || pool[0] || null;
    },

    async runScanTag(mode) {
      if (this.scanTag.busy) return;
      const problem = this.scanTagProblem();
      if (problem) { this.showToast(problem, 'error'); return; }
      const w = this.scanTag;
      w.busy = mode;
      let ran = false;
      try {
        // Don't run with the old filters: a failed save is tried once more,
        // and the window stays open when that fails too.
        if ((await this._scanTagSaving) === false && !(await this.saveFilters())) return;
        this._scanTagSaving = null;
        ran = true;
        try {
          localStorage.setItem('resolvarr-scan-tag', JSON.stringify({
            groupTags: w.groupTags, filterOn: w.filterOn, filterTag: (w.filterTag || '').trim(),
            newGroups: w.newGroups, sync: w.sync, notify: w.notify,
          }));
        } catch (e) { /* private mode */ }
        await this.runGroupsRequest(this.scanTagRequest(mode));
      } finally {
        w.busy = '';
        if (ran) w.open = false;
      }
    },

    // runGroupsRequest starts the run and shows its result on the page.
    // keepDiscover: leave the list of new groups as it is (Add and tag
    // from that list).
    async runGroupsRequest(req, keepDiscover) {
      if (this.scanLoading) return;
      this.scanLoading = true;
      let saved = false;
      this.scanError = '';
      this.historicalRunInfo = null;
      this.scanResults.tag = null;
      if (!keepDiscover) {
        this.scanResults.discover = null;
        this.scanDiscoverSelected = {};
        this.scanDiscoverExpanded = {};
      }
      try {
        const resp = await this.runFetch('/api/scan/release-groups', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(req),
        });
        const data = await resp.json().catch(() => ({}));
        if (!resp.ok) {
          this.scanError = data.error || ('HTTP ' + resp.status);
          return;
        }
        if (data.groupsAdded > 0) { saved = true; await this.loadGroups(); }
        if (data.discover) {
          data.discover._req = req;
          this.scanResults.discover = data.discover;
        }
        if (data.tag) {
          data.tag._req = req;
          this.scanResults.tag = data.tag;
          this.scanGroupExpanded = {};
          this.scanRowExpanded = {};
          this.scanInstanceFilter = 'both';
          this.scanFilter = this.pickDefaultScanFilter();
        }
        if (data.error) {
          this.scanError = data.error;
          this.showToast(data.error, 'error');
        } else if (req.mode === 'apply') {
          const a = data.tag && data.tag.applied;
          const parts = [];
          if (a) parts.push(a.itemsAdded + (a.itemsAdded === 1 ? ' tag added' : ' tags added') + ', ' + a.itemsRemoved + ' removed');
          if (data.groupsAdded > 0) parts.push(data.groupsAdded + (data.groupsAdded === 1 ? ' new group' : ' new groups') + ' on your list');
          if (a && a.tagsDeleted && a.tagsDeleted.length) parts.push(a.tagsDeleted.length + ' unused deleted');
          this.showToast(parts.length ? 'Done: ' + parts.join(', ') : 'Done. No new groups.', 'success');
        }
        if (req.notify && !data.notified) {
          this.showToast('No notification was sent. No notification agent is set to send scheduled run results.', 'info');
        }
      } catch (e) {
        this.scanError = e.message || 'The run failed';
      } finally {
        // Cancelled or failed after the new groups were added.
        if (!saved && req.mode === 'apply' && req.newGroups) await this.loadGroups();
        // A preview read the library again, so the table does too, with a
        // row for the one tag it used.
        else if (req.mode !== 'apply') this.loadGroupTagCounts();
        this.scanLoading = false;
      }
    },

    // "Add and tag" under New release groups: the ticked names go on the
    // list switched on, then the same run is applied without looking for
    // more groups.
    canAddAndTag() {
      const d = this.scanResults.discover;
      return !!(d && d._req) && !this.isHistoricalForAction('discover');
    },
    async addAndTagDiscovered() {
      const d = this.scanResults.discover;
      if (!this.canAddAndTag() || this.scanLoading) return;
      const req = { ...d._req, mode: 'apply', groupTags: true, newGroups: '' };
      const picked = this.discoveredSelectedCount();
      await this.addDiscoveredSearches(Object.keys(this.scanDiscoverSelected), true);
      // Stopped on an error: what is left stays ticked.
      if (!picked || this.discoveredSelectedCount() > 0) return;
      await this.runGroupsRequest(req, true);
    },

    // New groups the preview counted in, which Apply puts on the list. The
    // server leaves out a name that is already on the list, or whose tag is
    // empty or already in use, so those are not counted.
    scanApplyNewGroups() {
      const r = this.scanResults.tag, d = this.scanResults.discover;
      if (!r || !r._req || !r._req.newGroups || !d) return 0;
      const taken = new Set(this.groups.map(g => (g.tag || '').toLowerCase()));
      const listed = new Set(this.groups.map(g => (g.search || '').toLowerCase()));
      let n = 0;
      for (const x of d.discovered || []) {
        if (x.known || x.looksLikeMessage || x.added) continue;
        const tag = this.discoveredGroupTag(x.search);
        if (!tag || taken.has(tag) || listed.has((x.search || '').toLowerCase())) continue;
        taken.add(tag);
        n++;
      }
      return n;
    },
    // True for a tag row of a group this run found.
    scanGroupIsNew(name) {
      const d = this.scanResults.discover, r = this.scanResults.tag;
      if (!d || !r || !d._req || d._req !== r._req) return false;
      return (d.discovered || []).some(x => !x.known && (x.search || '').toLowerCase() === (name || '').toLowerCase());
    },

    // ===== Rule editor: what the rule tags =====
    //
    // Stored as tagSource 'filter-only' (only the one tag), or anything
    // else (group tags) with alsoFilterTag for both.
    ruleTagsGroups() {
      const o = (this.editingRule && this.editingRule.options) || {};
      return o.tagSource !== 'filter-only';
    },
    ruleTagsAll() {
      const o = (this.editingRule && this.editingRule.options) || {};
      return o.tagSource === 'filter-only' || !!o.alsoFilterTag;
    },
    // At least one stays on: the last tick can't be removed.
    setRuleTags(groups, all) {
      const o = this.editingRule.options;
      if (!groups && !all) return;
      if (groups) {
        if (o.tagSource === 'filter-only') o.tagSource = 'active';
        o.alsoFilterTag = !!all;
      } else {
        o.tagSource = 'filter-only';
        o.alsoFilterTag = false;
      }
      if (all && !o.filterOnlyTag) o.filterOnlyTag = 'lossless-web';
    },
    ruleTagsText() {
      const tag = ((this.editingRule.options || {}).filterOnlyTag || 'lossless-web');
      const parts = [];
      if (this.ruleTagsGroups()) parts.push('release group tags');
      if (this.ruleTagsAll()) parts.push('the tag ' + tag + ' on every movie that passes the filters');
      const s = parts.join(', and ');
      return s.charAt(0).toUpperCase() + s.slice(1);
    },
    // True when a release group already uses the rule's tag name. The
    // server refuses it too.
    ruleEditorFilterOnlyCollides() {
      if (!this.editingRule || !this.editingRule.options) return false;
      const t = (this.editingRule.options.filterOnlyTag || '').toLowerCase().trim();
      if (!t) return false;
      const appType = this.ruleEditorInstanceType() || 'radarr';
      return (this.groups || []).some(g => g.type === appType && g.tag && g.tag.toLowerCase() === t);
    },
  };
}
