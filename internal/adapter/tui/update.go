package tui

import (
	"time"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
)

// Init returns the initial command.
func (m Model) Init() tea.Cmd {
	if !m.image.IsAnimated() {
		return nil
	}
	return m.frameTick()
}

// frameTick schedules the next frame after the current frame's delay.
func (m Model) frameTick() tea.Cmd {
	gen := m.animGen
	return tea.Tick(m.image.Frames[m.frameIndex].Delay, func(time.Time) tea.Msg {
		return frameTickMsg{gen: gen}
	})
}

func (m Model) handleFrameTick(msg frameTickMsg) (tea.Model, tea.Cmd) {
	if msg.gen != m.animGen || m.paused || m.err != nil {
		return m, nil
	}

	m.frameIndex = (m.frameIndex + 1) % len(m.image.Frames)
	m.renderFrame.SetFrame(m.frameIndex)
	cmd := m.updateFrame()
	if m.err != nil {
		return m, nil
	}
	return m, tea.Batch(cmd, m.frameTick())
}

func (m Model) toggleAnimation() (tea.Model, tea.Cmd) {
	if !m.image.IsAnimated() {
		return m, nil
	}

	m.paused = !m.paused
	m.animGen++
	if m.paused {
		return m, nil
	}
	return m, m.frameTick()
}

// statusMessageDuration is how long a transient status bar message stays.
const statusMessageDuration = 2 * time.Second

// startCopy runs a copy command unless another one is still running, so that
// the clipboard always ends up with the copy reported in the status bar.
func (m Model) startCopy(newCmd func() tea.Cmd) (tea.Model, tea.Cmd) {
	if m.copying {
		return m, nil
	}
	m.copying = true
	return m, newCmd()
}

// copyImagePath copies the image path in a command so that running the
// clipboard command does not block rendering.
func (m Model) copyImagePath() tea.Cmd {
	uc, img := m.copyPath, m.image
	return func() tea.Msg {
		path, err := uc.Execute(img)
		return copyResultMsg{path: path, err: err}
	}
}

// copyImageData copies the image data in a command because encoding a large
// image and running the clipboard command would block rendering. An animated
// image is copied as the frame shown when the key was pressed.
func (m Model) copyImageData() tea.Cmd {
	uc, img, frame := m.copyImage, m.image, m.frameIndex
	return func() tea.Msg {
		return copyImageResultMsg{err: uc.Execute(img, frame)}
	}
}

// handleCopyResult shows the result of copying the image path.
func (m Model) handleCopyResult(msg copyResultMsg) (tea.Model, tea.Cmd) {
	return m.showCopyStatus("Copied:", msg.path, msg.err)
}

// handleCopyImageResult shows the result of copying the image data.
func (m Model) handleCopyImageResult(msg copyImageResultMsg) (tea.Model, tea.Cmd) {
	return m.showCopyStatus("Copied image:", m.image.Path, msg.err)
}

// showCopyStatus shows a copy result in the status bar. A failure is not
// stored in m.err because that would replace the image with an error screen.
func (m Model) showCopyStatus(label, text string, err error) (tea.Model, tea.Cmd) {
	m.copying = false
	m.statusGen++
	if err != nil {
		m.statusLabel, m.statusText, m.statusErr = "Copy failed:", err.Error(), true
	} else {
		m.statusLabel, m.statusText, m.statusErr = label, text, false
	}

	gen := m.statusGen
	return m, tea.Tick(statusMessageDuration, func(time.Time) tea.Msg {
		return clearStatusMsg{gen: gen}
	})
}

// Update handles messages and updates the model.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if key, ok := msg.(tea.KeyMsg); ok && m.ack != nil {
		if consumed, done := m.ack.consumeReplyKey(key); consumed {
			if done {
				return m.handleFrameReply()
			}
			return m, nil
		}
	}

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		if m.onResize != nil {
			m.onResize()
		}
		cellW, cellH := QueryCellSize()
		m.viewport.SetCellAspectRatio(cellH / cellW)
		m.viewport.SetTerminalSize(msg.Width, msg.Height-1) // -1 for status bar
		m.ready = true
		return m, m.updateFrame()

	case tea.KeyMsg:
		return m.handleKeyMsg(msg)

	case tea.MouseMsg:
		return m.handleMouseMsg(msg)

	case frameTickMsg:
		return m.handleFrameTick(msg)

	case copyResultMsg:
		return m.handleCopyResult(msg)

	case copyImageResultMsg:
		return m.handleCopyImageResult(msg)

	case frameAckTimeoutMsg:
		if m.ack == nil {
			return m, nil
		}
		return m.handleFrameAckTimeout(msg)

	case clearStatusMsg:
		if msg.gen == m.statusGen {
			m.statusLabel, m.statusText, m.statusErr = "", "", false
		}
		return m, nil
	}

	return m, nil
}

func (m Model) handleKeyMsg(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, m.keymap.Quit):
		// Quitting before the terminal replies to the frame in flight would
		// leave the reply to the shell, which shows it as typed text.
		if m.ack != nil && m.ack.waiting && m.ack.replied && !m.ack.silent {
			m.ack.quitting = true
			return m, nil
		}
		return m, tea.Quit
	case key.Matches(msg, m.keymap.ZoomIn):
		m.vpCtrl.ZoomIn(m.viewport)
	case key.Matches(msg, m.keymap.ZoomOut):
		m.vpCtrl.ZoomOut(m.viewport)
	case key.Matches(msg, m.keymap.PanUp):
		m.vpCtrl.PanUp(m.viewport)
	case key.Matches(msg, m.keymap.PanDown):
		m.vpCtrl.PanDown(m.viewport)
	case key.Matches(msg, m.keymap.PanLeft):
		m.vpCtrl.PanLeft(m.viewport)
	case key.Matches(msg, m.keymap.PanRight):
		m.vpCtrl.PanRight(m.viewport)
	case key.Matches(msg, m.keymap.ResetView):
		m.vpCtrl.ResetView(m.viewport)
	case key.Matches(msg, m.keymap.FitToWindow):
		m.vpCtrl.FitToWindow(m.viewport)
	case key.Matches(msg, m.keymap.ToggleMinimap):
		m.renderFrame.SetMinimapEnabled(!m.renderFrame.MinimapEnabled())
	case key.Matches(msg, m.keymap.ToggleAnimation):
		return m.toggleAnimation()
	case key.Matches(msg, m.keymap.CopyPath):
		return m.startCopy(m.copyImagePath)
	case key.Matches(msg, m.keymap.CopyImage):
		return m.startCopy(m.copyImageData)
	default:
		return m, nil
	}

	return m, m.updateFrame()
}

func (m Model) handleMouseMsg(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	switch msg.Button {
	case tea.MouseButtonLeft:
		switch msg.Action {
		case tea.MouseActionPress:
			m.dragging = true
			m.dragStartTermX = msg.X
			m.dragStartTermY = msg.Y
			m.dragStartOffX = m.viewport.OffsetX
			m.dragStartOffY = m.viewport.OffsetY
			return m, nil

		case tea.MouseActionMotion:
			if m.dragging && m.config.Mouse.DragToPan {
				dx := msg.X - m.dragStartTermX
				dy := msg.Y - m.dragStartTermY

				pxPerCellX := m.viewport.VisibleWidth() / float64(m.viewport.TermWidth)
				pxPerCellY := m.viewport.VisibleHeight() / float64(m.viewport.TermHeight)

				m.viewport.OffsetX = m.dragStartOffX - float64(dx)*pxPerCellX
				m.viewport.OffsetY = m.dragStartOffY - float64(dy)*pxPerCellY
				m.viewport.Clamp()
				return m, m.updateFrame()
			}
			return m, nil
		}

	case tea.MouseButtonNone:
		if msg.Action == tea.MouseActionRelease {
			m.dragging = false
			return m, nil
		}

	case tea.MouseButtonWheelUp:
		if m.config.Mouse.ScrollToZoom {
			m.vpCtrl.ZoomAtPoint(m.viewport, m.config.Mouse.ScrollSensitivity, msg.X, msg.Y)
			return m, m.updateFrame()
		}
		return m, nil

	case tea.MouseButtonWheelDown:
		if m.config.Mouse.ScrollToZoom {
			m.vpCtrl.ZoomAtPoint(m.viewport, -m.config.Mouse.ScrollSensitivity, msg.X, msg.Y)
			return m, m.updateFrame()
		}
		return m, nil
	}

	return m, nil
}

// updateFrame renders the current view into renderedFrame. With frame ack
// enabled it returns the timeout command for the frame it sent, and while a
// frame is in flight it only marks the view dirty.
func (m *Model) updateFrame() tea.Cmd {
	if !m.ready {
		return nil
	}
	if m.ack != nil && m.ack.waiting {
		m.ack.dirty = true
		return nil
	}
	output, err := m.renderFrame.Execute(m.image, m.viewport)
	if err != nil {
		m.err = err
		return nil
	}
	m.renderedFrame = output
	if m.ack == nil || output == "" {
		return nil
	}

	return m.ack.waitForFrame(output)
}
