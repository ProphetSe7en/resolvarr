package engine

import "testing"

func TestKeepFileAudio(t *testing.T) {
	cases := []struct {
		name, pack, file, want string
		ok                     bool
	}{
		{"2.0 file in 5.1 Atmos pack, dots",
			"Show.S01.1080p.NF.WEB-DL.DDP5.1.Atmos.H.264-GRP",
			"Show.S01E01.Black.1080p.NF.WEB-DL.DDP2.0.H.264-GRP",
			"Show.S01.1080p.NF.WEB-DL.DDP2.0.H.264-GRP", true},
		{"2.0 file in spaced pack",
			"Show S01 1080p NF WEB-DL DDP 5.1 Atmos H.264-GRP",
			"Show.S01E01.1080p.NF.WEB-DL.DDP2.0.H.264-GRP",
			"Show S01 1080p NF WEB-DL DDP2.0 H.264-GRP", true},
		{"DD+ pack, AAC file",
			"Show S02 720p AMZN WEB-DL DD+ 5.1 H.264-GRP",
			"Show.S02E03.720p.AMZN.WEB-DL.AAC2.0.H.264-GRP",
			"Show S02 720p AMZN WEB-DL AAC2.0 H.264-GRP", true},
		{"file with Atmos keeps it",
			"Show.S01.2160p.WEB-DL.DDP5.1.H.265-GRP",
			"Show.S01E02.2160p.WEB-DL.DDP.Atmos.7.1.H.265-GRP",
			"Show.S01.2160p.WEB-DL.DDP.Atmos.7.1.H.265-GRP", true},
		{"TrueHD Atmos pack, DTS-HD file",
			"Show.S01.1080p.BluRay.TrueHD.Atmos.7.1.x264-GRP",
			"Show.S01E05.1080p.BluRay.DTS-HD.MA.5.1.x264-GRP",
			"Show.S01.1080p.BluRay.DTS-HD.MA.5.1.x264-GRP", true},
		{"same channels: pack audio used (Atmos can still be added)",
			"Show.S01.1080p.NF.WEB-DL.DDP5.1.Atmos.H.264-GRP",
			"Show.S01E02.1080p.NF.WEB-DL.DDP5.1.H.264-GRP", "", false},
		{"DDPA same channels", "Show.S01.1080p.WEB-DL.DDPA5.1.H.264-GRP",
			"Show.S01E02.1080p.WEB-DL.DDP5.1.H.264-GRP", "", false},
		{"file without audio", "Show.S01.1080p.WEB-DL.DDP5.1.H.264-GRP",
			"show.s01e02.1080p.web.h264-grp", "", false},
		{"pack without channels", "Show.S01.1080p.WEB-DL.H.264-GRP",
			"Show.S01E02.1080p.WEB-DL.DDP2.0.H.264-GRP", "", false},
		{"H.264 and 5.1 without codec are not audio", "Show.S01.1080p.WEB-DL.5.1.H.264-GRP",
			"Show.S01E02.1080p.WEB-DL.DDP2.0.H.264-GRP", "", false},
		{"multi-audio file is left alone",
			"Show S01 1080p BluRay TrueHD Atmos 7.1 x264-GRP",
			"Show.S01E01.1080p.BluRay.DD.5.1.TrueHD.Atmos.7.1.x264-GRP", "", false},
		{"multi-audio pack is left alone",
			"Show S01 1080p BluRay DTS-HD MA 5.1 AC3 2.0 x264-GRP",
			"Show.S01E01.1080p.BluRay.DTS-HD.MA.7.1.x264-GRP", "", false},
		{"episode title before the resolution is not audio",
			"Show S01 1080p WEB-DL DDP5.1 H.264-GRP",
			"Show.S01E01.Magnum.Opus.2.0.1080p.WEB-DL.DDP5.1.H.264-GRP", "", false},
		{"HE-AAC is not read as AAC",
			"Show.S01.1080p.WEB-DL.HE-AAC2.0.H.264-GRP",
			"Show.S01E01.1080p.WEB-DL.AAC5.1.H.264-GRP", "", false},
		{"dotted pack with a spaced suffix keeps dots",
			"Show.S01.1080p.WEB-DL.DDP5.1.H.264-GRP [tag]",
			"Show.S01E01.1080p.WEB-DL.DD+.2.0.H.264-GRP",
			"Show.S01.1080p.WEB-DL.DD+.2.0.H.264-GRP [tag]", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := KeepFileAudio(tc.pack, tc.file)
			if ok != tc.ok || got != tc.want {
				t.Fatalf("KeepFileAudio(%q, %q) = (%q, %v), want (%q, %v)", tc.pack, tc.file, got, ok, tc.want, tc.ok)
			}
		})
	}
}

// A 2.0 file in a 5.1 Atmos pack, end to end at the engine level: the
// per-episode title keeps the file's 2.0, and the audio trigger finds
// nothing missing.
func TestKeepFileAudioStopsAudioTrigger(t *testing.T) {
	pack := "Show S01 1080p NF WEB-DL DDP5.1 Atmos H.264-GRP"
	file := "Show.S01E01.Pilot.1080p.NF.WEB-DL.DDP2.0.H.264-GRP"
	if m := DiffMissingAudio(file, pack); len(m) == 0 {
		t.Fatalf("precondition: the pack title should report missing audio, got none")
	}
	title, ok := KeepFileAudio(pack, file)
	if !ok {
		t.Fatalf("KeepFileAudio did not apply")
	}
	if m := DiffMissingAudio(file, title); len(m) != 0 {
		t.Fatalf("audio trigger still fires: %v", m)
	}
	ep, ok := BuildSeasonPackEpisodeTitle(title, "S01E01", 1)
	if !ok || ep != "Show S01E01 1080p NF WEB-DL DDP2.0 H.264-GRP" {
		t.Fatalf("episode title = %q, %v", ep, ok)
	}
}
