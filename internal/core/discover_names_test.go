package core

import "testing"

func TestLooksLikeMessage_Boundary(t *testing.T) {
	if LooksLikeMessage("abcdefghijklmnopqrst") { // 20 characters
		t.Error("a 20-character name must not be flagged")
	}
	if !LooksLikeMessage("abcdefghijklmnopqrstu") { // 21 characters
		t.Error("a 21-character name must be flagged")
	}
	if LooksLikeMessage("  FraMeSToR  ") {
		t.Error("surrounding spaces must not count")
	}
}

func TestDiscoverNames_SetStatusMovesBetweenLists(t *testing.T) {
	var d DiscoverNames
	long := "Downloaded From Some Site Dot Com"
	if !d.NeedsCheck(long) {
		t.Fatal("an unchecked long name must need a check")
	}
	d.SetStatus(long, DiscoverNameIgnored)
	if !d.IsIgnored(long) || d.IsConfirmed(long) || d.NeedsCheck(long) {
		t.Fatalf("after ignored: %+v", d)
	}
	d.SetStatus(long, DiscoverNameGroup)
	if d.IsIgnored(long) || !d.IsConfirmed(long) || d.NeedsCheck(long) {
		t.Fatalf("after group: %+v", d)
	}
	d.SetStatus(long, DiscoverNameNone)
	if !d.IsEmpty() || !d.NeedsCheck(long) {
		t.Fatalf("after none: %+v", d)
	}
}

func TestDiscoverNames_CaseInsensitiveAndNoDuplicates(t *testing.T) {
	var d DiscoverNames
	d.SetStatus("SomeGroup", DiscoverNameIgnored)
	d.SetStatus("somegroup", DiscoverNameIgnored)
	if len(d.Ignored) != 1 || d.Ignored[0] != "somegroup" {
		t.Fatalf("Ignored = %v, want [somegroup]", d.Ignored)
	}
	if !d.IsIgnored("SOMEGROUP") {
		t.Error("lookup must ignore case")
	}
	if d.SetStatus("x", "bogus") || d.SetStatus("   ", DiscoverNameIgnored) {
		t.Error("unknown status or empty name must be refused")
	}
}

func TestConfigStore_GetDeepCopiesDiscoverNames(t *testing.T) {
	store := NewConfigStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *Config) {
		c.DiscoverNames = map[string]DiscoverNames{"radarr": {Ignored: []string{"a", "b"}}}
	}); err != nil {
		t.Fatal(err)
	}
	snap := store.Get()
	snap.DiscoverNames["radarr"].Ignored[0] = "changed"
	if got := store.Get().DiscoverNamesFor("radarr").Ignored[0]; got != "a" {
		t.Errorf("store changed through a snapshot: %q", got)
	}
}
