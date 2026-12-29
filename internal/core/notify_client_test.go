package core

import "testing"

// The notification client must refuse redirects to another host, so a
// token sent in a header does not follow one.
func TestNotifyClientHasRedirectGuard(t *testing.T) {
	app, err := NewApp(t.TempDir())
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	if app.NotifyClient == nil || app.NotifyClient.CheckRedirect == nil {
		t.Fatal("NotifyClient has no CheckRedirect")
	}
}
