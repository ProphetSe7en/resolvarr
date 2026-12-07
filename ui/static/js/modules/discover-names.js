// resolvarr UI: Discover verdicts per app type.
// Composed via { ...appDiscoverNames() } in app(); methods bind `this` to the Alpine component.
//
// Discover flags names over 20 characters as "looks like a message".
// The user marks each one: "It's a message" puts it on the ignore list,
// "It's a group" clears the flag. "Ignore" does the same for any other
// name. The server stores the lists per app type, leaves ignored names
// out of the next Discover run and never adds a flagged name on its own.
function appDiscoverNames() {
  return {
    discoverNames: { appType: '', ignored: [], confirmed: [] },
    discoverNamesBusy: false,
    discoverFilter: 'new',   // 'new' | 'known' | 'message' | 'ignored'

    // Called from the result window's x-effect when a result opens.
    async loadDiscoverNames(appType) {
      if (!appType) {
        if (this.discoverFilter === 'known') this.discoverFilter = 'new';
        return;
      }
      // A verdict saved while this load is in flight wins: drop the
      // older answer instead of overwriting the newer lists.
      const token = (this._discoverNamesToken = (this._discoverNamesToken || 0) + 1);
      let data;
      try {
        const resp = await this.apiFetch('/api/discover/names/' + encodeURIComponent(appType));
        if (!resp.ok) throw new Error(await resp.text());
        data = await resp.json();
      } catch (e) {
        data = { appType: appType, ignored: [], confirmed: [] };
      }
      if (token !== this._discoverNamesToken) return;
      this.discoverNames = data;
      // Open on the list that has rows.
      const rows = (this.scanResults.discover && this.scanResults.discover.discovered) || [];
      const fresh = rows.filter(d => !d.looksLikeMessage && !d.known).length;
      const flagged = rows.filter(d => d.looksLikeMessage).length;
      const known = rows.filter(d => d.known).length;
      this.discoverFilter = fresh > 0 ? 'new' : (flagged > 0 ? 'message' : (known > 0 ? 'known' : 'new'));
    },

    discoverAppType() {
      const r = this.scanResults.discover;
      return (r && r.instance && r.instance.type) || '';
    },

    discoverMessageCount() {
      const rows = (this.scanResults.discover && this.scanResults.discover.discovered) || [];
      return rows.filter(d => d.looksLikeMessage).length;
    },

    // New groups: not flagged as a message and not already on the list.
    discoverNewCount() {
      const rows = (this.scanResults.discover && this.scanResults.discover.discovered) || [];
      return rows.filter(d => !d.looksLikeMessage && !d.known).length;
    },

    // Groups already on the Release groups list, listed when the run
    // asked for an overview ("Also list groups you already have").
    discoverKnownCount() {
      const rows = (this.scanResults.discover && this.scanResults.discover.discovered) || [];
      return rows.filter(d => d.known).length;
    },

    // Groups a rule run added. A saved result shows them as added.
    discoverAddedCount() {
      const rows = (this.scanResults.discover && this.scanResults.discover.discovered) || [];
      return rows.filter(d => d.added).length;
    },

    // New groups that can still be ticked and added.
    discoverAddableCount() {
      const rows = (this.scanResults.discover && this.scanResults.discover.discovered) || [];
      return rows.filter(d => !d.looksLikeMessage && !d.known && !d.added).length;
    },

    // Rows for the 'new' and 'message' filters; 'ignored' renders from
    // discoverNames.ignored instead.
    discoverRows() {
      const rows = (this.scanResults.discover && this.scanResults.discover.discovered) || [];
      if (this.discoverFilter === 'message') return rows.filter(d => d.looksLikeMessage);
      if (this.discoverFilter === 'known') return rows.filter(d => d.known);
      return rows.filter(d => !d.looksLikeMessage && !d.known);
    },

    // setDiscoverName stores one verdict and updates the open result:
    //   'ignored' takes the name out of the list,
    //   'group'   clears its flag so it can be added,
    //   'none'    (Include again) takes it off the ignore list.
    async setDiscoverName(name, status) {
      const appType = this.discoverAppType() || this.discoverNames.appType;
      if (!appType || !name || this.discoverNamesBusy) return;
      this.discoverNamesBusy = true;
      this._discoverNamesToken = (this._discoverNamesToken || 0) + 1;
      try {
        const resp = await this.apiFetch('/api/discover/names/' + encodeURIComponent(appType), {
          method: 'PUT',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ name: name, status: status }),
        });
        if (!resp.ok) throw new Error((await resp.text()) || ('HTTP ' + resp.status));
        this.discoverNames = await resp.json();
        const r = this.scanResults.discover;
        if (r && Array.isArray(r.discovered)) {
          if (status === 'ignored') {
            r.discovered = r.discovered.filter(d => d.search !== name);
            if (r.totals) {
              r.totals.discovered = r.discovered.length;
              r.totals.discoverIgnored = (r.totals.discoverIgnored || 0) + 1;
            }
            if (this.scanDiscoverSelected[name]) {
              const sel = { ...this.scanDiscoverSelected };
              delete sel[name];
              this.scanDiscoverSelected = sel;
            }
          } else if (status === 'group') {
            r.discovered = r.discovered.map(d => d.search === name ? { ...d, looksLikeMessage: false } : d);
          }
        }
        if (status === 'ignored') this.showToast(name + ' is ignored. Discover leaves it out from now on.', 'success');
        else if (status === 'group') this.showToast(name + ' is marked as a release group. You can add it now.', 'success');
        else this.showToast(name + ' is no longer ignored. It shows up again on the next Discover run.', 'success');
        // Back to the main list once the flagged list is empty.
        if (this.discoverFilter === 'message' && this.discoverMessageCount() === 0) this.discoverFilter = 'new';
      } catch (e) {
        this.showToast('Could not save: ' + e.message, 'error');
      } finally {
        this.discoverNamesBusy = false;
      }
    },
  };
}
