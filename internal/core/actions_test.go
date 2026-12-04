package core

import (
	"sort"
	"testing"
)

// TestWebhookFunctionAppliesTo_Pinned locks the per-Arr gate for every
// webhook function to the table it had before it was read from the
// action registry. A registry edit that changes who can use a function
// shows up here.
func TestWebhookFunctionAppliesTo_Pinned(t *testing.T) {
	want := map[WebhookFunction][2]bool{ // {radarr, sonarr}
		WebhookFnTagReleaseGroups: {true, false},
		WebhookFnDiscover:         {true, false},
		WebhookFnTagDvDetail:      {true, false},
		WebhookFnSyncToSecondary:  {true, false},
		WebhookFnQbitSeTag:        {false, true},
		WebhookFnTagAudio:         {true, true},
		WebhookFnTagVideo:         {true, true},
		WebhookFnRecover:          {true, true},
		WebhookFnFileDeleteClean:  {true, true},
		WebhookFnGrabRename:       {true, true},
		WebhookFnQbitCategoryFix:  {true, true},
		WebhookFnStuckReconcile:   {true, true},
		WebhookFnPlexLabelSync:    {true, true},
	}
	for fn, w := range want {
		if got := WebhookFunctionAppliesTo(fn, "radarr"); got != w[0] {
			t.Errorf("%s on radarr = %v, want %v", fn, got, w[0])
		}
		if got := WebhookFunctionAppliesTo(fn, "sonarr"); got != w[1] {
			t.Errorf("%s on sonarr = %v, want %v", fn, got, w[1])
		}
		if WebhookFunctionAppliesTo(fn, "") || WebhookFunctionAppliesTo(fn, "lidarr") {
			t.Errorf("%s applies to an unknown app type", fn)
		}
	}
	if WebhookFunctionAppliesTo("nope", "radarr") {
		t.Error("unknown function applies")
	}
}

// TestValidJobMode_Pinned locks the accepted schedule modes.
func TestValidJobMode_Pinned(t *testing.T) {
	for _, m := range []JobMode{JobModeTag, JobModeDiscover, JobModeRecover,
		JobModeAudioTags, JobModeVideoTags, JobModeDvDetail,
		JobModeMissingEpisodes, JobModePlexSync, JobModeTbaRefresh, JobModeQbitSeTag,
		JobModeReconcile, JobModeCombined} {
		if !ValidJobMode(m) {
			t.Errorf("ValidJobMode(%q) = false", m)
		}
	}
	for _, m := range []JobMode{"", "cleanup", "grabRename", "release-type-overview", "nope"} {
		if ValidJobMode(m) {
			t.Errorf("ValidJobMode(%q) = true", m)
		}
	}
}

// TestActionRegistry_WebhookFunctionsMatch: the selectable webhook
// functions are exactly the registry's webhook functions.
func TestActionRegistry_WebhookFunctionsMatch(t *testing.T) {
	var fromList, fromRegistry []string
	for _, fn := range AllWebhookFunctions() {
		fromList = append(fromList, string(fn))
	}
	for _, a := range Actions() {
		if a.WebhookFn != "" {
			fromRegistry = append(fromRegistry, string(a.WebhookFn))
		}
	}
	sort.Strings(fromList)
	sort.Strings(fromRegistry)
	if len(fromList) != len(fromRegistry) {
		t.Fatalf("webhook functions %v, registry %v", fromList, fromRegistry)
	}
	for i := range fromList {
		if fromList[i] != fromRegistry[i] {
			t.Fatalf("webhook functions %v, registry %v", fromList, fromRegistry)
		}
	}
}

// TestActionRegistry_WellFormed checks the invariants every entry must
// hold.
func TestActionRegistry_WellFormed(t *testing.T) {
	ids := map[string]bool{}
	scan := map[string]bool{}
	modes := map[JobMode]bool{}
	fns := map[WebhookFunction]bool{}
	for _, a := range Actions() {
		if a.ID == "" || a.Label == "" {
			t.Errorf("entry %+v lacks ID or Label", a)
		}
		if ids[a.ID] {
			t.Errorf("duplicate ID %q", a.ID)
		}
		ids[a.ID] = true
		if len(a.AppliesTo) == 0 {
			t.Errorf("%s: AppliesTo is empty", a.ID)
		}
		for _, app := range a.AppliesTo {
			if app != "radarr" && app != "sonarr" {
				t.Errorf("%s: unknown app type %q", a.ID, app)
			}
		}
		if a.ScanAction == "" && a.OneOffPath == "" && a.JobMode == "" && a.WebhookFn == "" {
			t.Errorf("%s: on no surface", a.ID)
		}
		if a.ScanAction != "" && a.OneOffPath != "" {
			t.Errorf("%s: both ScanAction and OneOffPath", a.ID)
		}
		if a.ScanAction != "" && a.ScanAction != a.ID {
			t.Errorf("%s: ScanAction %q differs from ID", a.ID, a.ScanAction)
		}
		if a.JobMode != "" && string(a.JobMode) != a.ID {
			t.Errorf("%s: JobMode %q differs from ID", a.ID, a.JobMode)
		}
		if a.CombinedPhase && a.JobMode == "" {
			t.Errorf("%s: CombinedPhase without JobMode", a.ID)
		}
		if a.JobMode == JobModeCombined {
			t.Errorf("%s: combined is not a feature", a.ID)
		}
		if a.ScanAction != "" && scan[a.ScanAction] {
			t.Errorf("duplicate ScanAction %q", a.ScanAction)
		}
		scan[a.ScanAction] = true
		if a.JobMode != "" && modes[a.JobMode] {
			t.Errorf("duplicate JobMode %q", a.JobMode)
		}
		modes[a.JobMode] = true
		if a.WebhookFn != "" && fns[a.WebhookFn] {
			t.Errorf("duplicate WebhookFn %q", a.WebhookFn)
		}
		fns[a.WebhookFn] = true
	}
}

// Actions must hand out copies: a caller editing AppliesTo must not
// change the registry.
func TestActions_ReturnsCopy(t *testing.T) {
	a := Actions()
	a[0].AppliesTo[0] = "lidarr"
	if Actions()[0].AppliesTo[0] == "lidarr" {
		t.Fatal("Actions() aliases the registry")
	}
}
