// resolvarr UI: the Release groups table
//
// Search, filter chips and totals over the group list. Per group and
// instance: movies from the group, movies with the tag, and the change the
// last Tag run made (from /api/instances/{id}/release-groups/
// last-run, written by every Apply Tag run). Edit and Delete sit in a
// small menu per row. Ticked rows can be switched on, paused or deleted
// together (POST /api/groups/bulk).
//
// Composed into the Alpine root via { ...appReleaseGroupsPageModule() } in app().
function appReleaseGroupsPageModule() {
  return {
    rgQuery: '',
    rgFilter: 'all',     // all | on | off | missing | empty | changed
    rgMenuOpen: '',      // id of the group whose menu is open

    // What each instance of the type on screen has, by instance id:
    //   tags     tag label (lower case) -> { id, count }
    //   tagsErr  why the tags could not be read ('' when they were)
    //   library  group id -> movies with a file from the group
    //   fits     group id -> those that qualify for the group's tag; with
    //            from set, those that qualify in that instance
    //   from     name of the instance the tags are copied from, or ''
    //   fromBy   row id -> that name, when there is more than one
    //   own      with from: ids of rows whose tag is set here, not copied
    //   missing  group id -> those that qualify but do not have it
    //   total    movies from any of the groups, each counted once
    //   libErr   true when the four above could not be read
    //   run      the last Tag run started on this instance, or null
    // null = not read yet. The old numbers stay until new ones arrive.
    rgData: {},

    // Every instance keeps its place in the table, whichever one was
    // picked last for a run.
    rgInsts() {
      return this.scanAvailableInstances();
    },
    // Dragging an instance's name in the table head onto another one puts
    // it there.
    rgDrag: '',     // id being dragged
    rgDragOver: '', // id it is held over
    rgDragStart(inst, ev) {
      this.rgDrag = inst.id;
      ev.dataTransfer.effectAllowed = 'move';
      ev.dataTransfer.setData('text/plain', inst.name);
    },
    rgDrop(target) {
      const insts = this.rgInsts(), from = insts.find(i => i.id === this.rgDrag);
      this.rgDrag = this.rgDragOver = '';
      if (from && from.id !== target.id) this.instMoveTo(from, insts.findIndex(i => i.id === target.id));
    },
    rgOf(inst) {
      return (inst && this.rgData[inst.id]) || { tags: null, tagsErr: '', library: null, fits: null, missing: null, total: 0, shared: [], from: '', fromBy: {}, own: [], libErr: false, run: null };
    },
    _rgSet(inst, values) {
      this.rgData = { ...this.rgData, [inst.id]: { ...this.rgOf(inst), ...values } };
    },

    // Reads tags, library and last run for every instance shown. Only the
    // newest call may write, so a late answer never replaces a newer one.
    async loadGroupTagCounts() {
      const seq = this._rgTagSeq = (this._rgTagSeq || 0) + 1;
      const insts = this.rgInsts();
      this.rgLoadMatches();
      await Promise.all(insts.flatMap(inst => {
        const base = '/api/instances/' + encodeURIComponent(inst.id);
        const tags = async () => {
          try {
            const r = await this.apiFetch(base + '/tags');
            const d = await r.json().catch(() => null);
            if (!r.ok) throw new Error((d && d.error) || 'HTTP ' + r.status);
            const map = {};
            for (const t of (d || [])) map[(t.label || '').toLowerCase()] = { id: t.id, count: t.usageCount || 0 };
            if (seq === this._rgTagSeq) this._rgSet(inst, { tags: map, tagsErr: '' });
          } catch (e) {
            if (seq === this._rgTagSeq) this._rgSet(inst, { tags: null, tagsErr: (e && e.message) || 'no answer' });
          }
        };
        const run = async () => {
          let d = null;
          try {
            const r = await this.apiFetch(base + '/release-groups/last-run');
            if (r.ok) d = await r.json();
          } catch (e) { /* no change shown */ }
          if (seq === this._rgTagSeq) this._rgSet(inst, { run: d && d.groups ? d : null });
        };
        return [tags(), run()];
      }));
    },
    // The library numbers alone: also read again when the filters change.
    async rgLoadMatches() {
      const seq = this._rgMatchSeq = (this._rgMatchSeq || 0) + 1;
      // The tag picked in Scan and tag, also when it was only previewed.
      let picked = '';
      try {
        const last = JSON.parse(localStorage.getItem('resolvarr-scan-tag') || '{}') || {};
        if (last.filterOn) picked = last.filterTag || '';
      } catch (e) { /* private mode */ }
      // While a result is on the page, the table counts the way that run
      // did. Otherwise the rules say which instance copies from which.
      const res = this.scanResults.tag && !this.isHistoricalForAction('tag') ? this.scanResults.tag : null;
      const ran = (res && res.instance && res.instance.id) || '';
      const copied = (res && res.mirrorInstance && res.mirrorInstance.id) || '';
      const stats = (res && res.groupStats) || [];
      const ranGroups = stats.some(s => s.groupId) ? '1' : '';
      // Groups that are on but not in the result: the rule left them out.
      const tagged = new Set(stats.map(s => (s.tag || '').toLowerCase()));
      const skipped = ranGroups ? this.groupsFilteredByInstanceType().filter(g => g.enabled && !tagged.has((g.tag || '').toLowerCase())).map(g => g.tag).join(',') : '';
      const ranTag = (stats.find(s => !s.groupId) || {}).tag || '';
      await Promise.all(this.rgInsts().filter(i => i.type === 'radarr').map(async inst => {
        let d = null;
        try {
          const r = await this.apiFetch('/api/instances/' + encodeURIComponent(inst.id) + '/release-groups/matches?' + new URLSearchParams({
            tag: picked, from: inst.id === ran ? 'none' : (inst.id === copied ? ran : ''), ranGroups, skipped, ranTag,
          }));
          if (r.ok) d = await r.json();
        } catch (e) { /* shown as ? */ }
        // The one tags for everything get the same numbers as a group,
        // under their own id.
        for (const s of (d && d.shared) || []) {
          const id = 'shared:' + s.tag;
          d.library[id] = d.files; d.matches[id] = s.matches; d.missing[id] = s.missing;
        }
        if (seq === this._rgMatchSeq) this._rgSet(inst, {
          shared: d ? (d.shared || []) : this.rgOf(inst).shared, from: d ? (d.from || '') : this.rgOf(inst).from, fromBy: d ? (d.fromBy || {}) : this.rgOf(inst).fromBy,
          own: d ? [...(d.own || []), ...(d.shared || []).filter(s => s.own).map(s => 'shared:' + s.tag)] : this.rgOf(inst).own, library: d ? (d.library || {}) : null, fits: d ? (d.matches || {}) : null, missing: d ? (d.missing || {}) : null, total: d ? (d.total || 0) : 0, libErr: !d });
      }));
    },

    // One tag for everything that passes the filters, such as lossless-web:
    // shown as a row above the groups, whatever the sort.
    rgSharedRows() {
      const tags = [...new Set(this.rgInsts().flatMap(i => this.rgOf(i).shared.map(s => s.tag)))].sort();
      return tags.map(t => ({ id: 'shared:' + t, tag: t, display: t, search: t, mode: 'filtered', enabled: true, shared: true }));
    },
    rgSharedFor(f, query) {
      const q = (query || '').trim().toLowerCase();
      return this.rgSharedRows().filter(g => (!q || g.tag.includes(q)) &&
        (f === 'all' || (f === 'missing' && this.rgInsts().some(i => this.rgUntagged(g, i) > 0)) || (f === 'changed' && this.rgHasChange(g))));
    },
    rgTableRows() {
      return [...this.rgSharedFor(this.rgFilter, this.rgQuery), ...this.rgRows()];
    },

    // Movies with the group's tag in this instance; 0 while not known.
    groupTagCount(g, inst) {
      const e = (this.rgOf(inst).tags || {})[(g.tag || '').toLowerCase()];
      return e ? e.count : 0;
    },
    groupTagId(g, inst) {
      const e = (this.rgOf(inst).tags || {})[(g.tag || '').toLowerCase()];
      return e ? e.id : null;
    },
    // Where this row's tag is copied from in this instance, or ''.
    rgFrom(g, inst) {
      const d = this.rgOf(inst);
      return d.from && !d.own.includes(g.id) ? (d.fromBy[g.id] || d.from) : '';
    },
    // The arrow between two columns: which way tags are copied between this
    // instance and the one to its left. '' when they are not.
    rgArrow(inst) {
      const insts = this.rgInsts(), left = insts[insts.findIndex(i => i.id === inst.id) - 1];
      if (!left) return '';
      if (this.rgOf(inst).from === left.name) return 'right';
      return this.rgOf(left).from === inst.name ? 'left' : '';
    },
    // The same when the instances are below each other: a mark by the one
    // that gets the tags, coming from above or below.
    rgArrowStacked(inst) {
      const from = this.rgOf(inst).from, insts = this.rgInsts();
      if (!from) return '';
      return insts.findIndex(i => i.name === from) > insts.findIndex(i => i.id === inst.id) ? '↱' : '↳';
    },
    rgArrowTitle(inst) {
      const to = this.rgArrow(inst) === 'left' ? this.rgInsts().find(i => this.rgOf(i).from === inst.name) : inst;
      return to && this.rgOf(to).from ? 'Tags copied from ' + this.rgOf(to).from + ' to ' + to.name : '';
    },
    // Every tag here is copied: how many movies here are from a group then
    // says nothing about the tags, so that column is left out.
    rgCopyOnly(inst) {
      const d = this.rgOf(inst);
      return !!d.from && d.own.length === 0;
    },
    // Width of the columns of each instance, on a wide screen.
    rgPairCols() {
      return this.rgInsts().map(i => this.rgCopyOnly(i) ? '190px' : '270px').join(' ') || '270px';
    },
    rgLibrary(g, inst) { return (this.rgOf(inst).library || {})[g.id] || 0; },
    rgFits(g, inst) { return (this.rgOf(inst).fits || {})[g.id] || 0; },

    // What a cell shows: the number, … while it loads, ? when it failed.
    rgTagText(g, inst) {
      const d = this.rgOf(inst);
      return d.tags ? String(this.groupTagCount(g, inst)) : (d.tagsErr ? '?' : '…');
    },
    rgLibraryText(g, inst) {
      const d = this.rgOf(inst);
      // A group added just now is not in the numbers yet.
      if (d.library && g.id in d.library) return String(d.library[g.id]);
      // One tag for everything that is not in use in this instance.
      if (d.library && g.shared) return '-';
      return d.libErr ? '?' : '…';
    },
    // '-' for a Simple group (it does not use the filters) and for a tag
    // that is not copied to an instance that gets others copied.
    rgFitsText(g, inst) {
      const t = this.rgLibraryText(g, inst);
      if (!/^\d/.test(t)) return t;
      const from = this.rgFrom(g, inst);
      return (from ? !(g.id in (this.rgOf(inst).fits || {})) : g.mode === 'simple') ? '-' : String(this.rgFits(g, inst));
    },
    rgLibraryTitle(g, inst) {
      const d = this.rgOf(inst);
      if (!d.library || !(g.id in d.library)) return d.libErr ? "Couldn't count the movies in " + inst.name : '';
      const all = this.rgLibrary(g, inst);
      return all + (all === 1 ? ' movie' : ' movies') + (g.shared ? ' with a file' : ' from ' + g.display) + ' in ' + inst.name;
    },
    rgFitsTitle(g, inst) {
      const t = this.rgFitsText(g, inst);
      const from = this.rgFrom(g, inst);
      if (t === '-' && from) return 'This tag is not copied to ' + inst.name + '.';
      if (t === '-' && g.shared) return 'Not used in ' + inst.name;
      if (t === '-') return 'Simple group: every movie gets the tag, the filters are not used.';
      if (!/^\d/.test(t)) return this.rgLibraryTitle(g, inst);
      const all = this.rgLibrary(g, inst), n = this.rgFits(g, inst);
      if (from) {
        return n + (n === 1 ? ' movie' : ' movies') + ' in ' + inst.name + (g.enabled ? ' should have' : ' would get') + ' the tag ' + g.tag + (g.enabled ? '' : ' if the group was on') + ': the file in ' + from +
          (g.shared ? '' : ' is from ' + g.display) + (g.mode === 'simple' ? '' : (g.shared ? ' passes the filters' : ' and passes the filters')) + '.';
      }
      const rule = g.shared && (this.rgOf(inst).shared.find(s => s.tag === g.tag) || {}).rule;
      return n + ' of ' + all + (all === 1 ? ' movie' : ' movies') + (g.shared ? '' : ' from ' + g.display) + (n === 1 ? ' passes' : ' pass') + (rule ? ' the filters of the rule ' + rule : ' your quality and audio filters') + '. Only ' + (n === 1 ? 'that one gets' : 'those get') + ' the tag ' + g.tag + '.';
    },
    rgTagTitle(g, inst) {
      const d = this.rgOf(inst);
      if (!d.tags) return d.tagsErr ? "Couldn't read the tags from " + inst.name : '';
      const n = this.groupTagCount(g, inst), left = this.rgUntagged(g, inst);
      let t = n + (n === 1 ? ' movie has' : ' movies have') + ' the tag ' + g.tag + ' in ' + inst.name + '.';
      if (this.rgOf(inst).library && !this.rgFrom(g, inst) && n > this.rgLibrary(g, inst)) t += ' Some have it without a file from this group here, for example because the tag was copied from another instance.';
      if (!g.enabled) t += ' The group is off, so nothing more is tagged.';
      else if (left && this.rgFrom(g, inst)) t += ' ' + left + ' more should have it.';
      else if (left) t += ' ' + left + ' more ' + (g.mode === 'simple' ? 'could have it.' : (left === 1 ? 'passes' : 'pass') + ' your filters.');
      return t;
    },
    // Movies that qualify but do not have the tag yet.
    rgUntagged(g, inst) {
      return (this.rgOf(inst).missing || {})[g.id] || 0;
    },
    // What the newest Tag run did to this group's tag in this instance:
    // a run started there, or one that copied its tags there. null when
    // there was none.
    rgChange(g, inst) {
      let best = null;
      for (const from of this.rgInsts()) {
        const run = this.rgOf(from).run;
        const s = run && (run.groups || []).find(x => x.tag === g.tag);
        if (!s) continue;
        const own = from.id === inst.id;
        if (!own && s.secondaryInstanceId !== inst.id) continue;
        const c = { at: s.at || run.at, added: (own ? s.added : s.secondaryAdded) || 0, removed: (own ? s.removed : s.secondaryRemoved) || 0 };
        if (!best || new Date(c.at) > new Date(best.at)) best = c;
      }
      return best;
    },
    // The preview shown on the page, or null. Saved results do not count.
    rgPreview() {
      const r = this.scanResults.tag;
      return r && r.mode === 'preview' && r.instance && r.groupStats && !this.isHistoricalForAction('tag') ? r : null;
    },
    // What applying that preview would do to this group's tag here.
    rgPlan(g, inst) {
      const r = this.rgPreview();
      const s = r && r.groupStats.find(x => x.tag === g.tag);
      if (!s) return null;
      if (r.instance.id === inst.id) return { added: s.added || 0, removed: s.removed || 0, tagged: s.tagged || 0 };
      if (r.mirrorInstance && r.mirrorInstance.id === inst.id) return { added: s.secondaryAdded || 0, removed: s.secondaryRemoved || 0, tagged: s.secondaryTagged || 0 };
      return null;
    },
    rgChangeParts(g, inst) {
      if (this.rgPreview()) {
        const p = this.rgPlan(g, inst) || {};
        return [p.added && { cls: 'rg-up', text: '+' + p.added + ' to add' }, p.removed && { cls: 'rg-down', text: '-' + p.removed + ' to remove' }].filter(Boolean);
      }
      const c = this.rgChange(g, inst);
      if (!c) return [];
      const out = [];
      if (c.added) out.push({ cls: 'rg-up', text: '+' + c.added });
      if (c.removed) out.push({ cls: 'rg-down', text: '-' + c.removed });
      return out;
    },
    rgChangeTitle(g, inst) {
      if (this.rgPreview()) {
        const p = this.rgPlan(g, inst);
        return p ? 'Apply would add ' + p.added + ' and remove ' + p.removed + '. Then ' + p.tagged + (p.tagged === 1 ? ' movie has' : ' movies have') + ' the tag.' : '';
      }
      const c = this.rgChange(g, inst);
      return c ? 'Done by the run ' + this.formatDate(c.at) + ': ' + c.added + ' added, ' + c.removed + ' removed. The number above already includes this.' : '';
    },
    rgHasChange(g) {
      return this.rgInsts().some(i => this.rgChangeParts(g, i).length > 0);
    },

    // Sort: by name (A to Z) or by a count in one of the instances (most
    // first). Clicking the same column again turns the order around.
    // Kept in the browser so the page opens the way it was left.
    rgSort: (() => { try { return JSON.parse(localStorage.getItem('resolvarr-rg-sort')) || { key: 'name', dir: 'asc' }; } catch (e) { return { key: 'name', dir: 'asc' }; } })(),
    rgSetSort(key) {
      if (this.rgSort.key === key) this.rgSort = { key, dir: this.rgSort.dir === 'asc' ? 'desc' : 'asc' };
      else this.rgSort = { key, dir: key === 'name' ? 'asc' : 'desc' };
      try { localStorage.setItem('resolvarr-rg-sort', JSON.stringify(this.rgSort)); } catch (e) { /* private mode */ }
    },
    rgSortMark(key) {
      const k = this.rgSort.key;
      if (key === 'name' && k !== 'name' && !this.rgInsts().some(i => ['library:', 'fits:', 'tagged:'].some(c => k === c + i.id && !(c === 'library:' && this.rgCopyOnly(i))))) return ' ▲';
      return k === key ? (this.rgSort.dir === 'asc' ? ' ▲' : ' ▼') : '';
    },
    rgRows() {
      const rows = this.rgRowsFor(this.rgFilter, this.rgQuery);
      let { key, dir } = this.rgSort;
      const name = g => (g.display || g.tag || '').toLowerCase();
      const byName = (a, b) => name(a).localeCompare(name(b), undefined, { numeric: true });
      let cmp = byName;
      // 'library:', 'fits:' or 'tagged:' + instance id
      const at = key.indexOf(':');
      const inst = at > 0 ? this.rgInsts().find(i => i.id === key.slice(at + 1) && !(key.startsWith('library:') && this.rgCopyOnly(i))) : null;
      if (inst) {
        const n = key.startsWith('library:') ? g => this.rgLibrary(g, inst) : key.startsWith('fits:') ? g => this.rgFitsText(g, inst) === '-' ? -1 : this.rgFits(g, inst) : g => this.groupTagCount(g, inst);
        cmp = (a, b) => (n(a) - n(b)) || (dir === 'asc' ? byName(a, b) : byName(b, a));
      }
      // Sorted by an instance that is gone: back to names, A to Z.
      if (!inst && key !== 'name') dir = 'asc';
      rows.sort(cmp);
      return dir === 'desc' ? rows.reverse() : rows;
    },
    rgRowsFor(f, query) {
      const q = (query || '').trim().toLowerCase();
      return this.groupsFilteredByInstanceType().filter(g => {
        if (q && ![g.display, g.search, g.tag].some(v => (v || '').toLowerCase().includes(q))) return false;
        if (f === 'on') return g.enabled;
        if (f === 'off') return !g.enabled;
        if (f === 'missing') return g.enabled && this.rgInsts().some(i => this.rgUntagged(g, i) > 0);
        if (f === 'empty') return this.rgInsts().length > 0 && this.rgInsts().every(i => this.rgCopyOnly(i) || (this.rgOf(i).library || {})[g.id] === 0);
        if (f === 'changed') return this.rgHasChange(g);
        return true;
      });
    },
    // Ticked groups. Only groups for the instance type on screen count, so
    // a tick left from the other type is never acted on.
    rgTicked: new Set(),
    rgBulkBusy: false,
    rgBulkDeleteList: null, // groups in the delete dialog; null = closed

    rgTickedGroups() {
      return this.groupsFilteredByInstanceType().filter(g => this.rgTicked.has(g.id));
    },
    rgTickedHidden() {
      const shown = new Set(this.rgRows().map(g => g.id));
      return this.rgTickedGroups().filter(g => !shown.has(g.id)).length;
    },
    rgTick(id, on) {
      const next = new Set(this.rgTicked);
      if (on) next.add(id); else next.delete(id);
      this.rgTicked = next;
    },
    rgAllTicked() {
      const rows = this.rgRows();
      return rows.length > 0 && rows.every(g => this.rgTicked.has(g.id));
    },
    rgTickShown(on) {
      const next = new Set(this.rgTicked);
      for (const g of this.rgRows()) { if (on) next.add(g.id); else next.delete(g.id); }
      this.rgTicked = next;
    },
    rgAskBulkDelete() {
      const list = this.rgTickedGroups();
      if (list.length) this.rgBulkDeleteList = list;
    },
    async rgBulk(action) {
      const list = action === 'delete' ? (this.rgBulkDeleteList || []) : this.rgTickedGroups();
      if (!list.length || this.rgBulkBusy) return;
      this.rgBulkBusy = true;
      try {
        const r = await this.apiFetch('/api/groups/bulk', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ ids: list.map(g => g.id), action }),
        });
        const d = await r.json().catch(() => ({}));
        if (!r.ok) throw new Error(d.error || 'HTTP ' + r.status);
        await this.loadGroups();
        this.rgTicked = new Set();
        this.rgBulkDeleteList = null;
        const what = { enable: 'switched on', disable: 'paused', delete: 'deleted' }[action];
        this.showToast(d.changed + (d.changed === 1 ? ' group ' : ' groups ') + what, 'success');
      } catch (e) {
        this.showToast('Could not change the groups: ' + e.message, 'error');
        // The list may have changed elsewhere: show it as it is now.
        await this.loadGroups();
        if (this.rgBulkDeleteList) {
          const left = this.rgBulkDeleteList.filter(g => this.groups.some(x => x.id === g.id));
          this.rgBulkDeleteList = left.length ? left : null;
        }
      } finally {
        this.rgBulkBusy = false;
      }
    },
    rgFilterCount(f) { return this.rgRowsFor(f, '').length + (f === 'all' ? 0 : this.rgSharedFor(f, '').length); },

    // Shown when the tag counts could not be read, so a 0 is never a guess.
    rgCountErrorText() {
      const names = (list, why) => list.map(i => i.name + (why ? ' (' + this.rgOf(i).tagsErr + ')' : '')).join(' and ');
      const tags = this.rgInsts().filter(i => this.rgOf(i).tagsErr);
      const lib = this.rgInsts().filter(i => this.rgOf(i).libErr && !this.rgOf(i).tagsErr);
      const out = [];
      if (tags.length) out.push("Couldn't read the tags from " + names(tags, true) + '.');
      if (lib.length) out.push("Couldn't count the movies in " + names(lib, false) + '.');
      return out.join(' ');
    },

    // Movies with a group tag, per instance. A tag two groups share is
    // counted once.
    rgTotalTagged(inst) {
      const seen = new Set();
      let n = 0;
      for (const g of this.groupsFilteredByInstanceType()) {
        const t = (g.tag || '').toLowerCase();
        if (seen.has(t)) continue;
        seen.add(t);
        n += this.groupTagCount(g, inst);
      }
      return n;
    },

    // The "looks for → tag" line, only when it says more than the name.
    rgShowMatch(g) {
      if (g.shared) return false;
      const d = (g.display || '').toLowerCase();
      return (g.search || '').toLowerCase() !== d || (g.tag || '').toLowerCase() !== d;
    },

    rgLastRunText() {
      if (this.rgPreview()) return 'Preview: the numbers under Tagged show what Apply would add and remove. Nothing is changed yet.';
      return this.rgInsts().some(i => this.rgOf(i).run)
        ? '+ and - are tags the last real run added and took off, already counted in Tagged. Hover for the date. A preview changes nothing here.' : '';
    },
  };
}
