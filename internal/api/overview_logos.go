package api

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	_ "image/jpeg" // registers the JPEG decoder
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	_ "golang.org/x/image/webp" // registers the WebP decoder
)

// Logos the user uploads for Overview cards. resolvarr ships none: brand
// logos are trademarks, so only the user's own files are used.
//
// On upload the image is decoded (PNG, JPEG or WebP, never SVG), the empty
// edge around the logo is cut away, a solid background is made
// see-through, and the result is saved as PNG. Saving a fresh PNG also
// drops anything else the file carried.
const (
	logoMaxBytes   = 2 << 20
	logoMaxSide    = 3000 // larger images are refused before decoding
	logoOutW       = 1200 // stored size: plenty for a card, small on disk
	logoOutH       = 360
	logoMaxFiles   = 300
	logoKeepPrefix = "-keep"
	logoPruneAge   = 24 * time.Hour
)

// One upload is decoded at a time: a large image takes real memory.
var logoUploadSlot = make(chan struct{}, 1)

var (
	overviewLogoIDRe   = regexp.MustCompile(`^[a-f0-9]{16}$`)
	overviewLogoFileRe = regexp.MustCompile(`^([a-f0-9]{16})(-keep)?\.png$`)
)

func (s *Server) overviewLogoDir() string {
	return filepath.Join(s.App.Config.Dir(), "overview-logos")
}

type logoUploadResult struct {
	ID     string `json:"id"`
	HasBg  bool   `json:"hasBg"`
	Tone   string `json:"tone"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

func (s *Server) handleUploadOverviewLogo(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, logoMaxBytes))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, 400, "the image is larger than 2 MB")
		} else {
			writeError(w, 400, "the upload did not come through")
		}
		return
	}
	// Go by the bytes, not by what the browser says the file is.
	switch http.DetectContentType(data) {
	case "image/png", "image/jpeg", "image/webp":
	default:
		writeError(w, 400, "use a PNG, JPEG or WebP image")
		return
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		writeError(w, 400, "the image could not be read")
		return
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > logoMaxSide || cfg.Height > logoMaxSide {
		writeError(w, 400, "the image must be at most 3000 by 3000 pixels")
		return
	}
	select {
	case logoUploadSlot <- struct{}{}:
		defer func() { <-logoUploadSlot }()
	case <-r.Context().Done():
		return
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		writeError(w, 400, "the image could not be read")
		return
	}
	dir := s.overviewLogoDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		writeError(w, 500, "could not save the logo")
		return
	}
	s.pruneOverviewLogos()
	if countLogos(dir) >= logoMaxFiles {
		writeError(w, 400, "too many logos stored; remove some from cards first")
		return
	}

	clean, keep, hasBg := processLogo(src)
	if visibleShare(clean) < 0.005 {
		writeError(w, 400, "no logo was found in the image; try one with a plain background")
		return
	}
	var idb [8]byte
	if _, err := rand.Read(idb[:]); err != nil {
		writeError(w, 500, "could not save the logo")
		return
	}
	id := hex.EncodeToString(idb[:])
	if err := writeLogoPNG(filepath.Join(dir, id+".png"), clean); err != nil {
		writeError(w, 500, "could not save the logo")
		return
	}
	if hasBg {
		if err := writeLogoPNG(filepath.Join(dir, id+logoKeepPrefix+".png"), keep); err != nil {
			os.Remove(filepath.Join(dir, id+".png"))
			writeError(w, 500, "could not save the logo")
			return
		}
	}
	b := clean.Bounds()
	writeJSON(w, logoUploadResult{ID: id, HasBg: hasBg, Tone: logoTone(clean), Width: b.Dx(), Height: b.Dy()})
}

func (s *Server) handleGetOverviewLogo(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("file")
	if !overviewLogoFileRe.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(filepath.Join(s.overviewLogoDir(), name)) // #nosec G703 -- name matched overviewLogoFileRe above: hex id, optional -keep, .png, no path separators
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// A logo never changes under its id; a new upload gets a new one.
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeContent(w, r, name, st.ModTime(), f)
}

func countLogos(dir string) int {
	entries, _ := os.ReadDir(dir)
	n := 0
	for _, e := range entries {
		if m := overviewLogoFileRe.FindStringSubmatch(e.Name()); m != nil && m[2] == "" {
			n++
		}
	}
	return n
}

// pruneOverviewLogos deletes logo files no card uses, and leftovers of a
// write that did not finish. Files younger than a day stay: the card that
// will use them may still be open in the editor.
func (s *Server) pruneOverviewLogos() {
	dir := s.overviewLogoDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	used := map[string]bool{}
	for _, cards := range s.App.Config.Get().Overview.Cards {
		for _, c := range cards {
			if c.Logo != "" {
				used[c.Logo] = true
			}
		}
	}
	for _, e := range entries {
		m := overviewLogoFileRe.FindStringSubmatch(e.Name())
		stray := m == nil && strings.HasSuffix(e.Name(), ".png.tmp")
		if !stray && (m == nil || used[m[1]]) {
			continue
		}
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > logoPruneAge {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

func writeLogoPNG(path string, img image.Image) error {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// processLogo returns the logo with its background removed (clean), the
// logo as it was but with the empty edge cut (keep), and whether the image
// had a solid background at all. Without one both are the same image.
func processLogo(src image.Image) (clean, keep *image.NRGBA, hasBg bool) {
	img := toNRGBA(src, logoOutW*2, logoOutH*2) // work on a sane size
	bg, hasBg := cornerColor(img)

	box := contentBox(img, bg, hasBg)
	keep = crop(img, box)
	keep = shrink(keep, logoOutW, logoOutH)
	if !hasBg {
		return keep, keep, false
	}
	clean = removeBackground(keep, bg)
	// The cleaned edge may now be see-through; cut it again.
	clean = crop(clean, contentBox(clean, color.NRGBA{}, false))
	return clean, keep, true
}

// toNRGBA copies the image into one we can work on, picking every n-th
// pixel when it is larger than w x h, so a big upload is never copied at
// full size. shrink does the careful scaling afterwards.
func toNRGBA(src image.Image, w, h int) *image.NRGBA {
	b := src.Bounds()
	step := 1
	for b.Dx()/step > w*2 || b.Dy()/step > h*2 {
		step++
	}
	ow, oh := (b.Dx()+step-1)/step, (b.Dy()+step-1)/step
	out := image.NewNRGBA(image.Rect(0, 0, ow, oh))
	for y := 0; y < oh; y++ {
		for x := 0; x < ow; x++ {
			out.Set(x, y, src.At(b.Min.X+x*step, b.Min.Y+y*step))
		}
	}
	return shrink(out, w, h)
}

// visibleShare is the part of the image that is not see-through.
func visibleShare(img *image.NRGBA) float64 {
	n, total := 0, len(img.Pix)/4
	for i := 3; i < len(img.Pix); i += 4 {
		if img.Pix[i] > 16 {
			n++
		}
	}
	if total == 0 {
		return 0
	}
	return float64(n) / float64(total)
}

// cornerColor is the background when all four corners agree on an opaque
// colour; a logo that is already see-through has no background.
func cornerColor(img *image.NRGBA) (color.NRGBA, bool) {
	b := img.Bounds()
	pts := [][2]int{{0, 0}, {b.Dx() - 1, 0}, {0, b.Dy() - 1}, {b.Dx() - 1, b.Dy() - 1}}
	first := img.NRGBAAt(0, 0)
	for _, p := range pts {
		c := img.NRGBAAt(p[0], p[1])
		if c.A < 250 || colorDist(c, first) > 24 {
			return color.NRGBA{}, false
		}
	}
	return first, true
}

func colorDist(a, b color.NRGBA) int {
	d := func(x, y uint8) int {
		if x > y {
			return int(x - y)
		}
		return int(y - x)
	}
	m := d(a.R, b.R)
	if v := d(a.G, b.G); v > m {
		m = v
	}
	if v := d(a.B, b.B); v > m {
		m = v
	}
	return m
}

// contentBox is the smallest box around everything that is not background,
// with a little air around it.
func contentBox(img *image.NRGBA, bg color.NRGBA, hasBg bool) image.Rectangle {
	b := img.Bounds()
	x0, y0, x1, y1 := b.Dx(), b.Dy(), -1, -1
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			c := img.NRGBAAt(x, y)
			content := c.A > 16
			if hasBg {
				content = c.A > 16 && colorDist(c, bg) > 28
			}
			if content {
				if x < x0 {
					x0 = x
				}
				if x > x1 {
					x1 = x
				}
				if y < y0 {
					y0 = y
				}
				if y > y1 {
					y1 = y
				}
			}
		}
	}
	if x1 < 0 {
		return b // nothing found: keep the whole image
	}
	pad := (max(x1-x0, y1-y0) + 1) / 50
	return image.Rect(max(0, x0-pad), max(0, y0-pad), min(b.Dx(), x1+pad+1), min(b.Dy(), y1+pad+1))
}

func crop(img *image.NRGBA, r image.Rectangle) *image.NRGBA {
	out := image.NewNRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	for y := 0; y < r.Dy(); y++ {
		copy(out.Pix[y*out.Stride:y*out.Stride+r.Dx()*4], img.Pix[(r.Min.Y+y)*img.Stride+r.Min.X*4:])
	}
	return out
}

// removeBackground makes the background see-through: only the part that
// reaches the edge of the image, so white letters inside a red badge stay.
// Pixels on the border of that area fade, so anti-aliased outlines stay
// smooth.
func removeBackground(img *image.NRGBA, bg color.NRGBA) *image.NRGBA {
	const t = 40
	out := image.NewNRGBA(img.Bounds())
	copy(out.Pix, img.Pix)
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	dist := func(x, y int) int {
		i := y*img.Stride + x*4
		return colorDist(color.NRGBA{img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3]}, bg)
	}
	seen := make([]bool, w*h)
	queue := make([]int, 0, 2*(w+h))
	push := func(x, y int) {
		if x < 0 || y < 0 || x >= w || y >= h || seen[y*w+x] {
			return
		}
		seen[y*w+x] = true
		d := dist(x, y)
		i := y*out.Stride + x*4
		switch {
		case d < t:
			out.Pix[i+3] = 0
			queue = append(queue, y*w+x) // spread from here
		case d < 2*t:
			out.Pix[i+3] = uint8(int(out.Pix[i+3]) * (d - t) / t) // #nosec G115 -- t <= d < 2t, so the result is below the old alpha (0-255)
		}
	}
	for x := 0; x < w; x++ {
		push(x, 0)
		push(x, h-1)
	}
	for y := 0; y < h; y++ {
		push(0, y)
		push(w-1, y)
	}
	for len(queue) > 0 {
		p := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		x, y := p%w, p/w
		push(x+1, y)
		push(x-1, y)
		push(x, y+1)
		push(x, y-1)
	}
	return out
}

// shrink scales the image down (never up) to fit w x h, averaging the
// pixels each new pixel covers.
func shrink(img *image.NRGBA, w, h int) *image.NRGBA {
	b := img.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= w && sh <= h {
		return img
	}
	scale := min(float64(w)/float64(sw), float64(h)/float64(sh))
	dw, dh := max(1, int(float64(sw)*scale)), max(1, int(float64(sh)*scale))
	out := image.NewNRGBA(image.Rect(0, 0, dw, dh))
	for dy := 0; dy < dh; dy++ {
		sy0, sy1 := dy*sh/dh, max(dy*sh/dh+1, (dy+1)*sh/dh)
		for dx := 0; dx < dw; dx++ {
			sx0, sx1 := dx*sw/dw, max(dx*sw/dw+1, (dx+1)*sw/dw)
			var r, g, bl, a, n int
			for y := sy0; y < sy1; y++ {
				for x := sx0; x < sx1; x++ {
					c := img.NRGBAAt(x, y)
					// Weight colour by alpha so see-through pixels do not
					// darken the edge.
					r += int(c.R) * int(c.A)
					g += int(c.G) * int(c.A)
					bl += int(c.B) * int(c.A)
					a += int(c.A)
					n++
				}
			}
			if a > 0 {
				out.SetNRGBA(dx, dy, color.NRGBA{uint8(r / a), uint8(g / a), uint8(bl / a), uint8(a / n)}) // #nosec G115 -- averages of 0-255 channel values stay in 0-255
			}
		}
	}
	return out
}

// logoTone says whether the visible part of the logo is mostly dark or
// mostly light, so the page can flip it to stand out on the theme.
func logoTone(img *image.NRGBA) string {
	var sum, weight float64
	for i := 0; i < len(img.Pix); i += 4 {
		a := float64(img.Pix[i+3])
		if a < 16 {
			continue
		}
		l := 0.2126*float64(img.Pix[i]) + 0.7152*float64(img.Pix[i+1]) + 0.0722*float64(img.Pix[i+2])
		sum += l * a
		weight += a
	}
	if weight == 0 || sum/weight < 128 {
		return "dark"
	}
	return "light"
}
