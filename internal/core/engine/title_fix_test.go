package engine

import "testing"

func TestTitlePartEnd(t *testing.T) {
	cases := []struct {
		name   string
		series bool
		want   string // the title part, "" when not found
	}{
		{"Varg.Veum.Kvinnen.I.Kjoeleskapet.2008.NORWEGiAN.1080p.AMZN.WEB-DL.H.264-NORViNE", false, "Varg.Veum.Kvinnen.I.Kjoeleskapet"},
		{"1917.2019.1080p.BluRay.x264-GRP", false, "1917"},
		{"Blade.Runner.2049.2017.2160p.UHD.BluRay-GRP", false, "Blade.Runner.2049"},
		{"2001.A.Space.Odyssey.1968.1080p.BluRay-GRP", false, "2001.A.Space.Odyssey"},
		{"Some Movie (2020) 1080p WEB-DL", false, "Some Movie"},
		{"NoYear.1080p.WEB-DL-GRP", false, ""},
		{"24.Stjerners.Julekalender.S04E05.NORWEGiAN.1080p.NRK.WEB-DL.H.264-NORViNE", true, "24.Stjerners.Julekalender"},
		{"Show.Name.S01.1080p.WEB-DL-GRP", true, "Show.Name"},
		{"Show Name 1x05 720p", true, "Show Name"},
		{"Show.Name.S01E01E02.1080p-GRP", true, "Show.Name"},
		{"Show.2024.12.06.1080p-GRP", true, ""},
		{"S01E01.1080p-GRP", true, ""},
		{"Movie.2019.DVDRip.x264-2020", false, "Movie"},
		{"[SubsPlease] Show S01E01 [1080p]", true, ""},
	}
	for _, c := range cases {
		end, ok := TitlePartEnd(c.name, c.series)
		got := ""
		if ok {
			got = c.name[:end]
		}
		if got != c.want {
			t.Errorf("%s: title part %q, want %q", c.name, got, c.want)
		}
	}
}

func TestTitleFixCandidates_RealCases(t *testing.T) {
	has := func(list []string, s string) bool {
		for _, x := range list {
			if x == s {
				return true
			}
		}
		return false
	}
	// The two names that imported after a rename by hand.
	got, ok := TitleFixCandidates("Varg.Veum.Kvinnen.I.Kjoeleskapet.2008.NORWEGiAN.1080p.AMZN.WEB-DL.H.264-NORViNE", false, "Varg Veum - Woman in the Fridge", nil, 2008)
	if !ok || !has(got, "Varg.Veum.Woman.in.the.Fridge.2008.NORWEGiAN.1080p.AMZN.WEB-DL.H.264-NORViNE") {
		t.Errorf("movie candidates = %v", got)
	}
	got, ok = TitleFixCandidates("24.Stjerners.Julekalender.S04E05.NORWEGiAN.1080p.NRK.WEB-DL.H.264-NORViNE", true, "24-stjerners julekalender (NO)", nil, 2022)
	if !ok || !has(got, "24.stjerners.julekalender.NO.S04E05.NORWEGiAN.1080p.NRK.WEB-DL.H.264-NORViNE") {
		t.Errorf("series candidates = %v", got)
	}
	// Without the suffix too, for Arrs whose titles have none.
	if !has(got, "24.stjerners.julekalender.S04E05.NORWEGiAN.1080p.NRK.WEB-DL.H.264-NORViNE") {
		t.Errorf("series candidates miss the no-suffix form: %v", got)
	}
}

func TestTitleFixCandidates_PrefixAndSeriesYear(t *testing.T) {
	got, ok := TitleFixCandidates("[SubsPlease] Norsk Tittel S01E01 [1080p]", true, "English Title", nil, 2020)
	if !ok || len(got) != 1 || got[0] != "[SubsPlease] English Title S01E01 [1080p]" {
		t.Errorf("prefix: %v", got)
	}
	got, _ = TitleFixCandidates("Doktor.Hvem.S01E01.1080p-GRP", true, "Doctor Who (2005)", nil, 2005)
	if len(got) < 2 || got[0] != "Doctor.Who.2005.S01E01.1080p-GRP" || got[1] != "Doctor.Who.S01E01.1080p-GRP" {
		t.Errorf("series year: %v", got)
	}
}

func TestTitleCandidates(t *testing.T) {
	got := TitleCandidates("Asbjørns julekalender", []string{"Ocean's Eleven (2001)"}, 2001, ".")
	want := []string{"Asbjørns.julekalender", "Asbjorns.julekalender", "Oceans.Eleven"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	if s := TitleCandidates("Movie", nil, 0, " "); len(s) != 1 || s[0] != "Movie" {
		t.Errorf("space separator: %v", s)
	}
}

func TestTitleFixCandidates_KeepsSpacesAndSkipsSameName(t *testing.T) {
	got, ok := TitleFixCandidates("Some Movie 2020 1080p WEB-DL-GRP", false, "Some Movie", nil, 2020)
	if !ok || len(got) != 0 {
		t.Errorf("same title should give no candidates, got %v", got)
	}
	got, _ = TitleFixCandidates("Den Store 2020 1080p WEB-DL-GRP", false, "The Big One", nil, 2020)
	if len(got) != 1 || got[0] != "The Big One 2020 1080p WEB-DL-GRP" {
		t.Errorf("got %v", got)
	}
}
