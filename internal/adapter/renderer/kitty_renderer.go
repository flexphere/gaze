package renderer

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/image/draw"

	"github.com/flexphere/gaze/internal/domain"
)

var imageIDCounter uint32

// maxFrameBytesPerSecond caps how much animation frame data is written to the
// terminal. tmux passthrough in particular slows down the whole terminal when
// flooded, so frames that would exceed the budget are skipped: the animation
// drops frames instead of making the terminal sluggish.
const maxFrameBytesPerSecond = 1 << 20

// KittyRenderer implements RendererPort using the Kitty Graphics Protocol.
type KittyRenderer struct {
	imageID      uint32
	spareID      uint32 // back buffer for animation frames (0 until the first frame)
	imgW         int
	imgH         int
	minimapID    uint32
	minimapBase  *image.RGBA // downscaled thumbnail (reused each frame)
	minimapFrame *image.RGBA // reusable work buffer for compositing
	minimapW     int         // minimap image width in pixels
	minimapH     int         // minimap image height in pixels

	// Minimap indicator cache to skip re-upload when unchanged
	prevIndicator   [4]int // pxLeft, pxTop, pxRight, pxBottom
	prevBorderColor string // cached border color
	prevCached      bool   // true when cache is valid

	// Animation frame state
	framePayloads map[image.Image]framePayload // encoded once per frame, reused every loop
	nextFrameAt   time.Time                    // frames before this time are skipped
	frontSrc      image.Image                  // frame shown under imageID
	now           func() time.Time             // replaceable clock for tests
}

// framePayload is an encoded frame ready to be chunked into an upload sequence.
type framePayload struct {
	format  string // Kitty transmission keys, e.g. "f=32,s=4,v=3,o=z"
	encoded string // base64 data
}

// NewKittyRenderer creates a new KittyRenderer.
func NewKittyRenderer() *KittyRenderer {
	return &KittyRenderer{now: time.Now}
}

// Upload encodes and transmits the image to the terminal via Kitty graphics protocol.
func (r *KittyRenderer) Upload(img *domain.ImageEntity) error {
	r.imageID = atomic.AddUint32(&imageIDCounter, 1)
	r.imgW = img.Width
	r.imgH = img.Height
	r.frontSrc = img.Source

	return r.uploadImage(r.imageID, img.Source)
}

// UploadFrame transmits an animation frame into the back buffer image and
// swaps it with the displayed one. Display then places the new frame and
// removes the placement of the old one. The frame is skipped when the
// transfer budget (maxFrameBytesPerSecond) is exhausted.
//
// Two image IDs are alternated instead of retransmitting under one ID:
// retransmitting the displayed image may drop its placement, and Bubbletea
// does not rewrite a line whose content is unchanged, so an identical
// placement sequence would never be re-emitted. Alternating IDs changes the
// placement sequence every frame and keeps the old frame visible until the
// new one is placed.
func (r *KittyRenderer) UploadFrame(src image.Image) error {
	seq, err := r.buildFrameUpload(src)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprint(os.Stdout, seq); err != nil {
		return fmt.Errorf("writing frame upload: %w", err)
	}
	return nil
}

// buildFrameUpload builds the upload sequence for the back buffer and swaps
// the front and back image IDs. It returns an empty string, leaving the
// displayed frame as is, when the frame is skipped by the transfer budget or
// is already displayed.
func (r *KittyRenderer) buildFrameUpload(src image.Image) (string, error) {
	// Frames skipped by the budget are still counted as shown by the caller,
	// so the displayed frame can come around again. Resending it would spend
	// the budget without changing the picture and, when the loop length lines
	// up with the wait, freeze the animation on that frame.
	if src == r.frontSrc {
		return "", nil
	}

	now := r.now()
	if now.Before(r.nextFrameAt) {
		return "", nil
	}

	payload, err := r.framePayload(src)
	if err != nil {
		return "", err
	}

	if r.spareID == 0 {
		r.spareID = atomic.AddUint32(&imageIDCounter, 1)
	}
	seq := buildChunkedUploadSequence(r.spareID, payload)
	r.imageID, r.spareID = r.spareID, r.imageID
	r.frontSrc = src
	r.nextFrameAt = now.Add(time.Duration(len(seq)) * time.Second / maxFrameBytesPerSecond)
	return seq, nil
}

// framePayload returns the cached encoding of src, encoding it on first use.
func (r *KittyRenderer) framePayload(src image.Image) (framePayload, error) {
	if p, ok := r.framePayloads[src]; ok {
		return p, nil
	}
	p, err := encodeFramePayload(src)
	if err != nil {
		return framePayload{}, err
	}
	if r.framePayloads == nil {
		r.framePayloads = make(map[image.Image]framePayload)
	}
	r.framePayloads[src] = p
	return p, nil
}

// Display generates the Kitty graphics escape sequence for the given viewport.
func (r *KittyRenderer) Display(vp *domain.Viewport) (string, error) {
	rect := vp.VisibleRect()

	srcX := rect.Min.X
	srcY := rect.Min.Y
	srcW := rect.Dx()
	srcH := rect.Dy()

	// Clamp source dimensions to valid range
	if srcW <= 0 || srcH <= 0 {
		return "", nil
	}

	displayCols, displayRows, ok := displayCells(vp, srcW, srcH)
	if !ok {
		return "", nil
	}

	// Clear previous display and show new frame
	// Move cursor to top-left, clear screen area, then display
	output := "\x1b[H" // move cursor to top-left
	output += fmt.Sprintf("\x1b_Ga=p,i=%d,p=1,x=%d,y=%d,w=%d,h=%d,c=%d,r=%d,q=2\x1b\\",
		r.imageID, srcX, srcY, srcW, srcH, displayCols, displayRows)
	if r.spareID > 0 {
		// Remove the previous animation frame now that the new one is placed.
		output += fmt.Sprintf("\x1b_Ga=d,d=i,i=%d,q=2\x1b\\", r.spareID)
	}

	return output, nil
}

// displayCells returns how many terminal cells a srcW x srcH source rectangle
// occupies when fitted into the viewport's terminal area, preserving its
// aspect ratio. ok is false when the terminal area is empty.
func displayCells(vp *domain.Viewport, srcW, srcH int) (cols, rows int, ok bool) {
	termCols := vp.TermWidth
	termRows := vp.TermHeight
	if termCols <= 0 || termRows <= 0 {
		return 0, 0, false
	}

	cellAspect := vp.CellAspect()
	imgAspect := float64(srcW) / float64(srcH)
	termAspect := float64(termCols) / (float64(termRows) * cellAspect)

	if imgAspect > termAspect {
		// Image is wider than terminal area
		cols = termCols
		rows = int(math.Round(float64(termCols) / imgAspect / cellAspect))
	} else {
		// Image is taller than terminal area
		rows = termRows
		cols = int(math.Round(float64(termRows) * cellAspect * imgAspect))
	}

	return max(cols, 1), max(rows, 1), true
}

// Clear removes the image from the terminal.
func (r *KittyRenderer) Clear() error {
	if r.imageID > 0 {
		fmt.Printf("\x1b_Ga=d,d=i,i=%d\x1b\\", r.imageID)
	}
	if r.spareID > 0 {
		fmt.Printf("\x1b_Ga=d,d=i,i=%d\x1b\\", r.spareID)
	}
	return nil
}

// UploadMinimap creates a downscaled thumbnail base image for the minimap.
// The base is kept in memory; actual upload happens in DisplayMinimap each frame
// (with the viewport indicator rectangle drawn on top).
func (r *KittyRenderer) UploadMinimap(img *domain.ImageEntity, cols, rows int, cellAspect float64) error {
	// Delete existing minimap image from terminal before assigning a new ID
	if r.minimapID > 0 {
		fmt.Printf("\x1b_Ga=d,d=i,i=%d\x1b\\", r.minimapID)
	}
	r.minimapID = atomic.AddUint32(&imageIDCounter, 1)
	r.prepareMinimapBase(img, cols, rows, cellAspect)
	return nil
}

// prepareMinimapBase downscales the image and prepares reusable buffers.
func (r *KittyRenderer) prepareMinimapBase(img *domain.ImageEntity, cols, rows int, cellAspect float64) {
	// Calculate pixel dimensions for the minimap.
	// Use a base cell width and derive height from aspect ratio.
	const baseCellW = 8.0
	cellH := baseCellW * cellAspect
	pixW := int(math.Round(float64(cols) * baseCellW))
	pixH := int(math.Round(float64(rows) * cellH))

	// Preserve aspect ratio within the target area
	imgAspect := float64(img.Width) / float64(img.Height)
	targetAspect := float64(pixW) / float64(pixH)

	if imgAspect > targetAspect {
		pixH = int(math.Round(float64(pixW) / imgAspect))
	} else {
		pixW = int(math.Round(float64(pixH) * imgAspect))
	}

	if pixW < 1 {
		pixW = 1
	}
	if pixH < 1 {
		pixH = 1
	}

	r.minimapW = pixW
	r.minimapH = pixH

	// Downscale image using high-quality CatmullRom interpolation
	r.minimapBase = image.NewRGBA(image.Rect(0, 0, pixW, pixH))
	draw.CatmullRom.Scale(r.minimapBase, r.minimapBase.Bounds(), img.Source, img.Source.Bounds(), draw.Over, nil)

	// Allocate reusable work buffer for per-frame compositing
	r.minimapFrame = image.NewRGBA(image.Rect(0, 0, pixW, pixH))

	// Reset indicator cache
	r.prevIndicator = [4]int{}
	r.prevBorderColor = ""
	r.prevCached = false
}

// DisplayMinimap composites the viewport indicator onto the minimap base,
// and returns all escape sequences as a single string so they are written
// atomically through Bubbletea's View() output.
//
// Re-transmits with the same image ID (which auto-replaces the old data in the
// terminal) and uses raw RGBA pixel data (f=32) to avoid expensive PNG encoding.
func (r *KittyRenderer) DisplayMinimap(vp *domain.Viewport, cols, rows int, borderColor string) (string, error) {
	if r.minimapID == 0 || r.minimapBase == nil || cols <= 0 || rows <= 0 {
		return "", nil
	}

	indicator, ok := r.minimapIndicator(vp)
	if !ok {
		return "", nil
	}

	startRow, startCol := minimapPosition(vp, cols, rows)

	// Build placement command (always needed since main image re-render may overwrite)
	placeCmd := fmt.Sprintf("\x1b[%d;%dH\x1b_Ga=p,i=%d,p=1,c=%d,r=%d,z=1,q=2\x1b\\",
		startRow, startCol, r.minimapID, cols, rows)

	// Skip re-upload if indicator rectangle and border color haven't changed.
	// The image is already in terminal memory; just re-place it.
	if !r.composeMinimap(indicator, borderColor) {
		return placeCmd, nil
	}

	// Build all escape sequences into one string so they are output atomically.
	// Re-transmitting with the same ID auto-replaces old data in the terminal.
	var out strings.Builder

	// 1. Upload frame with raw RGBA (f=32) — same ID auto-replaces old image
	uploadSeq := buildRGBAUploadSequence(r.minimapID, r.minimapFrame)
	out.WriteString(uploadSeq)

	// 2. Place minimap
	out.WriteString(placeCmd)

	return out.String(), nil
}

// minimapPosition returns the 1-based row and column of the minimap's
// top-left cell, which puts the minimap in the bottom-right corner.
func minimapPosition(vp *domain.Viewport, cols, rows int) (row, col int) {
	return max(vp.TermHeight-rows+1, 1), max(vp.TermWidth-cols+1, 1)
}

// minimapIndicator returns the visible area of the viewport in minimap pixel
// coordinates (left, top, right, bottom). ok is false when the image size is
// unknown.
func (r *KittyRenderer) minimapIndicator(vp *domain.Viewport) (indicator [4]int, ok bool) {
	imgW := float64(vp.ImgWidth)
	imgH := float64(vp.ImgHeight)
	if imgW <= 0 || imgH <= 0 {
		return [4]int{}, false
	}

	// Calculate indicator rectangle in pixel coordinates
	visRect := vp.VisibleRect()
	pxLeft := int(math.Round(float64(visRect.Min.X) / imgW * float64(r.minimapW)))
	pxTop := int(math.Round(float64(visRect.Min.Y) / imgH * float64(r.minimapH)))
	pxRight := int(math.Round(float64(visRect.Max.X) / imgW * float64(r.minimapW)))
	pxBottom := int(math.Round(float64(visRect.Max.Y) / imgH * float64(r.minimapH)))

	pxLeft = clampInt(pxLeft, 0, r.minimapW-1)
	pxTop = clampInt(pxTop, 0, r.minimapH-1)
	pxRight = clampInt(pxRight, 1, r.minimapW)
	pxBottom = clampInt(pxBottom, 1, r.minimapH)

	// Ensure the rectangle has at least 1px width/height after clamping
	if pxRight <= pxLeft {
		pxRight = pxLeft + 1
	}
	if pxBottom <= pxTop {
		pxBottom = pxTop + 1
	}
	// Re-clamp to bounds
	if pxRight > r.minimapW {
		pxRight = r.minimapW
	}
	if pxBottom > r.minimapH {
		pxBottom = r.minimapH
	}

	return [4]int{pxLeft, pxTop, pxRight, pxBottom}, true
}

// composeMinimap draws the indicator onto a copy of the minimap thumbnail in
// minimapFrame. It returns false, leaving minimapFrame as is, when the
// indicator and border color are the same as the last composed ones.
func (r *KittyRenderer) composeMinimap(indicator [4]int, borderColor string) bool {
	if r.prevCached && indicator == r.prevIndicator && borderColor == r.prevBorderColor {
		return false
	}

	copy(r.minimapFrame.Pix, r.minimapBase.Pix)
	drawRect(r.minimapFrame, indicator[0], indicator[1], indicator[2], indicator[3], parseHexColor(borderColor))

	r.prevIndicator = indicator
	r.prevBorderColor = borderColor
	r.prevCached = true
	return true
}

// ClearMinimap removes the minimap image from the terminal.
func (r *KittyRenderer) ClearMinimap() error {
	if r.minimapID > 0 {
		fmt.Printf("\x1b_Ga=d,d=i,i=%d\x1b\\", r.minimapID)
	}
	// Invalidate cache so next DisplayMinimap re-uploads
	r.prevCached = false
	return nil
}

// drawRect draws a visible indicator rectangle on the image.
// Uses the given border color with a dark outline for contrast.
func drawRect(img *image.RGBA, left, top, right, bottom int, border color.RGBA) {
	outline := color.RGBA{R: 0, G: 0, B: 0, A: 200}

	// Draw outline (1px outside the border)
	drawRectBorder(img, left-1, top-1, right+1, bottom+1, outline)
	// Draw main border
	drawRectBorder(img, left, top, right, bottom, border)
}

// parseHexColor parses a hex color string like "#FF0000" into a color.RGBA.
// Falls back to white on invalid input.
func parseHexColor(hex string) color.RGBA {
	c := color.RGBA{R: 255, G: 255, B: 255, A: 230}
	if len(hex) == 0 {
		return c
	}
	if hex[0] == '#' {
		hex = hex[1:]
	}
	if len(hex) != 6 {
		return c
	}
	r, ok1 := parseHexByte(hex[0:2])
	g, ok2 := parseHexByte(hex[2:4])
	b, ok3 := parseHexByte(hex[4:6])
	if !ok1 || !ok2 || !ok3 {
		return c
	}
	return color.RGBA{R: r, G: g, B: b, A: 230}
}

func parseHexByte(s string) (byte, bool) {
	var val byte
	for _, c := range s {
		val <<= 4
		switch {
		case c >= '0' && c <= '9':
			val |= byte(c - '0')
		case c >= 'a' && c <= 'f':
			val |= byte(c - 'a' + 10)
		case c >= 'A' && c <= 'F':
			val |= byte(c - 'A' + 10)
		default:
			return 0, false
		}
	}
	return val, true
}

// drawRectBorder draws a 1px rectangle border on the image.
func drawRectBorder(img *image.RGBA, left, top, right, bottom int, c color.RGBA) {
	bounds := img.Bounds()

	for x := left; x < right; x++ {
		if x >= bounds.Min.X && x < bounds.Max.X {
			if top >= bounds.Min.Y && top < bounds.Max.Y {
				img.SetRGBA(x, top, c)
			}
			if bottom-1 >= bounds.Min.Y && bottom-1 < bounds.Max.Y {
				img.SetRGBA(x, bottom-1, c)
			}
		}
	}
	for y := top; y < bottom; y++ {
		if y >= bounds.Min.Y && y < bounds.Max.Y {
			if left >= bounds.Min.X && left < bounds.Max.X {
				img.SetRGBA(left, y, c)
			}
			if right-1 >= bounds.Min.X && right-1 < bounds.Max.X {
				img.SetRGBA(right-1, y, c)
			}
		}
	}
}

// buildUploadSequence creates the Kitty upload escape sequences as a string
// using PNG encoding. Used for the main image upload.
func buildUploadSequence(id uint32, img image.Image) (string, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return "", fmt.Errorf("encoding image to PNG: %w", err)
	}

	encoded := base64.StdEncoding.EncodeToString(buf.Bytes())

	var out strings.Builder
	const chunkSize = 4096
	for i := 0; i < len(encoded); i += chunkSize {
		end := i + chunkSize
		if end > len(encoded) {
			end = len(encoded)
		}
		chunk := encoded[i:end]

		more := 1
		if end >= len(encoded) {
			more = 0
		}

		if i == 0 {
			fmt.Fprintf(&out, "\x1b_Gi=%d,f=100,a=t,t=d,q=2,m=%d;%s\x1b\\", id, more, chunk)
		} else {
			fmt.Fprintf(&out, "\x1b_Gi=%d,m=%d;%s\x1b\\", id, more, chunk)
		}
	}

	return out.String(), nil
}

// densePix returns the pixel bytes of img without row padding. The pixel
// buffer is used directly if it's densely packed (stride == 4*width and origin
// at 0,0). Otherwise rows are copied, which can happen with sub-images.
func densePix(img *image.RGBA) []byte {
	bounds := img.Bounds()
	w := bounds.Dx()
	h := bounds.Dy()

	const bytesPerPixel = 4
	if bounds.Min.X == 0 && bounds.Min.Y == 0 && img.Stride == w*bytesPerPixel {
		return img.Pix
	}
	pix := make([]byte, w*h*bytesPerPixel)
	for y := 0; y < h; y++ {
		srcOff := (y+bounds.Min.Y)*img.Stride + bounds.Min.X*bytesPerPixel
		dstOff := y * w * bytesPerPixel
		copy(pix[dstOff:dstOff+w*bytesPerPixel], img.Pix[srcOff:srcOff+w*bytesPerPixel])
	}
	return pix
}

// buildRGBAUploadSequence creates Kitty upload escape sequences using raw RGBA
// pixel data (f=32). This is much faster than PNG encoding since it skips the
// compression step and uses the image's pixel buffer directly.
func buildRGBAUploadSequence(id uint32, img *image.RGBA) string {
	bounds := img.Bounds()
	w := bounds.Dx()
	h := bounds.Dy()

	pix := densePix(img)

	encoded := base64.StdEncoding.EncodeToString(pix)

	var out strings.Builder
	const chunkSize = 4096
	for i := 0; i < len(encoded); i += chunkSize {
		end := i + chunkSize
		if end > len(encoded) {
			end = len(encoded)
		}
		chunk := encoded[i:end]

		more := 1
		if end >= len(encoded) {
			more = 0
		}

		if i == 0 {
			fmt.Fprintf(&out, "\x1b_Gi=%d,f=32,s=%d,v=%d,a=t,t=d,q=2,m=%d;%s\x1b\\",
				id, w, h, more, chunk)
		} else {
			fmt.Fprintf(&out, "\x1b_Gi=%d,m=%d;%s\x1b\\", id, more, chunk)
		}
	}

	return out.String()
}

// encodeFramePayload encodes an animation frame. RGBA frames are sent as
// zlib-compressed raw pixels (o=z), which is cheap to encode and shrinks the
// large flat areas typical of GIFs; other images fall back to PNG.
func encodeFramePayload(src image.Image) (framePayload, error) {
	rgba, ok := src.(*image.RGBA)
	if !ok {
		var buf bytes.Buffer
		if err := png.Encode(&buf, src); err != nil {
			return framePayload{}, fmt.Errorf("encoding frame to PNG: %w", err)
		}
		return framePayload{format: "f=100", encoded: base64.StdEncoding.EncodeToString(buf.Bytes())}, nil
	}

	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	if _, err := zw.Write(densePix(rgba)); err != nil {
		return framePayload{}, fmt.Errorf("compressing frame: %w", err)
	}
	if err := zw.Close(); err != nil {
		return framePayload{}, fmt.Errorf("compressing frame: %w", err)
	}
	bounds := rgba.Bounds()
	return framePayload{
		format:  fmt.Sprintf("f=32,s=%d,v=%d,o=z", bounds.Dx(), bounds.Dy()),
		encoded: base64.StdEncoding.EncodeToString(buf.Bytes()),
	}, nil
}

// buildChunkedUploadSequence splits an encoded payload into Kitty upload
// escape sequences.
func buildChunkedUploadSequence(id uint32, p framePayload) string {
	var out strings.Builder
	const chunkSize = 4096
	for i := 0; i < len(p.encoded); i += chunkSize {
		end := min(i+chunkSize, len(p.encoded))
		more := 0
		if end < len(p.encoded) {
			more = 1
		}
		if i == 0 {
			fmt.Fprintf(&out, "\x1b_Gi=%d,%s,a=t,t=d,q=2,m=%d;%s\x1b\\", id, p.format, more, p.encoded[i:end])
		} else {
			fmt.Fprintf(&out, "\x1b_Gi=%d,m=%d;%s\x1b\\", id, more, p.encoded[i:end])
		}
	}
	return out.String()
}

// uploadImage encodes and transmits an image to the terminal.
func (r *KittyRenderer) uploadImage(id uint32, img image.Image) error {
	seq, err := buildUploadSequence(id, img)
	if err != nil {
		return err
	}
	fmt.Print(seq)
	return nil
}

func clampInt(val, min, max int) int {
	if val < min {
		return min
	}
	if val > max {
		return max
	}
	return val
}
