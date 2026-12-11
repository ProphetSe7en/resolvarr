// resolvarr UI: Tag inventory page: tabs, tag-name search, "Set by",
// saved filters and the compare-instances table.
//
// The tag list, selection, rename, delete and the item-level compare live
// in tag-search.js; this module adds the page around them. Composed into
// the Alpine root via { ...appTagInventoryPage() } in app().
function appTagInventoryPage() {
  return {
    tagsTab: 'tags',        // 'tags' | 'find' | 'compare'
    tagsQuery: '',          // tag-name search on the Tags tab
    tagsSetBy: '',          // '' | 'resolvarr' | 'groups' | 'audio' | 'video' | 'dv' | 'other'
    tagsChip: 'all',        // 'all' | 'unused' | 'arr' | a saved filter id
    tagFilters: { radarr: null, sonarr: null }, // saved filters per app type (null = not loaded)
    tagFilterSaveOpen: false,
    tagFilterSaveName: '',
    tagFilterSaveError: '',
    tagFilterBusy: false,
    tagFilterMenu: '',      // id of the saved filter whose menu is open
    // Compare instances tab.
    invCmpTarget: '',
    invCmpTags: null,       // the other instance's tags, or null
    invCmpLoadedFor: '',    // "<this instance>|<other instance>" the list belongs to
    invCmpLoading: false,
    invCmpError: '',
    invCmpChip: 'diff',     // 'all' | 'diff' | 'onlyA' | 'onlyB' | 'same'
    invCmpQuery: '',

    // ---- Set by ----

    // Tag label (lower case) → what sets it, from the current settings:
    // release group tags of this app type, and the Audio, Video and Dolby
    // Vision tags with their prefix and own names. Anything else is
    // 'other' (another tool, older settings, a rule's own prefix).
    tagSetByMap() {
      const out = new Map();
      const add = (label, kind) => {
        const l = String(label || '').toLowerCase();
        if (l && !out.has(l)) out.set(l, kind);
      };
      const type = this.tagsAppType;
      for (const g of (this.groups || [])) {
        if ((g.type || 'radarr') === type) add(g.tag, 'groups');
      }
      const bucket = (b, vocab, kind) => {
        if (!b) return;
        const prefix = b.prefix || '';
        const labels = b.labels || {};
        for (const v of (vocab || [])) add(prefix + (labels[v] || v), kind);
      };
      const at = this.audioTags || {};
      bucket(at.audio, this.audioFullVocab ? this.audioFullVocab() : [], 'audio');
      const vt = this.videoTags || {};
      const vv = this.videoVocab || {};
      bucket(vt.resolution, vv.resolution, 'video');
      bucket(vt.codec, vv.codec, 'video');
      bucket(vt.hdr, vv.hdr, 'video');
      bucket(this.dvDetail, this.dvDetailVocab, 'dv');
      return out;
    },

    tagSetByLabel(kind) {
      return { groups: 'Release groups', audio: 'Audio', video: 'Video', dv: 'Dolby Vision', other: 'Other' }[kind] || 'Other';
    },

    // "Used in Radarr" text, for example "1 list, 2 indexers".
    tagUsedInText(t) {
      const u = (t && t.nonItemUsage) || {};
      const keys = Object.keys(u);
      if (!keys.length) return '';
      return keys.map(k => u[k] + ' ' + (u[k] === 1 ? k.replace(/s$/, '') : k).toLowerCase()).join(', ');
    },

    // ---- Matching ----

    // Tag-name search: words separated by spaces or commas, any of them
    // may match. A word without * matches anywhere in the name; with *
    // it is a pattern for the whole name (rg-*, *-old).
    tagNameMatches(label, search) {
      const words = String(search || '').toLowerCase().split(/[\s,]+/).filter(Boolean);
      if (!words.length) return true;
      const l = String(label || '').toLowerCase();
      return words.some(w => {
        if (!w.includes('*')) return l.includes(w);
        const re = new RegExp('^' + w.split('*').map(p => p.replace(/[.+?^${}()|[\]\\]/g, '\\$&')).join('.*') + '$');
        return re.test(l);
      });
    },

    _tagMatchesFilter(t, search, setBy, map) {
      if (!this.tagNameMatches(t.label, search)) return false;
      if (!setBy) return true;
      const kind = map.get(String(t.label).toLowerCase()) || 'other';
      if (setBy === 'resolvarr') return kind !== 'other';
      return kind === setBy;
    },

    _tagChipMatches(t, chip) {
      if (chip === 'unused') return (t.usageCount || 0) === 0;
      if (chip === 'arr') return Object.keys(t.nonItemUsage || {}).length > 0;
      return true;
    },

    // The rows on the Tags tab: sorted, each with its Set by and bar width.
    tagRows() {
      const map = this.tagSetByMap();
      const max = Math.max(1, ...this.tags.map(t => t.usageCount || 0));
      return this.sortedTags()
        .filter(t => this._tagChipMatches(t, this.tagsChip) && this._tagMatchesFilter(t, this.tagsQuery, this.tagsSetBy, map))
        .map(t => ({
          t,
          setBy: map.get(String(t.label).toLowerCase()) || 'other',
          bar: Math.max(1, Math.round(100 * (t.usageCount || 0) / max)),
          usedIn: this.tagUsedInText(t),
        }));
    },

    tagSummary() {
      const map = this.tagSetByMap();
      let resolvarr = 0, unused = 0, arr = 0;
      for (const t of this.tags) {
        if (map.has(String(t.label).toLowerCase())) resolvarr++;
        if ((t.usageCount || 0) === 0) unused++;
        if (Object.keys(t.nonItemUsage || {}).length) arr++;
      }
      return { total: this.tags.length, resolvarr, unused, arr };
    },

    // ---- Chips and saved filters ----

    savedTagFilters() {
      return this.tagFilters[this.tagsAppType] || [];
    },

    tagFilterCount(f) {
      const map = this.tagSetByMap();
      return this.tags.filter(t => this._tagMatchesFilter(t, f.search, f.setBy, map)).length;
    },

    pickTagChip(chip) {
      this.tagFilterMenu = '';
      this.tagFilterSaveOpen = false;
      if (chip === 'all' || chip === 'unused' || chip === 'arr') {
        // Built-in chips clear a saved filter's search.
        if (this.savedTagFilters().some(f => f.id === this.tagsChip)) {
          this.tagsQuery = '';
          this.tagsSetBy = '';
        }
        this.tagsChip = chip;
        return;
      }
      const f = this.savedTagFilters().find(x => x.id === chip);
      if (!f) return;
      if (this.tagsChip === chip) { this.pickTagChip('all'); return; }
      this.tagsChip = chip;
      this.tagsQuery = f.search || '';
      this.tagsSetBy = f.setBy || '';
    },

    // Typing or changing Set by leaves a saved filter once it no longer
    // matches what is on screen.
    onTagsQueryChange() {
      this.tagFilterSaveError = '';
      const f = this.savedTagFilters().find(x => x.id === this.tagsChip);
      if (f && ((f.search || '') !== this.tagsQuery.trim() || (f.setBy || '') !== this.tagsSetBy)) this.tagsChip = 'all';
    },

    tagFilterCanSave() {
      const q = this.tagsQuery.trim();
      if (!q && !this.tagsSetBy) return false;
      return !this.savedTagFilters().some(f => (f.search || '') === q && (f.setBy || '') === this.tagsSetBy);
    },

    openTagFilterSave() {
      this.tagFilterSaveOpen = true;
      this.tagFilterSaveError = '';
      const q = this.tagsQuery.trim();
      this.tagFilterSaveName = q ? q.slice(0, 40) : this.tagSetByLabel(this.tagsSetBy === 'resolvarr' ? '' : this.tagsSetBy);
      if (this.tagsSetBy === 'resolvarr' && !q) this.tagFilterSaveName = 'Set by resolvarr';
    },

    async loadTagFilters(appType, force) {
      if (appType !== 'radarr' && appType !== 'sonarr') return;
      if (this.tagFilters[appType] && !force) return;
      try {
        const r = await this.apiFetch('/api/tag-filters/' + appType);
        const d = await r.json();
        if (!r.ok) throw new Error(d.error || 'HTTP ' + r.status);
        this.tagFilters = { ...this.tagFilters, [appType]: d.filters || [] };
      } catch (e) {
        // The page works without them; the chips just stay empty.
        this.tagFilters = { ...this.tagFilters, [appType]: [] };
      }
    },

    async _putTagFilters(appType, list) {
      this.tagFilterBusy = true;
      try {
        const r = await this.apiFetch('/api/tag-filters/' + appType, {
          method: 'PUT',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ filters: list }),
        });
        const d = await r.json();
        if (!r.ok) throw new Error(d.error || 'HTTP ' + r.status);
        this.tagFilters = { ...this.tagFilters, [appType]: d.filters || [] };
        return true;
      } catch (e) {
        this.tagFilterSaveError = e.message;
        this.showToast('Could not save the filters: ' + e.message, 'error');
        return false;
      } finally {
        this.tagFilterBusy = false;
      }
    },

    async saveTagFilter() {
      const name = this.tagFilterSaveName.trim();
      if (!name) { this.tagFilterSaveError = 'Give the filter a name.'; return; }
      const appType = this.tagsAppType;
      const list = this.savedTagFilters();
      if (list.some(f => f.name.toLowerCase() === name.toLowerCase())) {
        this.tagFilterSaveError = 'There is already a filter with that name.';
        return;
      }
      const id = Date.now().toString(36) + Math.random().toString(36).slice(2, 6);
      const f = { id, name, search: this.tagsQuery.trim(), setBy: this.tagsSetBy };
      if (await this._putTagFilters(appType, [...list, f])) {
        this.tagFilterSaveOpen = false;
        if (this.tagsAppType === appType) this.tagsChip = id;
      }
    },

    async deleteTagFilter(f) {
      this.tagFilterMenu = '';
      const appType = this.tagsAppType;
      const list = this.savedTagFilters().filter(x => x.id !== f.id);
      if (await this._putTagFilters(appType, list) && this.tagsChip === f.id) this.tagsChip = 'all';
    },

    // ---- Selection ----

    tagRowsAllSelected() {
      const rows = this.tagRows();
      return rows.length > 0 && rows.every(r => this.tagsSelected.has(r.t.id));
    },

    toggleShownTags(checked) {
      const next = new Set(this.tagsSelected);
      for (const r of this.tagRows()) {
        if (checked) next.add(r.t.id); else next.delete(r.t.id);
      }
      this.tagsSelected = next;
      this.closeCompare();
    },

    clearTagSelection() {
      this.tagsSelected = new Set();
      this.closeCompare();
    },

    tagSelectionInfo() {
      const sel = this.tags.filter(t => this.tagsSelected.has(t.id));
      const shown = new Set(this.tagRows().map(r => r.t.id));
      const hidden = sel.filter(t => !shown.has(t.id)).length;
      const items = sel.reduce((n, t) => n + (t.usageCount || 0), 0);
      return { count: sel.length, items, hidden };
    },

    renameSelectedTags() {
      if (this.tagsSelected.size === 1) {
        const t = this.tags.find(x => this.tagsSelected.has(x.id));
        if (t) this.openRenameTag(t);
      } else if (this.tagsSelected.size > 1) {
        this.openBatchRename();
      }
    },

    compareSelectedTags() {
      if (this.compareOpen) { this.closeCompare(); return; }
      this.compareCrossInstanceTarget = '';
      this.toggleCompare();
    },

    // Row menu: compare one tag with the same name on another instance.
    compareTagAcross(t, instId) {
      this.tagMenuOpen = null;
      this.closeCompare();
      this.tagsSelected = new Set([t.id]);
      this.compareCrossInstanceTarget = instId;
      this.compareOpen = true;
      this.runCrossInstanceCompare(t.id, instId);
    },

    setTagsTab(tab) {
      if (this.tagsTab === tab) return;
      this.tagsTab = tab;
      this.tagMenuOpen = null;
      this.tagFilterMenu = '';
      this.closeCompare();
      if (tab === 'compare') this.invCmpEnsure();
    },

    // ---- Compare instances tab ----

    invCmpEnsure() {
      const cands = this.compareCrossInstanceCandidates();
      if (!cands.some(i => i.id === this.invCmpTarget)) this.invCmpTarget = cands[0] ? cands[0].id : '';
      if (this.invCmpTarget && this.invCmpLoadedFor !== this.tagsInstanceId + '|' + this.invCmpTarget) this.loadInvCmp();
    },

    async loadInvCmp() {
      const a = this.tagsInstanceId, b = this.invCmpTarget;
      if (!a || !b) return;
      this.closeCompare();
      this.invCmpLoading = true;
      this.invCmpError = '';
      this.invCmpTags = null;
      try {
        const r = await this.apiFetch('/api/instances/' + b + '/tags');
        const d = await r.json();
        if (this.tagsInstanceId !== a || this.invCmpTarget !== b) return;
        if (!r.ok) throw new Error(d.error || 'HTTP ' + r.status);
        this.invCmpTags = d || [];
        this.invCmpLoadedFor = a + '|' + b;
      } catch (e) {
        if (this.tagsInstanceId !== a || this.invCmpTarget !== b) return;
        this.invCmpError = e.message;
        this.invCmpLoadedFor = '';
      } finally {
        if (this.tagsInstanceId === a && this.invCmpTarget === b) this.invCmpLoading = false;
      }
    },

    invCmpSelfName() {
      const i = (this.instances || []).find(x => x.id === this.tagsInstanceId);
      return i ? i.name : 'this instance';
    },

    invCmpTargetName() {
      const i = (this.instances || []).find(x => x.id === this.invCmpTarget);
      return i ? i.name : '';
    },

    invCmpAllRows() {
      if (!this.invCmpTags) return [];
      const rows = new Map();
      for (const t of this.tags) rows.set(String(t.label).toLowerCase(), { label: t.label, aTag: t, a: t.usageCount || 0, b: null });
      for (const t of this.invCmpTags) {
        const k = String(t.label).toLowerCase();
        const row = rows.get(k) || { label: t.label, aTag: null, a: null, b: null };
        row.b = t.usageCount || 0;
        rows.set(k, row);
      }
      const nameA = this.invCmpSelfName();
      const nameB = this.invCmpTargetName();
      const out = [];
      for (const r of rows.values()) {
        let kind, text;
        if (r.b === null) { kind = 'onlyA'; text = 'Only on ' + nameA; }
        else if (r.a === null) { kind = 'onlyB'; text = 'Only on ' + nameB; }
        else if (r.a === r.b) { kind = 'same'; text = 'Same'; }
        else { kind = 'diff'; text = Math.abs(r.a - r.b) + ' more on ' + (r.a > r.b ? nameA : nameB); }
        out.push({ ...r, kind, text });
      }
      out.sort((x, y) => Math.max(y.a || 0, y.b || 0) - Math.max(x.a || 0, x.b || 0) || x.label.localeCompare(y.label));
      return out;
    },

    invCmpCounts() {
      const c = { all: 0, diff: 0, onlyA: 0, onlyB: 0, same: 0 };
      for (const r of this.invCmpAllRows()) { c.all++; c[r.kind]++; }
      return c;
    },

    invCmpRows() {
      return this.invCmpAllRows().filter(r =>
        (this.invCmpChip === 'all' || r.kind === this.invCmpChip) && this.tagNameMatches(r.label, this.invCmpQuery));
    },

    invCmpOpenRow(r) {
      if (!r.aTag || r.b === null) return;
      this.compareTagAcross(r.aTag, this.invCmpTarget);
    },
  };
}
