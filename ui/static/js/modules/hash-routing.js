// resolvarr UI — hash-routing (extracted from app.js, Stage 4 split).
// Composed via { ...appHashRouting() } in app(); methods bind `this` to the Alpine component.
function appHashRouting() {
  return {
    // ===== Hash routing (back/forward, bookmarks, copyable nav links) =====
    //
    // Hash format:
    //   #scan/<appType>/<scanSection>[/<groupsSection>] — Tag Library
    //   #tags/<tagsAppType>                              — Tag inventory
    //   #apphealth                                       App health
    //   #lists                                           — Lists (M5 placeholder)
    //   #webhooks/<webhookAppType>[/<webhookSection>]   Webhooks
    //   #settings/<section>                              — Settings sub-section
    //
    // setCurrentPage / setScanSection / setSettingsSection / setScanAppType
    // already write to localStorage on every change; pushNav() is just a
    // mirror to location.hash so browser back/forward + right-click "Open
    // in new tab" + bookmarks work. localStorage stays the source of truth
    // for "where was I" on a fresh tab open with no hash; the hash wins
    // when present (handled in init via restoreFromHash).

    // Every section a link or a saved "last visited" value may name.
    validScanSections: ['run', 'groups', 'recover', 'audio', 'video', 'dvdetail', 'dvlist',
      'missing-episodes', 'tba-refresh', 'plex-sync', 'qbit-se', 'reconcile',
      'release-type-overview', 'release-type-recover', 'profile-by-tag', 'history', 'overview'],
    validSettingsSections: ['instances', 'qbit', 'plex', 'apps', 'notifications', 'security', 'display', 'apphealth', 'logging', 'about'],

    buildNavHash() {
      const p = this.currentPage;
      if (p === 'tags')     return '#tags/' + (this.tagsAppType || 'radarr');
      if (p === 'lists')    return '#lists';
      if (p === 'apphealth') return '#apphealth';
      if (p === 'webhooks') return '#webhooks/' + (this.webhookAppType || 'radarr') + '/' + (this.webhookSection || 'activity');
      if (p === 'settings') return '#settings/' + (this.section || 'instances');
      // 'scan' (Tag Library) — appType + scan section + optional groups sub.
      const app = this.scanAppType || 'radarr';
      const sec = this.scanSection || 'run';
      let hash = '#scan/' + app + '/' + sec;
      if (sec === 'groups') hash += '/' + (this.groupsSection || 'active');
      return hash;
    },

    // navHref builds the hash a target page/section would produce, without
    // mutating any state. Used by nav anchors so right-click → "Open in new
    // tab" / "Copy link address" work, and the browser shows the URL on
    // hover. opts: { appType, scanSection, groupsSection, settingsSection,
    //                tagsAppType } — each defaults to current state.
    navHref(page, opts = {}) {
      if (page === 'tags')     return '#tags/' + (opts.tagsAppType || this.tagsAppType || 'radarr');
      if (page === 'lists')    return '#lists';
      if (page === 'apphealth') return '#apphealth';
      if (page === 'webhooks') return '#webhooks/' + (opts.webhookAppType || this.webhookAppType || 'radarr') + '/' + (opts.webhookSection || this.webhookSection || 'activity');
      if (page === 'settings') return '#settings/' + (opts.settingsSection || this.section || 'instances');
      const app = opts.appType || this.scanAppType || 'radarr';
      const sec = opts.scanSection || this.scanSection || 'run';
      let hash = '#scan/' + app + '/' + sec;
      if (sec === 'groups') hash += '/' + (opts.groupsSection || this.groupsSection || 'active');
      return hash;
    },

    pushNav() {
      if (this._navSkipPush) return;
      const hash = this.buildNavHash();
      // Initial render: location.hash is "" — pushState gives us the
      // canonical hash. Subsequent pushes only fire when the hash
      // actually changes so we don't pile up identical history entries.
      if (location.hash !== hash) {
        history.pushState(null, '', hash);
      }
      this._openWaitingResult();
    },

    restoreFromHash(hash) {
      if (!hash || hash === '#') return false;
      // Loop guard: if the parsed hash already matches current state,
      // skip — pushNav write triggered hashchange triggered restore;
      // bailing here breaks the cycle.
      if (hash === this.buildNavHash()) return true;
      const parts = hash.replace(/^#/, '').split('/').filter(Boolean);
      if (parts.length === 0) return false;
      const page = parts[0];
      const validPages = ['scan', 'tags', 'lists', 'webhooks', 'settings', 'apphealth'];
      if (!validPages.includes(page)) return false;
      const validScanSections = this.validScanSections;
      const validGroupsSections = ['active', 'discovered'];
      const validSettings = this.validSettingsSections;
      this._navSkipPush = true;
      try {
        if (page === 'scan') {
          this.currentPage = 'scan';
          if (parts[1] === 'radarr' || parts[1] === 'sonarr') this.scanAppType = parts[1];
          if (parts[2] && validScanSections.includes(parts[2])) {
            this.scanSection = (parts[2] === 'recover' || parts[2] === 'tag') ? 'groups' : parts[2];
          }
          // Overview turned off in Settings: an old link opens Rules.
          // Until the settings are loaded the answer is this browser's copy;
          // if resolvarr says the page is on after all, it opens then.
          if (this.scanSection === 'overview' && !this.ovEnabled()) {
            if (!this.ovServerLoaded) this.ovWanted = true;
            this.scanSection = 'run';
            try { history.replaceState(history.state, '', '#scan/' + this.scanAppType + '/run'); } catch (e) { /* ignore */ }
          }
          if (this.scanSection === 'groups' && parts[3] && validGroupsSections.includes(parts[3])) {
            this.groupsSection = parts[3];
          }
          // Mirror what setCurrentPage('scan') would have done so the
          // page lands in a coherent state on a fresh tab open with a
          // deep-link hash. Light side-effects only — no extra API
          // hits beyond what setCurrentPage already triggers.
          if (this.scanSection === 'run' || this.scanSection === 'history') {
            this.loadSchedules();
            this.startSchedulePoll();
          }
        } else if (page === 'tags') {
          this.currentPage = 'tags';
          if (parts[1] === 'radarr' || parts[1] === 'sonarr') this.tagsAppType = parts[1];
          // During start-up the instances are not loaded yet; init loads
          // the tags itself once they are.
          if ((this.instances || []).length) this.tagsEnsureLoaded();
        } else if (page === 'lists') {
          this.currentPage = 'lists';
        } else if (page === 'apphealth') {
          this.currentPage = 'apphealth';
          if (this.ahLoaded) this.loadAppHealth();
        } else if (page === 'webhooks' && parts[2] === 'setup') {
          // Webhook rules moved to Rules: old links and bookmarks land there.
          this.currentPage = 'scan';
          if (parts[1] === 'radarr' || parts[1] === 'sonarr') this.scanAppType = parts[1];
          this.scanSection = 'run';
          localStorage.setItem('resolvarr-scan-section', 'run');
          this.loadSchedules();
          this.startSchedulePoll();
          try { history.replaceState(history.state, '', '#scan/' + this.scanAppType + '/run'); } catch (e) { /* ignore */ }
        } else if (page === 'webhooks') {
          this.currentPage = 'webhooks';
          if (parts[1] === 'radarr' || parts[1] === 'sonarr') this.webhookAppType = parts[1];
          if (['activity', 'qbit'].includes(parts[2])) this.webhookSection = parts[2];
          if (this.webhookSection === 'qbit' && (this.qbitInstances || []).length) {
            if (!this.qbitActivityInstanceId) this.qbitActivityInstanceId = this.qbitInstances[0].id;
            this.loadQbitWebhookEvents(this.qbitActivityInstanceId);
          }
          // Side-effects (loadWebhookSetupPage / loadWebhookRules)
          // deferred to _dispatchPageMountEffects after loadConfig
          // resolves — restoreFromHash fires during init BEFORE
          // this.instances is populated, so iterating it here would
          // wipe webhookConfigs. The post-loadConfig dispatcher
          // re-fires the same side-effects with full data context.
        } else if (page === 'settings') {
          this.currentPage = 'settings';
          if (parts[1] && validSettings.includes(parts[1])) this.section = parts[1];
        }
        // One Radarr / Sonarr choice for every page: the link names the
        // type for its own page only. Before the config has loaded
        // (first paint) init() does this instead.
        if ((this.instances || []).length) {
          this.syncAppTypes();
          // Pick the instance the way a sidebar click does, so back /
          // forward never lands on a page with nothing picked.
          if (this.currentPage === 'scan' && !this.scanInstanceId) {
            this.initScan();
            if (this.scanSection === 'groups') this.loadGroups();
          }
          if (this.currentPage === 'webhooks') this.setWebhookSection(this.webhookSection);
        }
        if (this.currentPage === 'settings' && this.section === 'instances' && (this.instances || []).length) this.loadConnectionsPage();
        if (this.currentPage === 'scan' && this.scanSection === 'run') this.loadRulesPage();
        // A link or reload straight to History loads the list, the same
        // as a sidebar click does.
        if (this.currentPage === 'scan' && this.scanSection === 'history') this.loadScanHistory();
        if (this.currentPage === 'settings' && this.section === 'qbit') this.loadQbitInstances();
        if (this.currentPage === 'settings' && this.section === 'apps') this.loadAppConns();
        if (this.currentPage === 'settings' && this.section === 'plex') { this.loadPlexInstances(); this.loadConnectionUsage(); }
        // Mirror localStorage so a refresh without the hash also lands
        // back here — both surfaces stay aligned.
        localStorage.setItem('resolvarr-page', this.currentPage);
        if (this.section) localStorage.setItem('resolvarr-settings-section', this.section);
        if (this.scanSection) localStorage.setItem('resolvarr-scan-section', this.scanSection);
        if (this.scanAppType) localStorage.setItem('resolvarr-scan-app-type', this.scanAppType);
        if (this.tagsAppType) localStorage.setItem('resolvarr-tags-app-type', this.tagsAppType);
        if (this.webhookAppType) localStorage.setItem('resolvarr-webhook-app-type', this.webhookAppType);
        if (this.groupsSection) localStorage.setItem('resolvarr-groups-section', this.groupsSection);
        this._openWaitingResult();
        return true;
      } finally {
        this._navSkipPush = false;
      }
    },

  };
}
