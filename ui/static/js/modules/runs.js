// resolvarr UI — runs module
//
// Every run (a scan, a one-off action, a scheduled run) goes through the
// backend's /api/runs: started in the background, followed with progress,
// stoppable with Cancel. This module is the UI side of that:
//
//   - runFetch(path, opts): drop-in for apiFetch on the endpoints that
//     start a run. It starts the run through POST /api/runs, waits for it,
//     and resolves with a Response-like object ({ ok, status, json() })
//     carrying exactly what the blocking endpoint would have returned, so
//     callers keep their result handling as it is. Paths that are not a
//     run (apply follow-ups, anything the registry doesn't list) fall
//     through to apiFetch unchanged.
//   - runsActive: the running runs, manual and scheduled, polled from
//     GET /api/runs and shown in the shared progress panel with Cancel.
//   - actionRegistry: GET /api/actions, the backend's list of actions and
//     the Arr types they apply to. actionAppliesTo() lets the catalogs
//     take Arr applicability from it instead of their own copy.
//
// Composed into the Alpine root via { ...appRunsModule() } in app().
function appRunsModule() {
  return {
    actionRegistry: [],
    runsActive: [],
    _runsPollTimer: null,
    _runsCancelling: {},
    _runsFinished: {},
    // Runs this tab started and is waiting for; chain: started as a
    // step of a Quick fix-all / rule chain (the caller says so), so the
    // chain's Cancel stops them.
    _myRuns: {},

    async loadActionRegistry() {
      try {
        const r = await this.apiFetch('/api/actions');
        if (r.ok) this.actionRegistry = await r.json();
      } catch (e) { /* keep the catalogs' own lists */ }
    },

    // actionDef finds a registry entry by id, schedule mode, scan action
    // or webhook function name, so the UI's keys (which use any of those)
    // all resolve.
    actionDef(key) {
      // The backend leaves empty fields out, so an empty key would match
      // the first entry missing that field.
      if (!key) return null;
      return (this.actionRegistry || []).find(d =>
        d.id === key || d.jobMode === key || d.scanAction === key || d.webhookFn === key) || null;
    },

    // actionAppliesTo returns the Arr types the backend says key applies
    // to, or fallback when the registry doesn't know key (or hasn't
    // loaded). fallback may be an array or 'radarr' | 'sonarr' | 'both'.
    actionAppliesTo(key, fallback) {
      const d = this.actionDef(key);
      if (d && Array.isArray(d.appliesTo) && d.appliesTo.length) return d.appliesTo;
      if (fallback === 'both') return ['radarr', 'sonarr'];
      if (typeof fallback === 'string') return [fallback];
      return fallback || [];
    },

    // actionLabel: the backend's name for an action (id, schedule mode,
    // scan action or webhook function), or fallback (else key) when the
    // registry doesn't know it or hasn't loaded.
    actionLabel(key, fallback) {
      const d = this.actionDef(key);
      if (d && d.label) return d.label;
      return fallback || key;
    },

    // _runActionFor maps a request to the registry action it starts, or
    // null when the request is not a run.
    _runActionFor(path, body) {
      if (path === '/api/scan/run') return (body && body.action) || 'tag';
      const d = (this.actionRegistry || []).find(x => x.oneOffPath && x.oneOffPath === path);
      return d ? d.id : null;
    },

    // meta.chain marks a step of a Quick fix-all / rule chain.
    async runFetch(path, opts, meta) {
      opts = opts || {};
      let body = {};
      try { body = opts.body ? JSON.parse(opts.body) : {}; } catch (e) { body = null; }
      if (!this.actionRegistry.length) await this.loadActionRegistry();
      const action = body ? this._runActionFor(path, body) : null;
      if (!action) return this.apiFetch(path, opts);

      const start = await this.apiFetch('/api/runs', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ action, request: body }),
      });
      if (start.status === 404) return this.apiFetch(path, opts); // older backend
      if (!start.ok) return start; // 400 / 429: the caller shows the error
      const run = await start.json();
      const chain = !!(meta && meta.chain);
      this._myRuns[run.id] = { chain };
      this._trackRun(run);
      if (chain && this.chainCancelRequested) this.cancelRun(run.id);
      let done;
      try {
        done = await this._waitRun(run.id);
      } finally {
        delete this._myRuns[run.id];
      }
      // Only a standalone DV run may hand back what it finished before a
      // cancel, as the DV scan always did. Everywhere else a cancelled
      // run is an error: callers act on their result (Missing episodes
      // tags and untags from it) and must never act on a partial one.
      const res = this._runResponse(done, action === 'dvdetail' && !chain);
      if (res.cancelled && res.ok && !chain) {
        this.showToast('Cancelled. Showing what was done before it stopped.', 'info');
      }
      if (body && !this._runIsPreview(path, body, action)) this._tagCountsChanged();
      return res;
    },

    _runIsPreview(path, body, action) {
      const o = body.options || {};
      return /\/preview$/.test(path) || action === 'discover' ||
        body.mode === 'preview' || body.runMode === 'preview' || o.runMode === 'preview';
    },

    // A run that may have written tags makes the counts on the page
    // stale (Release groups, Audio, Video, Dolby Vision). Reload them
    // once the writes settle; steps that end close together share one
    // reload, and a newer reload always wins over an older one.
    _tagCountsChanged() {
      // The Overview reads its data again when it is next in view.
      this._ovStaleAt = Date.now();
      clearTimeout(this._tagCountsTimer);
      this._tagCountsTimer = setTimeout(() => {
        if (this.currentPage !== 'scan') return;
        if (this.scanSection === 'groups') this.loadGroupTagCounts();
        const action = { audio: 'audiotags', video: 'videotags', dvdetail: 'dvdetail' }[this.scanSection];
        if (action) this.tdLoadCounts(action, true);
      }, 800);
    },

    // cancelChainRuns stops the server runs a chain is waiting for, so
    // the chain's Cancel doesn't leave the current step running.
    cancelChainRuns() {
      for (const id in this._myRuns) {
        if (this._myRuns[id].chain) this.cancelRun(id);
      }
    },

    // _waitRun polls one run until it leaves "running". The first polls
    // come quickly so short runs don't wait; then every 700 ms. Gives up
    // after about two minutes of errors in a row.
    async _waitRun(id) {
      const delays = [0, 100, 300];
      let errors = 0;
      for (let i = 0; ; i++) {
        await new Promise(r => setTimeout(r, i < delays.length ? delays[i] : 700));
        let v = null;
        try {
          const r = await this.apiFetch('/api/runs/' + encodeURIComponent(id));
          if (r.status === 404) return { id, state: 'failed', status: 500, error: 'The run is gone (server restarted?)' };
          if (r.ok) v = await r.json();
        } catch (e) { /* network blip: keep waiting */ }
        if (!v) {
          if (++errors >= 170) {
            this._trackRun({ id, state: 'failed' });
            return { id, state: 'failed', status: 500, error: 'Lost contact with the server. The run may still finish; check History.' };
          }
          continue;
        }
        errors = 0;
        this._trackRun(v);
        if (v.state !== 'running') return v;
      }
    },

    // _runResponse turns a finished run into what fetch would have given
    // the caller of the blocking endpoint.
    _runResponse(v, allowPartial) {
      let status = v.status || (v.state === 'done' ? 200 : 500);
      let data = v.result;
      if (v.state === 'cancelled') {
        // A run stopped part-way may still have written what it did
        // (DV detail returns the files it finished): show that.
        if (!(allowPartial && data && v.status >= 200 && v.status < 300)) {
          status = 499;
          data = { error: 'Cancelled' };
        }
      } else if (v.resultExpired) {
        // The server keeps only the newest results; never pass this off
        // as an empty "nothing found".
        status = 410;
        data = { error: 'The run finished, but its result is no longer kept. See History.' };
      } else if (data === undefined || data === null) {
        data = v.error ? { error: v.error } : {};
      }
      return {
        ok: status >= 200 && status < 300,
        status,
        cancelled: v.state === 'cancelled',
        json: async () => data,
        text: async () => JSON.stringify(data),
      };
    },

    _trackRun(v) {
      if (!v || !v.id) return;
      const i = this.runsActive.findIndex(x => x.id === v.id);
      if (v.state !== 'running') {
        if (i >= 0) this.runsActive.splice(i, 1);
        delete this._runsCancelling[v.id];
        this._runsFinished[v.id] = Date.now();
        return;
      }
      if (this._runsFinished[v.id]) return; // a stale poll answer
      v.cancelling = !!this._runsCancelling[v.id];
      if (i >= 0) this.runsActive.splice(i, 1, v);
      else this.runsActive.push(v);
    },

    // startRunsPoll keeps runsActive current, so runs started elsewhere
    // (a schedule firing, another tab) show up too. Faster while
    // something runs; paused while the tab is hidden.
    startRunsPoll() {
      if (this._runsPollTimer) return;
      this._runsPollTimer = true; // claim before the first await
      const tick = async () => {
        if (!document.hidden) {
          try {
            const r = await this.apiFetch('/api/runs');
            if (r.ok) {
              const list = await r.json();
              const now = Date.now();
              for (const k in this._runsFinished) if (now - this._runsFinished[k] > 60000) delete this._runsFinished[k];
              this.runsActive = (list || [])
                .filter(v => v.state === 'running' && !this._runsFinished[v.id])
                .map(v => Object.assign(v, { cancelling: !!this._runsCancelling[v.id] }));
            }
          } catch (e) { /* next tick */ }
        }
        this._runsPollTimer = setTimeout(tick, this.runsActive.length ? 1500 : 5000);
      };
      tick();
    },

    async cancelRun(id) {
      try {
        await this.apiFetch('/api/runs/' + encodeURIComponent(id) + '/cancel', { method: 'POST' });
        this._runsCancelling[id] = true;
        // Cancelling one step of a chain cancels the chain, so it
        // doesn't go on to the next step.
        if (this._myRuns[id] && this._myRuns[id].chain) this.chainCancelRequested = true;
        const i = this.runsActive.findIndex(x => x.id === id);
        if (i >= 0) this.runsActive.splice(i, 1, Object.assign({}, this.runsActive[i], { cancelling: true }));
      } catch (e) {
        this.showToast('Could not cancel: ' + e.message, 'error');
      }
    },

    // ---- panel helpers ----

    runTitle(v) {
      const inst = (this.instances || []).find(i => i.id === v.instanceId);
      let t = v.source === 'schedule'
        ? ((this.schedules || []).find(s => s.id === v.scheduleId) || {}).name || 'Schedule'
        : this.actionLabel(v.action);
      if (inst) t += ' · ' + inst.name;
      return t;
    },

    runPercent(v) {
      const p = v.progress || {};
      if (p.total > 0) return Math.min(100, Math.round(100 * p.processed / p.total));
      return null; // unknown: indeterminate bar
    },

    runDetail(v) {
      const p = v.progress || {};
      const parts = [];
      if (p.phaseCount > 1) parts.push('Step ' + p.phaseIndex + ' of ' + p.phaseCount + (p.phase ? ': ' + p.phase : ''));
      else if (p.phase) parts.push(p.phase);
      if (p.total > 0) parts.push(p.processed + ' / ' + p.total);
      return parts.join(' · ');
    },

    runsPanelList() {
      return this.runsActive;
    },
  };
}
