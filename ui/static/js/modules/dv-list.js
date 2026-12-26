// resolvarr UI: the FEL/MEL list page (Dolby Vision, FEL/MEL list).
//
// Export: POST /api/dv-list/run { op: 'export' } reads the library's
// Dolby Vision files and returns every FEL and MEL movie. The file to
// share is built here from that result, with the details the user picks,
// so changing a choice needs no new read.
//
// Compare: the user picks a list file; its text goes to the same
// endpoint with op 'compare', which checks the file (only TMDB id,
// layer, title and year are kept) and sorts the movies into Upgrade,
// Not in Radarr and Already have.
//
// Both go through runFetch, so they show in the shared runs panel with
// progress and Cancel. Nothing here writes to Radarr.
//
// Composed via { ...appDvList() } in app().
function appDvList() {
  // Below the 1 MiB request limit, leaving room for the escaping the
  // file text gets inside the request.
  const MAX_FILE = 700 * 1024;

  // csvCell quotes a value for CSV, and keeps a spreadsheet from reading
  // a cell that starts with = + - @ as a formula.
  const csvCell = (v) => {
    let s = v == null ? '' : String(v);
    if (/^[=+\-@\t\r]/.test(s)) s = "'" + s;
    return /[",\r\n]/.test(s) ? '"' + s.replace(/"/g, '""') + '"' : s;
  };
  const csv = (header, rows) =>
    [header, ...rows].map(r => r.map(csvCell).join(',')).join('\r\n') + '\r\n';
  const today = () => {
    const d = new Date();
    const p = n => String(n).padStart(2, '0');
    return d.getFullYear() + '-' + p(d.getMonth() + 1) + '-' + p(d.getDate());
  };

  return {
    dvlReadAgain: false,
    dvlBusy: false,
    dvlError: '',
    dvlExport: null,
    dvlLayers: { fel: true, mel: true },
    dvlDetail: 'basic', // basic | group | file
    dvlFormat: 'csv',   // csv | json

    dvlCmpReadAgain: false,
    dvlCmpName: '',
    dvlCmpText: '',
    dvlCompare: null,
    dvlTab: 'upgrade',  // upgrade | missing | have
    dvlCmpLayer: 'all', // all | fel | mel

    dvlClearResults() {
      this.dvlExport = null;
      this.dvlCompare = null;
      this.dvlError = '';
    },

    async _dvlRun(body) {
      const res = await this.runFetch('/api/dv-list/run', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(body),
      });
      if (!res.ok) {
        let msg = 'HTTP ' + res.status;
        try {
          const j = await res.json();
          if (j && j.error) msg = j.error;
        } catch (e) { /* keep the status */ }
        throw new Error(msg);
      }
      return res.json();
    },

    async dvlRunExport() {
      if (this.dvlBusy || !this.scanInstanceId) return;
      this.dvlBusy = true;
      this.dvlError = '';
      this.dvlExport = null;
      const inst = this.scanInstanceId;
      try {
        const res = await this._dvlRun({ instanceId: inst, op: 'export', readAgain: !!this.dvlReadAgain });
        // Another page may have switched the instance meanwhile; the
        // result belongs to the one it was read from.
        if (this.scanInstanceId === inst) this.dvlExport = res;
      } catch (e) {
        if (this.scanInstanceId === inst) this.dvlError = (e && e.message) || String(e);
      } finally {
        this.dvlBusy = false;
      }
    },

    dvlCount(layer) {
      return ((this.dvlExport && this.dvlExport.movies) || []).filter(m => m.layer === layer).length;
    },

    dvlPicked() {
      return ((this.dvlExport && this.dvlExport.movies) || []).filter(m => this.dvlLayers[m.layer]);
    },

    // _dvlSave hands a text file to the browser as a download.
    _dvlSave(name, text, type) {
      const url = URL.createObjectURL(new Blob([text], { type }));
      const a = document.createElement('a');
      a.href = url;
      a.download = name;
      document.body.appendChild(a);
      a.click();
      a.remove();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
    },

    dvlDownload() {
      const movies = this.dvlPicked();
      if (!movies.length) return;
      const withGroup = this.dvlDetail === 'group' || this.dvlDetail === 'file';
      const withFile = this.dvlDetail === 'file';
      const name = 'fel-mel-list-' + today();
      if (this.dvlFormat === 'json') {
        const out = movies.map(m => {
          const o = { tmdbId: m.tmdbId, title: m.title, year: m.year || undefined, layer: m.layer };
          if (withGroup) o.releaseGroup = m.releaseGroup || '';
          if (withFile) o.file = m.file || '';
          return o;
        });
        const doc = { type: 'resolvarr-dv-list', version: 1, created: today(), movies: out };
        this._dvlSave(name + '.json', JSON.stringify(doc, null, 2) + '\n', 'application/json');
        return;
      }
      const header = ['tmdb_id', 'title', 'year', 'layer'];
      if (withGroup) header.push('release_group');
      if (withFile) header.push('file');
      const rows = movies.map(m => {
        const r = [m.tmdbId, m.title, m.year || '', m.layer];
        if (withGroup) r.push(m.releaseGroup || '');
        if (withFile) r.push(m.file || '');
        return r;
      });
      this._dvlSave(name + '.csv', csv(header, rows), 'text/csv');
    },

    dvlPickFile(ev) {
      const f = ev.target.files && ev.target.files[0];
      ev.target.value = '';
      this.dvlCompare = null;
      this.dvlError = '';
      if (!f) return;
      if (f.size > MAX_FILE) {
        this.dvlCmpName = '';
        this.dvlCmpText = '';
        this.dvlError = 'The file is too large. A list can be at most 700 KB.';
        return;
      }
      const reader = new FileReader();
      reader.onload = () => { this.dvlCmpName = f.name; this.dvlCmpText = String(reader.result || ''); };
      reader.onerror = () => { this.dvlError = 'The file could not be read.'; };
      reader.readAsText(f);
    },

    async dvlRunCompare() {
      if (this.dvlBusy || !this.scanInstanceId || !this.dvlCmpText) return;
      this.dvlBusy = true;
      this.dvlError = '';
      this.dvlCompare = null;
      const inst = this.scanInstanceId;
      try {
        const c = await this._dvlRun({
          instanceId: inst, op: 'compare', readAgain: !!this.dvlCmpReadAgain, list: this.dvlCmpText,
        });
        if (this.scanInstanceId !== inst) return; // switched meanwhile (see dvlRunExport)
        this.dvlCompare = c;
        this.dvlTab = (c.upgrade || []).length ? 'upgrade' : (c.missing || []).length ? 'missing' : 'have';
      } catch (e) {
        if (this.scanInstanceId === inst) this.dvlError = (e && e.message) || String(e);
      } finally {
        this.dvlBusy = false;
      }
    },

    dvlTabRows(tab) {
      const rows = (this.dvlCompare && this.dvlCompare[tab || this.dvlTab]) || [];
      return this.dvlCmpLayer === 'all' ? rows : rows.filter(r => r.listLayer === this.dvlCmpLayer);
    },

    dvlTabLabel(tab) {
      return { upgrade: 'Can be upgraded', missing: 'Not in Radarr', have: 'Already have' }[tab];
    },

    dvlDownloadTab() {
      const rows = this.dvlTabRows();
      if (!rows.length) return;
      const header = ['tmdb_id', 'title', 'year', 'list_layer'];
      if (this.dvlTab !== 'missing') header.push('you_have');
      const out = rows.map(r => {
        const x = [r.tmdbId, r.title, r.year || '', r.listLayer];
        if (this.dvlTab !== 'missing') x.push(r.current || '');
        return x;
      });
      const slug = { upgrade: 'can-upgrade', missing: 'not-in-radarr', have: 'already-have' }[this.dvlTab];
      this._dvlSave('fel-mel-' + slug + '-' + today() + '.csv', csv(header, out), 'text/csv');
    },
  };
}
