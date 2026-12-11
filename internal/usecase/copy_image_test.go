package usecase

import (
	"errors"
	"image"
	"testing"
	"time"

	"github.com/flexphere/gaze/internal/domain"
)

func TestCopyImageUseCase_Execute(t *testing.T) {
	errCopy := errors.New("no clipboard")

	static := image.NewRGBA(image.Rect(0, 0, 1, 1))
	frame0 := image.NewRGBA(image.Rect(0, 0, 2, 2))
	frame1 := image.NewRGBA(image.Rect(0, 0, 2, 2))
	staticImg := domain.NewImageEntity(static, "/tmp/a.png", "png")
	animatedImg := domain.NewAnimatedImageEntity([]domain.Frame{
		{Image: frame0, Delay: time.Millisecond},
		{Image: frame1, Delay: time.Millisecond},
	}, "/tmp/a.gif", "gif")

	tests := []struct {
		name       string
		img        *domain.ImageEntity
		frameIndex int
		copyErr    error
		wantCopied image.Image
		wantErr    error
		wantAnyErr bool
	}{
		{name: "copies the source of a static image", img: staticImg, wantCopied: static},
		{name: "ignores the frame index of a static image", img: staticImg, frameIndex: 5, wantCopied: static},
		{name: "copies the first frame of an animated image", img: animatedImg, frameIndex: 0, wantCopied: frame0},
		{name: "copies the given frame of an animated image", img: animatedImg, frameIndex: 1, wantCopied: frame1},
		{name: "rejects a negative frame index", img: animatedImg, frameIndex: -1, wantAnyErr: true},
		{name: "rejects a frame index past the last frame", img: animatedImg, frameIndex: 2, wantAnyErr: true},
		{name: "wraps the clipboard error", img: staticImg, copyErr: errCopy, wantCopied: static, wantErr: errCopy},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cb := &mockClipboard{err: tt.copyErr}

			err := NewCopyImageUseCase(cb).Execute(tt.img, tt.frameIndex)

			if tt.wantAnyErr {
				if err == nil {
					t.Fatal("Execute() error = nil, want an error")
				}
			} else if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Execute() error = %v, want %v", err, tt.wantErr)
			}
			if cb.copiedImage != tt.wantCopied {
				t.Errorf("clipboard received %p, want %p", cb.copiedImage, tt.wantCopied)
			}
		})
	}
}
