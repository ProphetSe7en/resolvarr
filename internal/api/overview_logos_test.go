package api

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"resolvarr/internal/core"
)

func logoServer(t *testing.T) (*Server, *core.ConfigStore) {
	t.Helper()
	store := core.NewConfigStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	return &Server{App: &core.App{Config: store}}, store
}

// A dark mark in the middle of a big white canvas, like a logo saved from
// a web page.
func logoOnWhite(w, h int) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{255, 255, 255, 255})
		}
	}
	for y := h/2 - 20; y < h/2+20; y++ {
		for x := w/2 - 100; x < w/2+100; x++ {
			img.SetNRGBA(x, y, color.NRGBA{10, 10, 10, 255})
		}
	}
	var buf bytes.Buffer
	png.Encode(&buf, img)
	return buf.Bytes()
}

func uploadLogo(s *Server, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/overview/logos", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	s.handleUploadOverviewLogo(rec, req)
	return rec
}

func TestOverviewLogo_UploadTrimsAndClears(t *testing.T) {
	s, _ := logoServer(t)
	rec := uploadLogo(s, logoOnWhite(1200, 700))
	if rec.Code != 200 {
		t.Fatalf("upload = %d %s", rec.Code, rec.Body.String())
	}
	var res logoUploadResult
	json.Unmarshal(rec.Body.Bytes(), &res)
	if !res.HasBg || res.Tone != "dark" {
		t.Fatalf("hasBg=%v tone=%q", res.HasBg, res.Tone)
	}
	// 200x40 mark plus a little air, not the 1200x700 canvas.
	if res.Width > 220 || res.Height > 60 || res.Width < 200 {
		t.Fatalf("not trimmed: %dx%d", res.Width, res.Height)
	}
	f, err := os.Open(filepath.Join(s.overviewLogoDir(), res.ID+".png"))
	if err != nil {
		t.Fatal(err)
	}
	img, _ := png.Decode(f)
	f.Close()
	if _, _, _, a := img.At(0, 0).RGBA(); a != 0 {
		t.Fatalf("corner of the cleaned logo is not see-through")
	}
	if _, err := os.Stat(filepath.Join(s.overviewLogoDir(), res.ID+"-keep.png")); err != nil {
		t.Fatalf("keep variant missing: %v", err)
	}

	// Served as a PNG, and only names of the right shape.
	get := func(name string) int {
		req := httptest.NewRequest(http.MethodGet, "/api/overview/logos/"+name, nil)
		req.SetPathValue("file", name)
		rec := httptest.NewRecorder()
		s.handleGetOverviewLogo(rec, req)
		if rec.Code == 200 && rec.Header().Get("Content-Type") != "image/png" {
			t.Fatalf("served as %q", rec.Header().Get("Content-Type"))
		}
		return rec.Code
	}
	if c := get(res.ID + ".png"); c != 200 {
		t.Fatalf("GET = %d", c)
	}
	for _, bad := range []string{"../resolvarr.json", res.ID + ".svg", "abc.png"} {
		if c := get(bad); c != 404 {
			t.Fatalf("GET %q = %d, want 404", bad, c)
		}
	}
}

func TestOverviewLogo_Refuses(t *testing.T) {
	s, _ := logoServer(t)
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	if rec := uploadLogo(s, svg); rec.Code != 400 {
		t.Fatalf("svg = %d, want 400", rec.Code)
	}
	wide := image.NewNRGBA(image.Rect(0, 0, 5000, 1))
	var buf bytes.Buffer
	png.Encode(&buf, wide)
	if rec := uploadLogo(s, buf.Bytes()); rec.Code != 400 || !strings.Contains(rec.Body.String(), "3000") {
		t.Fatalf("too wide = %d %s", rec.Code, rec.Body.String())
	}
	if rec := uploadLogo(s, bytes.Repeat([]byte{0x89}, 3<<20)); rec.Code != 400 {
		t.Fatalf("too big = %d", rec.Code)
	}
}

func TestOverviewLogo_PruneKeepsUsedAndNew(t *testing.T) {
	s, store := logoServer(t)
	dir := s.overviewLogoDir()
	os.MkdirAll(dir, 0o755)
	old := time.Now().Add(-25 * time.Hour)
	for _, n := range []string{"aaaaaaaaaaaaaaaa.png", "aaaaaaaaaaaaaaaa-keep.png", "bbbbbbbbbbbbbbbb.png", "cccccccccccccccc.png", "dddddddddddddddd.png.tmp"} {
		os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o644)
	}
	for _, n := range []string{"aaaaaaaaaaaaaaaa.png", "aaaaaaaaaaaaaaaa-keep.png", "bbbbbbbbbbbbbbbb.png", "dddddddddddddddd.png.tmp"} {
		os.Chtimes(filepath.Join(dir, n), old, old)
	}
	store.Update(func(c *core.Config) {
		c.Overview.Cards = map[string][]core.OverviewCard{"radarr": {{ID: "c1", Logo: "aaaaaaaaaaaaaaaa"}}}
	})
	s.pruneOverviewLogos()
	exists := func(n string) bool { _, err := os.Stat(filepath.Join(dir, n)); return err == nil }
	if !exists("aaaaaaaaaaaaaaaa.png") || !exists("aaaaaaaaaaaaaaaa-keep.png") {
		t.Fatal("a logo in use was deleted")
	}
	if exists("bbbbbbbbbbbbbbbb.png") {
		t.Fatal("an old unused logo was kept")
	}
	if exists("dddddddddddddddd.png.tmp") {
		t.Fatal("a stray temp file was kept")
	}
	if !exists("cccccccccccccccc.png") {
		t.Fatal("a new logo was deleted before its card was saved")
	}
}

func TestOverviewLogo_TransparentLogoKeepsItsLook(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 400, 200))
	for y := 80; y < 120; y++ {
		for x := 100; x < 300; x++ {
			img.SetNRGBA(x, y, color.NRGBA{250, 250, 250, 255})
		}
	}
	clean, _, hasBg := processLogo(img)
	if hasBg || logoTone(clean) != "light" || clean.Bounds().Dx() > 210 {
		t.Fatalf("hasBg=%v tone=%s w=%d", hasBg, logoTone(clean), clean.Bounds().Dx())
	}
}

// White letters inside a red badge on a white page: the page goes, the
// letters stay.
func TestOverviewLogo_KeepsBackgroundColourInsideTheLogo(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 400, 200))
	for y := 0; y < 200; y++ {
		for x := 0; x < 400; x++ {
			c := color.NRGBA{255, 255, 255, 255}
			if x >= 100 && x < 300 && y >= 60 && y < 140 {
				c = color.NRGBA{200, 20, 20, 255}
				if x >= 150 && x < 250 && y >= 90 && y < 110 {
					c = color.NRGBA{255, 255, 255, 255}
				}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	clean, _, hasBg := processLogo(img)
	if !hasBg {
		t.Fatal("white page not seen as background")
	}
	b := clean.Bounds()
	mid := clean.NRGBAAt(b.Dx()/2, b.Dy()/2)
	if mid.A != 255 || mid.R != 255 {
		t.Fatalf("white letters inside the badge were removed: %+v", mid)
	}
	if clean.NRGBAAt(0, 0).A != 0 {
		t.Fatal("page around the badge was not removed")
	}
}

func TestOverviewLogo_RefusesEmptyImage(t *testing.T) {
	s, _ := logoServer(t)
	img := image.NewNRGBA(image.Rect(0, 0, 300, 100))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	var buf bytes.Buffer
	png.Encode(&buf, img)
	if rec := uploadLogo(s, buf.Bytes()); rec.Code != 400 || !strings.Contains(rec.Body.String(), "no logo") {
		t.Fatalf("blank image = %d %s", rec.Code, rec.Body.String())
	}
}

func TestOverviewCards_LogoMustExist(t *testing.T) {
	s, _ := logoServer(t)
	rec := overviewReq(t, s, http.MethodPut, "radarr", `[{"id":"c1","name":"DV","logo":"0123456789abcdef"}]`)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "gone") {
		t.Fatalf("missing logo = %d %s", rec.Code, rec.Body.String())
	}
}

// WebP logos, lossless and lossy, are read like PNG and saved as PNG.
func TestOverviewLogo_AcceptsWebP(t *testing.T) {
	for _, name := range []string{"logo-on-white.webp", "logo-on-white-lossy.webp"} {
		data, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		s, _ := logoServer(t)
		rec := uploadLogo(s, data)
		if rec.Code != 200 {
			t.Fatalf("%s: upload = %d %s", name, rec.Code, rec.Body.String())
		}
		var got struct {
			ID    string `json:"id"`
			HasBg bool   `json:"hasBg"`
			Tone  string `json:"tone"`
			Width int    `json:"width"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if !got.HasBg || got.Tone != "dark" || got.Width == 0 || got.Width >= 400 {
			t.Fatalf("%s: got %+v, want a trimmed dark logo with its white page removed", name, got)
		}
	}
}
