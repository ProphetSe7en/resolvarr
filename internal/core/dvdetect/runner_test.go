package dvdetect

import (
	"context"
	"errors"
	"testing"
)

func TestRunner_Stub_Success(t *testing.T) {
	r := Runner{
		Stub: func(path string) (string, bool, error) {
			return "Profile: 7.6\nFEL\nCM v4.0\n", true, nil
		},
	}
	d, ok, err := r.Detect(context.Background(), "/fake/movie.mkv")
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if !ok {
		t.Fatal("expected ok=true")
	}
	if d.Profile != 7 || d.Layer != "fel" || d.CMVersion != 4 {
		t.Errorf("detail = %+v, want Profile=7 Layer=fel CMVersion=4", d)
	}
}

func TestRunner_Stub_NoRpu(t *testing.T) {
	// "API said DV but stream has no RPU" — stub returns ok=false
	// without an error. Caller treats this as "fall through to no-dv".
	r := Runner{
		Stub: func(path string) (string, bool, error) {
			return "", false, nil
		},
	}
	d, ok, err := r.Detect(context.Background(), "/fake/movie.mkv")
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if ok {
		t.Error("expected ok=false (no RPU)")
	}
	if d.Profile != 0 {
		t.Errorf("detail unexpectedly populated: %+v", d)
	}
}

func TestRunner_Stub_ExtractionFailed(t *testing.T) {
	// Hard error path — caller surfaces this as a per-file warning
	// rather than tagging.
	wantErr := errors.New("ffmpeg: invalid input")
	r := Runner{
		Stub: func(path string) (string, bool, error) {
			return "", false, wantErr
		},
	}
	_, _, err := r.Detect(context.Background(), "/fake/movie.mkv")
	if !errors.Is(err, wantErr) {
		t.Errorf("Detect err = %v, want wraps %v", err, wantErr)
	}
}

func TestRunner_NoStubNoBins_ReturnsToolsMissing(t *testing.T) {
	r := Runner{} // no Stub, no DvBin/FfBin
	_, _, err := r.Detect(context.Background(), "/fake/movie.mkv")
	if !errors.Is(err, ErrToolsMissing) {
		t.Errorf("Detect err = %v, want ErrToolsMissing", err)
	}
}

func TestRunner_BinsSetButMissing(t *testing.T) {
	r := Runner{
		DvBin: "/no/such/dovi_tool",
		FfBin: "/no/such/ffmpeg",
	}
	_, _, err := r.Detect(context.Background(), "/fake/movie.mkv")
	if !errors.Is(err, ErrToolsMissing) {
		t.Errorf("Detect err = %v, want ErrToolsMissing", err)
	}
}

func TestParseCompatID(t *testing.T) {
	// Trimmed ffmpeg 8.1 info-level input dumps.
	cases := map[string]string{
		"P8.4 HLG": `Input #0, matroska,webm, from 'x.mkv':
  Stream #0:0: Video: hevc (Main 10), yuv420p10le(tv, bt2020nc/bt2020/arib-std-b67), 3840x2160, 24 fps
    Side data:
      DOVI configuration record: version: 1.0, profile: 8, level: 6, rpu flag: 1, el flag: 0, bl flag: 1, compatibility id: 4, compression: 0
  Stream #0:1(eng): Audio: dts (dca) (DTS-HD MA), 48000 Hz, 5.1(side), s32p (24 bit)`,
		"P8.1":      `      DOVI configuration record: version: 1.0, profile: 8, level: 6, rpu flag: 1, el flag: 0, bl flag: 1, compatibility id: 1, compression: 0`,
		"P7.6":      `      DOVI configuration record: version: 1.0, profile: 7, level: 6, rpu flag: 1, el flag: 1, bl flag: 1, compatibility id: 6, compression: 0`,
		"no record": `  Stream #0:0: Video: hevc (Main 10), yuv420p10le(tv, bt2020nc/bt2020/smpte2084), 3840x2160`,
		"empty":     "",
	}
	want := map[string]int{"P8.4 HLG": 4, "P8.1": 1, "P7.6": 6, "no record": 0, "empty": 0}
	for name, in := range cases {
		if got := ParseCompatID(in); got != want[name] {
			t.Errorf("%s: ParseCompatID = %d, want %d", name, got, want[name])
		}
	}
}

func TestStderrTail(t *testing.T) {
	in := "Input #0\n  Stream #0:0: Video\nline3\n\nInvalid data found when processing input\n"
	if got := stderrTail(in); got != "line3 |  | Invalid data found when processing input" {
		t.Errorf("stderrTail = %q", got)
	}
}
