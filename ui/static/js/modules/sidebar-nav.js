// resolvarr UI: sidebar navigation
//
// The left sidebar is the one place to move around the app. It does not
// own any page state of its own: every item maps onto the state the pages
// already read (currentPage, scanSection, webhookSection, section, and the
// per-page app types), so the pages behave exactly as they did when they
// had their own tabs and Radarr / Sonarr buttons.
//
// The Radarr / Sonarr switcher at the top sets the app type for every page
// at once (Library, Tag inventory and Webhooks used to have one each), and
// colours the app through data-app on <body>.
//
// Composed into the Alpine root via { ...appSidebarNavModule() } in app().
// Same width as the phone rules in css/mobile.css.
const MOBILE_QUERY = '(max-width: 760px)';

function appSidebarNavModule() {
  const I = (d) => '<svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">' + d + '</svg>';
  const ICONS = {
    overview: I('<path d="M3 3v18h18"/><path d="M7 16v-4"/><path d="M11 16V8"/><path d="M15 16v-6"/><path d="M19 16V5"/>'),
    apphealth: I('<path d="M3 12h4l3-8 4 16 3-8h4"/>'),
    apps:     I('<rect x="3" y="3" width="7" height="7" rx="1"/><rect x="14" y="3" width="7" height="7" rx="1"/><rect x="3" y="14" width="7" height="7" rx="1"/><path d="M17.5 14v7"/><path d="M14 17.5h7"/>'),
    groups:   I('<path d="M12.6 2.6A2 2 0 0 0 11.2 2H4a2 2 0 0 0-2 2v7.2a2 2 0 0 0 .6 1.4l8.7 8.7a2.4 2.4 0 0 0 3.4 0l6.6-6.6a2.4 2.4 0 0 0 0-3.4z"/><circle cx="7.5" cy="7.5" r="1.5"/>'),
    audio:    I('<path d="M11 5 6 9H2v6h4l5 4z"/><path d="M15.5 8.5a5 5 0 0 1 0 7"/><path d="M19 5a10 10 0 0 1 0 14"/>'),
    video:    I('<rect x="2" y="4" width="20" height="14" rx="2"/><path d="M8 21h8"/><path d="M12 18v3"/>'),
    dv:       I('<path d="M12 3v2"/><path d="M12 19v2"/><path d="m4.9 4.9 1.4 1.4"/><path d="m17.7 17.7 1.4 1.4"/><path d="M3 12h2"/><path d="M19 12h2"/><path d="m4.9 19.1 1.4-1.4"/><path d="m17.7 6.3 1.4-1.4"/><circle cx="12" cy="12" r="4"/>'),
    qbitse:   I('<path d="M12 3v12"/><path d="m7 10 5 5 5-5"/><path d="M5 21h14"/>'),
    plexsync: I('<rect x="3" y="3" width="18" height="18" rx="2"/><path d="m10 8 6 4-6 4z"/>'),
    inventory:I('<path d="M8 6h13"/><path d="M8 12h13"/><path d="M8 18h13"/><path d="M3 6h.01"/><path d="M3 12h.01"/><path d="M3 18h.01"/>'),
    missing:  I('<rect x="3" y="4" width="18" height="18" rx="2"/><path d="M16 2v4"/><path d="M8 2v4"/><path d="M3 10h18"/><path d="m14 14-4 4"/><path d="m10 14 4 4"/>'),
    tba:      I('<path d="M12 20h9"/><path d="M16.4 3.6a2.1 2.1 0 1 1 3 3L7 19l-4 1 1-4z"/>'),
    reltypes: I('<path d="m12 2 10 5-10 5L2 7z"/><path d="m2 17 10 5 10-5"/><path d="m2 12 10 5 10-5"/>'),
    profile:  I('<path d="m17 2 4 4-4 4"/><path d="M3 11v-1a4 4 0 0 1 4-4h14"/><path d="m7 22-4-4 4-4"/><path d="M21 13v1a4 4 0 0 1-4 4H3"/>'),
    stuck:    I('<path d="M5 22h14"/><path d="M5 2h14"/><path d="M17 22v-4.2a2 2 0 0 0-.6-1.4L12 12l-4.4 4.4a2 2 0 0 0-.6 1.4V22"/><path d="M7 2v4.2a2 2 0 0 0 .6 1.4L12 12l4.4-4.4a2 2 0 0 0 .6-1.4V2"/>'),
    rules:    I('<path d="M13 2 3 14h9l-1 8 10-12h-9z"/>'),
    history:  I('<path d="M3 12a9 9 0 1 0 3-6.7L3 8"/><path d="M3 3v5h5"/><path d="M12 7v5l4 2"/>'),
    arr:      I('<rect x="2" y="3" width="20" height="8" rx="2"/><rect x="2" y="13" width="20" height="8" rx="2"/><path d="M6 7h.01"/><path d="M6 17h.01"/>'),
    qbit:     I('<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><path d="m7 10 5 5 5-5"/><path d="M12 15V3"/>'),
    plex:     I('<rect x="2" y="7" width="20" height="15" rx="2"/><path d="m17 2-5 5-5-5"/>'),
    settings: I('<path d="M12.2 2h-.4a2 2 0 0 0-2 2v.2a2 2 0 0 1-1 1.7l-.4.3a2 2 0 0 1-2 0l-.2-.1a2 2 0 0 0-2.7.7l-.2.4a2 2 0 0 0 .7 2.7l.2.1a2 2 0 0 1 1 1.7v.5a2 2 0 0 1-1 1.8l-.2.1a2 2 0 0 0-.7 2.7l.2.4a2 2 0 0 0 2.7.7l.2-.1a2 2 0 0 1 2 0l.4.3a2 2 0 0 1 1 1.7v.2a2 2 0 0 0 2 2h.4a2 2 0 0 0 2-2v-.2a2 2 0 0 1 1-1.7l.4-.3a2 2 0 0 1 2 0l.2.1a2 2 0 0 0 2.7-.7l.2-.4a2 2 0 0 0-.7-2.7l-.2-.1a2 2 0 0 1-1-1.8v-.5a2 2 0 0 1 1-1.7l.2-.1a2 2 0 0 0 .7-2.7l-.2-.4a2 2 0 0 0-2.7-.7l-.2.1a2 2 0 0 1-2 0l-.4-.3a2 2 0 0 1-1-1.7V4a2 2 0 0 0-2-2z"/><circle cx="12" cy="12" r="3"/>'),
    logout:   I('<path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4"/><path d="m16 17 5-5-5-5"/><path d="M21 12H9"/>'),
  };

  // One entry per sidebar row. kind says which page state it drives:
  //   scan     → Library page, scanSection = to
  //   tags     → Tag inventory
  //   webhooks → the event tabs of History (Webhooks page), webhookSection = to
  //   settings → Settings page, section = to
  //   apphealth → App health. needsHealth: only shown while it is turned on
  // only: shown for that app type alone. global: not tied to Radarr or
  // Sonarr, so it shows in neutral colours. sub: rows shown under the item.
  const R = 'radarr', S = 'sonarr';
  const HISTORY_TABS = [
    { label: 'Runs',           kind: 'scan',     to: 'history' },
    { label: 'Webhook events', kind: 'webhooks', to: 'activity' },
    { label: 'qBit events',    kind: 'webhooks', to: 'qbit' },
  ];
  const NAV = [
    { group: 'Library', items: [
      { id: 'overview',  label: 'Overview',            kind: 'scan', to: 'overview' },
      { id: 'apphealth', label: 'App health',          kind: 'apphealth', needsHealth: true },
    ]},
    { group: 'Tagging', items: [
      { id: 'groups',    label: 'Release groups',      kind: 'scan', to: 'groups' },
      { id: 'audio',     label: 'Audio',               kind: 'scan', to: 'audio' },
      { id: 'video',     label: 'Video',               kind: 'scan', to: 'video' },
      { id: 'dv',        label: 'Dolby Vision',        kind: 'scan', to: 'dvdetail', only: R, sub: [
        { label: 'Tags',         kind: 'scan', to: 'dvdetail' },
        { label: 'FEL/MEL list', kind: 'scan', to: 'dvlist' },
      ]},
      { id: 'qbitse',    label: 'qBit Season/Episode', kind: 'scan', to: 'qbit-se', only: S },
      { id: 'plexsync',  label: 'Plex labels',         kind: 'scan', to: 'plex-sync' },
      { id: 'inventory', label: 'Tag inventory',       kind: 'tags' },
    ]},
    { group: 'Library fixes', items: [
      { id: 'missing',   label: 'Missing episodes',    kind: 'scan', to: 'missing-episodes', only: S },
      { id: 'tba',       label: 'TBA titles',          kind: 'scan', to: 'tba-refresh', only: S },
      { id: 'reltypes',  label: 'Release types',       kind: 'scan', to: 'release-type-overview', only: S, sub: [
        { label: 'Overview', kind: 'scan', to: 'release-type-overview' },
        { label: 'Recover',  kind: 'scan', to: 'release-type-recover' },
      ]},
      { id: 'profile',   label: 'Profile switcher',    kind: 'scan', to: 'profile-by-tag' },
      { id: 'stuck',     label: 'Stuck downloads',     kind: 'scan', to: 'reconcile' },
    ]},
    { group: 'Automation', items: [
      { id: 'rules',     label: 'Rules',               kind: 'scan', to: 'run' },
      // History holds everything that has happened: runs, and the events
      // Radarr, Sonarr and qBittorrent sent in. The two event tabs are
      // the Webhooks page (webhookSection), so their links stay the same.
      { id: 'history',   label: 'History',             kind: 'scan', to: 'history', sub: HISTORY_TABS },
    ]},
    { group: 'Connections', global: true, items: [
      { id: 'arr',       label: 'Radarr & Sonarr',     kind: 'settings', to: 'instances' },
      { id: 'qbit',      label: 'qBittorrent',         kind: 'settings', to: 'qbit' },
      { id: 'plex',      label: 'Plex',                kind: 'settings', to: 'plex' },
      { id: 'apps',      label: 'Other apps',          kind: 'settings', to: 'apps', needsHealth: true },
    ]},
    { group: '', global: true, items: [
      { id: 'settings',  label: 'Settings',            kind: 'settings', to: 'notifications', sub: [
        { label: 'Notifications', kind: 'settings', to: 'notifications' },
        { label: 'Security',      kind: 'settings', to: 'security' },
        { label: 'Display',       kind: 'settings', to: 'display' },
        { label: 'App health',    kind: 'settings', to: 'apphealth' },
        { label: 'Logging',       kind: 'settings', to: 'logging' },
        { label: 'About',         kind: 'settings', to: 'about' },
      ]},
    ]},
  ];

  return {
    sidebarCollapsed: localStorage.getItem('resolvarr-sidebar-collapsed') === '1',
    sidebarNarrow: false,
    // Phones: the sidebar is a drawer that slides in from the left, opened
    // with the menu button in the bar above the page.
    sidebarMobile: false,
    sidebarOpen: false,
    navFlyout: null,      // { id, top } while a collapsed item's sub-menu is open
    _navFlyoutTimer: null,

    navIcon(id) { return ICONS[id] || ''; },

    // Groups and items for the current app type. Items for the other type
    // are left out; a group left empty is dropped.
    navGroups() {
      const t = this.scanAppType;
      return NAV.map(g => ({ ...g, items: g.items.filter(it => (!it.only || it.only === t) && (it.id !== 'overview' || this.ovEnabled()) && (!it.needsHealth || this.ah.enabled)) }))
        .filter(g => g.items.length);
    },

    sidebarIsCollapsed() { return !this.sidebarMobile && (this.sidebarCollapsed || this.sidebarNarrow); },

    toggleSidebar() {
      if (this.sidebarNarrow) return; // narrow screens always show icons only
      this.sidebarCollapsed = !this.sidebarCollapsed;
      localStorage.setItem('resolvarr-sidebar-collapsed', this.sidebarCollapsed ? '1' : '0');
      this.navFlyout = null;
    },

    initSidebar() {
      // init() runs twice (Alpine calls it, and so does x-init): two key
      // listeners would toggle twice per press, so add them once.
      if (window.__resolvarrSidebarInit) return;
      window.__resolvarrSidebarInit = true;
      try {
        const mq = matchMedia('(max-width: 900px)');
        this.sidebarNarrow = mq.matches;
        mq.addEventListener('change', e => { this.sidebarNarrow = e.matches; this.navFlyout = null; });
        const mm = matchMedia(MOBILE_QUERY);
        this.sidebarMobile = mm.matches;
        mm.addEventListener('change', e => {
          this.sidebarMobile = e.matches; this.sidebarOpen = false; this.navFlyout = null;
          if (typeof this.applyUIScale === 'function') this.applyUIScale();
        });
      } catch (e) { /* older browsers: no auto-collapse */ }
      // Ctrl+B / Cmd+B toggles, as in clonarr.
      window.addEventListener('keydown', e => {
        if ((e.ctrlKey || e.metaKey) && !e.shiftKey && !e.altKey && (e.key === 'b' || e.key === 'B')) {
          const tag = (e.target && e.target.tagName) || '';
          if (tag === 'INPUT' || tag === 'TEXTAREA' || (e.target && e.target.isContentEditable)) return;
          e.preventDefault();
          this.toggleSidebar();
        }
        if (e.key === 'Escape' && this.sidebarOpen) this.sidebarOpen = false;
      });
      // Back and forward in the browser move to another page: close the drawer.
      window.addEventListener('hashchange', () => { this.sidebarOpen = false; });
    },

    // True on pages that aren't about Radarr or Sonarr (Connections,
    // Settings): the app shows neutral colours there.
    isGlobalPage() {
      return ['settings', 'lists', 'apphealth'].includes(this.currentPage);
    },

    // The data-app value on <body>: drives --app-color.
    appTheme() {
      return this.isGlobalPage() ? 'resolvarr' : (this.scanAppType === 'sonarr' ? 'sonarr' : 'radarr');
    },

    appTypeCount(type) {
      return (this.instances || []).filter(i => i.type === type).length;
    },

    // switchAppType sets the app type on every page that has one. On a
    // global page it also moves to Rules for that type, so the click has
    // a visible result.
    switchAppType(type) {
      if (!this.scanAppTypeAvailable(type)) return;
      const skip = this._navSkipPush;
      this._navSkipPush = true;
      try {
        this.setScanAppType(type);
        this.setTagsAppType(type);
        this.setWebhookAppType(type);
        if (this.isGlobalPage()) this._navGo({ kind: 'scan', to: 'run' });
      } finally {
        this._navSkipPush = skip;
      }
      this.pushNav();
    },

    // syncAppTypes makes the three per-page app types agree after load.
    // The page in view leads, so a link to #tags/sonarr keeps Sonarr.
    // Also used after back / forward, where the link names one type only.
    syncAppTypes() {
      let lead = this.scanAppType;
      if (this.currentPage === 'tags') lead = this.tagsAppType;
      else if (this.currentPage === 'webhooks') lead = this.webhookAppType;
      if (!this.scanAppTypeAvailable(lead)) lead = this.scanAppType;
      if (!this.scanAppTypeAvailable(lead)) lead = lead === 'radarr' ? 'sonarr' : 'radarr';
      if (!this.scanAppTypeAvailable(lead)) return; // no instances at all
      const skip = this._navSkipPush;
      this._navSkipPush = true;
      try {
        this.setScanAppType(lead);
        this.setTagsAppType(lead);
        this.setWebhookAppType(lead);
        // A link can set scanAppType without its setter: keep the picked
        // instance of the same type.
        const inst = (this.instances || []).find(i => i.id === this.scanInstanceId);
        if (inst && inst.type !== this.scanAppType) {
          const first = this.scanAvailableInstances()[0];
          this.scanInstanceId = first ? first.id : '';
          if (this.scanInstanceId) this.onGroupsInstanceChange();
        }
        if (!this.scanSectionVisible(this.scanSection)) {
          if (this.currentPage === 'scan') this.setScanSection('run');
          else { this.scanSection = 'run'; localStorage.setItem('resolvarr-scan-section', 'run'); }
        }
      } finally {
        this._navSkipPush = skip;
      }
    },

    setWebhookSection(section) {
      // Webhook rules moved to Rules.
      if (section === 'setup') { this._navGo({ kind: 'scan', to: 'run' }); return; }
      this.webhookSection = section;
      if (section === 'activity') {
        // Pick the instance when the app type has one and none is picked.
        const pool = this.webhookInstancesForAppType();
        if (!pool.some(i => i.id === this.webhookActivityInstanceId) && pool.length) {
          this.webhookActivityInstanceId = pool[0].id;
          this.loadWebhookEvents(this.webhookActivityInstanceId);
        }
      }
      if (section === 'qbit') {
        if (!this.qbitActivityInstanceId && (this.qbitInstances || []).length) {
          this.qbitActivityInstanceId = this.qbitInstances[0].id;
        }
        if (this.qbitActivityInstanceId) this.loadQbitWebhookEvents(this.qbitActivityInstanceId);
      }
      this.pushNav();
    },

    // _navGo moves to a nav target with the same side effects the old
    // tabs had, and writes one history entry.
    _navGo(t) {
      const skip = this._navSkipPush;
      this._navSkipPush = true;
      try {
        if (t.kind === 'scan') {
          this.setScanSection(t.to);
          if (this.currentPage !== 'scan') {
            this.setCurrentPage('scan');
            this.initScan();
          }
          if (t.to === 'groups') this.loadGroups();
        } else if (t.kind === 'tags') {
          this.setCurrentPage('tags');
          this.tagsEnsureLoaded();
        } else if (t.kind === 'webhooks') {
          if (this.currentPage !== 'webhooks') this.setCurrentPage('webhooks');
          this.setWebhookSection(t.to);
        } else if (t.kind === 'apphealth') {
          this.setCurrentPage('apphealth');
          this.loadAppHealth();
        } else if (t.kind === 'settings') {
          if (this.currentPage !== 'settings') this.setCurrentPage('settings');
          this.setSettingsSection(t.to);
        }
      } finally {
        this._navSkipPush = skip;
      }
      this.pushNav();
      this.navFlyout = null;
      window.scrollTo(0, 0);
    },

    // Ctrl / Cmd / Shift-click opens the link in a new tab or window, as
    // links do; a plain click moves here.
    navClick(e, item) {
      if (e.ctrlKey || e.metaKey || e.shiftKey || e.button === 1) return;
      e.preventDefault();
      // The drawer stays open on an item with sub-rows, so one can be picked.
      if (this.sidebarMobile && !(item.sub && item.sub.length)) this.sidebarOpen = false;
      this._navGo(item);
    },

    navGo(item) { this._navGo(item); },

    _navMatches(t) {
      if (t.kind === 'scan') return this.currentPage === 'scan' && this.scanSection === t.to;
      if (t.kind === 'tags') return this.currentPage === 'tags';
      if (t.kind === 'webhooks') return this.currentPage === 'webhooks' && this.webhookSection === t.to;
      if (t.kind === 'apphealth') return this.currentPage === 'apphealth';
      if (t.kind === 'settings') return this.currentPage === 'settings' && this.section === t.to;
      return false;
    },

    // An item is active when it or one of its sub-rows is the page in view.
    navIsActive(item) {
      if (item.sub) return item.sub.some(s => this._navMatches(s));
      return this._navMatches(item);
    },

    navSubIsActive(sub) { return this._navMatches(sub); },

    // The tabs above the History page: the same three as its sub-rows.
    historyTabs() { return HISTORY_TABS; },

    navHrefFor(t) {
      if (t.kind === 'scan') return this.navHref('scan', { scanSection: t.to });
      if (t.kind === 'tags') return this.navHref('tags');
      if (t.kind === 'webhooks') return this.navHref('webhooks', { webhookSection: t.to });
      if (t.kind === 'apphealth') return this.navHref('apphealth');
      if (t.kind === 'settings') return this.navHref('settings', { settingsSection: t.to });
      return '#';
    },

    // Sub-rows show under the active item while the sidebar is open.
    navShowSub(item) {
      return !!item.sub && !this.sidebarIsCollapsed() && this.navIsActive(item);
    },

    // Collapsed sidebar: hovering an item with sub-rows opens them beside
    // the icon, so every page stays one click away.
    navFlyoutOpen(item, el) {
      if (!item.sub || !this.sidebarIsCollapsed()) return;
      clearTimeout(this._navFlyoutTimer);
      const r = el.getBoundingClientRect();
      const scale = parseFloat(getComputedStyle(document.documentElement).getPropertyValue('--ui-scale')) || 1;
      this.navFlyout = { id: item.id, top: r.top / scale, item };
    },
    navFlyoutClose() {
      clearTimeout(this._navFlyoutTimer);
      this._navFlyoutTimer = setTimeout(() => { this.navFlyout = null; }, 180);
    },
    navFlyoutKeep() { clearTimeout(this._navFlyoutTimer); },

    // The title in the bar above the page: where you are.
    navCurrentLabel() {
      for (const g of NAV) {
        for (const it of g.items) {
          if (it.only && it.only !== this.scanAppType) continue;
          if (it.sub) {
            const s = it.sub.find(x => this._navMatches(x));
            if (s) return { group: g.group || 'Settings', item: it.label, sub: it.id === 'settings' ? '' : s.label, page: it.id === 'settings' ? s.label : it.label };
          } else if (this.navIsActive(it)) {
            return { group: g.group, item: it.label, sub: '', page: it.label };
          }
        }
      }
      return { group: '', item: '', sub: '', page: '' };
    },
  };
}
