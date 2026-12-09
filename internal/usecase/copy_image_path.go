package usecase

import (
	"fmt"

	"github.com/flexphere/gaze/internal/domain"
)

// CopyImagePathUseCase copies the path of the displayed image to the clipboard.
type CopyImagePathUseCase interface {
	// Execute copies img.Path and returns the copied text.
	Execute(img *domain.ImageEntity) (string, error)
}

type copyImagePathUseCase struct {
	clipboard ClipboardPort
}

// NewCopyImagePathUseCase creates a new CopyImagePathUseCase.
func NewCopyImagePathUseCase(clipboard ClipboardPort) CopyImagePathUseCase {
	return &copyImagePathUseCase{clipboard: clipboard}
}

func (uc *copyImagePathUseCase) Execute(img *domain.ImageEntity) (string, error) {
	if err := uc.clipboard.Copy(img.Path); err != nil {
		return "", fmt.Errorf("copying image path: %w", err)
	}
	return img.Path, nil
}
