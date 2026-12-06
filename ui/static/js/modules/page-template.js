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
      this.onGroupsInstanceChange();
    },

    // ===== Settings summary, for pages with many options =====
    // The page shows the settings a run will use as a few short lines,
    // with Edit settings and the run button under them. Both open the
    // existing single-action wizard: Edit shows only its settings step
    // and saves the choices for next time; the run button skips that
    // step. The values are the ones the wizard has always started from:
    // the choices remembered for this action over the saved defaults.
    pgSettingsRev: 0,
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

    pgSettingsFor(action) {
      void this.pgSettingsRev;
      const base = action === 'videotags' ? this.snapshotGlobalVideoTags()
        : action === 'dvdetail' ? this.snapshotGlobalDvDetail()
        : this.snapshotGlobalAudioTags();
      const key = this._pgSettingsKey[action];
      const saved = this._loadPerActionState(action, this._pgArrType());
      return saved && saved[key] ? this._mergeBucketSnapshot(saved[key], base) : base;
    },

    pgAudioSettings() { return this.pgSettingsFor('audiotags'); },

    _pgRenamed(bucket) {
      return Object.values((bucket && bucket.labels) || {}).filter(v => v && String(v).trim()).length;
    },

    _pgPrefixText(pre, example) {
      return pre ? pre + ' (tags like ' + pre + example + ')' : 'None (tags like ' + example + ')';
    },

    // An empty allow-list means every value.
    _pgPicked(allowed, vocab) {
      if (!allowed.length) return 'All';
      const v = vocab.filter(x => allowed.includes(x));
      if (!v.length) return 'None';
      return v.length === vocab.length ? 'All' : v.join(', ');
    },

    // [label, value] rows, or null when audio tagging is off.
    pgAudioSummary() {
      const t = this.pgAudioSettings();
      const a = t.audio || {};
      if (!a.enabled) return null;
      const av = a.allowedValues || [];
      const pre = a.prefix || '';
      const rows = [
        ['Codecs', this._pgPicked(av, this.audioVocab.codecs)],
        ['Channels', this._pgPicked(av, this.audioVocab.channels)],
        ['Atmos', (!av.length || av.includes('atmos')) ? 'Yes' : 'No'],
        ['Tag prefix', this._pgPrefixText(pre, 'truehd')],
      ];
      const renamed = this._pgRenamed(a);
      if (renamed) rows.push(['Renamed tags', renamed + (renamed === 1 ? ' value' : ' values')]);
      rows.push(['Remove old tags', t.removeOrphanedTags ? 'Yes, when you Apply' : 'No']);
      return rows;
    },

    pgVideoSummary() {
      const t = this.pgSettingsFor('videotags');
      const rows = [];
      let any = false, renamed = 0;
      for (const [k, label] of [['resolution', 'Resolution'], ['codec', 'Codec'], ['hdr', 'HDR']]) {
        const b = t[k] || {};
        if (!b.enabled) { rows.push([label, 'Off']); continue; }
        any = true;
        renamed += this._pgRenamed(b);
        let v = this._pgPicked(b.allowedValues || [], (this.videoVocab && this.videoVocab[k]) || []);
        if (b.prefix) v += ' · prefix ' + b.prefix;
        rows.push([label, v]);
      }
      if (!any) return null;
      const on = ['resolution', 'codec', 'hdr'].filter(k => t[k] && t[k].enabled);
      if (!on.some(k => t[k].prefix)) rows.push(['Tag prefix', this._pgPrefixText('', { resolution: '2160p', codec: 'h265', hdr: 'dv' }[on[0]])]);
      if (renamed) rows.push(['Renamed tags', renamed + (renamed === 1 ? ' value' : ' values')]);
      rows.push(['Remove old tags', t.removeOrphanedTags ? 'Yes, when you Apply' : 'No']);
      return rows;
    },

    // Empty allow-list means every value except the opt-in ones
    // (dvprofile8-1 / 8-4), as in the editor's checkboxes.
    pgDvSummary() {
      const d = this.pgSettingsFor('dvdetail');
      if (!d.enabled) return null;
      const av = d.allowedValues || [];
      const vocab = this.dvDetailVocab || [];
      const on = av.length ? vocab.filter(v => av.includes(v)) : vocab.filter(v => !this.dvDetailIsOptIn(v));
      const rows = [
        ['Tags', on.length ? on.join(', ') : 'None'],
        ['Tag prefix', this._pgPrefixText(d.prefix || '', 'fel')],
      ];
      const renamed = this._pgRenamed(d);
      if (renamed) rows.push(['Renamed tags', renamed + (renamed === 1 ? ' value' : ' values')]);
      rows.push(['Remove old tags', d.removeOrphanedTags ? 'Yes, when you Apply' : 'No']);
      return rows;
    },

    pgSummary(action) {
      if (action === 'videotags') return this.pgVideoSummary();
      if (action === 'dvdetail') return this.pgDvSummary();
      return this.pgAudioSummary();
    },

    pgSettingsTitle() {
      const t = this._pgText[(this.ruleEditor || {}).fixedAction];
      return t ? t.settings : 'Settings';
    },

    pgSettingsNote() {
      const t = this._pgText[(this.ruleEditor || {}).fixedAction];
      return t ? 'Used each time you click ' + t.run + ' on the ' + t.page + ' page. Rules keep their own settings.' : '';
    },

    pgHasSavedSettings(action) {
      void this.pgSettingsRev;
      return !!this._loadPerActionState(action, this._pgArrType());
    },

    pgResetSettings(action) {
      try { localStorage.removeItem(this._perActionStateKey(action, this._pgArrType())); } catch (e) { /* ignore */ }
      this.pgSettingsRev++;
      this.showToast('Settings reset to your defaults', 'success');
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

    pgSetTarget(action, value) {
      this.pgTarget = { ...this.pgTarget, [this._pgTargetKey(action)]: value };
    },

    pgTargetLabel(action) {
      const v = this.pgTargetFor(action);
      if (v === '__both__') return 'both ' + (this._pgArrType() === 'sonarr' ? 'Sonarr' : 'Radarr') + ' instances';
      const inst = (this.instances || []).find(i => i.id === v);
      return inst ? inst.name : '';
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
      this.openSpecificActionWizard(action);
      const re = this.ruleEditor;
      if (!re || !re.open || re.fixedAction !== action) return;
      re.open = false;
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
      }
      if (re.error) this.showToast(re.error, 'error');
      // A run that stopped early leaves the hidden rule behind.
      if (this.ruleEditor === re && !re.open) this.editingRule = null;
    },

    pgEditSettings(action) {
      this.openSpecificActionWizard(action);
      const re = this.ruleEditor;
      if (re && re.open && re.fixedAction === action) { re.settingsOnly = true; re.step = 0; }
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
        if (this.bucketHasLabelCollision(b, vocab)) return 'Two renamed tags end up with the same name.';
      }
      return '';
    },

    pgSaveSettings() {
      const re = this.ruleEditor;
      if (!re || !re.settingsOnly || this.pgSettingsError()) return;
      this._savePerActionState(re.fixedAction, re.appType || 'radarr', this.editingRule);
      this.pgSettingsRev++;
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
