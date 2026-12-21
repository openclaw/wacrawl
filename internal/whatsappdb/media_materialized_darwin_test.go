//go:build darwin

package whatsappdb

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestCopyMediaFileTreatsNonblockingOpenAsMissing(t *testing.T) {
	old := openMediaFileForCopy
	t.Cleanup(func() { openMediaFileForCopy = old })
	openMediaFileForCopy = func(string, string) (*os.File, error) { return nil, syscall.EAGAIN }

	dir := t.TempDir()
	src := filepath.Join(dir, "photo.jpg")
	dest := filepath.Join(dir, "out", "photo.jpg")
	if err := os.WriteFile(src, []byte("image"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := copyMediaFile(dir, src, dest); !errors.Is(err, errMediaNotDownloaded) {
		t.Fatalf("nonblocking open error = %v, want media not downloaded", err)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatalf("destination should not exist: %v", err)
	}
}
