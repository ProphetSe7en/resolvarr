// resolvarr UI: tells an open page that a new version is running.
//
// After an update the container serves the new version, but a tab that
// was open before keeps running the old page against the new server.
// The page remembers the version it was loaded with and asks the server
// again every few minutes and when the tab is shown. When they differ, a
// bar at the top offers Reload. It never reloads by itself, so a rule
// being edited is not lost.
//
// Composed into the Alpine root via { ...appVersionCheckModule() } in app().
function appVersionCheckModule() {
  return {
    // The version this page was loaded with. Empty until the check starts.
    loadedVersion: '',
    // The version the server runs now, when it differs from loadedVersion.
    newVersion: '',
    _versionCheckedAt: 0,
    _versionTimer: null,

    // version is the one the server wrote into the page (data-version on
    // <body>), so it is the version of the code this page runs. init()
    // can run twice; the timer and listener are set up once.
    startVersionCheck(version) {
      if (!version || this._versionTimer) return;
      this.loadedVersion = version;
      this._versionTimer = setInterval(() => this.checkVersion(), 5 * 60 * 1000);
      document.addEventListener('visibilitychange', () => {
        if (document.visibilityState === 'visible') this.checkVersion();
      });
    },

    async checkVersion() {
      if (!this.loadedVersion || this.newVersion || document.visibilityState === 'hidden') return;
      // A tab switched back and forth asks at most once a minute.
      const now = Date.now();
      if (now - this._versionCheckedAt < 60 * 1000) return;
      this._versionCheckedAt = now;
      try {
        // A check in the background never sends the user to the login page.
        const r = await this.apiFetch('/api/version', { cache: 'no-store', headers: { 'X-Skip-Login-Redirect': '1' } });
        if (!r.ok) return;
        const d = await r.json();
        if (d.version && d.version !== this.loadedVersion) this.newVersion = d.version;
      } catch {
        // The server is restarting or unreachable: ask again next time.
      }
    },

    reloadForNewVersion() {
      window.location.reload();
    },
  };
}
