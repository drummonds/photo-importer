package photoinbox

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"testing"
)

// tree builds files (and, for names ending in "/", empty folders) under a
// fresh PhotoInbox root.
func tree(t *testing.T, paths ...string) string {
	t.Helper()
	root := t.TempDir()
	for _, p := range paths {
		full := filepath.Join(root, p)
		if p[len(p)-1] == '/' {
			if err := os.MkdirAll(full, 0o755); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("12345"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// remaining lists everything left under root, folders with a trailing slash.
func remaining(t *testing.T, root string) []string {
	t.Helper()
	var got []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == root {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		if d.IsDir() {
			rel += "/"
		}
		got = append(got, rel)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(got)
	return got
}

func TestCleanupApply(t *testing.T) {
	cases := []struct {
		name string
		have []string
		want []string
	}{
		{"empty folder", []string{"2002/"}, nil},
		{"only junk files, any case",
			[]string{"2003/Thumbs.db", "2003/ZbThumbnail.info", "2003/Picasa.INI", "2003/a.dxo", "2003/b.ptn", "2003/thumbs.DB"}, nil},
		{"only an @eaDir", []string{"2004/@eaDir/IMG_1.JPG/SYNOPHOTO_THUMB_M.jpg"}, nil},
		{"only junk-only folders", []string{"2005/11/2005_11_15/Thumbs.db", "2005/11/2005_11_16/@eaDir/x", "2005/12/"}, nil},
		{"photo keeps folder, its junk and its @eaDir",
			[]string{"2006/IMG_1.JPG", "2006/Thumbs.db", "2006/@eaDir/IMG_1.JPG/thumb.jpg"},
			[]string{"2006/", "2006/@eaDir/", "2006/@eaDir/IMG_1.JPG/", "2006/@eaDir/IMG_1.JPG/thumb.jpg", "2006/IMG_1.JPG", "2006/Thumbs.db"}},
		{"non-photo leftover keeps folder", []string{"docs/HMRC demand.pdf", "docs/Thumbs.db"},
			[]string{"docs/", "docs/HMRC demand.pdf", "docs/Thumbs.db"}},
		{"junk-only folder beside one with a photo",
			[]string{"2007/a/Thumbs.db", "2007/b/IMG_2.JPG"},
			[]string{"2007/", "2007/b/", "2007/b/IMG_2.JPG"}},
		{"root is never removed, its junk stays", []string{"Thumbs.db", "@eaDir/x"},
			[]string{"@eaDir/", "@eaDir/x", "Thumbs.db"}},
		{"#recycle is never touched", []string{"#recycle/old/Thumbs.db", "#recycle/empty/"},
			[]string{"#recycle/", "#recycle/empty/", "#recycle/old/", "#recycle/old/Thumbs.db"}},
		{"awkward names", []string{"2004-08-25 France's trip/Thumbs.db", "new\nline/Thumbs.db", "-rf/Thumbs.db"}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := tree(t, c.have...)
			inbox := Inbox{Run: Local, Path: root}
			plan, err := inbox.Plan(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if err := inbox.Apply(context.Background(), plan); err != nil {
				t.Fatal(err)
			}
			if got := remaining(t, root); !slices.Equal(got, c.want) {
				t.Errorf("left behind:\n got %q\nwant %q", got, c.want)
			}
		})
	}
}

func TestPlanReportsWithoutChanging(t *testing.T) {
	have := []string{"2005/11/Thumbs.db", "2005/11/@eaDir/x", "2005/12/", "2006/IMG_1.JPG", "2006/Thumbs.db"}
	root := tree(t, have...)
	before := remaining(t, root)

	plan, err := Inbox{Run: Local, Path: root}.Plan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := remaining(t, root); !slices.Equal(got, before) {
		t.Errorf("Plan changed the inbox: %q", got)
	}
	// Top reports each removable tree once, by its topmost folder.
	if want := []string{"2005"}; !slices.Equal(plan.Top, want) {
		t.Errorf("Top = %q, want %q", plan.Top, want)
	}
	if len(plan.Folders) != 3 {
		t.Errorf("Folders = %q, want 2005, 2005/11, 2005/12", plan.Folders)
	}
	if len(plan.JunkFiles) != 1 || plan.Bytes != 5 {
		t.Errorf("JunkFiles = %q, Bytes = %d; want one file of 5 bytes", plan.JunkFiles, plan.Bytes)
	}
}

func TestPlanFailsWhenInboxMissing(t *testing.T) {
	_, err := Inbox{Run: Local, Path: filepath.Join(t.TempDir(), "nope")}.Plan(context.Background())
	if err == nil {
		t.Fatal("want an error for a missing PhotoInbox")
	}
}
