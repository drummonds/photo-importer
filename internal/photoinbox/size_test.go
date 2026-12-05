package photoinbox

import (
	"context"
	"path/filepath"
	"testing"
)

func TestSizeSumsFilesLeavingOutSynologyFolders(t *testing.T) {
	// tree writes 5 bytes per file.
	root := tree(t, "2024/01/a.jpg", "2024/02/b.jpg", "My Photos/c.jpg", "empty/",
		"2024/01/@eaDir/a.jpg/thumb.jpg", "#recycle/old.jpg")
	got, err := Host{}.Size(context.Background(), root)
	if err != nil || got != 15 {
		t.Errorf("Size = %d, %v; want 15", got, err)
	}
}

func TestSizeOfEmptyFolderIsZero(t *testing.T) {
	got, err := Host{}.Size(context.Background(), t.TempDir())
	if err != nil || got != 0 {
		t.Errorf("Size = %d, %v; want 0", got, err)
	}
}

func TestSizeFailsForMissingFolder(t *testing.T) {
	if _, err := (Host{}).Size(context.Background(), filepath.Join(t.TempDir(), "it's gone")); err == nil {
		t.Error("want an error for a missing folder")
	}
}
