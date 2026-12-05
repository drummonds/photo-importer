package photoinbox

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestStageCopiesNamedFilesKeepingPaths(t *testing.T) {
	store := tree(t, "Camera/a.jpg", "Camera/b.jpg", "Africa/a.jpg", "My Trip/it's here.jpg")
	inbox := Inbox{Path: filepath.Join(t.TempDir(), "Photo Inbox")}
	if err := os.Mkdir(inbox.Path, 0o755); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	rels := []string{"Camera/a.jpg", "Africa/a.jpg", "My Trip/it's here.jpg"}
	if err := inbox.Stage(ctx, store, "phone", rels); err != nil {
		t.Fatal(err)
	}
	got, err := inbox.Staged(ctx, "phone")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Africa/a.jpg", "Camera/a.jpg", "My Trip/it's here.jpg"}
	if !slices.Equal(got, want) {
		t.Errorf("Staged = %q, want %q", got, want)
	}
	if _, err := os.Stat(filepath.Join(inbox.Path, "photo-importer", "phone", "Camera", "a.jpg")); err != nil {
		t.Errorf("staging is not at photo-importer/<store>/: %v", err)
	}
	if _, err := os.Stat(filepath.Join(store, "Camera", "a.jpg")); err != nil {
		t.Errorf("staging must copy, not move: %v", err)
	}
}

func TestStagedIsEmptyBeforeAnythingIsStaged(t *testing.T) {
	got, err := Inbox{Path: t.TempDir()}.Staged(context.Background(), "phone")
	if err != nil || len(got) != 0 {
		t.Errorf("Staged = %q, %v; want none, nil", got, err)
	}
}

func TestStagedIgnoresSynologyMetadata(t *testing.T) {
	root := tree(t, "photo-importer/phone/a.jpg", "photo-importer/phone/@eaDir/a.jpg/thumb.jpg")
	got, err := Inbox{Path: root}.Staged(context.Background(), "phone")
	if err != nil || !slices.Equal(got, []string{"a.jpg"}) {
		t.Errorf("Staged = %q, %v; want just a.jpg", got, err)
	}
}

func TestImportRunsCommandInTheInbox(t *testing.T) {
	root := tree(t, "photo-importer/phone/a.jpg")
	inbox := Inbox{Path: root}
	out, err := inbox.Import(context.Background(), "ls photo-importer/phone && rm photo-importer/phone/a.jpg")
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if string(out) != "a.jpg\n" {
		t.Errorf("output = %q", out)
	}
	if _, err := inbox.Import(context.Background(), "echo boom >&2; exit 3"); err == nil {
		t.Error("want an error when the import command fails")
	}
}
