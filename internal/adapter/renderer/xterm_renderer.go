package renderer

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"fmt"
	"image"
	"math"
	"strings"
	"sync/atomic"

	"golang.org/x/image/draw"

	"github.com/flexphere/gaze/internal/domain"
)

// XtermRenderer implements RendererPort for xterm.js with @xterm/addon-image
// (used by Paseo, VS Code and other web based terminals). The addon speaks
// the Kitty graphics protocol but differs from kitty in ways that break
// KittyRenderer:
//
//   - The addon attaches an image to the cells it covers, one tile per cell.
//     Writing to or erasing a cell (Bubbletea appends EL to the lines it
//     redraws) drops that tile, so a frame must be drawn after Bubbletea's
//     own output, and a smaller frame leaves the tiles of a larger previous
//     frame behind.
//   - Every placement decodes the whole transmitted image again, then crops
//     and scales it in the browser. Placing a source rectangle of a large
//     image on each zoom or pan is slow.
//
// So each frame is cropped and scaled here to the pixel size of the image
// area, drawn on a transparent canvas that covers the whole image area, and
// sent with a=T. Every cell of the image area then gets a tile of the new
// frame, which replaces whatever the previous frame left. Each frame uses a
// fresh image ID so delayed replies cannot be mistaken for a newer frame.
type XtermRenderer struct {
	cellSize func() (width, height float64) // terminal cell size in pixels

	src       *image.RGBA                 // frame being shown, converted for fast scaling
	rgbaCache map[image.Image]*image.RGBA // converted animation frames
	canvas    *image.RGBA                 // reusable frame buffer

	frameID uint32 // most recently transmitted frame

	minimap      KittyRenderer // reuses the thumbnail and indicator code
	minimapIDs   [2]uint32
	minimapIndex int

	quiet bool // suppress the reply to each frame, see SuppressFrameReplies
}

// NewXtermRenderer creates an XtermRenderer. cellSize reports the terminal
// cell size in pixels; it is called on every frame so that it follows font
// size changes.
func NewXtermRenderer(cellSize func() (width, height float64)) *XtermRenderer {
	return &XtermRenderer{
		cellSize:   cellSize,
		minimapIDs: [2]uint32{atomic.AddUint32(&imageIDCounter, 1), atomic.AddUint32(&imageIDCounter, 1)},
	}
}

// Upload keeps the image for Display. Nothing is sent to the terminal: each
// frame is transmitted already cropped and scaled.
func (r *XtermRenderer) Upload(img *domain.ImageEntity) error {
	r.src = r.toRGBA(img.Source)
	return nil
}

// UploadFrame selects the animation frame that the next Display draws.
func (r *XtermRenderer) UploadFrame(src image.Image) error {
	r.src = r.toRGBA(src)
	return nil
}

// toRGBA converts src to *image.RGBA, for which x/image/draw has a fast
// scaling path. Animation frames are converted once and reused.
func (r *XtermRenderer) toRGBA(src image.Image) *image.RGBA {
	if rgba, ok := src.(*image.RGBA); ok {
		return rgba
	}
	if rgba, ok := r.rgbaCache[src]; ok {
		return rgba
	}
	rgba := image.NewRGBA(src.Bounds())
	draw.Draw(rgba, rgba.Bounds(), src, src.Bounds().Min, draw.Src)
	if r.rgbaCache == nil {
		r.rgbaCache = make(map[image.Image]*image.RGBA)
	}
	r.rgbaCache[src] = rgba
	return rgba
}

// Display returns the escape sequence that draws the visible part of the
// image over the whole image area, with the cursor at its top-left cell.
// The cursor does not move (C=1).
func (r *XtermRenderer) Display(vp *domain.Viewport) (string, error) {
	return r.display(vp, 0, 0, "")
}

// DisplayWithMinimap sends the image and minimap as one frame.
func (r *XtermRenderer) DisplayWithMinimap(vp *domain.Viewport, cols, rows int, borderColor string) (string, error) {
	return r.display(vp, cols, rows, borderColor)
}

func (r *XtermRenderer) display(vp *domain.Viewport, cols, rows int, borderColor string) (string, error) {
	if r.src == nil {
		return "", nil
	}
	rect := vp.VisibleRect()
	if rect.Dx() <= 0 || rect.Dy() <= 0 {
		return "", nil
	}
	displayCols, displayRows, ok := displayCells(vp, rect.Dx(), rect.Dy())
	if !ok {
		return "", nil
	}

	cellW, cellH := r.cellSize()
	canvasW := max(int(math.Round(float64(vp.TermWidth)*cellW)), 1)
	canvasH := max(int(math.Round(float64(vp.TermHeight)*cellH)), 1)
	if r.canvas == nil || r.canvas.Rect.Dx() != canvasW || r.canvas.Rect.Dy() != canvasH {
		r.canvas = image.NewRGBA(image.Rect(0, 0, canvasW, canvasH))
	} else {
		clear(r.canvas.Pix)
	}

	dst := image.Rect(0, 0,
		min(int(math.Round(float64(displayCols)*cellW)), canvasW),
		min(int(math.Round(float64(displayRows)*cellH)), canvasH))
	srcRect := rect.Add(r.src.Rect.Min)
	scaler(srcRect, dst).Scale(r.canvas, dst, r.src, srcRect, draw.Src, nil)

	straight := image.NewNRGBA(r.canvas.Bounds())
	draw.Draw(straight, straight.Bounds(), r.canvas, r.canvas.Bounds().Min, draw.Src)
	if cols > 0 && rows > 0 && r.minimap.minimapBase != nil {
		indicator, ok := r.minimap.minimapIndicator(vp)
		if ok {
			base := r.minimap.minimapBase
			minimap := image.NewNRGBA(base.Bounds())
			draw.Draw(minimap, minimap.Bounds(), base, base.Bounds().Min, draw.Src)
			pixels := &image.RGBA{Pix: minimap.Pix, Stride: minimap.Stride, Rect: minimap.Rect}
			drawRect(pixels, indicator[0], indicator[1], indicator[2], indicator[3], parseHexColor(borderColor))
			row, col := minimapPosition(vp, cols, rows)
			dst := image.Rect(int(math.Round(float64(col-1)*cellW)), int(math.Round(float64(row-1)*cellH)),
				int(math.Round(float64(col-1+cols)*cellW)), int(math.Round(float64(row-1+rows)*cellH)))
			draw.ApproxBiLinear.Scale(straight, dst, minimap, minimap.Bounds(), draw.Src, nil)
		}
	}
	payload, err := encodeNRGBAZlib(straight)
	if err != nil {
		return "", err
	}
	// Without q=2 the addon replies after the frame is drawn, which tells the
	// TUI when to send the next one (see tui.frameAck).
	control := fmt.Sprintf("a=T,%s,c=%d,r=%d,C=1", payload.format, vp.TermWidth, vp.TermHeight)
	if r.quiet {
		control += ",q=2"
	}
	id := atomic.AddUint32(&imageIDCounter, 1)
	seq := "\x1b[H" + buildControlledChunks(id, control, payload.encoded)
	if r.frameID != 0 {
		seq += fmt.Sprintf("\x1b_Ga=d,d=I,i=%d,q=2\x1b\\", r.frameID)
	}
	r.frameID = id
	return seq, nil
}

// SuppressFrameReplies makes the terminal not reply to frames. Use it when
// nothing reads the replies (--static), as they would otherwise show up in
// the shell as typed text.
func (r *XtermRenderer) SuppressFrameReplies() {
	r.quiet = true
}

// scaler picks the interpolator for scaling src to dst. ApproxBiLinear
// samples only the source pixels next to each destination pixel, which
// takes about 10 ms for a full screen frame regardless of the source size.
// When shrinking to less than half, it skips source pixels and drops thin
// lines and small text, so BiLinear, which averages over all of them, is
// used instead (about 50 ms for a 4000x2250 source shrunk to 1600x900).
func scaler(src, dst image.Rectangle) draw.Interpolator {
	if src.Dx() >= 2*dst.Dx() || src.Dy() >= 2*dst.Dy() {
		return draw.BiLinear
	}
	return draw.ApproxBiLinear
}

// Clear frees the transmitted images in the terminal.
func (r *XtermRenderer) Clear() error {
	for _, id := range []uint32{r.frameID, r.minimapIDs[0], r.minimapIDs[1]} {
		if id == 0 {
			continue
		}
		fmt.Printf("\x1b_Ga=d,d=I,i=%d,q=2\x1b\\", id)
	}
	return nil
}

// UploadMinimap prepares the minimap thumbnail. It is transmitted by
// DisplayMinimap together with the indicator.
func (r *XtermRenderer) UploadMinimap(img *domain.ImageEntity, cols, rows int, cellAspect float64) error {
	r.minimap.prepareMinimapBase(img, cols, rows, cellAspect)
	return nil
}

// DisplayMinimap returns the sequence that draws the minimap in the
// bottom-right corner. It must come after the frame from Display, whose
// tiles it replaces.
//
// The minimap is transmitted with every frame even when the indicator has
// not moved: the frame overwrites all tiles of the shown minimap, and the
// addon then deletes the transmitted image too, so placing it again (a=p)
// would fail with ENOENT.
func (r *XtermRenderer) DisplayMinimap(vp *domain.Viewport, cols, rows int, borderColor string) (string, error) {
	if r.minimap.minimapBase == nil || cols <= 0 || rows <= 0 {
		return "", nil
	}
	indicator, ok := r.minimap.minimapIndicator(vp)
	if !ok {
		return "", nil
	}
	base := r.minimap.minimapBase
	frame := image.NewNRGBA(base.Bounds())
	draw.Draw(frame, frame.Bounds(), base, base.Bounds().Min, draw.Src)
	// drawRect writes straight color bytes; the thumbnail is straight alpha too.
	straight := &image.RGBA{Pix: frame.Pix, Stride: frame.Stride, Rect: frame.Rect}
	drawRect(straight, indicator[0], indicator[1], indicator[2], indicator[3], parseHexColor(borderColor))
	encoded := base64.StdEncoding.EncodeToString(frame.Pix)
	control := fmt.Sprintf("a=T,f=32,s=%d,v=%d,c=%d,r=%d,C=1,q=2",
		frame.Rect.Dx(), frame.Rect.Dy(), cols, rows)
	row, col := minimapPosition(vp, cols, rows)
	r.minimapIndex = 1 - r.minimapIndex
	return fmt.Sprintf("\x1b[%d;%dH", row, col) + buildControlledChunks(r.minimapIDs[r.minimapIndex], control, encoded), nil
}

// ClearMinimap does nothing: the next frame covers the minimap's cells.
func (r *XtermRenderer) ClearMinimap() error {
	return nil
}

// encodeNRGBAZlib encodes img as zlib-compressed raw RGBA (f=32,o=z). The
// addon inflates it with the browser's DecompressionStream and wraps it in
// ImageData, so the browser does not decode a PNG. BestSpeed keeps encoding
// at a few milliseconds per frame; the transparent letterbox and the flat
// areas of screenshots compress well even at this level.
func encodeNRGBAZlib(straight *image.NRGBA) (framePayload, error) {
	var buf bytes.Buffer
	zw, err := zlib.NewWriterLevel(&buf, zlib.BestSpeed)
	if err != nil {
		return framePayload{}, fmt.Errorf("compressing frame: %w", err)
	}
	if _, err := zw.Write(straight.Pix); err != nil {
		return framePayload{}, fmt.Errorf("compressing frame: %w", err)
	}
	if err := zw.Close(); err != nil {
		return framePayload{}, fmt.Errorf("compressing frame: %w", err)
	}
	return framePayload{
		format:  fmt.Sprintf("f=32,s=%d,v=%d,o=z", straight.Rect.Dx(), straight.Rect.Dy()),
		encoded: base64.StdEncoding.EncodeToString(buf.Bytes()),
	}, nil
}

// buildControlledChunks splits encoded into Kitty graphics escape sequences.
// The first chunk carries the control keys; the rest only the ID and the
// continuation flag.
func buildControlledChunks(id uint32, control, encoded string) string {
	var out strings.Builder
	const chunkSize = 4096
	for i := 0; i < len(encoded) || i == 0; i += chunkSize {
		end := min(i+chunkSize, len(encoded))
		more := 0
		if end < len(encoded) {
			more = 1
		}
		if i == 0 {
			fmt.Fprintf(&out, "\x1b_Gi=%d,%s,m=%d;%s\x1b\\", id, control, more, encoded[i:end])
		} else {
			fmt.Fprintf(&out, "\x1b_Gi=%d,m=%d;%s\x1b\\", id, more, encoded[i:end])
		}
	}
	return out.String()
}
