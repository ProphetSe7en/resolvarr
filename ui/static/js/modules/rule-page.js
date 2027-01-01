// resolvarr UI: the rule editor as one page
//
// Saved rules (schedule, by hand and webhook) open as a page instead of a
// step-by-step wizard: "When and where" at the top, then one card per step
// with a short summary. Edit opens that step's settings in place, "+ Add
// steps" adds several at once, and the steps always show in the order the
// server runs them. Run once uses the same page with a Run button and no
// name or times. One-off runs started from a page (fixedAction) keep the
// wizard.
//
// The step settings are the same blocks the wizard shows (index.html,
// one per section); this module only decides which of them show and in
// which order (CSS flex order), so what a rule saves is unchanged.
//
// Composed into the Alpine root via { ...appRulePageModule() } in app().
function appRulePageModule() {
  // The sections each step owns, for both rule kinds.
  const OWNS = {
    // schedule / by hand
    discover: ['filters', 'rg'], tag: ['filters', 'rg'], recover: [],
    audiotags: ['audio'], videotags: ['video'], dvdetail: ['dvdetail'],
    missingepisodes: ['missingepisodes'], plexsync: ['plexsync'], tbarefresh: ['tbarefresh'],
    qbitsetag: ['qbitse'], reconcile: ['stuckreconcile'],
    // webhook
    fnDiscover: ['filters', 'rg'], fnTagReleaseGroups: ['filters', 'rg'], fnRecover: [],
    fnTagAudio: ['audio'], fnTagVideo: ['video'], fnTagDvDetail: ['dvdetail'],
    fnPlexLabelSync: ['plexlabelsync'], fnGrabRename: ['grabrename'], fnQbitSeTag: ['qbitse'],
    fnStuckReconcile: ['stuckreconcile'], fnQbitCategoryFix: ['qbitcategoryfix'],
    fnHardlinkCheck: [],
  };
  // Scheduled step value -> FUNCTION_INFO key, for the short line
  // under each step in + Add steps.
  const SCHEDULE_INFO = {
    discover: 'discover', recover: 'recover', tag: 'tagReleaseGroups', audiotags: 'tagAudio',
    videotags: 'tagVideo', dvdetail: 'tagDvDetail', missingepisodes: 'missingepisodes',
    plexsync: 'plexLabelSync', tbarefresh: 'tbarefresh', qbitsetag: 'qbitSeTag', reconcile: 'stuckReconcile',
  };
  // Webhook steps that run when Radarr or Sonarr grabs; the rest run on
  // import (EventsForFunction in core/webhook_rules.go).
  const ON_GRAB = ['fnGrabRename', 'fnQbitSeTag'];
  // Webhook steps in the order they happen: the grab-time steps first,
  // then the import-time ones in the server's run order
  // (canonicalFunctionOrder in webhook_dispatch.go).
  const WEBHOOK_ORDER = ['fnGrabRename', 'fnQbitSeTag', 'fnHardlinkCheck', 'fnRecover', 'fnDiscover', 'fnTagReleaseGroups',
    'fnTagAudio', 'fnTagVideo', 'fnTagDvDetail', 'fnPlexLabelSync', 'fnQbitCategoryFix', 'fnStuckReconcile'];

  return {
    // The page layout is for saved rules and Run once.
    ruleEditorPageMode() {
      const re = this.ruleEditor || {};
      return !!(re.open && this.editingRule && !re.fixedAction);
    },

    // Every step this rule can have, in run order, with whether it is on.
    rulePageActions() {
      const r = this.editingRule;
      if (!r) return [];
      if (this.ruleEditorIsWebhook()) {
        const list = this.functionInfoList({ webhook: true })
          .filter(fn => OWNS[fn.optionFlag] !== undefined)
          .map(fn => ({
            key: fn.optionFlag, label: fn.label, fn,
            on: !!(r.options && r.options[fn.optionFlag]),
            disabledReason: this.webhookFnDisabled(fn) ? this.webhookFnDisabledReason(fn) : '',
          }));
        return list.sort((a, b) => WEBHOOK_ORDER.indexOf(a.key) - WEBHOOK_ORDER.indexOf(b.key));
      }
      // The catalog is already in the server's run order (chainPhases).
      // An older rule saved as Stuck downloads alone (mode 'reconcile')
      // shows that one step.
      const alone = r.mode === 'reconcile';
      return this.ruleCombinedSubstepsForInstance().map(s => ({
        key: s.value, label: s.label, disabledReason: '',
        on: alone ? s.value === 'reconcile' : this.ruleEditorCombinedHas(s.value),
      }));
    },
    rulePageOnActions()  { return this.rulePageActions().filter(a => a.on); },
    rulePageOffActions() { return this.rulePageActions().filter(a => !a.on); },

    // One short line on what a step does, for the picker and the card title.
    rulePageBlurb(a) {
      if (!a) return '';
      const fn = a.fn || (this.FUNCTION_INFO || {})[SCHEDULE_INFO[a.key]];
      if (!fn) return '';
      return (this.ruleEditorIsWebhook() && fn.blurbWebhook) || fn.blurb || fn.blurbWebhook || '';
    },
    // + Add steps in groups: on a webhook rule, the grab steps and the
    // import steps; on a scheduled rule, one group without a heading.
    rulePageOffGroups() {
      const off = this.rulePageOffActions();
      if (!this.ruleEditorIsWebhook()) return [{ key: 'all', title: '', items: off }];
      const app = this.ruleEditorInstanceType() === 'sonarr' ? 'Sonarr' : 'Radarr';
      return [
        { key: 'grab', title: 'When ' + app + ' grabs', items: off.filter(a => ON_GRAB.includes(a.key)) },
        { key: 'import', title: 'When a file is imported', items: off.filter(a => !ON_GRAB.includes(a.key)) },
      ].filter(g => g.items.length > 0);
    },

    rulePageSetAction(a, on) {
      if (!a || a.on === on) return;
      const r = this.editingRule;
      // A Stuck-downloads-only rule becomes a normal rule with that step,
      // so steps added or removed here are saved.
      if (!this.ruleEditorIsWebhook() && r.mode === 'reconcile') {
        r.mode = 'combined';
        r.options.combinedModes = ['reconcile'];
      }
      if (this.ruleEditorIsWebhook()) this.webhookFnToggle(a.fn, on);
      else this.ruleEditorCombinedToggle(a.key);
      if (on && a.key === 'reconcile') this.rulePageSeedReconcile();
    },
    // A new Stuck downloads step starts from the clients and categories
    // last used on the Stuck downloads page. The rule keeps its own copy.
    rulePageSeedReconcile() {
      const r = this.editingRule;
      if (!r || this.ruleEditorIsWebhook()) return;
      this.reconcileEnsureScheduleCfg();
      const rc = r.reconcile;
      const fromPage = this.reconcileTargetsPayload();
      if (rc && rc.targets.length === 0 && fromPage.length > 0) {
        rc.targets = fromPage.map(t => ({ ...t }));
        if (r.reconcileUi) r.reconcileUi.move = true;
      }
      // The parked-release delay is for saved rules only.
      if (!this.ruleEditor.isQuickFix) this.reconcileLoadDelay();
    },
    // Each step of a schedule rule sends its own notification; the card
    // switch turns one off (options.notifyMutedSteps). Not on webhook
    // rules or Run once.
    rulePageNotifyShown() {
      return !this.ruleEditorIsWebhook() && !(this.ruleEditor && this.ruleEditor.isQuickFix);
    },
    rulePageNotifyOn(a) {
      const o = (this.editingRule && this.editingRule.options) || {};
      return !(o.notifyMutedSteps || []).includes(a.key);
    },
    rulePageNotifySet(a, on) {
      const o = this.editingRule.options;
      const muted = (o.notifyMutedSteps || []).filter(k => k !== a.key);
      if (!on) muted.push(a.key);
      o.notifyMutedSteps = muted;
    },

    rulePageRemove(a) {
      if (this.ruleEditor.pageOpen === a.key) this.ruleEditor.pageOpen = '';
      // A step added back later starts with its notification on.
      if (this.rulePageNotifyShown()) this.rulePageNotifySet(a, true);
      this.rulePageSetAction(a, false);
    },

    // The sections a step's Edit opens (only those that apply now).
    rulePageSections(a) {
      return (OWNS[a.key] || []).filter(s => this.ruleEditorTabVisible(s));
    },
    rulePageToggleOpen(a) {
      this.ruleEditor.pageOpen = this.ruleEditor.pageOpen === a.key ? '' : a.key;
    },

    // "+ Add steps": tick several, then add them in one go.
    rulePageStartAdd() { this.ruleEditor.pageAdding = true; this.ruleEditor.pagePick = []; },
    rulePageCancelAdd() { this.ruleEditor.pageAdding = false; this.ruleEditor.pagePick = []; },
    rulePagePickToggle(key) {
      const p = this.ruleEditor.pagePick || (this.ruleEditor.pagePick = []);
      const i = p.indexOf(key);
      if (i >= 0) p.splice(i, 1); else p.push(key);
    },
    rulePageAddPicked() {
      const pick = this.ruleEditor.pagePick || [];
      for (const a of this.rulePageOffActions()) {
        if (pick.includes(a.key) && !a.disabledReason) this.rulePageSetAction(a, true);
      }
      this.rulePageCancelAdd();
    },

    // Which section blocks show, and where. Outside the page layout the
    // wizard's own rule applies (one section at a time).
    ruleSectionShown(id) {
      if (!this.ruleEditorPageMode()) return this.ruleEditorCurrentSection() === id;
      if (id === 'basics') return true;
      if (id === 'schedule') return this.ruleEditorTabVisible('schedule');
      if (id === 'review') return false;
      const open = this.ruleEditor.pageOpen;
      if (!open) return false;
      const a = this.rulePageOnActions().find(x => x.key === open);
      return !!a && this.rulePageSections(a).includes(id);
    },
    // Flex order inside the page: When and where (0, 1), the Steps
    // heading (5), each step card (10 + 2i) with its open settings right
    // under it (11 + 2i), then + Add steps (900).
    ruleSectionStyle(id) {
      if (!this.ruleEditorPageMode()) return {};
      if (id === 'basics') return { order: 0 };
      if (id === 'schedule') return { order: 1 };
      const on = this.rulePageOnActions();
      const i = on.findIndex(a => a.key === this.ruleEditor.pageOpen);
      if (i < 0) return { order: 950 };
      return { order: 11 + 2 * i, borderTopLeftRadius: 0, borderTopRightRadius: 0, background: 'var(--bg-elevated)' };
    },
    rulePageCardStyle(i) { return { order: 10 + 2 * i }; },

    // One line under each step's name.
    rulePageSummary(a) {
      const r = this.editingRule || {};
      const k = a.key;
      const has = (x) => this.rulePageSections(a).includes(x);
      if (has('audio') && r.audioTags) return this.reviewBucketSummary(r.audioTags.audio, this.audioFullVocab().length);
      if (has('video') && r.videoTags) {
        const v = r.videoTags, parts = [];
        if (v.resolution && v.resolution.enabled) parts.push('resolution');
        if (v.codec && v.codec.enabled) parts.push('codec');
        if (v.hdr && v.hdr.enabled) parts.push('HDR');
        return parts.length ? 'Tags ' + parts.join(', ') : 'Off';
      }
      if (has('dvdetail') && r.dvDetail) return this.reviewBucketSummary(r.dvDetail, this.dvDetailVocab.length);
      if (has('rg')) {
        const f = this.reviewActiveFilters();
        const filters = f.length ? 'Filters: ' + f.join(', ') : 'No filters';
        return k === 'tag' || k === 'fnTagReleaseGroups' ? this.rulePageTagTarget(r.options || {}) + '. ' + filters : filters;
      }
      if (has('stuckreconcile') && this.stuckReconcileCfg()) {
        const cfg = this.stuckReconcileCfg(), ui = this.ruleEditorIsWebhook() ? null : this.reconcileUi();
        const move = !ui || ui.move;
        const t = move ? (cfg.targets || []).filter(x => x.qbitInstanceId) : [];
        const names = t.map(x => {
          const q = (this.qbitInstances || []).find(y => y.id === x.qbitInstanceId);
          return (q ? q.name : 'qBittorrent') + (x.postCategory ? ' → ' + x.postCategory : '');
        });
        const parts = [];
        if (names.length) parts.push(names.join(', '));
        else if (move) parts.push('No download client picked yet');
        if (ui && ui.parked) parts.push('Removes releases that wait too long');
        if (cfg.blocklistRegrabs && !this.ruleEditor.isQuickFix) parts.push('Blocklists what would be grabbed again');
        return parts.join('. ') || 'Only lists them';
      }
      const qbitName = (cfg) => {
        const q = cfg && (this.qbitInstances || []).find(y => y.id === cfg.qbitInstanceId);
        return q ? 'In ' + q.name : 'No qBittorrent picked yet';
      };
      if (has('grabrename')) return qbitName(r.grabRename);
      if (has('qbitse')) return qbitName(r.qbitSe);
      if (has('qbitcategoryfix')) return qbitName(r.qbitCategoryFix);
      if (has('plexsync') || has('plexlabelsync')) return this.reviewPlexTagsSummary(this.reviewPlexCfg());
      if (k === 'recover' || k === 'fnRecover') return 'Fills in missing release groups from the grab history and renames the file';
      if (k === 'fnHardlinkCheck') return 'Warns when an import was copied instead of hardlinked';
      if (this.rulePageSections(a).length === 0) return 'Nothing to set';
      return '';
    },

    // Which tags the Tag step sets: one per release group, one for
    // everything, or both.
    rulePageTagTarget(o) {
      const one = (o.filterOnlyTag || '').trim() || '(no tag name yet)';
      if (o.tagSource === 'filter-only') return 'Tags everything with ' + one + ', no release group tags';
      return o.alsoFilterTag ? 'Tags your release groups, and everything with ' + one : 'Tags your release groups';
    },

    // The first step that still needs something, for Save.
    rulePageFirstBlock() {
      for (const a of this.rulePageOnActions()) {
        for (const s of this.rulePageSections(a)) {
          const why = this.ruleEditorStepBlockedReason(s);
          if (why) return { action: a, section: s, reason: why };
        }
      }
      return null;
    },
    rulePageError() {
      const r = this.editingRule;
      if (!r) return '';
      if (!this.ruleEditor.isQuickFix && !(r.name || '').trim()) return 'Pick a name for the rule.';
      if (this.rulePageOnActions().length === 0) return 'Add at least one step.';
      const b = this.rulePageFirstBlock();
      if (!b) return '';
      // The wizard's wording points at a Next button and "above"; the
      // page has neither.
      const why = b.reason.replace(/ before continuing/g, '').replace(/ above/g, '');
      // Named after the settings block: Discover and Tag share the
      // filter and release group blocks.
      const name = b.section === 'filters' || b.section === 'rg' ? this.ruleEditorStepLabel(b.section) : b.action.label;
      return name + ': ' + why;
    },
    rulePageSave() {
      const b = this.rulePageFirstBlock();
      if (b) { this.ruleEditor.pageOpen = b.action.key; return; }
      if (this.rulePageError()) return;
      this.saveRuleEditor();
    },
  };
}
