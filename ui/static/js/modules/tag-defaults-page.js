// resolvarr UI: the settings on the Audio, Video and Dolby Vision pages
//
// Each page edits the saved defaults (/api/audio-tags, /api/video-tags,
// /api/dv-detail) in place and saves every change. Preview and Tag on the
// page run with them, new rule steps start from them, and rules without
// settings of their own follow them. Each value shows how many movies (or
// series) have its tag now.
//
// Saving reads the stored config first and changes only what the page
// shows (on/off, prefix, ticked values, tag names, Sonarr's series
// choice), so settings the page does not show, such as webhook-only
// options, stay as they are.
//
// One shared partial (partials/tag-defaults.html) renders all three; its
// wrapper sets `act` to audiotags, videotags or dvdetail.
//
// Composed into the Alpine root via { ...appTagDefaultsPageModule() } in app().
function appTagDefaultsPageModule() {
  const URL = { audiotags: '/api/audio-tags', videotags: '/api/video-tags', dvdetail: '/api/dv-detail' };
  const VIDEO = [['resolution', 'Resolution'], ['codec', 'Codec'], ['hdr', 'HDR']];

  return {
    tdCounts: {},      // instance id -> { tag label: movies or series with it }
    tdSaveState: {},   // action -> 'saving' | 'saved' | 'error'
    tdRemoveOld: {},   // action -> remove tags for unticked values, next Apply only
    tdLegacyRev: 0,
    _tdQueue: {},

    // The page's tag groups. b is the live saved-defaults object.
    tdBuckets(action) {
      if (action === 'audiotags') {
        const v = this.audioVocab || {};
        return [{ key: 'audio', title: 'Tag audio', b: this.audioTags.audio, optIn: [], groups: [
          { label: 'Codec', values: v.codecs || [] },
          { label: 'Channels', values: v.channels || [] },
          { label: 'Atmos', values: v.flags || [] },
        ] }];
      }
      if (action === 'videotags') {
        return VIDEO.map(([k, t]) => ({ key: k, title: t, b: this.videoTags[k], optIn: [],
          groups: [{ label: '', values: (this.videoVocab && this.videoVocab[k]) || [] }] }));
      }
      return [{ key: 'dvdetail', title: 'Tag Dolby Vision details', b: this.dvDetail, optIn: this.dvDetailOptIn || [],
        groups: [{ label: '', values: this.dvDetailVocab || [] }] }];
    },
    tdAllValues(bk) { return bk.groups.flatMap(g => g.values); },
    // "All" leaves out the opt-in values (Dolby Vision 8.1 / 8.4).
    tdDefaultValues(bk) { return this.tdAllValues(bk).filter(v => !bk.optIn.includes(v)); },

    tdOn(action) { return this.tdBuckets(action).some(bk => bk.b && bk.b.enabled && !this.tdShowsNone(bk)); },

    // Same two modes as the engine: no list and no "select" means all.
    tdChecked(bk, v) {
      const b = bk.b, av = b.allowedValues || [];
      if (this.tdShowsNone(bk)) return false;
      if (b.selectMode !== 'select' && av.length === 0) return !bk.optIn.includes(v);
      return av.includes(v);
    },
    tdToggle(action, bk, v) {
      const b = bk.b, full = this.tdDefaultValues(bk), all = this.tdAllValues(bk);
      let av = this.tdShowsNone(bk) ? [] : (b.selectMode !== 'select' && !(b.allowedValues || []).length) ? [...full] : [...(b.allowedValues || [])];
      // Values no longer offered would make the server refuse the save.
      av = av.filter(x => all.includes(x));
      av = av.includes(v) ? av.filter(x => x !== v) : [...av, v];
      av.sort((x, y) => all.indexOf(x) - all.indexOf(y));
      if (av.length === 0) {
        // Nothing ticked turns the group off. A rule reads "on with
        // nothing ticked" as every value (an older saved form).
        b.enabled = false;
        b.selectMode = '';
        b.allowedValues = [];
      } else if (av.length === full.length && full.every(x => av.includes(x))) {
        b.selectMode = '';
        b.allowedValues = [];
      } else {
        b.selectMode = 'select';
        b.allowedValues = av;
      }
      this.tdSave(action);
    },
    tdSetAll(action, bk) {
      bk.b.selectMode = '';
      bk.b.allowedValues = [];
      this.tdSave(action);
    },
    // Saved as on with nothing ticked (older settings). Runs from the page
    // treat it as off.
    tdShowsNone(bk) {
      const b = bk.b;
      return !!(b && b.enabled && b.selectMode === 'select' && !(b.allowedValues || []).length);
    },

    // Why the settings can't be saved, or ''.
    tdError(action) {
      for (const bk of this.tdBuckets(action)) {
        const b = bk.b;
        if (!b) continue;
        const name = action === 'videotags' ? bk.title + ': ' : '';
        if (!this.autoTagPrefixRule.test(b.prefix || '')) return name + 'a tag prefix can only use a-z, 0-9 and -.';
        if (this.tdAllValues(bk).some(v => !this.bucketLabelValid(b, v))) return name + 'a tag name can only use a-z, 0-9 and -.';
        if (this.bucketHasLabelCollision(b)) return name + 'two values have the same tag name.';
      }
      return '';
    },

    // Saves in order, one request at a time per page.
    tdSave(action) {
      if (this.tdError(action)) return Promise.resolve();
      const next = (this._tdQueue[action] || Promise.resolve()).then(() => this._tdSaveNow(action));
      this._tdQueue[action] = next.catch(() => {});
      return next;
    },
    async _tdSaveNow(action) {
      if (this.tdError(action)) return;
      this.tdSaveState = { ...this.tdSaveState, [action]: 'saving' };
      const pick = (b) => {
        const o = {
          enabled: !!b.enabled,
          prefix: b.prefix || '',
          allowedValues: [...(b.allowedValues || [])],
          selectMode: b.selectMode || '',
          labels: { ...(b.labels || {}) },
        };
        if (b.sonarrAggregation) o.sonarrAggregation = b.sonarrAggregation;
        return o;
      };
      try {
        const g = await this.apiFetch(URL[action]);
        if (!g.ok) throw new Error('HTTP ' + g.status);
        const cur = ((await g.json()) || {}).config || {};
        // Typing may have started while the GET ran; that change saves
        // when its field is left.
        if (this.tdError(action)) { this.tdSaveState = { ...this.tdSaveState, [action]: '' }; return; }
        let body;
        if (action === 'audiotags') {
          body = { ...cur, audio: { ...(cur.audio || {}), ...pick(this.audioTags.audio) } };
        } else if (action === 'videotags') {
          body = { ...cur };
          for (const [k] of VIDEO) body[k] = { ...(cur[k] || {}), ...pick(this.videoTags[k]) };
        } else {
          body = { ...cur, ...pick(this.dvDetail) };
        }
        const r = await this.apiFetch(URL[action], {
          method: 'PUT',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(body),
        });
        if (!r.ok) {
          const e = await r.json().catch(() => ({}));
          throw new Error(e.error || 'HTTP ' + r.status);
        }
        this.tdSaveState = { ...this.tdSaveState, [action]: 'saved' };
      } catch (e) {
        this.tdSaveState = { ...this.tdSaveState, [action]: 'error' };
        this.showToast('Settings not saved: ' + String(e.message).replace(/\s*\u2014\s*/g, ': '), 'error');
      }
    },

    tdSaveText(action) {
      const err = this.tdError(action);
      if (err) return 'Not saved: ' + err.charAt(0).toUpperCase() + err.slice(1);
      const s = this.tdSaveState[action];
      if (s === 'saving') return 'Saving…';
      if (s === 'error') return 'Not saved. Change it again to retry. Runs wait until it is saved.';
      return 'Saved as your defaults. New rules start from these.';
    },

    // Rules with no settings of their own for this step use the defaults.
    tdFollowers(action) {
      const key = this._pgSettingsKey[action];
      const fn = { audiotags: 'tagAudio', videotags: 'tagVideo', dvdetail: 'tagDvDetail' }[action];
      const out = [];
      for (const s of this.schedules || []) {
        const o = s.options || {};
        const has = s.mode === action || (s.mode === 'combined' && (o.combinedModes || []).includes(action));
        if (has && s.enabled !== false && !s[key]) out.push(s.name);
      }
      for (const w of this.webhookRules || []) {
        if (w.enabled !== false && (w.functions || []).includes(fn) && !w[key]) out.push(w.name);
      }
      return out;
    },

    // ===== Counts per tag =====
    tdCountIds(action) {
      const t = this.pgTargetFor(action);
      if (t === '__both__') return this.pgRunPool().map(i => i.id);
      return t ? [t] : [];
    },
    async tdLoadCounts(action, force) {
      for (const id of this.tdCountIds(action)) {
        if (this.tdCounts[id] && !force) continue;
        try {
          const r = await this.apiFetch('/api/instances/' + encodeURIComponent(id) + '/tags');
          if (!r.ok) continue;
          const map = {};
          for (const t of (await r.json()) || []) map[(t.label || '').toLowerCase()] = t.usageCount || 0;
          this.tdCounts = { ...this.tdCounts, [id]: map };
        } catch (e) { /* counts are a nice-to-have */ }
      }
    },
    tdTagName(bk, v) { return (bk.b.prefix || '') + (this.bucketLabelValue(bk.b, v) || v); },
    tdCount(action, bk, v) {
      const ids = this.tdCountIds(action);
      if (!ids.length || ids.some(id => !this.tdCounts[id])) return '';
      const name = this.tdTagName(bk, v);
      return ids.map(id => this.tdCounts[id][name] || 0).join(' / ');
    },
    tdCountTitle(action, bk, v) {
      const ids = this.tdCountIds(action);
      if (!ids.length || ids.some(id => !this.tdCounts[id])) return '';
      const name = this.tdTagName(bk, v);
      const what = this._pgArrType() === 'sonarr' ? 'series' : 'movies';
      return ids.map(id => {
        const inst = (this.instances || []).find(i => i.id === id);
        return (inst ? inst.name : id) + ': ' + (this.tdCounts[id][name] || 0) + ' ' + what + ' with ' + name;
      }).join('\n');
    },

    // ===== Choices remembered in this browser (before the defaults) =====
    // The pages used to keep their own choices in the browser. When those
    // differ from the defaults, the page offers to use them once.
    _tdNorm(b, bk) {
      if (!b) return '';
      b = this._tdLegacyFix(b);
      const vals = this.tdAllValues(bk).filter(v => this.tdChecked({ ...bk, b }, v));
      const labels = Object.entries(b.labels || {}).filter(([, l]) => l && String(l).trim()).sort();
      return JSON.stringify([!!b.enabled, b.prefix || '', vals, labels, b.sonarrAggregation || '']);
    },
    tdLegacy(action) {
      void this.tdLegacyRev;
      const key = this._pgSettingsKey[action];
      const m = this._loadPerActionState(action, this._pgArrType());
      const saved = m && m[key];
      if (!saved) return null;
      const differs = this.tdBuckets(action).some(bk => {
        const mb = action === 'audiotags' ? saved.audio : action === 'videotags' ? saved[bk.key] : saved;
        return mb && this._tdNorm(mb, bk) !== this._tdNorm(bk.b, bk);
      });
      return differs ? saved : null;
    },
    // The old wizard saved "every value" as select with an empty list.
    _tdLegacyFix(b) {
      if (b && b.enabled && b.selectMode === 'select' && !(b.allowedValues || []).length) return { ...b, selectMode: '', allowedValues: [] };
      return b;
    },
    tdUseLegacy(action) {
      const saved = this.tdLegacy(action);
      if (!saved) return;
      for (const bk of this.tdBuckets(action)) {
        let mb = action === 'audiotags' ? saved.audio : action === 'videotags' ? saved[bk.key] : saved;
        if (!mb) continue;
        mb = this._tdLegacyFix(mb);
        bk.b.enabled = !!mb.enabled;
        bk.b.prefix = mb.prefix || '';
        bk.b.allowedValues = Array.isArray(mb.allowedValues) ? [...mb.allowedValues] : [];
        bk.b.selectMode = mb.selectMode || '';
        bk.b.labels = { ...(mb.labels || {}) };
        if (mb.sonarrAggregation) bk.b.sonarrAggregation = mb.sonarrAggregation;
      }
      this.tdDropLegacy(action);
      this.tdSave(action);
    },
    tdDropLegacy(action) {
      try { localStorage.removeItem(this._perActionStateKey(action, this._pgArrType())); } catch (e) { /* ignore */ }
      this.tdLegacyRev++;
    },
  };
}
