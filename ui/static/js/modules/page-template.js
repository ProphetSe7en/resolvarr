// resolvarr UI: shared page template helpers
//
// The instance line under a page title (.pg-meta): shows which Radarr or
// Sonarr the page works on, as plain text when there is one and as a
// picker when there are several. It drives scanInstanceId, the same
// value the page's run uses, so what you see is what runs.
//
// Composed into the Alpine root via { ...appPageTemplateModule() } in app().
function appPageTemplateModule() {
  return {
    pgInstances() {
      return this.scanAvailableInstances();
    },

    pgInstance() {
      return (this.instances || []).find(i => i.id === this.scanInstanceId) || null;
    },

    // Same side effects as the old page-level instance picker, plus the
    // Library fixes results, which belong to the previous instance (TBA
    // renames and missing-episode searches act on the picked one).
    // Goes to an action's page to show a result there (from History,
    // a saved rule run or Quick fix-all). Uses the same setters as the
    // sidebar, so Radarr/Sonarr, the instance and the section change
    // with their usual side effects. Call it before setting the result:
    // switching instance clears the previous instance's results.
    // Returns false (and says so) when the instance no longer exists.
    // A result that names no instance (older saved runs) only goes to
    // the page.
    // A run the user starts (from a page, a wizard or the Plex run
    // window) notes where they were when it started. If they are
    // somewhere else when it finishes, the result waits instead of
    // moving them: a toast says where it is, and it opens when they go
    // to that page (same Radarr or Sonarr). Each run keeps its own
    // start place, and results opened on purpose (History, View result)
    // never pass through here.
    _resultsWaiting: {},
    _runPlace() {
      return [this.currentPage, this.scanSection || '', this.scanAppType || ''].join('|');
    },
    _resultPages: {
      tag: 'groups', discover: 'groups', recover: 'groups', cleanup: 'groups',
      audiotags: 'audio', videotags: 'video', dvdetail: 'dvdetail',
      missingepisodes: 'missing-episodes', tbarefresh: 'tba-refresh',
      reconcile: 'reconcile', plexsync: 'plex-sync',
    },
    _resultPageNames: {
      groups: 'Release groups', audio: 'Audio', video: 'Video', dvdetail: 'Dolby Vision',
      'missing-episodes': 'Missing episodes', 'tba-refresh': 'TBA titles',
      reconcile: 'Stuck downloads', 'plex-sync': 'Plex labels',
    },
    // Shows the result now when the user is still where the run started
    // and returns false; otherwise parks it and returns true.
    _resultWaitsIfMoved(startPlace, phase, instanceId, show) {
      if (this._runPlace() === startPlace) { show(); return false; }
      const section = this._resultPages[phase];
      const inst = instanceId && (this.instances || []).find(i => i.id === instanceId);
      const type = inst ? inst.type : (this.scanAppType || 'radarr');
      // Unknown page, or the user already went to the result's page.
      const onIt = this.currentPage === 'scan' && this.scanSection === section && this.scanAppType === type;
      if (!section || onIt) { show(); return false; }
      this._resultsWaiting = { ...this._resultsWaiting, [type + '|' + section]: show };
      const app = type === 'sonarr' ? 'Sonarr' : 'Radarr';
      this.showToast('The result is ready. Open ' + (this._resultPageNames[section] || 'its page') + ' under ' + app + ' to see it.', 'success');
      return true;
    },
    // Called after every move between pages.
    _openWaitingResult() {
      if (this.currentPage !== 'scan') return;
      const key = (this.scanAppType || '') + '|' + (this.scanSection || '');
      const show = this._resultsWaiting[key];
      if (!show) return;
      const rest = { ...this._resultsWaiting };
      delete rest[key];
      this._resultsWaiting = rest;
      this.$nextTick(() => show());
    },

    openResultOnPage(instanceId, section) {
      // A result opened on purpose replaces one waiting for the same page.
      const opened = instanceId && (this.instances || []).find(i => i.id === instanceId);
      const key = (opened ? opened.type : this.scanAppType) + '|' + section;
      if (this._resultsWaiting[key]) {
        const rest = { ...this._resultsWaiting };
        delete rest[key];
        this._resultsWaiting = rest;
      }
      if (!instanceId) {
        this.historyRun = null;
        this._navGo({ kind: 'scan', to: section });
        return true;
      }
      const inst = (this.instances || []).find(i => i.id === instanceId);
      if (!inst) {
        this.showToast('This result belongs to an instance that no longer exists, so it cannot be shown.', 'error');
        return false;
      }
      this.historyRun = null;
      const skip = this._navSkipPush;
      this._navSkipPush = true;
      try {
        this.setScanAppType(inst.type);
        this.setTagsAppType(inst.type);
        this.setWebhookAppType(inst.type);
        if (this.scanInstanceId !== inst.id) this.pgSetInstance(inst.id);
      } finally {
        this._navSkipPush = skip;
      }
      this._navGo({ kind: 'scan', to: section });
      return true;
    },

    pgSetInstance(id) {
      if (id === this.scanInstanceId) return;
      this.scanInstanceId = id;
      this.missingEpisodesPreview = null;
      this.tbaRefreshPreview = null;
      this.tbaRefreshSelected = {};
      if (this.dvlClearResults) this.dvlClearResults();
      this.tbaRefreshError = '';
      this.releaseTypeResults = null;
      this.releaseTypeError = '';
      this.rtrResults = null;
      this.rtrError = '';
      this.reconcileResults = null;
      this.reconcileError = '';
      this.onGroupsInstanceChange();
    },

    // ===== Settings, for pages with many options =====
    // Audio, Video and Dolby Vision edit their saved defaults on the page
    // (tag-defaults-page.js). The single-action wizard still runs them.
    _pgSettingsKey:  { audiotags: 'audioTags', videotags: 'videoTags', dvdetail: 'dvDetail' },
    _pgText: {
      audiotags: { run: 'Tag audio', what: 'audio tags', settings: 'Audio settings', page: 'Audio' },
      videotags: { run: 'Tag video', what: 'video tags', settings: 'Video settings', page: 'Video' },
      dvdetail:  { run: 'Tag Dolby Vision', what: 'Dolby Vision tags', settings: 'Dolby Vision settings', page: 'Dolby Vision' },
    },
    // Dolby Vision only: read every file again instead of using the cache.
    pgDvFresh: false,

    _pgArrType() { return this.scanAppType === 'sonarr' ? 'sonarr' : 'radarr'; },

    // ===== Run straight from the page =====
    // Preview and Tag audio run the same chain the single-action wizard
    // runs (openSpecificActionWizard builds the rule, saveRuleEditor
    // dispatches it), without showing the wizard. Where it runs is
    // picked on the page; a preview's result window offers Apply.
    pgTarget: {},
    // True while a run started from a page is in progress. That run has
    // no window of its own, so every rule editor stays closed until it
    // finishes (the chain reads the open rule editor as it goes).
    pgRunning: false,

    pgWizardBlocked() {
      if (!this.pgRunning) return false;
      this.showToast('Wait until the current run finishes', 'error');
      return true;
    },

    _pgTargetKey(action) { return action + '-' + this._pgArrType(); },

    pgRunPool() {
      const t = this._pgArrType();
      return (this.instances || []).filter(i => i.type === t).sort(instanceOrder);
    },

    // Instance id, or '__both__' when the page should run on every
    // instance of the type (two at most, as in the wizard).
    pgTargetFor(action) {
      const pool = this.pgRunPool();
      const has = id => pool.some(i => i.id === id);
      const v = this.pgTarget[this._pgTargetKey(action)];
      if (v === '__both__' && pool.length >= 2) return v;
      if (v && has(v)) return v;
      const rem = this.recallWizardInstance(action, pool);
      if (rem && has(rem)) return rem;
      if (has(this.scanInstanceId)) return this.scanInstanceId;
      return pool.length ? pool[0].id : '';
    },

    // keepResult: set by code that is showing a result for this target.
    // A choice the user makes hides the result, which belongs to the
    // previous instance.
    pgSetTarget(action, value, keepResult) {
      const changed = this.pgTargetFor(action) !== value;
      this.pgTarget = { ...this.pgTarget, [this._pgTargetKey(action)]: value };
      const shows = { audiotags: 'audio', videotags: 'video', dvdetail: 'dv' }[action];
      if (changed && !keepResult && shows && this.qfaDetail === shows) this.closeQfaDetail();
    },

    pgTargetLabel(action) {
      const v = this.pgTargetFor(action);
      if (v === '__both__') return 'both ' + (this._pgArrType() === 'sonarr' ? 'Sonarr' : 'Radarr') + ' instances';
      const inst = (this.instances || []).find(i => i.id === v);
      return inst ? inst.name : '';
    },

    pgRunTitle(action, mode) {
      if (!this.pgRunPool().length) return 'Add an instance first';
      if (!this.tdOn(action)) return 'Turn on tagging above first';
      if (this.tdError(action)) return 'Fix the settings above first';
      return mode === 'apply' ? 'Write the tags now' : 'See what would change. Nothing is written.';
    },

    pgRunBusy() {
      return !!(this.pgRunning || (this.ruleEditor && this.ruleEditor.busy) || this.scanLoading);
    },

    async pgRun(action, mode) {
      if (this.pgRunBusy()) return;
      const target = this.pgTargetFor(action);
      if (!target) return;
      const tx = this._pgText[action] || this._pgText.audiotags;
      if (mode === 'apply' && !await this.confirmDialog({
        title:       tx.run + ' now?',
        message:     'This writes ' + tx.what + ' in ' + this.pgTargetLabel(action) + '. Use Preview first if you want to see the changes before anything is written.',
        confirmText: tx.run,
      })) return;
      // A change still being saved goes into this run.
      if (this._tdQueue && this._tdQueue[action]) await this._tdQueue[action];
      if (this.tdError(action)) { this.showToast(this.tdError(action), 'error'); return; }
      if (this.tdSaveState[action] === 'error') { this.showToast('Your last change is not saved yet. Change it again, then run.', 'error'); return; }
      this.openSpecificActionWizard(action);
      const re = this.ruleEditor;
      if (!re || !re.open || re.fixedAction !== action) return;
      re.open = false;
      // The page runs with the saved defaults it shows, plus Remove tags
      // for unticked values when ticked for this run.
      const snap = action === 'videotags' ? this.snapshotGlobalVideoTags()
        : action === 'dvdetail' ? this.snapshotGlobalDvDetail()
        : this.snapshotGlobalAudioTags();
      snap.removeOrphanedTags = !!this.tdRemoveOld[action];
      // On with nothing ticked would run as every value in a rule.
      for (const b of action === 'videotags' ? [snap.resolution, snap.codec, snap.hdr] : action === 'dvdetail' ? [snap] : [snap.audio]) {
        if (b && b.enabled && b.selectMode === 'select' && !(b.allowedValues || []).length) b.enabled = false;
      }
      this.editingRule[this._pgSettingsKey[action]] = snap;
      this.pgRunning = true;
      try {
        // Change the instance only when it differs from the one the wizard
        // picked itself, exactly as a change in the wizard's picker would.
        if (this.perActionInstanceSelectorValue() !== target) {
          this.setPerActionInstance(target);
          this.ruleEditorOnInstanceChange();
        }
        this.editingRule.options.runMode = mode === 'apply' ? 'apply' : 'preview';
        if (action === 'dvdetail') this.editingRule.options.bypassDvCache = !!this.pgDvFresh;
        await this.saveRuleEditor();
      } finally {
        this.pgRunning = false;
        // Reading every file again is for one run; the next one uses
        // the cache unless ticked again.
        if (action === 'dvdetail') this.pgDvFresh = false;
        // Removing tags is for one run. Applying a preview's result
        // uses that preview's settings.
        this.tdRemoveOld = { ...this.tdRemoveOld, [action]: false };
      }
      if (mode === 'apply') this.tdLoadCounts(action, true);
      if (re.error) this.showToast(re.error, 'error');
      // A run that stopped early leaves the hidden rule behind.
      if (this.ruleEditor === re && !re.open) this.editingRule = null;
    },
  };
}
