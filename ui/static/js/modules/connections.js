// resolvarr UI: Connections pages
//
// Connections → Radarr & Sonarr shows one card per instance with
// everything about it: whether it connects, its webhook (URL, secret,
// whether events arrive), the qBittorrent it's linked to, and which
// rules use it. Connections → qBittorrent does the same for qBit.
// The cards reuse the existing instance, webhook and qBit functions;
// this module only adds the lookups the cards need and the loading.
//
// Composed into the Alpine root via { ...appConnectionsModule() } in app().
// The order of instances of one type in every list: as arranged by the
// user, then by name.
function instanceOrder(a, b) {
  return (a.order || 1e9) - (b.order || 1e9) || a.name.localeCompare(b.name);
}

function appConnectionsModule() {
  return {
    // webhookDetailsExpanded is shared with the old Webhooks page code;
    // the card's Details toggle uses the same flag.

    // Everything the Radarr & Sonarr cards read. Called when the page
    // opens; each loader keeps its own state, so this only fetches.
    async loadConnectionsPage() {
      this.loadWebhookRules();
      this.loadSchedules();
      this.loadQbitInstances();
      await this.loadWebhookSetupPage();
      this.webhookConfigsLoaded = true;
      // Loading picks an instance for Recent activity, which opens the
      // live event stream; that belongs to the Webhooks page only.
      if (this.currentPage !== 'webhooks') this.stopWebhookEventStream();
    },

    // Until the webhook settings have loaded, a card can't tell "not
    // set up" from "not read yet", and Set up webhook on a configured
    // instance would replace its URL.
    webhookConfigsLoaded: false,

    instancesSorted() {
      return [...(this.instances || [])].sort((a, b) => a.type.localeCompare(b.type) || instanceOrder(a, b));
    },
    // Not the first one of its type in every list yet.
    instCanBeFirst(inst) {
      return this.instancesSorted().find(i => i.type === inst.type).id !== inst.id;
    },
    // Puts an instance at a place (0 = first) among those of its type.
    // One move at a time, so a failed one can be put back.
    _instMoving: false,
    async instMoveTo(inst, place) {
      if (this._instMoving) return;
      this._instMoving = true;
      const ids = this.instancesSorted().filter(i => i.type === inst.type && i.id !== inst.id).map(i => i.id);
      ids.splice(place, 0, inst.id);
      const before = this.instances;
      // Only the lists change. The picked instance and results on screen
      // stay, and so does the saved order, which rules fall back on.
      this.instances = before.map(i => i.type === inst.type ? { ...i, order: ids.indexOf(i.id) + 1 } : i);
      try {
        const r = await this.apiFetch('/api/instances/order', {
          method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ ids }),
        });
        if (!r.ok) throw new Error((await r.json().catch(() => ({}))).error || 'HTTP ' + r.status);
      } catch (e) {
        this.instances = before;
        this.showToast('Could not change the order: ' + e.message, 'error');
      } finally {
        this._instMoving = false;
      }
    },

    instWebhook(inst) {
      const c = (this.webhookConfigs || {})[inst.id];
      return c && c.token ? c : null;
    },

    // Logged events for the instance, newest first. The log also holds
    // "(rejected)" rows (wrong or missing Secret, refused) and
    // "(unsigned)" warning rows, even with the event log off.
    _instEvents(inst) {
      return (this.webhookEvents || {})[inst.id] || [];
    },
    _instAcceptedEvents(inst) {
      return this._instEvents(inst).filter(e => e && e.eventType && e.eventType.charAt(0) !== '(');
    },

    // 'loading' | 'error' (settings could not be read) | 'none' |
    // 'refused' (newest event was rejected) | 'receiving' | 'waiting'
    // (set up, nothing logged yet) | 'unknown' (event log off, so
    // arrivals are not stored and can't be shown).
    instWebhookState(inst) {
      const cfgs = this.webhookConfigs || {};
      if (!(inst.id in cfgs)) return this.webhookConfigsLoaded ? 'error' : 'loading';
      const c = this.instWebhook(inst);
      if (!c) return 'none';
      const newest = this._instEvents(inst)[0];
      if (newest && newest.eventType === '(rejected)') return 'refused';
      if (!c.loggingEnabled) return 'unknown';
      return this._instAcceptedEvents(inst).length ? 'receiving' : 'waiting';
    },

    _ageText(iso) {
      const ms = Date.now() - new Date(iso).getTime();
      if (!(ms >= 0)) return '';
      if (ms < 60000) return 'just now';
      if (ms < 3600000) return Math.floor(ms / 60000) + ' min ago';
      if (ms < 86400000) return Math.floor(ms / 3600000) + ' h ago';
      return Math.floor(ms / 86400000) + ' d ago';
    },

    instWebhookText(inst) {
      const s = this.instWebhookState(inst);
      if (s === 'loading') return 'Checking…';
      if (s === 'error') return "Couldn't load. Reload the page.";
      if (s === 'none') return 'Not set up';
      if (s === 'refused') return 'Wrong password: check the Secret in ' + (inst.type === 'sonarr' ? 'Sonarr' : 'Radarr');
      if (s === 'waiting') return 'Ready, nothing received yet';
      if (s === 'unknown') return 'Ready (turn on the event log to see activity)';
      const ev = this._instAcceptedEvents(inst)[0];
      return 'Working · last event ' + this._ageText(ev.receivedAt);
    },

    instLinkedQbit(inst) {
      const id = inst.defaultQbitInstanceId;
      if (!id) return null;
      return (this.qbitInstances || []).find(q => q.id === id) || { id, name: '(removed)', missing: true };
    },

    // Rules that run on the instance, or copy tags to it (Sync to
    // secondary with this instance picked as the target).
    instRuleCount(inst) {
      return (this.schedules || []).filter(s => s.instanceId === inst.id ||
        (s.options && s.options.syncToSecondary && s.options.syncToInstanceId === inst.id)).length;
    },

    instWebhookRuleCount(inst) {
      return (this.webhookRules || []).filter(r => r.instanceId === inst.id ||
        ((r.functions || []).includes('syncToSecondary') && r.syncToInstanceId === inst.id)).length;
    },

    // "2 rules · 1 webhook rule", or '' when nothing uses it.
    instUsageParts(inst) {
      const parts = [];
      const r = this.instRuleCount(inst), w = this.instWebhookRuleCount(inst);
      if (r) parts.push({ text: r + (r === 1 ? ' rule' : ' rules'), go: { kind: 'scan', to: 'run' } });
      if (w) parts.push({ text: w + (w === 1 ? ' webhook rule' : ' webhook rules'), go: { kind: 'scan', to: 'run' } });
      return parts;
    },

    // Opens a rules page for the given app type, as one history entry.
    _goWithType(type, target) {
      if (type && this.scanAppTypeAvailable(type)) {
        const skip = this._navSkipPush;
        this._navSkipPush = true;
        try {
          this.setScanAppType(type);
          this.setTagsAppType(type);
          this.setWebhookAppType(type);
        } finally {
          this._navSkipPush = skip;
        }
      }
      this._navGo(target);
    },

    goToInstanceUsage(inst, target) {
      this._goWithType(inst.type, target);
    },

    // Webhook wizard with this instance already picked.
    openWebhookWizardFor(inst) {
      this.openWebhookWizard();
      this.webhookWizard.appType = inst.type;
      this.webhookWizard.instanceId = inst.id;
    },

    // Arr instances that use this qBit for their downloads.
    qbitLinkedArrs(qi) {
      return (this.instances || []).filter(i => i.defaultQbitInstanceId === qi.id);
    },

    // Rules that write Plex labels to this server. Schedules keep the
    // Plex step under plexSync, webhook rules under plexLabelSync.
    // A removed Plex step leaves its settings behind on the rule, so
    // count only rules whose steps still include Plex labels (the same
    // test the rule editor uses).
    plexUsageParts(pi) {
      const schedHasPlex = x => x.mode === 'plexsync' ||
        (x.mode === 'combined' && ((x.options && x.options.combinedModes) || []).includes('plexsync'));
      const rs = (this.schedules || []).filter(x => schedHasPlex(x) && x.plexSync && x.plexSync.plexInstanceId === pi.id);
      const ws = (this.webhookRules || []).filter(x => (x.functions || []).includes('plexLabelSync') &&
        x.plexLabelSync && x.plexLabelSync.plexInstanceId === pi.id);
      const typeOf = list => {
        const inst = (this.instances || []).find(i => list.length && i.id === list[0].instanceId);
        return inst ? inst.type : '';
      };
      const parts = [];
      if (rs.length) parts.push({ text: rs.length + (rs.length === 1 ? ' rule' : ' rules'), type: typeOf(rs), go: { kind: 'scan', to: 'run' } });
      if (ws.length) parts.push({ text: ws.length + (ws.length === 1 ? ' webhook rule' : ' webhook rules'), type: typeOf(ws), go: { kind: 'scan', to: 'run' } });
      return parts;
    },

    // Rules and webhook rules for the "Used by" rows.
    loadConnectionUsage() {
      this.loadWebhookRules();
      this.loadSchedules();
    },

    // Getting started: three steps that tick themselves off from the
    // config. Hidden once all are done, or when dismissed.
    gettingStartedDismissed: localStorage.getItem('resolvarr-getting-started-dismissed') === '1',

    gettingStartedSteps() {
      const insts = this.instances || [];
      const hasHook = insts.some(i => this.instWebhook(i));
      const hasRule = (this.schedules || []).length > 0 || (this.webhookRules || []).length > 0;
      return [
        { key: 'instance', done: insts.length > 0, title: 'Add Radarr or Sonarr',
          text: 'Connect resolvarr to your library.', action: 'Add instance' },
        { key: 'webhook', done: hasHook, title: 'Set up a webhook',
          text: 'Tag new downloads automatically. Optional.', action: 'Set up webhook' },
        { key: 'rule', done: hasRule, title: 'Add a rule',
          text: 'Choose what resolvarr should tag.', action: 'Go to Rules' },
      ];
    },

    gettingStartedVisible() {
      if (this.gettingStartedDismissed) return false;
      return this.gettingStartedSteps().some(st => !st.done);
    },

    gettingStartedGo(st) {
      if (st.key === 'instance') return this.openInstanceModal();
      if (st.key === 'webhook') {
        const inst = (this.instances || []).find(i => !this.instWebhook(i));
        if (inst) this.openWebhookWizardFor(inst);
        return;
      }
      if (st.key === 'rule') {
        const first = (this.instances || [])[0];
        this._goWithType(first && first.type, { kind: 'scan', to: 'run' });
      }
    },

    dismissGettingStarted() {
      this.gettingStartedDismissed = true;
      localStorage.setItem('resolvarr-getting-started-dismissed', '1');
    },

    openQbitEvents(qi) {
      this.qbitActivityInstanceId = qi.id;
      this._navGo({ kind: 'webhooks', to: 'qbit' });
    },
  };
}
