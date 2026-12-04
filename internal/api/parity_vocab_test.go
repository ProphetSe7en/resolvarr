package api

// Vocabulary checks across the tag families (audio, video resolution /
// codec / HDR, DV detail):
//
//   - every value the engine can emit is in the family's vocabulary,
//     so it can be ticked, renamed and cleaned up;
//   - the cleanup universe (AllPossible*) is exactly the vocabulary;
//   - the validators behind rules, schedules, scans and global config
//     accept every vocabulary value, as an allowed value and as a label
//     key, and refuse values from another family;
//   - every DV value has a readable name in notifications;
//   - upgrade safety: testdata/parity/vocabulary.json records each
//     family's values. A value added later fails this test until it is
//     a deliberate decision. For DV a new value must be opt-in, so rules
//     on "all values" don't start tagging it. Audio and video have no
//     opt-in, so a new value there is tagged by every "all values" rule
//     straight after the update; the failure says so.
//
// Regenerate after an intended change:
//
//	go test ./internal/api/ -run VocabParity -update-parity-golden

import (
	"encoding/json"
	"os"
	"reflect"
	"sort"
	"testing"

	"resolvarr/internal/core"
	"resolvarr/internal/core/engine"
)

func vocabFamilies() map[string][]string {
	codecs, channels, flags := engine.AudioVocabulary()
	res, codec, hdr := engine.VideoVocabulary()
	return map[string][]string{
		"audio":      append(append(append([]string(nil), codecs...), channels...), flags...),
		"resolution": res,
		"codec":      codec,
		"hdr":        hdr,
		"dv":         engine.DvDetailVocabulary(),
	}
}

func asSet(vs []string) map[string]bool {
	out := map[string]bool{}
	for _, v := range vs {
		out[v] = true
	}
	return out
}

func keysOf(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Raw values as Radarr/Sonarr report them, plus odd ones.
var (
	rawVideoCodecs = []string{"x264", "h264", "AVC", "x265", "h265", "HEVC", "AV1", "VP9", "MPEG-4", "XviD", "DivX", "MPEG2", "MPEG-2", "VC1", "VC-1", "WMV3", "", "unknown"}
	rawHdrTypes    = []string{"", "SDR", "HDR10", "HDR10Plus", "HLG", "PQ", "DV", "DV HDR10", "DV HDR10Plus", "DV HLG", "DV SDR", "HDR", "weird"}
	rawResolutions = []string{"", "3840x2160", "4096x1716", "3840x1600", "2560x1440", "1920x1080", "1920x800", "1440x1080", "1280x720", "1280x536", "720x576", "720x480", "640x360", "garbage"}
	rawHeights     = []int{0, 2160, 1600, 1440, 1080, 800, 720, 576, 480, 360}
	rawQuality     = []int{0, 2160, 1080, 720, 576, 480, 360, 240}
	rawAudioCodecs = []string{"", "TrueHD", "TrueHD Atmos", "DTS-X", "DTS:X", "DTS-HD MA", "DTS-HD HRA", "DTS-ES", "DTS", "EAC3", "EAC3 Atmos", "DD+", "AC3", "DD", "AAC", "HE-AAC", "FLAC", "PCM", "LPCM", "Opus", "MP3", "Vorbis", "unknown"}
	rawChannels    = []float64{0, 1, 1.0, 2, 2.1, 3, 4, 5, 5.1, 6, 6.1, 7.1, 8}
)

func allBuckets() engine.BucketConfig { return engine.BucketConfig{Enabled: true} }

func TestVocabParity_EmittedValuesAreInVocabulary(t *testing.T) {
	fam := vocabFamilies()
	audio := asSet(fam["audio"])
	video := asSet(append(append(append([]string(nil), fam["resolution"]...), fam["codec"]...), fam["hdr"]...))
	vcfg := engine.VideoTagsConfig{Resolution: allBuckets(), Codec: allBuckets(), HDR: allBuckets()}
	acfg := engine.AudioTagsConfig{Audio: allBuckets()}
	seenVideo, seenAudio := map[string]bool{}, map[string]bool{}

	for _, c := range rawVideoCodecs {
		for _, h := range rawHdrTypes {
			for _, r := range rawResolutions {
				for _, ht := range rawHeights {
					for _, q := range rawQuality {
						for _, bd := range []int{0, 8, 10} {
							mi := engine.MediaInfo{VideoCodec: c, VideoDynamicRangeType: h, VideoResolution: r, Height: ht, VideoBitDepth: bd}
							for _, tag := range engine.VideoTagsForFile(mi, q, vcfg) {
								seenVideo[tag] = true
								if !video[tag] {
									t.Errorf("video emitted %q (not in vocabulary) for %+v quality %d", tag, mi, q)
								}
							}
						}
					}
				}
			}
		}
	}
	for _, c := range rawAudioCodecs {
		for _, ch := range rawChannels {
			for _, feat := range []string{"", "Atmos"} {
				mi := engine.MediaInfo{AudioCodec: c, AudioChannels: ch, AudioAdditionalFeatures: feat}
				for _, tag := range engine.AudioTagsForFile(mi, acfg) {
					seenAudio[tag] = true
					if !audio[tag] {
						t.Errorf("audio emitted %q (not in vocabulary) for %+v", tag, mi)
					}
				}
			}
		}
	}
	dvAll := engine.DvDetailConfig{Enabled: true, AllowedValues: fam["dv"], SelectMode: "select"}
	dvVocab := asSet(fam["dv"])
	seenDv := map[string]bool{}
	for _, p := range []int{0, 4, 5, 7, 8, 9} {
		for _, l := range []string{"", "fel", "mel", "other"} {
			for _, cm := range []int{0, 2, 3, 4} {
				for _, id := range []int{0, 1, 2, 4, 6} {
					for _, tag := range engine.EmitDvDetailTags(engine.DvDetail{Profile: p, Layer: l, CMVersion: cm, CompatID: id}, dvAll) {
						seenDv[tag] = true
						if !dvVocab[tag] {
							t.Errorf("dv emitted %q (not in vocabulary) for profile %d layer %q cm %d compat %d", tag, p, l, cm, id)
						}
					}
				}
			}
		}
	}
	for _, tag := range engine.EmitNoDvTag(dvAll) {
		seenDv[tag] = true
	}

	// The other way round: every vocabulary value is reachable from some
	// input, or it is a value nothing can ever tag.
	for _, v := range fam["audio"] {
		if !seenAudio[v] {
			t.Errorf("audio value %q is never emitted by any test input", v)
		}
	}
	for _, f := range []string{"resolution", "codec", "hdr"} {
		for _, v := range fam[f] {
			if !seenVideo[v] {
				t.Errorf("%s value %q is never emitted by any test input", f, v)
			}
		}
	}
	for _, v := range fam["dv"] {
		if !seenDv[v] {
			t.Errorf("dv value %q is never emitted by any test input", v)
		}
	}
}

// Cleanup may only remove tags the engine could have made, and must be
// able to remove every one of them, also after a rename.
func TestVocabParity_CleanupUniverseIsVocabulary(t *testing.T) {
	fam := vocabFamilies()
	renamed := func(vs []string) map[string]string {
		m := map[string]string{}
		for _, v := range vs {
			m[v] = "x-" + v
		}
		return m
	}
	prefixed := func(vs []string, p string) []string {
		out := []string{}
		for _, v := range vs {
			out = append(out, p+v)
		}
		sort.Strings(out)
		return out
	}

	if got := keysOf(engine.AllPossibleAudioTags(engine.AudioTagsConfig{Audio: engine.BucketConfig{Enabled: true, Prefix: "a-"}})); !reflect.DeepEqual(got, prefixed(fam["audio"], "a-")) {
		t.Errorf("audio cleanup universe %v, vocabulary %v", got, prefixed(fam["audio"], "a-"))
	}
	if got := keysOf(engine.AllPossibleAudioTags(engine.AudioTagsConfig{Audio: engine.BucketConfig{Enabled: true, Labels: renamed(fam["audio"])}})); !reflect.DeepEqual(got, prefixed(fam["audio"], "x-")) {
		t.Errorf("audio cleanup universe with renamed labels %v", got)
	}

	vcfg := engine.VideoTagsConfig{
		Resolution: engine.BucketConfig{Enabled: true, Prefix: "r-"},
		Codec:      engine.BucketConfig{Enabled: true, Prefix: "c-"},
		HDR:        engine.BucketConfig{Enabled: true, Prefix: "h-", Labels: renamed(fam["hdr"])},
	}
	want := append(append(prefixed(fam["resolution"], "r-"), prefixed(fam["codec"], "c-")...), prefixed(fam["hdr"], "h-x-")...)
	sort.Strings(want)
	if got := keysOf(engine.AllPossibleVideoTags(vcfg)); !reflect.DeepEqual(got, want) {
		t.Errorf("video cleanup universe %v, want %v", got, want)
	}

	// DV: unticked and opt-in values stay removable.
	dcfg := engine.DvDetailConfig{Enabled: true, Prefix: "dv-", AllowedValues: []string{"mel"}, SelectMode: "select", Labels: map[string]string{"no-dv": "nodv"}}
	wantDv := prefixed(fam["dv"], "dv-")
	for i, v := range wantDv {
		if v == "dv-no-dv" {
			wantDv[i] = "dv-nodv"
		}
	}
	sort.Strings(wantDv)
	if got := keysOf(engine.AllPossibleDvDetailTags(dcfg)); !reflect.DeepEqual(got, wantDv) {
		t.Errorf("dv cleanup universe %v, want %v", got, wantDv)
	}
}

func TestVocabParity_ValidatorsAcceptVocabulary(t *testing.T) {
	fam := vocabFamilies()
	labels := func(vs []string) map[string]string {
		m := map[string]string{}
		for _, v := range vs {
			m[v] = "lbl-" + v
		}
		return m
	}
	bucket := func(vs []string) core.TagBucket {
		return core.TagBucket{Enabled: true, AllowedValues: vs, SelectMode: "select", Labels: labels(vs)}
	}

	if err := validateAudioTagsConfig(core.AudioTagsConfig{Audio: bucket(fam["audio"])}); err != nil {
		t.Errorf("audio vocabulary refused: %v", err)
	}
	if err := validateVideoTagsConfig(core.VideoTagsConfig{Resolution: bucket(fam["resolution"]), Codec: bucket(fam["codec"]), HDR: bucket(fam["hdr"])}); err != nil {
		t.Errorf("video vocabulary refused: %v", err)
	}
	if err := validateDvDetailConfig(core.DvDetailConfig{Enabled: true, AllowedValues: fam["dv"], SelectMode: "select", Labels: labels(fam["dv"])}); err != nil {
		t.Errorf("dv vocabulary refused: %v", err)
	}

	// A value from another family, or an unknown one, is refused, both
	// as an allowed value and as a label key.
	wrong := []struct {
		name string
		err  error
	}{
		{"hdr value in audio", validateAudioTagsConfig(core.AudioTagsConfig{Audio: core.TagBucket{Enabled: true, AllowedValues: []string{"hdr10"}}})},
		{"codec value in hdr", validateVideoTagsConfig(core.VideoTagsConfig{HDR: core.TagBucket{Enabled: true, AllowedValues: []string{"h265"}}})},
		{"resolution label in codec", validateVideoTagsConfig(core.VideoTagsConfig{Codec: core.TagBucket{Enabled: true, Labels: map[string]string{"1080p": "fullhd"}}})},
		{"video value in dv", validateDvDetailConfig(core.DvDetailConfig{Enabled: true, AllowedValues: []string{"dv"}})},
		{"unknown dv label", validateDvDetailConfig(core.DvDetailConfig{Enabled: true, Labels: map[string]string{"dvprofile9": "p9"}})},
	}
	for _, w := range wrong {
		if w.err == nil {
			t.Errorf("%s: accepted", w.name)
		}
	}
}

func TestVocabParity_DvNotificationNames(t *testing.T) {
	seen := map[string]string{}
	for _, v := range engine.DvDetailVocabulary() {
		name := dvDetailHumanLabel(v)
		if name == v {
			t.Errorf("dv value %q has no readable name in notifications", v)
		}
		if other, dup := seen[name]; dup {
			t.Errorf("dv values %q and %q share the name %q", other, v, name)
		}
		seen[name] = v
	}
}

// vocabGolden is the recorded state of each family.
type vocabGolden struct {
	Families map[string][]string `json:"families"`
	DvOptIn  []string            `json:"dvOptIn"`
}

func TestVocabParity_UpgradeSafety(t *testing.T) {
	fam := vocabFamilies()
	optIn := engine.DvDetailOptInValues()

	// "All values" on DV means every value except the opt-in ones.
	allMode := engine.EmittableDvDetailTags(engine.DvDetailConfig{Enabled: true})
	wantAll := []string{}
	optSet := asSet(optIn)
	for _, v := range fam["dv"] {
		if !optSet[v] {
			wantAll = append(wantAll, v)
		}
	}
	sort.Strings(wantAll)
	if got := keysOf(allMode); !reflect.DeepEqual(got, wantAll) {
		t.Errorf("dv all-values emits %v, want vocabulary minus opt-in %v", got, wantAll)
	}

	path := parityGoldenPath("vocabulary.json")
	now := vocabGolden{Families: map[string][]string{}, DvOptIn: sortedCopy(optIn)}
	for f, vs := range fam {
		now.Families[f] = sortedCopy(vs)
	}
	if *updateParityGolden {
		b, _ := json.MarshalIndent(now, "", "  ")
		if err := os.WriteFile(path, append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s (run with -update-parity-golden): %v", path, err)
	}
	var was vocabGolden
	if err := json.Unmarshal(b, &was); err != nil {
		t.Fatal(err)
	}
	for f, vs := range now.Families {
		before := asSet(was.Families[f])
		for _, v := range vs {
			if before[v] {
				continue
			}
			switch {
			case f == "dv" && !optSet[v]:
				t.Errorf("new dv value %q is not opt-in: every rule on \"all values\" would start tagging it after the update. Add it to dvDetailOptIn.", v)
			case f == "dv":
				t.Errorf("new dv value %q (opt-in). Confirm and run -update-parity-golden.", v)
			default:
				t.Errorf("new %s value %q: %s has no opt-in, so every rule on \"all values\" tags it straight after the update. Decide whether that is wanted, then run -update-parity-golden.", f, v, f)
			}
		}
		for _, v := range was.Families[f] {
			if !asSet(vs)[v] {
				t.Errorf("%s value %q was removed: rules that allow or rename it fail validation after the update, and its tags are no longer cleaned up.", f, v)
			}
		}
	}
	for _, v := range was.DvOptIn {
		if !optSet[v] {
			t.Errorf("dv value %q is no longer opt-in: rules on \"all values\" would start tagging it after the update.", v)
		}
	}
}
