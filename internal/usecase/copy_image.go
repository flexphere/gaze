package usecase

import (
	"fmt"

	"github.com/flexphere/gaze/internal/domain"
)

// CopyImageUseCase copies the displayed image itself to the clipboard.
type CopyImageUseCase interface {
	// Execute copies the whole image at its original resolution. For an
	// animated image it copies the frame at frameIndex.
	Execute(img *domain.ImageEntity, frameIndex int) error
}

type copyImageUseCase struct {
	clipboard ClipboardPort
}

// NewCopyImageUseCase creates a new CopyImageUseCase.
func NewCopyImageUseCase(clipboard ClipboardPort) CopyImageUseCase {
	return &copyImageUseCase{clipboard: clipboard}
}

func (uc *copyImageUseCase) Execute(img *domain.ImageEntity, frameIndex int) error {
	src := img.Source
	if img.IsAnimated() {
		if frameIndex < 0 || frameIndex >= len(img.Frames) {
			return fmt.Errorf("copying image: frame index %d out of range [0, %d)", frameIndex, len(img.Frames))
		}
		src = img.Frames[frameIndex].Image
	}

	if err := uc.clipboard.CopyImage(src); err != nil {
		return fmt.Errorf("copying image: %w", err)
	}
	return nil
}
