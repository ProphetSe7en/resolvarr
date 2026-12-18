// resolvarr UI: App health
//
// The App health page, its switch under Settings and the Other apps page
// under Connections. The server reads the apps every 15 minutes; this only
// shows the last reading. Composed into the Alpine root via
// { ...appHealthModule() } in app().
const AH_KINDS = {
  radarr:      { label: 'Radarr', logo: 'radarrNew.png' },
  sonarr:      { label: 'Sonarr', logo: 'sonarr.png' },
  qbittorrent: { label: 'qBittorrent', logo: 'qbittorrent.svg' },
  plex:        { label: 'Plex', logo: 'plex.svg' },
  prowlarr:    { label: 'Prowlarr', logo: 'prowlarr.svg', port: 9696, key: 'In Prowlarr: Settings, General, API Key.' },
  bazarr:      { label: 'Bazarr', logo: 'bazarr.svg', port: 6767, key: 'In Bazarr: the general settings, under Security.' },
  autobrr:     { label: 'autobrr', logo: 'autobrr.svg', port: 7474, key: 'In autobrr: Settings, API keys. Give it read access to IRC, Matrix, Feeds, Lists and Indexers.', full: true },
  qui:         { label: 'qui', logo: 'qui.svg', port: 7476, key: 'In qui: Settings, API keys. Give it read access to Instances, System, Backups, Cross-seed, Orphan scan, Dir Scan, RSS and Indexers, for all instances.', full: true },
  clonarr:     { label: 'Clonarr', logo: 'clonarr.png', port: 6060, key: 'In Clonarr: Settings, Security.' },
};
const AH_WEEK = 7 * 24 * 3600 * 1000;

function ahCount(n, word) { return n + ' ' + word + (n === 1 ? '' : 's'); }

// "35 minutes", "4 hours", "9 days".
function ahSpan(ms) {
  const min = Math.max(0, Math.round(ms / 60000));
  if (min < 1) return 'less than a minute';
  if (min < 60) return ahCount(min, 'minute');
  if (min < 48 * 60) return ahCount(Math.floor(min / 60), 'hour');
  return ahCount(Math.floor(min / 1440), 'day');
}

function appHealthModule() {
  return {
    ah: { enabled: false, reading: false, logos: true, count: 0, apps: [], issues: [], summary: { cron: '', agentIds: [], whenOk: false } },
    ahLoaded: false,
    ahError: '',
    ahBusy: false,
    ahTab: 'open',
    ahOnly: '',      // the one app the list shows, or empty for all
    ahOpen: '',      // the issue that is opened, as app|key
    ahMenu: '',
    ahEdit: false,   // the list of warnings to turn on and off is open
    ahNow: Date.now(),
    ahSending: false,
    _ahTimer: null,
    _ahChange: 0,    // goes up with every change, see loadAppHealth

    async ahRequest(method, path, body) {
      const opts = { method };
      if (body !== undefined) {
        opts.headers = { 'Content-Type': 'application/json' };
        opts.body = JSON.stringify(body);
      }
      const r = await this.apiFetch(path, opts);
      const d = await r.json().catch(e => {
        if (r.ok) throw e; // cut off on the way, not an empty answer
        return {};
      });
      if (!r.ok) throw new Error(d.error || 'HTTP ' + r.status);
      return d;
    },

    _ahSet(d) {
      this.ah = d;
      if (this.ahOnly && !this.ahWatched().some(a => a.id === this.ahOnly)) this.ahOnly = '';
      this.ahNow = Date.now();
      this.ahLoaded = true;
      this.ahError = '';
    },

    async loadAppHealth() {
      // An answer asked for before a change would undo it on the page.
      const change = this._ahChange;
      try {
        const d = await this.ahRequest('GET', '/api/app-health');
        if (change === this._ahChange) this._ahSet(d);
      } catch (e) { this.ahError = e.message; }
    },

    // The number in the menu stays fresh while the window is in view.
    // Nothing is asked for again while App health is known to be off.
    initAppHealth() {
      this.loadAppHealth();
      if (this._ahTimer) return;
      this._ahTimer = setInterval(() => {
        if ((this.ah.enabled || !this.ahLoaded) && !document.hidden) this.loadAppHealth();
      }, 60000);
    },

    // Reads every app now. A new app can miss a reading already under way,
    // so it is read once more when one still waits.
    async ahCheck() {
      if (this.ahBusy) return;
      this.ahBusy = true;
      try {
        for (let i = 0; i < 2; i++) {
          const d = await this.ahRequest('POST', '/api/app-health/check');
          this._ahChange++;
          this._ahSet(d);
          if (!this.ah.apps.some(a => a.status === 'waiting')) break;
        }
      } catch (e) {
        this.showToast('Could not check the apps: ' + e.message, 'error');
      } finally {
        this.ahBusy = false;
      }
    },

    async ahSetEnabled(on) {
      try {
        await this.ahRequest('PUT', '/api/app-health/enabled', { enabled: !!on });
        this._ahChange++;
        await this.loadAppHealth();
        if (on) this.ahCheck();
      } catch (e) {
        this.ah = { ...this.ah }; // puts the tick box back
        this.showToast('Could not save the setting: ' + e.message, 'error');
      }
    },

    async ahSetLogos(show) {
      try {
        await this.ahRequest('PUT', '/api/app-health/logos', { show: !!show });
        this._ahChange++;
        this.ah = { ...this.ah, logos: !!show };
      } catch (e) {
        this.ah = { ...this.ah };
        this.showToast('Could not save the setting: ' + e.message, 'error');
      }
    },

    async ahSetShown(app, shown) {
      try {
        await this.ahRequest('PUT', '/api/app-health/shown', { app: app.id, shown: !!shown });
        this._ahChange++;
        await this.loadAppHealth();
        if (shown) this.ahCheck();
      } catch (e) {
        this.ah = { ...this.ah, apps: this.ah.apps.map(a => ({ ...a })) };
        this.showToast('Could not save the setting: ' + e.message, 'error');
      }
    },

    async ahIgnore(i, mode) {
      this.ahMenu = '';
      try {
        const d = await this.ahRequest('POST', '/api/app-health/ignore', { app: i.app, key: i.key, mode });
        this._ahChange++;
        this._ahSet(d);
        this.ahOpen = '';
        // The row is gone, and the keyboard focus with it.
        document.querySelector('.ah-tabs .is-on')?.focus();
      } catch (e) {
        this.showToast('Could not save: ' + e.message, 'error');
        this.loadAppHealth();
      }
    },

    // ---- warnings turned off for an app ----

    ahMuted(id, kind) { return (this.ahApp(id).muted || []).includes(kind); },
    // The apps a row turns a kind off for: every app that shares the row.
    // An indexer in Prowlarr is turned off there, for all that use it.
    ahMuteApps(i) {
      const has = id => (this.ahApp(id).kinds || []).some(k => k.id === i.kind);
      return (i.app.startsWith('prowlarr:') ? [i.app] : [i.app, ...(i.also || [])]).filter(has);
    },
    ahKindLabel(i) { return ((this.ahApp(i.app).kinds || []).find(k => k.id === i.kind) || {}).label || ''; },
    ahMuteText(i) {
      const ids = this.ahMuteApps(i);
      return 'Turn off “' + this.ahKindLabel(i) + '” for ' + (ids.length > 2 ? 'these ' + ids.length + ' apps' : ids.map(id => this.ahApp(id).name).join(' and '));
    },
    async ahMuteRow(i) {
      const label = this.ahKindLabel(i), ids = this.ahMuteApps(i);
      this.ahMenu = '';
      if (!await this.ahSetWarning(ids, i.kind, false)) return;
      this.ahOpen = '';
      this.showToast('“' + label + '” is turned off. To turn it on again, click ' + (ids.length === 1 ? this.ahApp(ids[0]).name : 'the app') + ' at the top and then Edit warnings.', 'success');
      document.querySelector('.ah-tabs .is-on')?.focus();
    },
    async ahSetWarning(apps, kind, on) {
      try {
        const d = await this.ahRequest('PUT', '/api/app-health/warnings', { apps, kind, on: !!on });
        this._ahChange++;
        this._ahSet(d);
        return true;
      } catch (e) {
        this.ah = { ...this.ah, apps: this.ah.apps.map(a => ({ ...a, muted: [...(a.muted || [])] })) }; // puts the tick box back
        this.showToast('Could not save: ' + e.message, 'error');
        return false;
      }
    },

    // ---- the summary that is sent ----

    // The saved time as the choices on the page. A time they cannot show
    // was saved another way, and is kept until another choice is made.
    ahSum() {
      const c = this.ah.summary.cron, out = { often: '', every: 6, hour: 8, minute: 0, dow: 1 };
      let m;
      if (!c) return out;
      if (c === '0 * * * *') return { ...out, often: 'hours', every: 1 };
      if ((m = c.match(/^0 \*\/(\d+) \* \* \*$/))) return { ...out, often: 'hours', every: +m[1] };
      if ((m = c.match(/^(\d+) (\d+) \* \* (\*|[0-6])$/))) {
        return { ...out, often: m[3] === '*' ? 'daily' : 'weekly', hour: +m[2], minute: +m[1], dow: m[3] === '*' ? 1 : +m[3] };
      }
      return { ...out, often: 'other' };
    },
    ahSumTime(change) {
      const s = { ...this.ahSum(), ...change };
      if (s.often === 'other') return;
      this.ahSumSave({ cron: !s.often ? '' : s.often === 'hours' ? (s.every === 1 ? '0 * * * *' : '0 */' + s.every + ' * * *')
        : s.minute + ' ' + s.hour + ' * * ' + (s.often === 'weekly' ? s.dow : '*') });
    },
    ahSumTo(id, on) {
      const ids = this.ah.summary.agentIds.filter(x => x !== id);
      this.ahSumSave({ agentIds: on ? [...ids, id] : ids });
    },
    async ahSumSave(change) {
      const summary = { ...this.ah.summary, ...change }, mine = ++this._ahChange;
      this.ah = { ...this.ah, summary };
      try {
        const d = await this.ahRequest('PUT', '/api/app-health/summary', change);
        if (mine === this._ahChange) this._ahSet(d);
      } catch (e) {
        this.showToast('Could not save the setting: ' + e.message, 'error');
        this.loadAppHealth();
      }
    },
    // The chosen notifications that can be sent to.
    ahSumAgents() { return this.agents.filter(a => a.enabled && this.ah.summary.agentIds.includes(a.id)); },
    ahSumHours() {
      return Array.from({ length: 24 }, (_, h) => ({ h, label: this.timeFormat === '12h' ? (h % 12 || 12) + (h < 12 ? ' AM' : ' PM') : String(h).padStart(2, '0') }));
    },
    ahSumMinutes() {
      const all = Array.from({ length: 12 }, (_, n) => n * 5), now = this.ahSum().minute;
      return all.includes(now) ? all : [...all, now].sort((a, b) => a - b);
    },
    ahSumHint() {
      if (!this.ah.summary.cron) return '';
      if (!this.ahSumAgents().length) return 'Nothing is sent until you choose where to send it.';
      return this.ah.summary.next ? 'Next time: ' + this.ahDate(this.ah.summary.next) + '.' : '';
    },
    async ahSumSend() {
      if (this.ahSending) return;
      this.ahSending = true;
      try {
        const { sent } = await this.ahRequest('POST', '/api/app-health/summary/send');
        const bad = sent.filter(s => s.error);
        if (bad.length) this.showToast('Not sent to ' + bad.map(s => s.name + ': ' + s.error).join('. '), 'error');
        else this.showToast('Sent to ' + sent.map(s => s.name).join(' and ') + '.', 'success');
      } catch (e) {
        this.showToast('Could not send: ' + e.message, 'error');
      } finally {
        this.ahSending = false;
      }
    },

    // ---- what the page shows ----

    // Like formatDate, without the seconds.
    ahDate(iso) {
      return new Date(iso).toLocaleString(this.serverLocale || 'en-GB',
        { ...this.dateFormatOptions(), year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' });
    },

    ahKind(kind) { return (AH_KINDS[kind] || {}).label || kind; },
    ahWatched() { return this.ah.apps.filter(a => a.status !== 'off'); },
    ahApp(id) { return this.ah.apps.find(a => a.id === id) || { name: '', kind: '' }; },
    ahId(i) { return i.app + '|' + i.key; },
    ahLogo(kind) { return this.ah.logos && AH_KINDS[kind] ? '/icons/' + AH_KINDS[kind].logo : ''; },

    // Problems found in a queue are handled on the Stuck downloads page.
    ahInQueue(i) { return /^(stuck|loop|waiting):/.test(i.key); },
    // A rule in resolvarr is fixed here, not in the app.
    ahIsRule(i) { return i.key.startsWith('rule:'); },
    ahOpenRules(i) { this.openResultOnPage(i.app.slice(i.app.indexOf(':') + 1), 'run'); },
    ahOpenQueue(i) {
      if (!this.openResultOnPage(i.app.slice(i.app.indexOf(':') + 1), 'reconcile')) return;
      this.$nextTick(() => { this.rcPageInit(); this.rcRun('preview'); });
    },

    // A click on an app shows only that app, and one more shows all again.
    ahPick(id) {
      this.ahOnly = this.ahOnly === id ? '' : id;
      this.ahEdit = false;
      this.ahTab = 'open';
      this.ahOpen = '';
      this.ahMenu = '';
    },
    // The issues in a tab, of the chosen app only.
    ahList(tab) { return this.ahIn(tab).filter(i => !this.ahOnly || i.app === this.ahOnly || (i.also || []).includes(this.ahOnly)); },
    // "Radarr, Sonarr and Sonarr 4K"
    ahAlso(i) {
      const names = (i.also || []).map(id => this.ahApp(id).name);
      return names.length < 2 ? names.join('') : names.slice(0, -1).join(', ') + ' and ' + names.at(-1);
    },

    ahIn(tab) {
      return this.ah.issues.filter(i => {
        if (i.ignored) return tab === 'ignored';
        if (i.solvedAt) return tab === 'solved' && this.ahNow - new Date(i.solvedAt) < AH_WEEK;
        return tab === 'open';
      }).sort((a, b) => tab === 'solved' ? new Date(b.solvedAt) - new Date(a.solvedAt) : 0);
    },
    ahTabs() {
      return [['open', 'Open'], ['ignored', 'Ignored'], ['solved', 'Solved the last 7 days']]
        .map(([id, label]) => ({ id, label, n: this.ahList(id).length }));
    },

    _ahUnread() { return this.ahWatched().filter(a => a.status === 'unread' || a.status === 'waiting'); },

    ahHeadline() {
      // Info rows need nothing done, so they are not in the headline.
      const open = this.ahIn('open').filter(i => i.severity !== 'info');
      if (!open.length) {
        if (!this.ahWatched().length) return 'No apps to read';
        return this._ahUnread().length ? 'Not every app could be read' : 'Nothing to fix';
      }
      const errors = open.filter(i => i.severity === 'error').length;
      const parts = [];
      if (errors) parts.push(ahCount(errors, 'error'));
      if (open.length > errors) parts.push(ahCount(open.length - errors, 'warning'));
      return parts.join(' and ') + ' in ' + ahCount(new Set(open.flatMap(i => [i.app, ...(i.also || [])])).size, 'app');
    },
    ahReadLine() {
      if (this.ahBusy) return 'Reading the apps now.';
      if (!this.ah.lastCheck) return 'The apps have not been read yet.';
      const all = this.ahWatched().length, ok = all - this._ahUnread().length;
      const ms = this.ahNow - new Date(this.ah.lastCheck);
      return (ok === all ? ahCount(all, 'app') : ok + ' of ' + ahCount(all, 'app')) + ' read '
        + (ms < 60000 ? 'just now' : ahSpan(ms) + ' ago') + '. Checked every 15 minutes.';
    },
    ahAppText(a) {
      if (a.status === 'ok') return 'OK';
      if (a.status === 'issues') return ahCount(a.issues, 'issue');
      if (a.status === 'waiting') return 'Not read yet';
      return 'Not read';
    },
    ahAppTone(a) {
      if (a.status === 'ok') return 'good';
      if (a.status === 'waiting') return 'none';
      // Grey until it has lasted: a restart is not a problem.
      if (a.status === 'unread') return this.ah.issues.some(i => i.app === a.id && i.key.startsWith('app:') && !i.solvedAt) ? 'error' : 'none';
      return a.worst === 'error' ? 'error' : 'warning';
    },
    ahAppTitle(a) {
      if (a.status !== 'unread') return '';
      return 'Could not be read: ' + a.error + '.' + (a.lastRead ? ' Last read ' + this.ahDate(a.lastRead) + '.' : '');
    },

    ahWhen(i) {
      const since = new Date(i.since), last = new Date(i.lastSeen);
      const often = i.times > 1 ? ', comes and goes, ' + i.times + ' times the last 7 days' : '';
      if (i.watching) {
        // Not there now, but it may come back on the same row.
        return 'not there since ' + this.ahDate(i.solvedAt) + ', watched until ' + this.ahDate(i.watching) + ' in case it comes back' + often;
      }
      if (i.solvedAt) {
        // Between two readings nobody knows how long it lasted.
        return 'solved ' + this.ahDate(i.solvedAt) + (often || ', lasted ' + (last - since < 15 * 60000 ? 'a short time' : ahSpan(last - since)));
      }
      let s = i.gone ? 'last seen ' + this.ahDate(i.lastSeen) + ', not there now'
        : 'since ' + this.ahDate(i.since) + ' (' + ahSpan(this.ahNow - since) + ')';
      if (often) s += (i.times === 2 && !i.gone ? ', came back after it was gone' : often) + ', first seen ' + this.ahDate(i.firstSeen);
      const a = this.ahApp(i.app);
      if (a.status === 'unread' && !i.key.startsWith('app:')) {
        s += a.lastRead ? ', app not read since ' + this.ahDate(a.lastRead) : ', app not read';
      }
      return s;
    },
    ahUntil(i) {
      return i.until && !i.solvedAt && new Date(i.until) > this.ahNow ? 'Tries again ' + this.ahDate(i.until) + '.' : '';
    },
    ahEmptyText() {
      const only = this.ahOnly && this.ahApp(this.ahOnly);
      if (this.ahTab === 'ignored') return 'You have not ignored anything' + (only ? ' in ' + only.name : '') + '.';
      if (this.ahTab === 'solved') return 'Nothing was solved' + (only ? ' in ' + only.name : '') + ' the last 7 days.';
      if (only && only.status === 'waiting') return only.name + ' has not been read yet.';
      if (only && only.status === 'unread') return this.ahAppTitle(only);
      if (only) return only.name + ' reports no errors or warnings' + ((only.muted || []).length ? ' of the kinds that are turned on.' : '.');
      if (!this.ahWatched().length) return 'Connect an app, or choose which apps to show under Settings, App health.';
      const missing = this._ahUnread().length;
      if (missing === this.ahWatched().length) return 'None of the apps could be read yet.';
      return (missing ? 'The apps that were read' : 'Your apps') + ' report no errors or warnings.';
    },

    // ---- Other apps ----

    appConns: [],
    appConnsLoaded: false,
    appConnsError: '',
    appConnModal: { open: false },

    async loadAppConns() {
      try {
        this.appConns = await this.ahRequest('GET', '/api/app-connections');
        this.appConnsLoaded = true;
        this.appConnsError = '';
      } catch (e) { this.appConnsError = e.message; }
    },
    appConnKinds() { return ['prowlarr', 'bazarr', 'autobrr', 'qui', 'clonarr'].map(id => ({ id, ...AH_KINDS[id] })); },
    appConnKind() { return AH_KINDS[this.appConnModal.kind] || AH_KINDS.prowlarr; },
    appConnState(c) { return this.ah.apps.find(a => a.id === c.kind + ':' + c.id) || { status: 'waiting' }; },

    _appConnFrom: null, // gets the keyboard focus back
    openAppConn(c) {
      this._appConnFrom = document.activeElement;
      this.appConnModal = {
        open: true, id: c ? c.id : '', kind: c ? c.kind : 'prowlarr', name: c ? c.name : '', url: c ? c.url : '',
        apiKey: '', trustedCerts: !!(c && c.trustedCerts), busy: false, testing: false, result: '', ok: false,
      };
    },
    closeAppConn() {
      if (this.appConnModal.busy) return;
      this.appConnModal.open = false;
      this._appConnFrom?.focus?.();
    },
    _appConnBody() {
      const m = this.appConnModal;
      return { id: m.id, kind: m.kind, name: m.name.trim() || AH_KINDS[m.kind].label, url: m.url, apiKey: m.apiKey, trustedCerts: m.trustedCerts };
    },
    appConnReady() {
      const m = this.appConnModal;
      return !!(m.open && !m.busy && !m.testing && (m.url || '').trim() && (m.id || (m.apiKey || '').trim()));
    },
    async testAppConn() {
      const m = this.appConnModal;
      const body = this._appConnBody(), asked = JSON.stringify(body);
      m.testing = true;
      m.result = '';
      try {
        const d = await this.ahRequest('POST', '/api/app-connections/test', body);
        // Changed while it was tested: the answer is about the old values.
        if (JSON.stringify(this._appConnBody()) !== asked) return;
        m.ok = d.ok;
        m.result = d.ok ? 'Connected. ' + (d.issues ? ahCount(d.issues, 'issue') + ' right now.' : 'No issues right now.')
          : 'Could not read ' + AH_KINDS[m.kind].label + ': ' + d.error + '.';
      } catch (e) {
        m.ok = false;
        m.result = 'Could not test: ' + e.message;
      } finally {
        m.testing = false;
      }
    },
    async saveAppConn() {
      const m = this.appConnModal;
      m.busy = true;
      try {
        await this.ahRequest(m.id ? 'PUT' : 'POST', '/api/app-connections' + (m.id ? '/' + m.id : ''), this._appConnBody());
        m.open = false;
        this._appConnFrom?.focus?.();
        await this.loadAppConns();
        this.showToast(AH_KINDS[m.kind].label + ' saved', 'success');
        this.ahCheck();
      } catch (e) {
        m.ok = false;
        m.result = 'Could not save: ' + e.message;
      } finally {
        m.busy = false;
      }
    },
    async deleteAppConn(c) {
      const ok = await this.confirmDialog({
        title: 'Delete ' + c.name + '?',
        message: 'App health stops reading it, and what it remembers about it is removed. Nothing changes in ' + this.ahKind(c.kind) + ' itself.',
        confirmText: 'Delete', kind: 'danger',
      });
      if (!ok) return;
      try {
        await this.ahRequest('DELETE', '/api/app-connections/' + c.id);
        await this.loadAppConns();
        this.loadAppHealth();
      } catch (e) {
        this.showToast('Could not delete: ' + e.message, 'error');
      }
    },
  };
}
