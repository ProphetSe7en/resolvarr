// resolvarr UI: the Rules page
//
// One list for every saved rule of the picked app type. Two kinds are
// stored apart and keep their own editor and actions:
//   schedule rules  run at set times or when you click Run now
//                   (/api/schedules)
//   webhook rules   run when Radarr or Sonarr sends a webhook
//                   (/api/webhook-rules)
// This module gives both one row shape so the page can list them
// together. Every button calls the same function the old cards did.
//
// Composed into the Alpine root via { ...appRulesPageModule() } in app().
function appRulesPageModule() {
  const DAYS = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun'];
  const isNum = (s) => /^\d+$/.test(s);

  return {
    rulesMenuOpen: '',   // key of the row whose More menu is open
    rulesNewOpen: false, // the New rule menu
    // 'grid' (cards with their buttons) or 'list' (one row per rule),
    // remembered per browser.
    rulesView: localStorage.getItem('resolvarr-rules-view') === 'list' ? 'list' : 'grid',

    rulesSetView(v) {
      if (v !== 'grid' && v !== 'list') return;
      this.rulesView = v;
      this.rulesMenuOpen = '';
      try { localStorage.setItem('resolvarr-rules-view', v); } catch (e) { /* private mode */ }
    },

    // Everything the page reads. Called when the page opens. Schedules
    // are loaded by setScanSection / the page entry itself.
    async loadRulesPage() {
      if (!(this.instances || []).length) return;
      this.loadWebhookRules();
      this.loadQbitInstances();
      this.loadPlexInstances();
      await this._rulesLoadWebhookConfigs();
    },

    // Which instances have a webhook set up (New rule needs it). Only
    // the settings: unlike loadWebhookSetupPage this reads no events
    // and opens no live stream, which belong to the Webhooks page.
    async _rulesLoadWebhookConfigs() {
      const insts = this.instances || [];
      const before = { ...(this.webhookConfigs || {}) };
      const results = await Promise.all(insts.map(async inst => {
        try {
          const r = await this.apiFetch('/api/instances/' + inst.id + '/webhook');
          if (r.ok) return [inst.id, await r.json()];
        } catch (e) { /* leave it unset: shown as not set up */ }
        return null;
      }));
      const next = { ...(this.webhookConfigs || {}) };
      // Skip any instance whose setting changed while this was loading
      // (the webhook wizard saved it): that value is newer.
      for (const r of results) if (r && next[r[0]] === before[r[0]]) next[r[0]] = r[1];
      this.webhookConfigs = next;
      this.webhookConfigsLoaded = true;
    },

    _instById(id) {
      return (this.instances || []).find(i => i.id === id) || null;
    },

    _ruleLast(status, at, durationMs) {
      return {
        status: status || '',
        at,
        dur: durationMs,
        text: status === 'ok' ? 'OK' : status === 'partial' ? 'Partly done' : status === 'error' ? 'Failed'
          : status === 'cancelled' ? 'Cancelled' : '',
      };
    },

    _ruleRowSchedule(sj) {
      const o = sj.options || {};
      const inst = this._instById(sj.instanceId);
      const steps = sj.mode === 'combined'
        ? (o.combinedModes || []).map(m => this.actionLabel(m))
        : [this.actionLabel(sj.mode)];
      const extras = [];
      if (this.scheduleEffectiveMode(sj) === 'simple') extras.push('no filters');
      if (o.cleanupUnusedTags) extras.push('removes unused tags');
      if (o.syncToSecondary) extras.push('syncs tags to the secondary instance');
      const h = sj.history || [];
      const last = h.length ? h[h.length - 1] : null;
      return {
        key: 's:' + sj.id,
        kind: 'schedule',
        src: sj,
        name: sj.name,
        problem: sj.problem || '',
        what: steps.filter(Boolean).join(', '),
        extras,
        instance: inst ? inst.name : '(missing)',
        trigger: sj.cron ? this.cronText(sj.cron) : 'Manual only',
        triggerSub: this._ruleNextText(sj),
        mode: o.runMode === 'apply' ? 'apply' : (o.runMode === 'preview' ? 'preview' : ''),
        canToggle: !!sj.cron,
        enabled: !!sj.enabled,
        busy: this.scheduleBusyId === sj.id,
        last: last ? this._ruleLast(last.status, last.startedAt, last.durationMs) : null,
        lastOpens: !!(last && last.resultPath),
        lastTitle: last ? (last.summary || '') : '',
        hasHistory: h.length > 0,
      };
    },

    _ruleRowWebhook(rule) {
      const inst = this._instById(rule.instanceId);
      const extras = [];
      if (rule.tagSource === 'filter-only' || rule.alsoFilterTag) extras.push('one tag for every release that passes the filters');
      if ((rule.audioTags && rule.audioTags.stripOnFileDelete) || (rule.videoTags && rule.videoTags.stripOnFileDelete) || (rule.dvDetail && rule.dvDetail.stripOnFileDelete)) {
        extras.push('removes tags when a file is deleted');
      }
      if (rule.webhook && rule.webhook.token) extras.push('own webhook URL');
      const last = this.lastWebhookRun(rule);
      return {
        key: 'w:' + rule.id,
        kind: 'webhook',
        src: rule,
        name: rule.name,
        problem: rule.problem || '',
        what: (rule.functions || []).map(fn => this.webhookFnDisplayName(fn)).join(', '),
        extras,
        instance: inst ? inst.name : '(missing)',
        trigger: this.webhookTriggerText(rule),
        triggerSub: rule.enabled ? '' : 'Paused',
        mode: 'apply',
        canToggle: true,
        enabled: !!rule.enabled,
        busy: false,
        last: last ? this._ruleLast(last.status, last.startedAt, last.durationMs) : null,
        lastOpens: !!last,
        lastTitle: last ? (last.summary || '') : '',
        hasHistory: (rule.history || []).length > 0,
      };
    },

    _ruleNextText(sj) {
      if (!sj.cron) return '';
      if (!sj.enabled) return 'Paused';
      const n = this.scheduleNextRun(sj);
      return n && n !== '(invalid cron)' ? 'Next ' + n : '';
    },

    // Schedule rules first, then webhook rules, each in saved order.
    rulesRows() {
      const t = this.scanAppType;
      const rows = this.schedulesForCurrentApp().map(sj => this._ruleRowSchedule(sj));
      for (const r of (this.webhookRules || [])) {
        const inst = this._instById(r.instanceId);
        if (inst && inst.type === t) rows.push(this._ruleRowWebhook(r));
      }
      return rows;
    },

    // The Rules page in two groups: rules that run at set times or by
    // hand, and rules that run when Radarr/Sonarr sends a webhook. Empty
    // groups are left out.
    rulesGroups() {
      const rows = this.rulesRows();
      const app = this.scanAppType === 'sonarr' ? 'Sonarr' : 'Radarr';
      return [
        { kind: 'schedule', title: 'On a schedule or by hand', sub: 'Run at set times, or when you click Run now.',
          rows: rows.filter(r => r.kind === 'schedule') },
        { kind: 'webhook', title: 'When ' + app + ' grabs or imports', sub: 'Run each time ' + app + ' sends a webhook.',
          rows: rows.filter(r => r.kind === 'webhook') },
      ].filter(g => g.rows.length > 0);
    },

    // "On import", "On grab and import": the events a webhook rule
    // runs on, from the same list Connections shows.
    webhookTriggerText(rule) {
      const ev = this.webhookEventsForRule(rule);
      const parts = [];
      if (ev.includes('On Grab')) parts.push('grab');
      if (ev.includes('On File Import') || ev.includes('On File Upgrade')) parts.push('import');
      if (ev.some(e => /Delete/.test(e))) parts.push('file delete');
      if (!parts.length) return 'No events';
      const list = parts.length === 1 ? parts[0] : parts.slice(0, -1).join(', ') + ' and ' + parts[parts.length - 1];
      return 'On ' + list;
    },

    _cronTime(h, m) {
      const d = new Date(2000, 0, 1, Number(h), Number(m));
      const o = { hour: '2-digit', minute: '2-digit' };
      if (this.timeFormat === '24h') o.hour12 = false;
      else if (this.timeFormat === '12h') o.hour12 = true;
      return d.toLocaleTimeString(this.serverLocale || 'en-GB', o);
    },

    _every(n, unit) {
      return Number(n) === 1 ? 'Every ' + unit : 'Every ' + n + ' ' + unit + 's';
    },

    // cronText turns the common cron shapes into words ("Daily at 03:00",
    // "Every 6 hours"). Anything else is shown as the expression itself.
    cronText(expr) {
      const f = String(expr || '').trim().split(/\s+/);
      if (f.length !== 5) return 'Custom: ' + expr;
      const [m, h, dom, mon, dow] = f;
      // Out-of-range numbers are left to the cron check to report.
      if ((isNum(m) && Number(m) > 59) || (isNum(h) && Number(h) > 23)) return 'Custom: ' + expr;
      const anyDay = dom === '*' && mon === '*';
      if (anyDay && dow === '*' && isNum(m) && isNum(h)) return 'Daily at ' + this._cronTime(h, m);
      if (anyDay && dow === '*' && isNum(m) && h === '*') return 'Every hour';
      if (anyDay && dow === '*' && isNum(m) && /^\*\/\d+$/.test(h)) return this._every(h.slice(2), 'hour');
      if (anyDay && dow === '*' && /^\*\/\d+$/.test(m) && h === '*') return this._every(m.slice(2), 'minute');
      if (anyDay && /^[0-7](-[0-7])?(,[0-7](-[0-7])?)*$/.test(dow) && isNum(m) && isNum(h)) {
        const days = dow.split(',').map(part => {
          const [a, b] = part.split('-');
          return b === undefined ? DAYS[Number(a)] : DAYS[Number(a)] + ' to ' + DAYS[Number(b)];
        });
        return 'Weekly on ' + days.join(', ') + ' at ' + this._cronTime(h, m);
      }
      if (isNum(dom) && mon === '*' && dow === '*' && isNum(m) && isNum(h)) {
        return 'Monthly on day ' + dom + ' at ' + this._cronTime(h, m);
      }
      return 'Custom: ' + expr;
    },

    // ----- row actions: the same functions the old cards called -----
    ruleRun(row) {
      if (row.kind === 'schedule') this.runScheduleNow(row.src);
    },
    ruleEdit(row) {
      this.rulesMenuOpen = '';
      if (row.kind === 'schedule') this.openEditRuleModal(row.src);
      else this.openEditWebhookRuleModal(row.src);
    },
    ruleHistory(row) {
      this.rulesMenuOpen = '';
      if (row.kind === 'schedule') this.openHistory(row.src);
      else this.openWebhookRuleHistory(row.src);
    },
    ruleDelete(row) {
      this.rulesMenuOpen = '';
      if (row.kind === 'schedule') this.openDeleteSchedule(row.src);
      else this.confirmDeleteWebhookRule(row.src);
    },
    ruleToggle(row) {
      if (row.kind === 'schedule') this.toggleScheduleEnabled(row.src);
      else this.toggleWebhookRuleEnabled(row.src);
    },
    ruleOpenLast(row) {
      if (!row.lastOpens) return;
      if (row.kind === 'schedule') {
        const h = row.src.history || [];
        this.viewScheduleRunDetails(row.src, h[h.length - 1]);
      } else {
        this.openWebhookRuleHistory(row.src);
      }
    },

    // ----- New rule menu -----
    // One entry for a schedule rule, and one per instance for a webhook
    // rule, since a webhook rule belongs to the instance that sends it.
    rulesNewWebhookTargets() {
      return (this.instances || []).filter(i => i.type === this.scanAppType).map(inst => {
        const cfg = (this.webhookConfigs || {})[inst.id];
        return {
          inst,
          ready: !!(cfg && cfg.token),
          checking: !this.webhookConfigsLoaded,
        };
      });
    },
    rulesNewSchedule() {
      this.rulesNewOpen = false;
      this.openCreateRuleWizard();
    },
    // An instance without a webhook can't send events yet: take the user
    // to Connections, where its card has Set up webhook.
    rulesNewWebhook(t) {
      if (t.checking) return;
      this.rulesNewOpen = false;
      if (!t.ready) {
        this._navGo({ kind: 'settings', to: 'instances' });
        return;
      }
      this.openWebhookRuleEditor(t.inst.id);
    },
  };
}
