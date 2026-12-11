package usecase

import (
	"errors"
	"image"
	"testing"

	"github.com/flexphere/gaze/internal/domain"
)

type mockClipboard struct {
	copied      string
	copiedImage image.Image
	err         error
}

func (m *mockClipboard) CopyImage(img image.Image) error {
	m.copiedImage = img
	return m.err
}

func (m *mockClipboard) Copy(text string) error {
	m.copied = text
	return m.err
}

func TestCopyImagePathUseCase_Execute(t *testing.T) {
	errCopy := errors.New("no clipboard")

	tests := []struct {
		name     string
		copyErr  error
		wantText string
		wantErr  error
	}{
		{name: "returns the copied path", wantText: "/tmp/a.png"},
		{name: "wraps the clipboard error", copyErr: errCopy, wantErr: errCopy},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			img := domain.NewImageEntity(image.NewRGBA(image.Rect(0, 0, 1, 1)), "/tmp/a.png", "png")
			cb := &mockClipboard{err: tt.copyErr}

			got, err := NewCopyImagePathUseCase(cb).Execute(img)

			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Execute() error = %v, want %v", err, tt.wantErr)
			}
			if got != tt.wantText {
				t.Errorf("Execute() = %q, want %q", got, tt.wantText)
			}
			if cb.copied != "/tmp/a.png" {
				t.Errorf("clipboard received %q, want %q", cb.copied, "/tmp/a.png")
			}
		})
	}
}
