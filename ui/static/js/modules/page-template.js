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
    openResultOnPage(instanceId, section) {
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
    _pgSettingsStep: { audiotags: 'audio', videotags: 'video', dvdetail: 'dvdetail' },
    _pgSettingsKey:  { audiotags: 'audioTags', videotags: 'videoTags', dvdetail: 'dvDetail' },
    _pgText: {
      audiotags: { run: 'Tag audio', what: 'audio tags', settings: 'Audio settings', page: 'Audio' },
      videotags: { run: 'Tag video', what: 'video tags', settings: 'Video settings', page: 'Video' },
      dvdetail:  { run: 'Tag Dolby Vision', what: 'Dolby Vision tags', settings: 'Dolby Vision settings', page: 'Dolby Vision' },
    },
    // Dolby Vision only: read every file again instead of using the cache.
    pgDvFresh: false,

    _pgArrType() { return this.scanAppType === 'sonarr' ? 'sonarr' : 'radarr'; },

    pgSettingsTitle() {
      const t = this._pgText[(this.ruleEditor || {}).fixedAction];
      return t ? t.settings : 'Settings';
    },

    pgSettingsNote() {
      const t = this._pgText[(this.ruleEditor || {}).fixedAction];
      return t ? 'Used each time you click ' + t.run + ' on the ' + t.page + ' page. Rules keep their own settings.' : '';
    },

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
      return (this.instances || []).filter(i => i.type === t).sort((a, b) => a.name.localeCompare(b.name));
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

    // Why Save settings is blocked, or ''. Runs from the page skip the
    // settings step, so anything the engine would refuse is caught here.
    pgSettingsError() {
      const blocked = this.ruleEditorStepBlockedReason();
      if (blocked) return blocked;
      const r = this.editingRule;
      const fa = (this.ruleEditor || {}).fixedAction;
      if (!r || !this._pgSettingsStep[fa]) return '';
      const buckets = fa === 'audiotags' ? [[r.audioTags && r.audioTags.audio, this.audioFullVocab()]]
        : fa === 'videotags' ? ['resolution', 'codec', 'hdr'].map(k => [r.videoTags && r.videoTags[k], (this.videoVocab && this.videoVocab[k]) || []])
        : [[r.dvDetail, this.dvDetailVocab || []]];
      for (const [b, vocab] of buckets) {
        if (!b) continue;
        if (!this.autoTagPrefixRule.test(b.prefix || '')) return 'A tag prefix can only use a-z, 0-9 and -.';
        if (vocab.some(v => !this.bucketLabelValid(b, v))) return 'A renamed tag can only use a-z, 0-9 and -.';
        if (this.bucketHasLabelCollision(b)) return 'Two renamed tags end up with the same name.';
      }
      return '';
    },

    pgSaveSettings() {
      const re = this.ruleEditor;
      if (!re || !re.settingsOnly || this.pgSettingsError()) return;
      this._savePerActionState(re.fixedAction, re.appType || 'radarr', this.editingRule);
      this.closeRuleEditor();
      this.showToast('Settings saved', 'success');
    },

    // Narrows the wizard's steps for Edit settings.
    pgFilterSteps(steps) {
      const re = this.ruleEditor || {};
      const own = re.fixedAction && this._pgSettingsStep[re.fixedAction];
      if (!own) return steps;
      if (re.settingsOnly) return steps.filter(s => s === own);
      return steps;
    },
  };
}
