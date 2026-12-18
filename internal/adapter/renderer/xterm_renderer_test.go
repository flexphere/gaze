package renderer

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"image"
	"image/color"
	"io"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/image/draw"

	"github.com/flexphere/gaze/internal/domain"
)

var kittyAPC = regexp.MustCompile(`\x1b_G([^;]*);([^\x1b]*)\x1b\\`)

// decodeXtermFrame joins the chunks of one transmission and returns the
// control keys of the first chunk and the inflated pixels.
func decodeXtermFrame(t *testing.T, seq string) (string, []byte) {
	t.Helper()
	matches := kittyAPC.FindAllStringSubmatch(seq, -1)
	if len(matches) == 0 {
		t.Fatalf("no Kitty graphics sequence in %q", seq)
	}
	var encoded strings.Builder
	for _, m := range matches {
		encoded.WriteString(m[2])
	}
	compressed, err := base64.StdEncoding.DecodeString(encoded.String())
	if err != nil {
		t.Fatalf("decoding base64: %v", err)
	}
	zr, err := zlib.NewReader(bytes.NewReader(compressed))
	if err != nil {
		t.Fatalf("opening zlib stream: %v", err)
	}
	pix, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("inflating: %v", err)
	}
	return matches[0][1], pix
}

func newXtermTestSetup(imgW, imgH, cols, rows int) (*XtermRenderer, *domain.ImageEntity, *domain.Viewport) {
	src := image.NewRGBA(image.Rect(0, 0, imgW, imgH))
	for i := range src.Pix {
		src.Pix[i] = 0xff
	}
	img := domain.NewImageEntity(src, "test.png", "png")
	vp := domain.NewViewport(domain.DefaultConfig().Viewport)
	vp.SetCellAspectRatio(2)
	vp.SetTerminalSize(cols, rows)
	vp.SetImageSize(imgW, imgH)
	r := NewXtermRenderer(func() (float64, float64) { return 8, 16 })
	return r, img, vp
}

func TestXtermRenderer_Display(t *testing.T) {
	tests := []struct {
		name        string
		imgW, imgH  int
		opaqueRight int // pixels from the left that hold the image on row 0
	}{
		// 400x100 fits 40x5 cells (320x80 px): the image fills 40x(320/4/16=5) cells.
		{"wide image fills the width", 400, 100, 320},
		// 100x400 fits 10 rows: 10 rows * 16 px = 160 px high, 40 px wide.
		{"tall image is letterboxed on the right", 100, 400, 40},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, img, vp := newXtermTestSetup(tt.imgW, tt.imgH, 40, 10)
			if err := r.Upload(img); err != nil {
				t.Fatal(err)
			}

			seq, err := r.Display(vp)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(seq, "\x1b[H") {
				t.Errorf("sequence does not start at the top-left cell: %q", seq[:10])
			}
			control, pix := decodeXtermFrame(t, seq)
			for _, key := range []string{"a=T", "f=32", "s=320", "v=160", "o=z", "c=40", "r=10", "C=1"} {
				if !strings.Contains(","+control+",", ","+key+",") {
					t.Errorf("control %q lacks %s", control, key)
				}
			}
			if strings.Contains(control, "q=") {
				t.Errorf("control %q suppresses the reply that paces frames", control)
			}
			if got, want := len(pix), 320*160*4; got != want {
				t.Fatalf("pixel bytes = %d, want %d", got, want)
			}
			alpha := func(x, y int) byte { return pix[(y*320+x)*4+3] }
			if alpha(0, 0) != 0xff || alpha(tt.opaqueRight-1, 0) != 0xff {
				t.Errorf("image area is not opaque")
			}
			if tt.opaqueRight < 320 && alpha(tt.opaqueRight, 0) != 0 {
				t.Errorf("letterbox at x=%d is not transparent", tt.opaqueRight)
			}
		})
	}
}

func TestXtermRenderer_DisplayUsesUniqueIDs(t *testing.T) {
	r, img, vp := newXtermTestSetup(400, 100, 40, 10)
	if err := r.Upload(img); err != nil {
		t.Fatal(err)
	}
	idOf := func() string {
		seq, err := r.Display(vp)
		if err != nil {
			t.Fatal(err)
		}
		return regexp.MustCompile(`i=\d+`).FindString(seq)
	}
	first, second, third := idOf(), idOf(), idOf()
	if first == second {
		t.Errorf("consecutive frames use the same ID %s", first)
	}
	if first == third || second == third {
		t.Errorf("frames reuse IDs: %s, %s, %s", first, second, third)
	}
}

func TestXtermRenderer_DisplayDeletesPreviousFrame(t *testing.T) {
	r, img, vp := newXtermTestSetup(10, 10, 2, 2)
	if err := r.Upload(img); err != nil {
		t.Fatal(err)
	}
	first, err := r.Display(vp)
	if err != nil {
		t.Fatal(err)
	}
	id := regexp.MustCompile(`i=\d+`).FindString(first)
	second, err := r.Display(vp)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(second, "a=d,d=I,"+id+",q=2") {
		t.Errorf("previous frame %s was not deleted", id)
	}
}

func TestXtermRenderer_DisplayPreservesStraightAlpha(t *testing.T) {
	r, _, vp := newXtermTestSetup(1, 1, 1, 1)
	r.cellSize = func() (float64, float64) { return 1, 1 }
	src := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	src.SetNRGBA(0, 0, color.NRGBA{R: 200, G: 100, B: 50, A: 128})
	if err := r.Upload(domain.NewImageEntity(src, "test.png", "png")); err != nil {
		t.Fatal(err)
	}
	seq, err := r.Display(vp)
	if err != nil {
		t.Fatal(err)
	}
	_, pix := decodeXtermFrame(t, seq)
	want := []byte{199, 99, 49, 128}
	if !bytes.Equal(pix, want) {
		t.Errorf("pixels = %v, want %v", pix, want)
	}
}

func TestXtermRenderer_DisplayWithMinimapSendsOneImage(t *testing.T) {
	r, img, vp := newXtermTestSetup(400, 400, 40, 10)
	if err := r.Upload(img); err != nil {
		t.Fatal(err)
	}
	if err := r.UploadMinimap(img, 8, 4, vp.CellAspect()); err != nil {
		t.Fatal(err)
	}
	vp.ZoomIn()
	seq, err := r.DisplayWithMinimap(vp, 8, 4, "#ff0000")
	if err != nil {
		t.Fatal(err)
	}
	matches := kittyAPC.FindAllStringSubmatch(seq, -1)
	transmissions := 0
	for _, match := range matches {
		if strings.Contains(match[1], "a=T") {
			transmissions++
		}
	}
	if transmissions != 1 {
		t.Fatalf("image transmissions = %d, want 1", transmissions)
	}
	_, pix := decodeXtermFrame(t, seq)
	foundRed := false
	for y := 96; y < 160; y++ {
		for x := 256; x < 320; x++ {
			i := (y*320 + x) * 4
			if pix[i] > 180 && pix[i+1] < 50 && pix[i+2] < 50 {
				foundRed = true
			}
		}
	}
	if !foundRed {
		t.Error("minimap indicator is missing from the frame")
	}
}

func TestXtermRenderer_DisplayMinimap(t *testing.T) {
	r, img, vp := newXtermTestSetup(400, 400, 40, 10)
	if err := r.Upload(img); err != nil {
		t.Fatal(err)
	}
	vp.ZoomIn()
	if err := r.UploadMinimap(img, 8, 4, vp.CellAspect()); err != nil {
		t.Fatal(err)
	}

	first, err := r.DisplayMinimap(vp, 8, 4, "#ff0000")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(first, "\x1b[7;33H") {
		t.Errorf("minimap is not moved to the bottom-right corner: %q", first[:10])
	}
	if !strings.Contains(first, "a=T,f=32") {
		t.Errorf("first minimap is not transmitted: %q", first[:40])
	}

	// The frame overwrites the minimap's tiles, which deletes it in the
	// addon, so an unchanged minimap is still transmitted to the other ID.
	again, err := r.DisplayMinimap(vp, 8, 4, "#ff0000")
	if err != nil {
		t.Fatal(err)
	}
	firstID := regexp.MustCompile(`i=\d+`).FindString(first)
	secondID := regexp.MustCompile(`i=\d+`).FindString(again)
	if !strings.Contains(again, "a=T,f=32") || secondID == firstID {
		t.Errorf("unchanged minimap IDs = %s, %s", firstID, secondID)
	}
}

func TestXtermRenderer_DisplayMinimapPreservesStraightAlpha(t *testing.T) {
	r, _, vp := newXtermTestSetup(16, 16, 4, 4)
	src := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			src.SetNRGBA(x, y, color.NRGBA{R: 200, G: 100, B: 50, A: 128})
		}
	}
	img := domain.NewImageEntity(src, "test.png", "png")
	if err := r.UploadMinimap(img, 4, 4, vp.CellAspect()); err != nil {
		t.Fatal(err)
	}
	seq, err := r.DisplayMinimap(vp, 4, 4, "#ff0000")
	if err != nil {
		t.Fatal(err)
	}
	match := kittyAPC.FindStringSubmatch(seq)
	if match == nil {
		t.Fatal("missing minimap")
	}
	pix, err := base64.StdEncoding.DecodeString(match[2])
	if err != nil {
		t.Fatal(err)
	}
	w := r.minimap.minimapW
	center := pix[(w*2+2)*4:][:4]
	if !bytes.Equal(center, []byte{199, 99, 49, 128}) {
		t.Errorf("thumbnail pixel = %v", center)
	}
	if !bytes.Equal(pix[:4], []byte{255, 0, 0, 230}) {
		t.Errorf("border pixel = %v", pix[:4])
	}
}

func TestXtermRenderer_UploadFrameConvertsOnce(t *testing.T) {
	r := NewXtermRenderer(func() (float64, float64) { return 8, 16 })
	frame := image.NewPaletted(image.Rect(0, 0, 2, 2), color.Palette{color.White})
	if err := r.UploadFrame(frame); err != nil {
		t.Fatal(err)
	}
	first := r.src
	if err := r.UploadFrame(frame); err != nil {
		t.Fatal(err)
	}
	if r.src != first {
		t.Errorf("frame was converted again")
	}
}

func TestBuildControlledChunks(t *testing.T) {
	encoded := strings.Repeat("A", 4096+10)
	got := buildControlledChunks(7, "a=T,f=32", encoded)
	want := "\x1b_Gi=7,a=T,f=32,m=1;" + strings.Repeat("A", 4096) + "\x1b\\" +
		"\x1b_Gi=7,m=0;" + strings.Repeat("A", 10) + "\x1b\\"
	if got != want {
		t.Errorf("buildControlledChunks() = %q, want %q", got, want)
	}
}

func TestScaler(t *testing.T) {
	dst := image.Rect(0, 0, 100, 100)
	tests := []struct {
		name string
		src  image.Rectangle
		want draw.Interpolator
	}{
		{"enlarging", image.Rect(0, 0, 50, 50), draw.ApproxBiLinear},
		{"shrinking a little", image.Rect(0, 0, 199, 150), draw.ApproxBiLinear},
		{"shrinking to half", image.Rect(0, 0, 200, 100), draw.BiLinear},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := scaler(tt.src, dst); got != tt.want {
				t.Errorf("scaler() = %v, want %v", got, tt.want)
			}
		})
	}
}
