// resolvarr UI — shared page template helpers
//
// The instance line under a page title (.pg-meta): shows which Radarr or
// Sonarr the page works on, as plain text when there is one and as a
// picker when there are several. It drives scanInstanceId, the same
// value the page's run uses, so what you see is what runs.
//
// Composed into the Alpine root via { ...appPageTemplateModule() } in app().
function appPageTemplateModule() {
  return {
    pgInstances() {
      return this.scanAvailableInstances();
    },

    pgInstance() {
      return (this.instances || []).find(i => i.id === this.scanInstanceId) || null;
    },

    // Same side effects as the old page-level instance picker, plus the
    // Missing episodes preview, which belongs to the previous instance.
    pgSetInstance(id) {
      if (id === this.scanInstanceId) return;
      this.scanInstanceId = id;
      this.missingEpisodesPreview = null;
      this.onGroupsInstanceChange();
    },
  };
}
