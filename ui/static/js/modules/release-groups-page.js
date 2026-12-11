// resolvarr UI: the Release groups table
//
// Search, filter chips and totals over the group list, and per group the
// change the last Tag run made (from /api/instances/{id}/release-groups/
// last-run, written by every Apply Tag run). Edit and Delete sit in a
// small menu per row.
//
// Composed into the Alpine root via { ...appReleaseGroupsPageModule() } in app().
function appReleaseGroupsPageModule() {
  return {
    rgQuery: '',
    rgFilter: 'all',     // all | on | off | empty | changed
    rgMenuOpen: '',      // id of the group whose menu is open
    rgLastRun: null,     // { at, secondaryInstanceId, groups[] } or null
    rgLastRunFor: '',    // instance id rgLastRun belongs to

    async rgLoadLastRun() {
      const id = this.scanInstanceId;
      if (!id) { this.rgLastRun = null; this.rgLastRunFor = ''; return; }
      try {
        const r = await this.apiFetch('/api/instances/' + encodeURIComponent(id) + '/release-groups/last-run');
        const d = r.ok ? await r.json() : {};
        if (this.scanInstanceId !== id) return;
        this.rgLastRun = d && d.at ? d : null;
        this.rgLastRunFor = id;
      } catch (e) {
        if (this.scanInstanceId === id) { this.rgLastRun = null; this.rgLastRunFor = id; }
      }
    },

    // { added, removed } from the last Tag run that covered this group's
    // tag, or null when none did (or it mirrored to another instance).
    rgChange(g, which) {
      const run = this.rgLastRunFor === this.scanInstanceId ? this.rgLastRun : null;
      if (!run) return null;
      const s = (run.groups || []).find(x => x.tag === g.tag);
      if (!s) return null;
      if (which === 'secondary') {
        const sec = this.secondaryInstanceForGroups();
        if (!sec || s.secondaryInstanceId !== sec.id) return null;
      }
      return which === 'secondary'
        ? { added: s.secondaryAdded || 0, removed: s.secondaryRemoved || 0 }
        : { added: s.added || 0, removed: s.removed || 0 };
    },
    rgChangeParts(g, which) {
      const c = this.rgChange(g, which);
      if (!c) return [];
      const out = [];
      if (c.added) out.push({ cls: 'rg-up', text: '+' + c.added });
      if (c.removed) out.push({ cls: 'rg-down', text: '-' + c.removed });
      return out;
    },
    rgChangeTitle(g, which) {
      const c = this.rgChange(g, which);
      if (!c) return '';
      const s = ((this.rgLastRun || {}).groups || []).find(x => x.tag === g.tag);
      const when = s && s.at ? ' (' + new Date(s.at).toLocaleString() + ')' : '';
      return 'Last Tag run' + when + ': ' + c.added + ' added, ' + c.removed + ' removed';
    },
    rgHasChange(g) {
      const a = this.rgChange(g, 'primary'), b = this.rgChange(g, 'secondary');
      return !!((a && (a.added || a.removed)) || (b && (b.added || b.removed)));
    },

    rgRows() { return this.rgRowsFor(this.rgFilter, this.rgQuery); },
    rgRowsFor(f, query) {
      const q = (query || '').trim().toLowerCase();
      return this.groupsFilteredByInstanceType().filter(g => {
        if (q && ![g.display, g.search, g.tag].some(v => (v || '').toLowerCase().includes(q))) return false;
        if (f === 'on') return g.enabled;
        if (f === 'off') return !g.enabled;
        if (f === 'empty') return g.enabled && this.scanInstanceId && !this.tagCountsLoading.primary && !this.tagCountsError.primary && this.groupTagCount(g, 'primary') === 0;
        if (f === 'changed') return this.rgHasChange(g);
        return true;
      });
    },
    rgFilterCount(f) { return this.rgRowsFor(f, '').length; },

    // Shown when the tag counts could not be read, so a 0 is never a guess.
    rgCountErrorText() {
      const parts = [];
      const p = this.activeInstance(), s = this.secondaryInstanceForGroups();
      if (this.tagCountsError.primary && p) parts.push(p.name + ' (' + this.tagCountsError.primary + ')');
      if (this.tagCountsError.secondary && s) parts.push(s.name + ' (' + this.tagCountsError.secondary + ')');
      return "Couldn't read the tags from " + parts.join(' and ') + ', so the counts are unknown.';
    },

    // Movies with a group tag, per instance. A tag two groups share is
    // counted once.
    rgTotalTagged(which) {
      const seen = new Set();
      let n = 0;
      for (const g of this.groupsFilteredByInstanceType()) {
        const t = (g.tag || '').toLowerCase();
        if (seen.has(t)) continue;
        seen.add(t);
        n += this.groupTagCount(g, which);
      }
      return n;
    },

    // The "looks for → tag" line, only when it says more than the name.
    rgShowMatch(g) {
      const d = (g.display || '').toLowerCase();
      return (g.search || '').toLowerCase() !== d || (g.tag || '').toLowerCase() !== d;
    },

    rgLastRunText() {
      const run = this.rgLastRunFor === this.scanInstanceId ? this.rgLastRun : null;
      if (!run) return 'The change column fills in after the first Tag run that applies.';
      return 'Change from the last Tag run, ' + new Date(run.at).toLocaleString() + '. Hover a change for its date.';
    },
  };
}
