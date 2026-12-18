package apphealth

import (
	"context"
	"strings"
	"testing"
)

const clonarrSummary = `{"rules":{"list":[
	{"instanceId":"r","instanceName":"Movies","profileName":"HD","arrProfileId":4,"arrProfileName":"HD Bluray","lastSyncError":"update profile: HTTP 400","orphaned":false},
	{"instanceId":"r","instanceName":"Movies","profileName":"UHD","arrProfileId":5,"lastSyncError":"connection refused","orphaned":false},
	{"instanceId":"r","instanceName":"Movies","profileName":"Fine","arrProfileId":6,"orphaned":false},
	{"instanceId":"s","instanceName":"Series","trashProfileId":"abc","profileName":"abc","arrProfileId":4,"lastSyncError":"no longer exists","orphaned":true}]}}`

func TestReadClonarr(t *testing.T) {
	routes := map[string]string{
		"/api/widget/summary":  clonarrSummary,
		"/api/auto-sync/rules": `[{"instanceId":"r","arrProfileId":4,"enabled":false},{"instanceId":"r","arrProfileId":5,"enabled":true}]`,
		"/api/trash/status":    `{"pullError":"git fetch: exit status 128"}`,
	}
	a := fakeApp(t, KindClonarr, routes)
	got := mustRead(t, a)
	want := strings.Join([]string{
		"error sync:r:4 Profile HD Bluray could not be synced to Movies",
		"error sync:r:5 Profile UHD could not be synced to Movies",
		"warning gone:s:4 A profile is gone from Series",
		"warning guides Clonarr could not get the TRaSH Guides",
	}, "\n")
	if titles(got) != want {
		t.Fatalf("got\n%s\nwant\n%s", titles(got), want)
	}
	if off, on := byKey(got, "sync:r:4"), byKey(got, "sync:r:5"); !strings.Contains(off.Help, "The rule is off") || strings.Contains(on.Help, "rule is off") || off.Message == "" {
		t.Errorf("off %+v\non %+v", off, on)
	}
	for _, i := range got {
		if kindOf(KindClonarr, i.Key) == "" {
			t.Errorf("%s cannot be turned off", i.Key)
		}
	}

	// The list of rules is only for the advice.
	delete(routes, "/api/auto-sync/rules")
	if got := mustRead(t, a); titles(got) != want || strings.Contains(byKey(got, "sync:r:4").Help, "rule is off") {
		t.Errorf("without the rules: %s", titles(got))
	}
	// What was wrong with the guides is left alone when they cannot be read.
	routes["/api/trash/status"] = `<html>`
	if got := mustRead(t, a); byKey(got, "unread").Title == "" || byKey(got, "sync:r:5").Title == "" {
		t.Errorf("guides not read: %s", titles(got))
	}
	// No rules is fine, no list is not Clonarr.
	routes["/api/widget/summary"], routes["/api/trash/status"] = `{"rules":{"list":[]}}`, `{}`
	if got := mustRead(t, a); len(got) != 0 {
		t.Errorf("no rules: %s", titles(got))
	}
	routes["/api/widget/summary"] = `{}`
	if _, err := Read(context.Background(), a); err == nil {
		t.Error("an answer without rules must be told")
	}
}

func TestReadClonarr_OneRowForAnAppThatIsDown(t *testing.T) {
	rule := func(inst, id, msg string) string {
		return `{"instanceId":"` + inst + `","instanceName":"` + inst + `","profileName":"P` + id + `","arrProfileId":` + id + `,"lastSyncError":"` + msg + `"}`
	}
	const down = "Movies is not reachable: connection refused"
	routes := map[string]string{"/api/trash/status": `{}`}
	a := fakeApp(t, KindClonarr, routes)
	for n, rules := range [][]string{
		{rule("m", "1", down), rule("m", "2", "HTTP 400"), rule("m", "3", down), rule("s", "1", "Series became unreachable")},
		{rule("m", "2", "HTTP 400"), rule("m", "3", down), rule("s", "1", "Series became unreachable")},
	} {
		routes["/api/widget/summary"] = `{"rules":{"list":[` + strings.Join(rules, ",") + `]}}`
		got := mustRead(t, a)
		m := byKey(got, "sync:m:unreachable")
		if len(got) != 3 || byKey(got, "sync:m:2").Title == "" || byKey(got, "sync:s:unreachable").Title == "" ||
			!strings.HasPrefix(m.Help, []string{"2 profiles were", "One profile was"}[n]) {
			t.Errorf("%d: %s\n%+v", n, titles(got), m)
		}
	}
}
