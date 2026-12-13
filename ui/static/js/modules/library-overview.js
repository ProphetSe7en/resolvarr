// resolvarr UI: library overview
//
// A page that shows what the library holds: how many titles are Dolby
// Vision, have lossless audio, carry a given tag, and so on. The user
// picks the cards. The server (GET /api/overview/<instance>) lists
// every movie, or every series split into groups of alike episode
// files, with what each file is; all counting happens here.
//
// Composed into the Alpine root via { ...appLibraryOverview() } in app().
function appLibraryOverview() {
  const AUDIO_LABELS = {
    'truehd': 'TrueHD', 'dts-x': 'DTS:X', 'dts-hd-ma': 'DTS-HD MA', 'flac': 'FLAC', 'pcm': 'PCM',
    'eac3': 'EAC3', 'dts-hd-hra': 'DTS-HD HRA', 'dts-es': 'DTS-ES', 'dts': 'DTS', 'ac3': 'AC3',
    'aac': 'AAC', 'opus': 'Opus',
  };
  const LOSSLESS = ['TrueHD', 'DTS:X', 'DTS-HD MA', 'FLAC', 'PCM'];
  // Better first: decides which file speaks for a movie that is in more
  // than one Radarr instance.
  const AUDIO_RANK = ['TrueHD', 'DTS:X', 'DTS-HD MA', 'FLAC', 'PCM', 'EAC3', 'DTS-HD HRA', 'DTS-ES', 'DTS', 'AC3', 'AAC', 'Opus', 'Unknown'];
  const RANGE_RANK = ['HDR10Plus', 'HDR10', 'PQ', 'SDR', ''];
  const SOURCE_RANK = ['Remux', 'Bluray', 'WEB', 'TV', 'DVD', 'Other', ''];
  const SOURCE_LABELS = { remux: 'Remux', bluray: 'Bluray', web: 'WEB', tv: 'TV', dvd: 'DVD', other: 'Other' };
  const RANGE_LABELS = { sdr: 'SDR', pq: 'PQ', hdr10: 'HDR10', hdr10plus: 'HDR10Plus' };

  // One server row in the shape the page counts with.
  function toItem(r, instId, idx) {
    const onDisk = r.n > 0;
    const audio = onDisk ? (AUDIO_LABELS[r.audio] || 'Unknown') : '';
    return {
      id: instId + ':' + r.item + ':' + idx,
      series: instId + ':' + r.item,
      key: r.key || (instId + ':' + r.item),
      title: r.title + (r.year ? ' (' + r.year + ')' : ''),
      tags: r.tags || [],
      onDisk,
      episodes: r.n,
      sizeGb: (r.size || 0) / 1e9,
      res: onDisk ? (r.res || 0) : 0,
      range: onDisk ? (RANGE_LABELS[r.range] || 'SDR') : '',
      dv: !!r.dv,
      dvProfile: r.dvProfile || '',
      dvChecked: !!r.dvChecked,
      audio,
      lossless: LOSSLESS.includes(audio),
      atmos: !!r.atmos,
      channels: (r.channels || '').replace('-', '.'),
      source: onDisk ? (SOURCE_LABELS[r.source] || 'Other') : '',
      rg: onDisk ? (r.rg || '') : '',
      mon: !!r.mon,
      avail: !!r.avail,
      miss: r.miss || 0,
    };
  }
  const better = (rank, a, b) => (rank.indexOf(a) <= rank.indexOf(b) ? a : b);

  // A movie in more than one Radarr instance counts once, as its best
  // file: highest resolution, then Dolby Vision, then a known Dolby
  // Vision profile, then the best audio,
  // then the best source. That file speaks for the movie; the tags of
  // all copies and their total size are kept.
  function fileScore(it) {
    if (!it.onDisk) return [-1];
    return [it.res, it.dv ? 1 : 0, it.dvChecked ? 1 : 0, -AUDIO_RANK.indexOf(it.audio), -SOURCE_RANK.indexOf(it.source)];
  }
  function beats(a, b) {
    const x = fileScore(a), y = fileScore(b);
    for (let i = 0; i < Math.max(x.length, y.length); i++) {
      if ((x[i] ?? -99) !== (y[i] ?? -99)) return (x[i] ?? -99) > (y[i] ?? -99);
    }
    return false;
  }
  function mergeByKey(items) {
    const by = new Map();
    for (const it of items) {
      const m = by.get(it.key);
      if (!m) { by.set(it.key, { ...it, tags: [...it.tags] }); continue; }
      const tags = [...m.tags];
      it.tags.forEach(t => { if (!tags.includes(t)) tags.push(t); });
      const size = m.sizeGb + it.sizeGb;
      const win = beats(it, m) ? { ...it } : m;
      // Looked for, or out, in any instance counts for the movie.
      win.mon = m.mon || it.mon; win.avail = m.avail || it.avail;
      win.tags = tags; win.sizeGb = size;
      by.set(it.key, win);
    }
    return [...by.values()];
  }

  // Memo for the rows in view and for card counts. Keys include a data
  // version, so a new read from the server starts over.
  let libMemo = { key: '', rows: [], raw: [] };
  let tagMemo = { lib: null, tags: [] };
  const statMemo = new Map();

  // What a card can count. Each property has a test on one item.
  const PROPS = {
    dv:        { label: 'Dolby Vision',   color: '--accent-purple',        test: it => it.dv },
    // Profiles come from Dolby Vision tags (the DV cache), so only files it has
    // read can match. Radarr only. The check knows profiles 7 and 8.
    dvfel:     { label: 'DV P7 FEL',      color: '--accent-purple',        test: it => it.dvProfile === '7 FEL', dvp: true },
    dvmel:     { label: 'DV P7 MEL',      color: '--accent-purple',        test: it => it.dvProfile === '7 MEL', dvp: true },
    dvp8:      { label: 'DV P8',          color: '--accent-purple',        test: it => it.dvProfile === '8', dvp: true },
    hdr10plus: { label: 'HDR10+',         color: '--accent-teal',          test: it => it.range === 'HDR10Plus' },
    hdr:       { label: 'Any HDR',        color: '--accent-sky',           test: it => it.onDisk && (it.dv || it.range !== 'SDR') },
    lossless:  { label: 'Lossless audio', color: '--accent-mint',          test: it => it.lossless },
    atmos:     { label: 'Atmos',          color: '--accent-blue',          test: it => it.atmos },
    uhd:       { label: '4K',             color: '--radarr-color',         test: it => it.res === 2160 },
    remux:     { label: 'Remux',          color: '--accent-green',         test: it => it.source === 'Remux' },
    web:       { label: 'WEB',            color: '--accent-orange-bright', test: it => it.source === 'WEB' },
  };
  const TAG_COLOR = '--accent-pink';
  const BASES = {
    all:  { label: 'whole library',   test: () => true },
    disk: { label: 'files on disk',   test: it => it.onDisk },
    uhd:  { label: '4K only',         test: it => it.res === 2160 },
  };
  const COLORS = ['purple', 'teal', 'app', 'green', 'orange', 'pink', 'sky'];

  // What a number card counts. Missing is what the Arr itself lists
  // under Wanted, Missing: in Radarr every monitored movie with no file,
  // out or not (Not available yet is the part that is not out); in
  // Sonarr the monitored episodes that have aired with no file.
  const NUM_SETS = {
    radarr: [
      { key: 'all', label: 'All in Radarr', test: () => true },
      { key: 'file', label: 'With a file', test: it => it.onDisk },
      { key: 'missing', label: 'Missing', test: it => !it.onDisk && it.mon, noFile: true },
      { key: 'waiting', label: 'Not available yet', test: it => !it.onDisk && it.mon && !it.avail, noFile: true },
      { key: 'unmon', label: 'Not monitored', test: it => !it.mon },
    ],
    sonarr: [
      { key: 'all', label: 'All series', test: () => true },
      { key: 'file', label: 'Episodes with a file', test: it => it.onDisk },
      { key: 'missing', label: 'Missing episodes', test: it => it.miss > 0, noFile: true },
      { key: 'unmon', label: 'Series not monitored', test: it => !it.mon },
    ],
  };

  // Ready-made cards. Those marked def make up the page a new user
  // gets; every one can be added again from Add card after removing it.
  const PRESETS = [
    // Number cards: the row along the top.
    { id: 'n-all', def: true, kind: 'num', set: 'all', show: 'count', name: '', color: 'app',
      r: ['Movies in Radarr', 'Every movie Radarr knows, with a file or not.'],
      s: ['Series in Sonarr', 'Every series Sonarr knows.'] },
    { id: 'n-file', def: true, kind: 'num', set: 'file', show: 'count', name: '', color: 'app',
      r: ['On disk', 'Movies that have a file.'],
      s: ['Episodes on disk', 'Episodes that have a file.'] },
    { id: 'n-size', def: true, kind: 'num', set: 'all', show: 'size', name: '', color: 'app',
      r: ['Size on disk', 'How much space the files take.'],
      s: ['Size on disk', 'How much space the files take.'] },
    { id: 'n-4k', def: true, kind: 'num', set: 'file', show: 'count', name: '', props: ['uhd'], color: 'app',
      r: ['In 4K', 'Movies with a 4K file.'],
      s: ['Episodes in 4K', 'Episodes with a 4K file.'] },
    { id: 'n-missing', kind: 'num', set: 'missing', show: 'count', name: '', color: 'orange',
      r: ['Missing', 'Monitored movies with no file, out or not. For one instance, the same count as Wanted, Missing in Radarr.'],
      s: ['Missing episodes', 'Monitored episodes that have aired but have no file. The same count as Wanted, Missing in Sonarr.'] },
    { id: 'n-waiting', radarrOnly: true, kind: 'num', set: 'waiting', show: 'count', name: '', color: 'sky',
      r: ['Not available yet', 'The missing movies that are not out yet, by the minimum availability Radarr is set to.'] },
    { id: 'n-unmon', kind: 'num', set: 'unmon', show: 'count', name: '', color: 'purple',
      r: ['Not monitored', 'Movies Radarr does not look for.'],
      s: ['Series not monitored', 'Series Sonarr does not look for.'] },
    { id: 'c1', def: true, name: 'Dolby Vision', props: ['dv'], base: 'uhd', color: 'purple', detail: 'dvprofile',
      desc: 'Share of 4K titles in Dolby Vision, with the profiles Dolby Vision tags has read.' },
    { id: 'c2', def: true, name: 'Lossless audio', props: ['lossless'], base: 'disk', color: 'teal', detail: 'audio',
      desc: 'TrueHD, DTS:X, DTS-HD MA, FLAC or PCM, split by codec.' },
    { id: 'c4', def: true, name: 'Atmos', props: ['atmos'], base: 'disk', color: 'sky', detail: '',
      desc: 'Files with an Atmos track.' },
    { id: 'c5', def: true, name: 'DV and lossless', props: ['dv', 'lossless'], base: 'uhd', color: 'pink', detail: '',
      desc: '4K titles that have both Dolby Vision and lossless audio.' },
    { id: 'c6', def: true, name: 'Remux', props: ['remux'], base: 'disk', color: 'green', detail: '',
      desc: 'Untouched copies of the disc.' },
    { id: 'p-4k', def: true, name: '4K', props: ['uhd'], base: 'disk', color: 'app', detail: '',
      desc: 'Files in 4K.' },
    { id: 'c7', def: true, name: '', kind: 'bars', bars: ['audio', 'video', 'resolution', 'source'],
      desc: 'Bars that show how the files on disk split up by audio, video, resolution and source.' },
    { id: 'p-dv7', radarrOnly: true, name: 'DV profile 7', props: ['dvfel', 'dvmel'], match: 'any', base: 'uhd', color: 'purple', detail: '',
      desc: 'Dolby Vision profile 7, FEL or MEL. Counts the files Dolby Vision tags has read.' },
    { id: 'p-hdr', name: 'HDR', props: ['hdr'], base: 'uhd', color: 'orange', detail: '',
      desc: 'Share of 4K titles with any kind of HDR, Dolby Vision included.' },
    { id: 'p-hdr10plus', name: 'HDR10+', props: ['hdr10plus'], base: 'uhd', color: 'teal', detail: '',
      desc: 'Share of 4K titles in HDR10+.' },
    { id: 'p-web', name: 'WEB', props: ['web'], base: 'disk', color: 'orange', detail: '',
      desc: 'Files from streaming services.' },
  ];
  const DEFAULT_CARDS = PRESETS.filter(p => p.def);

  // Cards used to be kept in the browser under this name. They are moved
  // to resolvarr the first time the page loads its settings.
  const STORE = 'resolvarr-overview-cards-';
  const saveQueue = {};

  // A card counts titles that have all (or any) of its picks, and none of
  // its left-out picks. Older saved cards lack the newer fields.
  // A "bars" card shows the breakdown bars instead of a percentage.
  const BAR_KEYS = [
    { key: 'audio', label: 'Audio' }, { key: 'video', label: 'Video' },
    { key: 'resolution', label: 'Resolution' }, { key: 'source', label: 'Source' },
  ];
  function ovErrText(e) {
    let msg = String((e && e.message) || e);
    try { msg = JSON.parse(msg).error || msg; } catch (x) { /* plain text */ }
    return msg;
  }
  function normCard(c) {
    const out = { match: 'all', ...c };
    ['props', 'tags', 'notProps', 'notTags'].forEach(k => { if (!Array.isArray(out[k])) out[k] = []; });
    delete out.def; delete out.desc; delete out.radarrOnly; delete out.r; delete out.s;
    if (out.kind !== 'bars' && out.kind !== 'num') delete out.kind;
    if (out.kind === 'bars' && !Array.isArray(out.bars)) out.bars = BAR_KEYS.map(b => b.key);
    if (out.kind === 'num') { out.set = out.set || 'all'; out.show = out.show || 'count'; out.color = out.color || 'app'; }
    else { delete out.set; delete out.show; }
    return out;
  }
  const DEFAULTS_SHOWN = DEFAULT_CARDS.map(normCard);
  const OV_DETAIL_MAX = 6;       // counts shown under a card
  const OV_DETAIL_TAGS_MAX = 8;  // tags a card's breakdown can pick

  return {
    ovEditing: false,
    ovCardsByApp: {},
    // The editor and the title list keep their last object while closed,
    // so nothing in the hidden markup reads a null.
    ovEditorOpen: false,
    ovEditor: { index: null, advanced: false, tagsOpen: false, tagQuery: '', tagKeep: [], card: normCard({ id: '', name: '', base: 'disk', color: 'purple', detail: '' }) },
    ovPickerOpen: false,
    ovInfoOpen: null, // card whose "i" note is open by a tap
    ovGridW: 0, // width of the card grid, kept by a ResizeObserver
    ovLogoBusy: false,
    ovLogoError: '',
    ovListOpen: false,
    ovList: { card: normCard({ id: '', name: '', base: 'all', color: 'app', detail: '' }), rows: [], query: '' },
    ovData: {},          // instance id -> { rows, fetchedAt, failed } from the server
    ovLoading: {},       // instance id -> true while reading
    ovErrors: {},        // instance id -> message
    ovDataVersion: 0,
    ovNow: Date.now(),
    ovInstanceByApp: {},   // app -> instance id, '' for all instances of that type
    ovDragIndex: null,
    ovDropIndex: null,

    // The page setup lives in resolvarr (GET /api/config). The browser
    // keeps a copy of on/off only to draw the menu right before it loads.
    ovEnabledFlag: localStorage.getItem('resolvarr-overview-enabled') !== '0',
    ovServerLoaded: false,
    ovWanted: false,
    ovServerCards: {},
    ovNumbersSeen: {},   // app -> number cards already offered (see ovCards)
    ovIntroSeen: localStorage.getItem('resolvarr-overview-intro') === '1',

    ovEnabled() { return this.ovEnabledFlag; },
    // Called by loadConfig with cfg.overview.
    ovApplyConfig(ov) {
      ov = ov || {};
      const first = !this.ovServerLoaded;
      this.ovServerCards = ov.cards || {};
      this.ovNumbersSeen = ov.numbers || {};
      this.ovServerLoaded = true;
      let hidden = !!ov.hidden;
      try {
        // Turned off in this browser before the setting moved to resolvarr.
        if (!hidden && localStorage.getItem('resolvarr-overview-enabled') === '0' && !localStorage.getItem('resolvarr-overview-moved')) {
          hidden = true;
          this.ovPutShown(false)
            .then(() => { try { localStorage.setItem('resolvarr-overview-moved', '1'); } catch (e) { /* no storage */ } })
            .catch(() => { /* tried again on the next load */ });
        } else {
          localStorage.setItem('resolvarr-overview-moved', '1');
        }
        localStorage.setItem('resolvarr-overview-enabled', hidden ? '0' : '1');
      } catch (e) { /* no storage */ }
      this.ovEnabledFlag = !hidden;
      if (hidden && this.scanSection === 'overview') this.setScanSection('run');
      if (!hidden && this.ovWanted && this.currentPage === 'scan' && this.scanSection === 'run') {
        this.setScanSection('overview');
        try { history.replaceState(history.state, '', '#scan/' + this.scanAppType + '/overview'); } catch (e) { /* ignore */ }
      }
      this.ovWanted = false;
      if (first) this.ovCardsByApp = {};
    },
    ovPutShown(on) {
      return this.apiFetch('/api/config/overview', {
        method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ hidden: !on }),
      }).then(async r => { if (!r.ok) throw new Error((await r.text()).trim() || ('HTTP ' + r.status)); });
    },
    ovSetEnabled(on) {
      const was = this.ovEnabledFlag;
      this.ovEnabledFlag = !!on;
      try { localStorage.setItem('resolvarr-overview-enabled', on ? '1' : '0'); } catch (e) { /* no storage */ }
      this.ovPutShown(on).catch(e => {
        this.ovEnabledFlag = was;
        this.showToast('Could not save the setting: ' + ovErrText(e), 'error');
      });
      if (!on && this.scanSection === 'overview') {
        this.scanSection = 'run';
        localStorage.setItem('resolvarr-scan-section', 'run');
      }
    },
    ovDismissIntro() {
      this.ovIntroSeen = true;
      localStorage.setItem('resolvarr-overview-intro', '1');
    },
    // First visit after the update: open on Overview once, with the
    // notice that says how to turn it off. A link in the address bar wins.
    // Also runs after the saved page is restored: a saved Overview with
    // the page turned off opens Rules instead of a blank page.
    ovFirstLanding() {
      if (this.scanSection === 'overview' && !this.ovEnabled()) {
        if (!this.ovServerLoaded) this.ovWanted = true;
        this.scanSection = 'run';
      }
      if (!this.ovEnabled() || this.ovIntroSeen || location.hash) return;
      if (localStorage.getItem('resolvarr-overview-landed') === '1') return;
      localStorage.setItem('resolvarr-overview-landed', '1');
      this.currentPage = 'scan';
      this.scanSection = 'overview';
    },

    ovApp() { return this.scanAppType === 'sonarr' ? 'sonarr' : 'radarr'; },
    ovInstances() { return (this.instances || []).filter(i => i.type === this.ovApp()).sort(instanceOrder); },
    ovInstanceId() {
      const app = this.ovApp();
      if (this.ovInstanceByApp[app] === undefined) this.ovInstanceByApp[app] = localStorage.getItem('resolvarr-overview-instance-' + app) || '';
      const id = this.ovInstanceByApp[app];
      return id && this.ovInstances().some(i => i.id === id) ? id : '';
    },
    ovSetInstance(id) {
      this.ovInstanceByApp[this.ovApp()] = id;
      localStorage.setItem('resolvarr-overview-instance-' + this.ovApp(), id);
    },
    ovScopeText() {
      const list = this.ovInstances();
      const id = this.ovInstanceId();
      if (id) return (list.find(i => i.id === id) || {}).name || '';
      return list.length > 1 ? 'all ' + list.length + ' instances' : (list[0] ? list[0].name : '');
    },
    ovScopeInstances() {
      const id = this.ovInstanceId();
      return this.ovInstances().filter(i => !id || i.id === id);
    },
    ovLib() {
      const insts = this.ovScopeInstances();
      const key = this.ovApp() + '|' + insts.map(i => i.id).join(',') + '|' + this.ovDataVersion;
      if (libMemo.key === key) return libMemo.rows;
      let rows = [];
      insts.forEach(inst => {
        const d = this.ovData[inst.id];
        if (d) d.rows.forEach((r, idx) => rows.push(toItem(r, inst.id, idx)));
      });
      const raw = rows;
      if (!this.ovIsSonarr() && insts.length > 1) rows = mergeByKey(rows);
      libMemo = { key, rows, raw };
      statMemo.clear();
      return rows;
    },
    // Read every instance in view that has no data yet (or all of them,
    // on Refresh). Runs when the page shows and when the instance changes.
    ovEnsureLoaded(force) {
      if (this.currentPage !== 'scan' || this.scanSection !== 'overview') return;
      // A run that wrote tags after a read started makes that read stale;
      // each instance is read again when it next comes into view.
      const staleAt = this._ovStaleAt || 0;
      this.ovScopeInstances().forEach(inst => {
        if (this.ovLoading[inst.id]) return;
        const have = this.ovData[inst.id];
        const stale = !!(have && (have.startedAt || 0) < staleAt);
        if (!force && !stale && (have || this.ovErrors[inst.id])) return;
        const startedAt = Date.now();
        this.ovLoading = { ...this.ovLoading, [inst.id]: true };
        const errs = { ...this.ovErrors }; delete errs[inst.id]; this.ovErrors = errs;
        fetch('/api/overview/' + encodeURIComponent(inst.id) + (force || stale ? '?refresh=1' : ''))
          .then(async r => {
            if (!r.ok) throw new Error((await r.text()).trim() || ('HTTP ' + r.status));
            return r.json();
          })
          .then(d => {
            this.ovData = { ...this.ovData, [inst.id]: { rows: d.rows || [], fetchedAt: d.fetchedAt, failed: d.failed || 0, startedAt } };
            this.ovDataVersion++;
          })
          .catch(e => {
            let msg = String(e.message || e);
            try { msg = JSON.parse(msg).error || msg; } catch (x) { /* plain text */ }
            this.ovErrors = { ...this.ovErrors, [inst.id]: msg };
          })
          .finally(() => {
            const l = { ...this.ovLoading }; delete l[inst.id]; this.ovLoading = l;
            // Tags written while this read ran: read once more.
            if (startedAt < (this._ovStaleAt || 0)) this.ovEnsureLoaded();
          });
      });
    },
    ovIsLoading() { return this.ovScopeInstances().some(i => this.ovLoading[i.id]); },
    ovHasData() { return this.ovScopeInstances().some(i => this.ovData[i.id]); },
    ovErrorList() {
      return this.ovScopeInstances().filter(i => this.ovErrors[i.id]).map(i => ({ id: i.id, name: i.name, msg: this.ovErrors[i.id] }));
    },
    ovFailedText() {
      const n = this.ovScopeInstances().reduce((a, i) => a + ((this.ovData[i.id] || {}).failed || 0), 0);
      return n ? 'The files of ' + n + ' series could not be read, so they are left out. Refresh to try again.' : '';
    },
    ovIsSonarr() { return this.ovApp() === 'sonarr'; },

    ovCards() {
      const app = this.ovApp();
      // Until the settings are in, show the ready-made cards and save nothing.
      if (!this.ovServerLoaded) return DEFAULTS_SHOWN;
      if (!this.ovCardsByApp[app]) {
        const server = this.ovServerCards[app];
        if (Array.isArray(server)) {
          const cards = server.map(normCard);
          // Cards saved before number cards existed: the numbers that
          // used to sit along the top come back as cards, once.
          if (!this.ovNumbersSeen[app] && !cards.some(c => c.kind === 'num')) {
            cards.unshift(...DEFAULT_CARDS.filter(c => c.kind === 'num').map(normCard));
            this.ovCardsByApp[app] = cards;
            this.ovNumbersSeen = { ...this.ovNumbersSeen, [app]: true };
            this.ovSave(app);
          } else {
            this.ovCardsByApp[app] = cards;
          }
        } else {
          let saved = null;
          try { saved = JSON.parse(localStorage.getItem(STORE + app) || 'null'); } catch (e) { saved = null; }
          if (Array.isArray(saved)) {
            // Cards from this browser move to resolvarr. Cards saved before
            // the bars became a card get the bars, at the end.
            const cards = saved.map(normCard);
            let barsFlag = null;
            try { barsFlag = localStorage.getItem('resolvarr-overview-bars-' + app); } catch (e) { /* no storage */ }
            if (!barsFlag && !cards.some(c => c.kind === 'bars')) cards.push(normCard(DEFAULT_CARDS.find(c => c.kind === 'bars')));
            if (!cards.some(c => c.kind === 'num')) cards.unshift(...DEFAULT_CARDS.filter(c => c.kind === 'num').map(normCard));
            this.ovCardsByApp[app] = cards;
            this.ovSave(app);
          } else {
            this.ovCardsByApp[app] = DEFAULT_CARDS.map(normCard);
          }
        }
      }
      return this.ovCardsByApp[app];
    },
    // Saves go one at a time per app; a change made while one is on its
    // way is sent right after it, so the last change always wins.
    ovSave(appArg) {
      const app = appArg || this.ovApp();
      if (!this.ovServerLoaded || !this.ovCardsByApp[app]) return;
      const q = saveQueue[app] || (saveQueue[app] = { busy: false, again: false });
      if (q.busy) { q.again = true; return; }
      q.busy = true;
      const body = JSON.stringify(this.ovCardsByApp[app]);
      this.apiFetch('/api/config/overview/cards/' + app, {
        method: 'PUT', headers: { 'Content-Type': 'application/json' }, body,
      })
        .then(async r => {
          if (!r.ok) throw new Error((await r.text()).trim() || ('HTTP ' + r.status));
          this.ovServerCards = { ...this.ovServerCards, [app]: JSON.parse(body) };
          try {
            localStorage.removeItem(STORE + app);
            localStorage.removeItem('resolvarr-overview-bars-' + app);
          } catch (e) { /* no storage */ }
        })
        .catch(e => this.showToast('Could not save the Overview cards: ' + ovErrText(e), 'error'))
        .finally(() => {
          q.busy = false;
          if (q.again) { q.again = false; this.ovSave(app); }
        });
    },
    ovReset() {
      this.ovCardsByApp[this.ovApp()] = DEFAULT_CARDS.map(normCard);
      this.ovSave();
    },

    // On Sonarr a card about the file counts episodes; a card of tags
    // alone counts series, since tags sit on the series.
    ovCountsFiles(card) {
      return (card.props || []).length + (card.notProps || []).length > 0;
    },
    ovWeight(it, card) {
      return this.ovIsSonarr() && this.ovCountsFiles(card) ? it.episodes : 1;
    },
    ovUnit(card, n) {
      if (this.ovIsSonarr()) return this.ovCountsFiles(card) ? (n === 1 ? 'episode' : 'episodes') : 'series';
      return n === 1 ? 'movie' : 'movies';
    },
    ovPctShown(card) {
      return this.ovStats(card).den ? this.ovPctText(this.ovStats(card).pct) : '–';
    },
    ovIsBars(card) { return card.kind === 'bars'; },
    ovBarsTitle(card) {
      if (card.name) return card.name;
      return this.ovIsSonarr() ? 'Episodes on disk' : 'Movies on disk';
    },
    ovBarKeys() { return BAR_KEYS; },
    // Instance picker: buttons for two to four instances, a list beyond.
    ovInstanceButtons() {
      const n = this.ovInstances().length;
      return n >= 2 && n <= 4;
    },
    ovAllLabel() { return this.ovInstances().length === 2 ? 'Both' : 'All'; },
    ovMatch(it, card) {
      if (card.kind === 'bars') return false;
      const tests = [
        ...(card.props || []).map(p => PROPS[p] ? PROPS[p].test(it) : false),
        ...(card.tags || []).map(t => it.tags.includes(t)),
      ];
      if (!tests.length) return false;
      const hit = card.match === 'any' ? tests.some(Boolean) : tests.every(Boolean);
      if (!hit) return false;
      if ((card.notProps || []).some(p => PROPS[p] && PROPS[p].test(it))) return false;
      if ((card.notTags || []).some(t => it.tags.includes(t))) return false;
      return true;
    },
    ovPickCount(card) { return (card.props || []).length + (card.tags || []).length; },
    ovStats(card) {
      const lib = this.ovLib();
      const mkey = libMemo.key + '|' + JSON.stringify([card.props, card.tags, card.notProps, card.notTags, card.match, card.base]);
      if (statMemo.has(mkey)) return statMemo.get(mkey);
      if (statMemo.size > 500) statMemo.clear();
      const base = BASES[card.base] || BASES.all;
      let num = 0, den = 0;
      if (this.ovIsSonarr() && !this.ovCountsFiles(card)) {
        // Tags sit on the series: count each series once.
        const all = new Set(), hit = new Set();
        for (const it of lib) {
          if (!base.test(it)) continue;
          all.add(it.series);
          if (this.ovMatch(it, card)) hit.add(it.series);
        }
        num = hit.size; den = all.size;
      } else {
        for (const it of lib) {
          if (!base.test(it)) continue;
          const w = this.ovWeight(it, card);
          den += w;
          if (this.ovMatch(it, card)) num += w;
        }
      }
      const out = { num, den, pct: den ? (num / den) * 100 : 0 };
      statMemo.set(mkey, out);
      return out;
    },
    ovPctText(pct) {
      if (pct > 0 && pct < 1) return '<1';
      return pct >= 10 ? Math.round(pct) : (Math.round(pct * 10) / 10);
    },
    ovOfText(card) {
      const s = this.ovStats(card);
      const base = card.base === 'uhd' ? '4K ' : '';
      if (!s.den) return 'No ' + base + this.ovUnit(card, 0) + (card.base === 'disk' ? ' on disk' : '');
      return this.ovFmt(s.num) + ' of ' + this.ovFmt(s.den) + ' ' + base + this.ovUnit(card, s.den);
    },
    // Plain sentence for what a card counts, e.g.
    // "Dolby Vision or Lossless audio, not tag kids".
    ovRuleText(card) {
      const picks = [
        ...(card.props || []).map(p => PROPS[p] ? PROPS[p].label : p),
        ...(card.tags || []).map(t => 'tag ' + t),
      ];
      const nots = [
        ...(card.notProps || []).map(p => PROPS[p] ? PROPS[p].label : p),
        ...(card.notTags || []).map(t => 'tag ' + t),
      ];
      let s = picks.join(card.match === 'any' ? ' or ' : ' and ');
      if (nots.length) s += ', not ' + nots.join(' or ');
      return s;
    },
    ovWhatText(card) {
      return this.ovRuleText(card) + ' · ' + (BASES[card.base] || BASES.all).label;
    },
    // Small breakdown under some cards.
    ovDetail(card) {
      const d = this.ovDetailParts(card);
      if (!this.ovUsesDvProfile(card) || card.detail === 'dvprofile' || this.ovIsSonarr()) return d;
      // A card that picks a profile says how much of the library the
      // check has read, so a low number is not taken as the whole story.
      const dv = this.ovLib().filter(it => (BASES[card.base] || BASES.all).test(it) && it.dv);
      const total = dv.length, checked = dv.filter(it => it.dvChecked).length;
      if (!total) return d;
      const note = checked
        ? 'Profile known for ' + this.ovFmt(checked) + ' of ' + this.ovFmt(total) + ' Dolby Vision titles, read by Dolby Vision tags.'
        : 'Run Dolby Vision tags to see which profiles these are. A Preview is enough.';
      return { parts: d ? d.parts : [], note };
    },
    ovDetailParts(card) {
      // Tags you pick: how many of the card's titles carry each, in the
      // order picked, a 0 included so the pick is never silently gone.
      // The other breakdowns count episodes on Sonarr; next to a series
      // count they would not add up, so a card of tags alone shows none.
      const lib = this.ovLib().filter(it => (BASES[card.base] || BASES.all).test(it) && this.ovMatch(it, card));
      if (card.detail === 'tags') return this.ovDetailTagParts(card, lib);
      if (this.ovIsSonarr() && !this.ovCountsFiles(card)) return null;
      if (card.detail === 'dvprofile') {
        const checked = lib.filter(it => it.dvChecked);
        const by = {};
        checked.forEach(it => { by[it.dvProfile] = (by[it.dvProfile] || 0) + this.ovWeight(it, card); });
        const parts = ['7 FEL', '7 MEL', '8', '5'].filter(k => by[k]).map(k => ({ label: 'P' + k, n: by[k] }));
        const checkedN = checked.reduce((a, it) => a + this.ovWeight(it, card), 0);
        const total = lib.reduce((a, it) => a + this.ovWeight(it, card), 0);
        if (!total) return null;
        if (!checkedN) return { parts, note: 'Run Dolby Vision tags to see which profiles these are. A Preview is enough.' };
        return { parts, note: 'Profile known for ' + this.ovFmt(checkedN) + ' of ' + this.ovFmt(total) + ', read by Dolby Vision tags.' };
      }
      return this.ovDetailValueParts(card, lib);
    },
    // Tags are set per movie or series, so a Sonarr card of tags alone
    // counts series here, like the card itself.
    ovDetailTagParts(card, lib) {
      const picked = (card.detailTags || []).slice(0, OV_DETAIL_TAGS_MAX);
      if (!picked.length) return null;
      const bySeries = this.ovIsSonarr() && !this.ovCountsFiles(card);
      const parts = picked.map(t => {
        const hit = lib.filter(it => it.tags.includes(t));
        return { label: t, n: bySeries ? new Set(hit.map(it => it.series)).size : hit.reduce((a, it) => a + this.ovWeight(it, card), 0) };
      });
      return { parts, note: '' };
    },
    ovDetailValueParts(card, lib) {
      const keyOf = {
        audio: it => it.audio,
        video: it => (it.dv ? 'Dolby Vision' : ({ HDR10Plus: 'HDR10+', PQ: 'Other HDR' }[it.range] || it.range)),
        resolution: it => ({ 2160: '4K', 1440: '1440p', 1080: '1080p', 720: '720p' }[it.res >= 2160 ? 2160 : it.res >= 1440 ? 1440 : it.res >= 1080 ? 1080 : it.res >= 720 ? 720 : 0] || (it.res > 0 ? 'SD' : 'Unknown')),
        source: it => it.source,
        group: it => it.rg || 'No group',
      }[card.detail];
      if (!keyOf) return null;
      const by = {};
      lib.filter(it => it.onDisk).forEach(it => { const k = keyOf(it); if (k) by[k] = (by[k] || 0) + this.ovWeight(it, card); });
      let parts = Object.entries(by).sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0])).map(([k, n]) => ({ label: k, n }));
      // Room for about six counts under a card: the largest, then the rest
      // as one "+N more".
      if (parts.length > OV_DETAIL_MAX) {
        const rest = parts.length - (OV_DETAIL_MAX - 1);
        parts = parts.slice(0, OV_DETAIL_MAX - 1).concat([{ label: '+' + rest + ' more', n: null }]);
      }
      return parts.length ? { parts, note: '' } : null;
    },
    // Tags offered for a card's breakdown: the search narrows them, the
    // picked ones always stay in view, first.
    // On Sonarr a card of tags alone counts series, and the file
    // breakdowns count episodes, so only tags are offered there.
    ovEditorFileBreakdowns() {
      return !this.ovIsSonarr() || this.ovCountsFiles(this.ovEditor.card);
    },
    ovDetailTagList() {
      const q = (this.ovEditor.detailQuery || '').trim().toLowerCase();
      const picked = this.ovEditor.card.detailTags || [];
      const rest = this.ovAllTags().filter(t => !picked.includes(t) && (!q || t.toLowerCase().includes(q)));
      return picked.concat(rest.slice(0, 40));
    },
    ovToggleDetailTag(t) {
      const c = this.ovEditor.card;
      const list = Array.isArray(c.detailTags) ? [...c.detailTags] : [];
      const i = list.indexOf(t);
      if (i >= 0) list.splice(i, 1);
      else if (list.length < OV_DETAIL_TAGS_MAX) list.push(t);
      c.detailTags = list;
    },
    ovRing(card) {
      const pct = Math.max(0, Math.min(100, this.ovStats(card).pct));
      const c = 2 * Math.PI * 30;
      return { dash: (pct / 100) * c + ' ' + c, empty: pct === 0 };
    },
    ovColorVar(color) {
      const map = { purple: '--accent-purple', teal: '--accent-teal', app: '--app-color', green: '--accent-green', orange: '--accent-orange-bright', pink: '--accent-pink', sky: '--accent-sky' };
      return 'var(' + (map[color] || '--app-color') + ')';
    },
    ovFmt(n) { return Math.round(n).toLocaleString(); },

    // Number cards: the row along the top. Each counts the titles in one
    // set (all, with a file, missing ...), or adds up their size, with
    // the same optional picks as the other cards.
    ovIsNum(card) { return card.kind === 'num'; },
    ovNumCards() { return this.ovCards().filter(c => c.kind === 'num'); },
    ovGridCards() { return this.ovCards().filter(c => c.kind !== 'num'); },
    // Columns for the card grid: as many as fit (cards at least 280px), then
    // spread evenly, so 6 cards are 3 + 3 rather than 4 + 2. A bar card takes a
    // full row and splits the cards into runs; the longest run decides. The +
    // card in Customize is left out, so cards keep their size when editing.
    ovGridStyle() {
      const gap = 12, min = 280;
      if (!this.ovGridW) return {};
      const fit = Math.max(1, Math.floor((this.ovGridW + gap) / (min + gap)));
      let run = 0, longest = 0;
      for (const c of this.ovGridCards()) {
        if (this.ovIsBars(c)) { run = 0; continue; }
        longest = Math.max(longest, ++run);
      }
      if (!longest) return {};
      const rows = Math.ceil(longest / fit);
      const cols = Math.ceil(longest / rows);
      return { gridTemplateColumns: `repeat(${cols}, minmax(0, 1fr))` };
    },
    ovWatchGrid(el) {
      const set = () => { this.ovGridW = el.clientWidth; };
      set();
      if (window.ResizeObserver) new ResizeObserver(set).observe(el);
    },
    ovIdx(card) { return this.ovCards().indexOf(card); },
    ovNumSets() { return NUM_SETS[this.ovApp()]; },
    ovNumSet(card) { return this.ovNumSets().find(x => x.key === card.set) || this.ovNumSets()[0]; },
    // No picks: every title in the set. Left-out picks still apply.
    ovNumMatch(it, card) {
      if (this.ovPickCount(card)) return this.ovMatch(it, card);
      if ((card.notProps || []).some(p => PROPS[p] && PROPS[p].test(it))) return false;
      return !(card.notTags || []).some(t => it.tags.includes(t));
    },
    ovNumRows(card) {
      const set = this.ovNumSet(card);
      return this.ovLib().filter(it => set.test(it) && this.ovNumMatch(it, card));
    },
    ovNumStats(card) {
      this.ovLib();
      const mkey = libMemo.key + '|num|' + JSON.stringify([card.set, card.show, card.props, card.tags, card.notProps, card.notTags, card.match]);
      if (statMemo.has(mkey)) return statMemo.get(mkey);
      if (statMemo.size > 500) statMemo.clear();
      const rows = this.ovNumRows(card);
      const set = this.ovNumSet(card).key;
      let n;
      if (card.show === 'size') {
        // Size goes by file: a movie in two Radarr instances counts once
        // above, but both its files take space, each judged on its own.
        const st = this.ovNumSet(card);
        n = libMemo.raw.filter(it => st.test(it) && this.ovNumMatch(it, card)).reduce((a, it) => a + it.sizeGb, 0);
      }
      else if (!this.ovIsSonarr()) n = rows.length;
      else if (set === 'file') n = rows.reduce((a, it) => a + it.episodes, 0);
      else if (set === 'missing') n = rows.reduce((a, it) => a + it.miss, 0);
      else n = new Set(rows.map(it => it.series)).size;
      const out = { n };
      statMemo.set(mkey, out);
      return out;
    },
    ovSizeText(gb) {
      return gb >= 1000 ? (gb / 1000).toFixed(1) + ' TB' : Math.round(gb) + ' GB';
    },
    ovNumValue(card) {
      const n = this.ovNumStats(card).n;
      return card.show === 'size' ? this.ovSizeText(n) : this.ovFmt(n);
    },
    // The words under the number, when the card has no name of its own.
    ovNumLabel(card) {
      if ((card.name || '').trim()) return card.name.trim();
      const sonarr = this.ovIsSonarr(), set = this.ovNumSet(card).key;
      const rule = this.ovPickCount(card) ? this.ovRuleText(card) : '';
      const via = (card.props || []).length ? 'in ' : 'with ';
      const words = sonarr
        ? { all: 'series in ' + this.ovScopeText(), file: 'episodes on disk', missing: 'missing episodes', unmon: 'series not monitored' }
        : { all: 'movies in ' + this.ovScopeText(), file: 'on disk', missing: 'missing', waiting: 'not available yet', unmon: 'not monitored' };
      if (card.show === 'size') {
        // Size of a narrower set says which: "not monitored, on disk".
        const head = set === 'all' || set === 'file' ? '' : words[set] + ', ';
        if (rule) return head + via + rule;
        return head ? head + 'on disk' : (sonarr ? 'on disk' : 'in size');
      }
      if (!rule) return words[set];
      if (set === 'file') return (card.props || []).length ? (sonarr ? 'episodes ' : '') + 'in ' + rule : words.file + ' with ' + rule;
      if (set === 'all') return (sonarr ? 'series ' : 'movies ') + 'with ' + rule;
      return words[set] + ', ' + rule;
    },
    ovDedupNote() {
      if (this.ovScopeInstances().length < 2) return '';
      return this.ovIsSonarr()
        ? 'A series in more than one instance is counted in each.'
        : 'A movie in more than one instance counts once, as its best file, and as missing only when no instance has a file.';
    },

    // Stacked bars at the bottom: how the files on disk split up.
    ovBreakdowns(card) {
      const want = card && Array.isArray(card.bars) ? card.bars : BAR_KEYS.map(b => b.key);
      return this.ovAllBreakdowns().filter(b => want.includes(b.key));
    },
    ovAllBreakdowns() {
      const lib = this.ovLib().filter(it => it.onDisk);
      const w = it => (this.ovIsSonarr() ? it.episodes : 1);
      // Each value keeps its colour whatever else is in the library.
      const split = (key, order, labels, colors) => {
        const by = {};
        let total = 0;
        lib.forEach(it => { const k = key(it); by[k] = (by[k] || 0) + w(it); total += w(it); });
        return order.filter(k => by[k]).map(k => ({ key: String(k), label: labels[k] || String(k), n: by[k], pct: by[k] / total * 100, color: colors[k] || '--text-muted-secondary' }));
      };
      const audioGroup = a => (LOSSLESS.includes(a) || a === 'EAC3' || a === 'AC3' || a === 'AAC') ? a : (a.startsWith('DTS') ? 'DTS' : 'Other');
      const resGroup = r => r >= 2160 ? 2160 : r >= 1440 ? 1440 : r >= 1080 ? 1080 : r >= 720 ? 720 : r > 0 ? 480 : 0;
      return [
        { key: 'audio', title: 'Audio', parts: split(it => audioGroup(it.audio),
            ['TrueHD', 'DTS:X', 'DTS-HD MA', 'FLAC', 'PCM', 'EAC3', 'DTS', 'AC3', 'AAC', 'Other'], { DTS: 'DTS (lossy)' },
            { 'TrueHD': '--accent-teal', 'DTS:X': '--accent-purple', 'DTS-HD MA': '--accent-mint', 'FLAC': '--accent-sky', 'PCM': '--accent-blue',
              'EAC3': '--accent-orange-bright', 'DTS': '--accent-orange', 'AC3': '--accent-pink', 'AAC': '--accent-red-soft' }) },
        { key: 'video', title: 'Video', parts: split(it => it.dv ? 'DV' : it.range, ['DV', 'HDR10Plus', 'HDR10', 'PQ', 'SDR'], { DV: 'Dolby Vision', HDR10Plus: 'HDR10+', PQ: 'Other HDR' },
            { DV: '--accent-purple', HDR10Plus: '--accent-teal', HDR10: '--accent-sky', PQ: '--accent-pink', SDR: '--accent-orange-bright' }) },
        { key: 'resolution', title: 'Resolution', parts: split(it => resGroup(it.res), [2160, 1440, 1080, 720, 480, 0], { 2160: '4K', 1440: '1440p', 1080: '1080p', 720: '720p', 480: 'SD', 0: 'Unknown' },
            { 2160: '--radarr-color', 1440: '--accent-mint', 1080: '--accent-sky', 720: '--accent-teal', 480: '--accent-pink' }) },
        { key: 'source', title: 'Source', parts: split(it => it.source, ['Remux', 'Bluray', 'WEB', 'TV', 'DVD', 'Other'], {},
            { Remux: '--accent-green', Bluray: '--accent-sky', WEB: '--accent-orange-bright', TV: '--accent-pink', DVD: '--accent-purple' }) },
      ];
    },

    ovUpdatedText() {
      if (this.ovIsLoading()) return 'Reading…';
      const times = this.ovScopeInstances().map(i => (this.ovData[i.id] || {}).fetchedAt).filter(Boolean).map(t => Date.parse(t));
      if (!times.length) return '';
      const m = Math.round((this.ovNow - Math.min(...times)) / 60000);
      return m < 1 ? 'Updated just now' : 'Updated ' + m + ' min ago';
    },
    ovRefresh() { this.ovEnsureLoaded(true); },
    // Keeps "Updated N min ago" moving while the page is open.
    ovStartClock() {
      if (window.__ovClock) return;
      window.__ovClock = setInterval(() => { this.ovNow = Date.now(); }, 30000);
    },

    // Customize: move, remove, add, change.
    // Number cards and the other cards are two rows: a card moves within
    // its own row.
    ovMoveTarget(i, d) {
      const cards = this.ovCards();
      if (!cards[i]) return -1;
      const num = cards[i].kind === 'num';
      for (let j = i + d; j >= 0 && j < cards.length; j += d) {
        if ((cards[j].kind === 'num') === num) return j;
      }
      return -1;
    },
    ovMove(i, d) {
      const cards = this.ovCards();
      const j = this.ovMoveTarget(i, d);
      if (j < 0) return;
      [cards[i], cards[j]] = [cards[j], cards[i]];
      this.ovSave();
    },
    ovRemove(i) { this.ovCards().splice(i, 1); this.ovSave(); },
    ovDragStart(i, ev) {
      this.ovDragIndex = i;
      try { ev.dataTransfer.effectAllowed = 'move'; ev.dataTransfer.setData('text/plain', String(i)); } catch (e) { /* ignore */ }
    },
    ovSameRow(a, b) {
      const cards = this.ovCards();
      return !!cards[a] && !!cards[b] && (cards[a].kind === 'num') === (cards[b].kind === 'num');
    },
    ovDragOver(i) { if (this.ovDragIndex !== null) this.ovDropIndex = this.ovSameRow(this.ovDragIndex, i) ? i : null; },
    ovDrop(i) {
      const from = this.ovDragIndex;
      this.ovDragIndex = null; this.ovDropIndex = null;
      if (from === null || from === i || !this.ovSameRow(from, i)) return;
      const cards = this.ovCards();
      const [c] = cards.splice(from, 1);
      cards.splice(i, 0, c);
      this.ovSave();
    },
    ovDragEnd() { this.ovDragIndex = null; this.ovDropIndex = null; },
    ovAllTags() {
      const lib = this.ovLib();
      if (tagMemo.lib === lib) return tagMemo.tags;
      const set = new Set();
      lib.forEach(it => it.tags.forEach(t => set.add(t)));
      tagMemo = { lib, tags: [...set].sort() };
      return tagMemo.tags;
    },
    // Tags in the editor: the search narrows the list, but tags already
    // picked always stay in view.
    // A tag clicked during a search stays too, so unpicking it, or
    // picking it on the other side, does not make it jump away.
    ovEditorTags() {
      const q = (this.ovEditor.tagQuery || '').trim().toLowerCase();
      const all = this.ovAllTags();
      if (!q) return all;
      const c = this.ovEditor.card, keep = this.ovEditor.tagKeep || [];
      return all.filter(t => t.toLowerCase().includes(q) || c.tags.includes(t) || c.notTags.includes(t) || keep.includes(t));
    },
    ovTagSearch(q) {
      this.ovEditor.tagQuery = q;
      this.ovEditor.tagKeep = [];
    },
    ovToggleTag(list, t, other) {
      if (!this.ovEditor.tagKeep.includes(t)) this.ovEditor.tagKeep.push(t);
      this.ovToggle(list, t, other);
    },
    ovTagSummary() {
      const t = this.ovEditor.card.tags;
      if (!t.length) return 'Tags on the ' + (this.ovIsSonarr() ? 'series in Sonarr' : 'movie in Radarr');
      return t.length <= 3 ? t.join(', ') : t.slice(0, 3).join(', ') + ' and ' + (t.length - 3) + ' more';
    },
    ovTagSearchShown() { return this.ovAllTags().length > 12; },
    ovPropList() {
      // A pick already on the card stays, so it can be taken off.
      const sonarr = this.ovIsSonarr(), c = this.ovEditor.card;
      if (this.ovEditorNoFile()) return [];
      const onCard = k => c.props.includes(k) || c.notProps.includes(k);
      return Object.entries(PROPS).filter(([k, v]) => !(sonarr && v.dvp && !onCard(k)))
        .map(([k, v]) => ({ key: k, label: v.label, color: 'var(' + v.color + ')' }));
    },
    ovUsesDvProfile(card) {
      return [...(card.props || []), ...(card.notProps || [])].some(p => PROPS[p] && PROPS[p].dvp);
    },
    ovTagColor() { return 'var(' + TAG_COLOR + ')'; },
    ovBaseList() { return Object.entries(BASES).map(([k, v]) => ({ key: k, label: v.label })); },
    ovColorList() { return COLORS; },
    ovOpenEditor(i) {
      const src = i == null ? normCard({ id: 'c' + Date.now(), name: '', base: 'disk', color: 'purple', detail: '' }) : normCard(this.ovCards()[i]);
      const card = JSON.parse(JSON.stringify(src));
      this.ovEditor = { index: i, card, advanced: card.notProps.length + card.notTags.length > 0, tagsOpen: card.tags.length > 0, tagQuery: '', tagKeep: [], detailQuery: '' };
      this.ovLogoError = '';
      this.ovEditorOpen = true;
    },
    // Picking a value on one side (count / leave out) takes it off the other.
    ovToggle(list, v, other) {
      const k = list.indexOf(v);
      if (k >= 0) { list.splice(k, 1); return; }
      list.push(v);
      if (other) { const o = other.indexOf(v); if (o >= 0) other.splice(o, 1); }
    },
    // Add card: ready-made cards first, or make your own.
    ovPresetList() {
      const cards = this.ovCards();
      const sonarr = this.ovIsSonarr();
      return PRESETS.filter(p => !(p.radarrOnly && sonarr)).map(p => {
        const text = p.kind === 'num' ? (sonarr ? p.s : p.r) : null;
        return {
          ...p,
          title: text ? text[0] : p.kind === 'bars' ? this.ovBarsTitle({}) : p.name,
          desc: text ? text[1] : p.desc,
          onPage: cards.some(c => c.id === p.id),
        };
      });
    },
    ovAddPreset(p) {
      if (this.ovCards().some(c => c.id === p.id)) return;
      this.ovCards().push(normCard(JSON.parse(JSON.stringify(PRESETS.find(x => x.id === p.id)))));
      this.ovSave();
    },
    ovMakeOwn() {
      this.ovPickerOpen = false;
      this.ovOpenEditor(null);
    },
    ovEditorSetKind(kind) {
      const c = this.ovEditor.card;
      if (kind === 'bars') {
        // A name made from the picks means nothing for bars: let it
        // follow the app (Movies or Episodes on disk).
        if (c.kind !== 'bars' && (!c.name.trim() || c.name.trim() === this.ovRuleText(c))) c.name = '';
        c.kind = 'bars';
        if (!Array.isArray(c.bars) || !c.bars.length) c.bars = BAR_KEYS.map(b => b.key);
      } else if (kind === 'num') {
        if (c.kind !== 'num' && c.name.trim() === this.ovRuleText(c)) c.name = '';
        c.kind = 'num';
        c.set = c.set || 'all';
        c.show = c.show || 'count';
        c.color = c.color || 'app';
      } else {
        c.kind = 'pct';
        c.base = c.base || 'disk';
        c.color = c.color || 'purple';
      }
    },
    // A set with no files (missing, not available yet) has nothing to
    // measure and no file to pick by: count only, tags only.
    ovEditorSetNumSet(key) {
      const c = this.ovEditor.card;
      c.set = key;
      if (this.ovNumSet(c).noFile) { c.show = 'count'; c.props = []; c.notProps = []; }
    },
    ovEditorNoFile() { return this.ovEditor.card.kind === 'num' && !!this.ovNumSet(this.ovEditor.card).noFile; },
    ovEditorName() {
      const c = this.ovEditor.card;
      if (c.name.trim()) return c.name.trim();
      if (c.kind === 'bars') return this.ovBarsTitle({});
      if (c.kind === 'num') return this.ovNumLabel(c).slice(0, 80);
      return (this.ovRuleText(c) || 'New card').slice(0, 80);
    },
    ovEditorValid() {
      const c = this.ovEditor.card;
      if (c.kind === 'bars') return (c.bars || []).length > 0;
      if (c.kind === 'num') return true;
      return this.ovPickCount(c) > 0;
    },
    // Logos: the user's own image, cleaned up by resolvarr on upload.
    ovHasLogo(card) { return !!card.logo && card.kind !== 'bars'; },
    ovShowName(card) { return !(this.ovHasLogo(card) && card.hideName); },
    ovLogoKept(card) { return !!card.logoHasBg && card.logoBg === 'keep'; },
    ovLogoUrl(card) {
      return '/api/overview/logos/' + encodeURIComponent(card.logo) + (this.ovLogoKept(card) ? '-keep' : '') + '.png';
    },
    // A logo shown on its own background is left as it is. Otherwise a dark
    // logo turns light on the dark theme and a light one dark on the light
    // theme (css/overview.css), unless the card says As uploaded.
    ovLogoClass(card) {
      if (this.ovLogoKept(card)) return 'ov-logo is-kept';
      if (card.logoColors === 'asis' || !card.logoTone) return 'ov-logo';
      return 'ov-logo tone-' + card.logoTone;
    },
    async ovUploadLogo(ev) {
      const input = ev.target, file = input.files && input.files[0];
      input.value = '';
      if (!file) return;
      this.ovLogoError = '';
      if (file.type && !/^image\/(png|jpeg|webp)$/.test(file.type)) { this.ovLogoError = 'Use a PNG, JPEG or WebP image.'; return; }
      if (file.size > 2 * 1024 * 1024) { this.ovLogoError = 'The image is larger than 2 MB.'; return; }
      this.ovLogoBusy = true;
      try {
        const r = await this.apiFetch('/api/overview/logos', { method: 'POST', headers: { 'Content-Type': file.type || 'application/octet-stream' }, body: file });
        if (!r.ok) throw new Error((await r.text()).trim() || ('HTTP ' + r.status));
        const d = await r.json();
        const c = this.ovEditor.card;
        const first = !c.logo;
        Object.assign(c, { logo: d.id, logoTone: d.tone, logoHasBg: !!d.hasBg, logoBg: '' });
        if (first) Object.assign(c, { logoPlace: '', logoColors: '', hideName: true });
      } catch (e) {
        this.ovLogoError = 'Could not use the image: ' + ovErrText(e);
      } finally {
        this.ovLogoBusy = false;
      }
    },
    ovRemoveLogo() {
      const c = this.ovEditor.card;
      ['logo', 'logoPlace', 'logoBg', 'logoColors', 'logoTone', 'logoHasBg', 'hideName'].forEach(k => delete c[k]);
    },
    ovEditorSave() {
      if (!this.ovEditorValid()) return;
      const c = this.ovEditor.card;
      if (c.kind === 'bars') {
        ['logo', 'logoPlace', 'logoBg', 'logoColors', 'logoTone', 'logoHasBg', 'hideName'].forEach(k => delete c[k]);
        // An empty name follows the app: Movies or Episodes on disk.
        c.name = c.name.trim();
        c.props = []; c.tags = []; c.notProps = []; c.notTags = [];
      } else if (c.kind === 'num') {
        ['logo', 'logoPlace', 'logoBg', 'logoColors', 'logoTone', 'logoHasBg', 'hideName', 'base', 'detail', 'detailTags', 'bars'].forEach(k => delete c[k]);
        // An empty name follows the count: "movies in Radarr", "missing".
        c.name = c.name.trim();
        if (this.ovNumSet(c).noFile) { c.props = []; c.notProps = []; c.show = 'count'; }
      } else {
        c.name = this.ovEditorName();
        delete c.kind;
        delete c.bars;
        delete c.set;
        delete c.show;
      }
      if (!this.ovEditor.advanced) { c.notProps = []; c.notTags = []; }
      if (c.kind === 'bars' || c.detail !== 'tags') delete c.detailTags;
      if (c.kind === 'bars') delete c.detail;
      // A ready-made card changed into something else is no longer that
      // card: give it its own id, so Add card offers the original again.
      const preset = PRESETS.find(p => p.id === c.id);
      if (preset) {
        const what = x => { const n = normCard(x); return JSON.stringify([n.kind || '', n.props, n.tags, n.notProps, n.notTags, n.match, n.kind === 'num' ? '' : n.base, n.bars, n.set, n.show]); };
        if (what(c) !== what(preset)) c.id = 'c' + Date.now();
      }
      const cards = this.ovCards();
      if (this.ovEditor.index == null) cards.push(c); else cards.splice(this.ovEditor.index, 1, c);
      this.ovSave();
      this.ovEditorOpen = false;
    },

    // The titles behind a card.
    ovOpenList(card) {
      if (this.ovEditing || card.kind === 'bars') return;
      const base = BASES[card.base] || BASES.all;
      const rows = card.kind === 'num' ? this.ovNumRows(card) : this.ovLib().filter(it => base.test(it) && this.ovMatch(it, card));
      this.ovList = { card, rows, query: '' };
      this.ovListOpen = true;
    },
    ovListTitle(card) { return card.kind === 'num' ? this.ovNumValue(card) + ' ' + this.ovNumLabel(card) : card.name; },
    ovListSub(card) {
      if (card.kind !== 'num') return this.ovOfText(card);
      return this.ovNumSet(card).label + (this.ovPickCount(card) ? ' · ' + this.ovRuleText(card) : '');
    },
    // On Sonarr the Episodes column shows the missing ones on a Missing card.
    ovListEpisodes(it) {
      const c = this.ovList.card;
      return c.kind === 'num' && c.set === 'missing' ? it.miss : it.episodes;
    },
    ovListRows() {
      const q = this.ovList.query.trim().toLowerCase();
      const rows = q ? this.ovList.rows.filter(it => it.title.toLowerCase().includes(q)) : this.ovList.rows;
      return rows.slice(0, 300);
    },
    ovRangeLabel(it) {
      if (!it.onDisk) return '';
      if (it.dv) return 'DV' + (it.dvProfile ? ' P' + it.dvProfile : '');
      return it.range === 'HDR10Plus' ? 'HDR10+' : it.range;
    },
    ovResLabel(it) { return !it.onDisk ? 'No file' : it.res >= 2160 ? '4K' : it.res ? it.res + 'p' : '?'; },
  };
}
