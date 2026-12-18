package main

import (
	"errors"
	"fmt"
	"math"
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/spf13/cobra"

	"github.com/flexphere/gaze/internal/adapter/config"
	"github.com/flexphere/gaze/internal/adapter/renderer"
	"github.com/flexphere/gaze/internal/adapter/tui"
	"github.com/flexphere/gaze/internal/domain"
	"github.com/flexphere/gaze/internal/infrastructure/clipboard"
	"github.com/flexphere/gaze/internal/infrastructure/filesystem"
	"github.com/flexphere/gaze/internal/usecase"
)

var version = "dev"

func main() {
	if err := newRootCmd().Execute(); err != nil {
		os.Exit(1)
	}
}

func newRootCmd() *cobra.Command {
	var (
		staticMode   bool
		rendererType string
	)

	cmd := &cobra.Command{
		Use:          "gaze <image>",
		Short:        "Terminal image viewer with zoom and pan",
		Long:         "gaze is a terminal image viewer that supports zoom, pan, and mouse interaction using the Kitty Graphics Protocol.",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
	}

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if staticMode {
			return runStatic(args, rendererType)
		}
		return runViewer(cmd, args, rendererType)
	}

	cmd.Flags().BoolVar(&staticMode, "static", false, "Display image and exit without interactive mode")
	cmd.Flags().StringVarP(&rendererType, "renderer", "r", "",
		"Renderer protocol (kitty, tmux, xterm). Defaults to xterm in a Paseo terminal and kitty elsewhere")
	cmd.Version = version

	return cmd
}

func createRenderer(rendererType string) (usecase.RendererPort, error) {
	switch resolveRendererType(rendererType, os.Getenv) {
	case "kitty":
		return renderer.NewKittyRenderer(), nil
	case "tmux":
		return renderer.NewTmuxRenderer()
	case "xterm":
		return renderer.NewXtermRenderer(tui.QueryCellSize), nil
	default:
		return nil, fmt.Errorf("unknown renderer type %q: supported values are kitty, tmux, xterm", rendererType)
	}
}

// resolveRendererType returns the renderer to use when --renderer is not
// given. Paseo's terminal is xterm.js with the image addon, which needs the
// xterm renderer; Paseo sets PASEO_TERMINAL_ID in the shells of its
// terminals (TERM_PROGRAM there is "kitty", so it cannot tell them apart).
// Inside tmux the outer terminal is unknown, so the kitty default is kept.
func resolveRendererType(rendererType string, getenv func(string) string) string {
	if rendererType != "" {
		return rendererType
	}
	if getenv("PASEO_TERMINAL_ID") != "" && getenv("TMUX") == "" {
		return "xterm"
	}
	return "kitty"
}

// probeCellSize asks the terminal for its cell size. xterm.js in Paseo
// answers after the device attributes reply, see
// tui.ProbeCellSizeAwaitingReply.
func probeCellSize(imgRenderer usecase.RendererPort) {
	if _, ok := imgRenderer.(*renderer.XtermRenderer); ok {
		tui.ProbeCellSizeAwaitingReply()
		return
	}
	tui.ProbeCellSize()
}

func runStatic(args []string, rendererType string) error {
	imagePath := args[0]

	// Load image
	imageLoader := filesystem.NewImageLoader()
	loadImageUC := usecase.NewLoadImageUseCase(imageLoader)
	img, err := loadImageUC.Execute(imagePath)
	if err != nil {
		return fmt.Errorf("loading image: %w", err)
	}

	// Query terminal dimensions
	cols, rows := tui.QueryTerminalSize()
	if cols <= 0 || rows <= 0 {
		return fmt.Errorf("determining terminal size: --static requires a TTY")
	}

	imgRenderer, err := createRenderer(rendererType)
	if err != nil {
		return err
	}
	if xtermR, ok := imgRenderer.(*renderer.XtermRenderer); ok {
		xtermR.SuppressFrameReplies()
	}

	// Calculate native cell dimensions (1:1 pixel mapping), capped at terminal size
	probeCellSize(imgRenderer)
	cellW, cellH := tui.QueryCellSize()
	nativeCols := int(math.Ceil(float64(img.Width) / cellW))
	nativeRows := int(math.Ceil(float64(img.Height) / cellH))
	displayCols := nativeCols
	if displayCols > cols {
		displayCols = cols
	}
	displayRows := nativeRows
	if displayRows > rows {
		displayRows = rows
	}

	// Build viewport via constructor to inherit default zoom/pan limits
	cfg := domain.DefaultConfig()
	vp := domain.NewViewport(cfg.Viewport)
	vp.SetCellAspectRatio(cellH / cellW)
	vp.SetTerminalSize(displayCols, displayRows)
	vp.SetImageSize(img.Width, img.Height)

	// Upload and display
	if err := imgRenderer.Upload(img); err != nil {
		return fmt.Errorf("uploading image: %w", err)
	}

	output, err := imgRenderer.Display(vp)
	if err != nil {
		return fmt.Errorf("displaying image: %w", err)
	}

	// Strip cursor-to-home (\x1b[H) used by interactive mode; static displays inline
	output = strings.TrimPrefix(output, "\x1b[H")

	// Calculate actual display rows to position cursor below the image
	cellAspect := vp.CellAspect()
	imgAspect := float64(img.Width) / float64(img.Height)
	termAspect := float64(displayCols) / (float64(displayRows) * cellAspect)
	dispRows := displayRows
	if imgAspect > termAspect {
		dispRows = int(math.Round(float64(displayCols) / imgAspect / cellAspect))
	}
	if dispRows <= 0 {
		dispRows = 1
	}

	// Display image and move cursor below it
	fmt.Print(output)
	fmt.Printf("\x1b[%dB\n", dispRows)
	return nil
}

func runViewer(_ *cobra.Command, args []string, rendererType string) error {
	imagePath := args[0]

	// Load configuration
	configLoader := config.NewTOMLLoader()
	cfg, err := configLoader.Load()
	if err != nil {
		return fmt.Errorf("loading config: %w", err)
	}

	// Load image
	imageLoader := filesystem.NewImageLoader()
	loadImageUC := usecase.NewLoadImageUseCase(imageLoader)
	img, err := loadImageUC.Execute(imagePath)
	if err != nil {
		return fmt.Errorf("loading image: %w", err)
	}

	// Create renderer and use cases
	imgRenderer, err := createRenderer(rendererType)
	if err != nil {
		return err
	}
	vpCtrl := usecase.NewViewportControlUseCase()
	renderFrameUC := usecase.NewRenderFrameUseCase(imgRenderer, cfg.Minimap)
	cb := clipboard.New()
	copyPathUC := usecase.NewCopyImagePathUseCase(cb)
	copyImageUC := usecase.NewCopyImageUseCase(cb)

	// Ask the terminal for its cell size before Bubbletea starts reading input
	probeCellSize(imgRenderer)

	// Create TUI model
	model := tui.NewModel(img, cfg, vpCtrl, renderFrameUC, copyPathUC, copyImageUC)

	// Wire up resize callback for renderers that need it (e.g. tmux pane offset)
	if tmuxR, ok := imgRenderer.(*renderer.TmuxRenderer); ok {
		model.SetOnResize(tmuxR.RefreshPaneOffset)
	}
	// xterm.js draws images asynchronously; send one frame at a time.
	if _, ok := imgRenderer.(*renderer.XtermRenderer); ok {
		model.EnableFrameAck()
	}

	// Run Bubbletea program
	p := tea.NewProgram(
		model,
		tea.WithAltScreen(),
		tea.WithMouseCellMotion(),
	)

	if _, err := p.Run(); err != nil {
		return fmt.Errorf("running viewer: %w", err)
	}

	// Clean up renderer — always attempt both cleanups
	var errs []error
	if err := imgRenderer.ClearMinimap(); err != nil {
		errs = append(errs, fmt.Errorf("clearing minimap: %w", err))
	}
	if err := imgRenderer.Clear(); err != nil {
		errs = append(errs, fmt.Errorf("clearing renderer: %w", err))
	}

	return errors.Join(errs...)
}
