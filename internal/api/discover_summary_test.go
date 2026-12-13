package api

import "testing"

func TestDiscoverSummaryText(t *testing.T) {
	mk := func(known, fresh, check int) *scanResponse {
		r := &scanResponse{}
		for i := 0; i < known; i++ {
			r.Discovered = append(r.Discovered, scanDiscoveredGroup{Known: true})
		}
		for i := 0; i < fresh; i++ {
			r.Discovered = append(r.Discovered, scanDiscoveredGroup{})
		}
		for i := 0; i < check; i++ {
			r.Discovered = append(r.Discovered, scanDiscoveredGroup{LooksLikeMessage: true})
		}
		r.Totals.Discovered = len(r.Discovered)
		return r
	}
	for _, c := range []struct {
		resp *scanResponse
		want string
	}{
		{mk(0, 0, 0), "0 new release-group candidates"},
		{mk(0, 1, 0), "1 new release-group candidate"},
		{mk(0, 1, 2), "1 new release-group candidate, 2 to check"},
		{mk(10, 1, 1), "12 release groups pass the filters, 1 of them new, 1 to check"},
	} {
		if got := discoverSummaryText(c.resp); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}
