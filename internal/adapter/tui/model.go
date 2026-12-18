package tui

import (
	"github.com/flexphere/gaze/internal/domain"
	"github.com/flexphere/gaze/internal/usecase"
)

// Model is the Bubbletea model for the image viewer.
type Model struct {
	image       *domain.ImageEntity
	viewport    *domain.Viewport
	config      *domain.Config
	keymap      KeyMap
	vpCtrl      usecase.ViewportControlUseCase
	renderFrame usecase.RenderFrameUseCase
	copyPath    usecase.CopyImagePathUseCase
	copyImage   usecase.CopyImageUseCase

	renderedFrame string
	err           error
	ready         bool

	// Mouse drag state
	dragging       bool
	dragStartTermX int
	dragStartTermY int
	dragStartOffX  float64
	dragStartOffY  float64

	// Optional callback invoked on window resize (e.g. to refresh tmux pane offset)
	onResize func()

	// Animation state. animGen is bumped on every pause/resume so that a tick
	// scheduled before the toggle is ignored, keeping a single tick chain.
	frameIndex int
	paused     bool
	animGen    int

	// Transient message shown in the status bar (e.g. after copying the
	// image path). statusGen is bumped whenever a new message is set so that
	// the clear tick of an older message does not erase a newer one.
	statusLabel string
	statusText  string
	statusErr   bool
	statusGen   int

	// copying is true while a copy command is running. Bubbletea runs
	// commands concurrently, so a second copy started in the meantime could
	// finish first and then be overwritten by the older one. Copy keys are
	// ignored until the running copy reports its result.
	copying bool

	// ack is set by EnableFrameAck; nil for terminals that draw images
	// synchronously.
	ack *frameAck
}

// frameTickMsg advances the animation by one frame.
type frameTickMsg struct {
	gen int
}

// copyResultMsg reports the result of copying the image path.
type copyResultMsg struct {
	path string
	err  error
}

// copyImageResultMsg reports the result of copying the image data.
type copyImageResultMsg struct {
	err error
}

// clearStatusMsg removes the status bar message set at generation gen.
type clearStatusMsg struct {
	gen int
}

// NewModel creates a new TUI model.
func NewModel(
	img *domain.ImageEntity,
	cfg *domain.Config,
	vpCtrl usecase.ViewportControlUseCase,
	renderFrame usecase.RenderFrameUseCase,
	copyPath usecase.CopyImagePathUseCase,
	copyImage usecase.CopyImageUseCase,
) Model {
	vp := domain.NewViewport(cfg.Viewport)
	cellW, cellH := QueryCellSize()
	vp.SetCellAspectRatio(cellH / cellW)
	vp.SetImageSize(img.Width, img.Height)

	return Model{
		image:       img,
		viewport:    vp,
		config:      cfg,
		keymap:      NewKeyMap(cfg.KeyBindings),
		vpCtrl:      vpCtrl,
		renderFrame: renderFrame,
		copyPath:    copyPath,
		copyImage:   copyImage,
	}
}

// SetOnResize sets a callback that is invoked on window resize events.
func (m *Model) SetOnResize(fn func()) {
	m.onResize = fn
}
