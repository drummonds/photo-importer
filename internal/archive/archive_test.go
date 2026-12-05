package archive

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"git.bytestone.uk/hum3/photo-importer/internal/photoinbox"
)

// fixture is a store on "the laptop", and a PhotoInbox and PhotoLibrary on
// "the NAS" (all local folders). The import command moves staged jpg and
// mp4 files flat into the library, as PhotoPrism's mv would.
type fixture struct {
	store   Store
	inbox   photoinbox.Inbox
	library string
	rec     *Record
	arch    *Archiver
}

const fakeImport = `find photo-importer -type f \( -name '*.jpg' -o -name '*.mp4' \) -exec mv {} "$LIBRARY"/ \;`

func newFixture(t *testing.T, files ...string) *fixture {
	t.Helper()
	f := &fixture{
		store:   Store{Name: "phone", Path: t.TempDir()},
		inbox:   photoinbox.Inbox{Path: t.TempDir()},
		library: t.TempDir(),
	}
	t.Setenv("LIBRARY", f.library)
	for _, rel := range files {
		f.write(t, rel)
	}
	rec, err := LoadRecord(filepath.Join(t.TempDir(), "state", "archived.txt"))
	if err != nil {
		t.Fatal(err)
	}
	f.rec = rec
	f.arch = &Archiver{Inbox: f.inbox, ImportCommand: fakeImport, Record: rec}
	return f
}

func (f *fixture) write(t *testing.T, rel string) {
	t.Helper()
	p := filepath.Join(f.store.Path, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("12345"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) inLibrary(t *testing.T) []string {
	t.Helper()
	es, err := os.ReadDir(f.library)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range es {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

func rels(fs []File) []string {
	var out []string
	for _, f := range fs {
		out = append(out, f.Rel)
	}
	return out
}

func TestScanCountsOnlyMediaAndSplitsByRecord(t *testing.T) {
	f := newFixture(t,
		"Camera/a.jpg", "Camera/B.JPG", "Camera/c.mp4", "Expert RAW/d.dng", "Camera/e.heic",
		"Camera/notes.txt", ".nomedia", "CozyMag/.cache/x.jpg", "Camera/.hidden.jpg")
	if err := f.rec.Add(f.store, []string{"Camera/a.jpg"}); err != nil {
		t.Fatal(err)
	}

	st, err := Scan(f.store, f.rec)
	if err != nil {
		t.Fatal(err)
	}
	if st.Media != 5 || st.Archived != 1 {
		t.Errorf("Media = %d, Archived = %d; want 5, 1", st.Media, st.Archived)
	}
	want := []string{"Camera/B.JPG", "Camera/c.mp4", "Camera/e.heic", "Expert RAW/d.dng"}
	if got := rels(st.Pending); !slices.Equal(got, want) {
		t.Errorf("Pending = %q, want %q", got, want)
	}
	if st.PendingBytes != 20 {
		t.Errorf("PendingBytes = %d, want 20", st.PendingBytes)
	}
}

func TestRunArchivesPendingAndRecordsWhatImportTook(t *testing.T) {
	// The fake import takes jpg and mp4 but leaves dng in staging.
	f := newFixture(t, "Camera/a.jpg", "Camera/b.jpg", "Camera/c.mp4", "Expert RAW/d.dng", "Camera/notes.txt")
	if err := f.rec.Add(f.store, []string{"Camera/a.jpg"}); err != nil {
		t.Fatal(err)
	}

	res, err := f.arch.Run(context.Background(), f.store, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Archived != 2 || !slices.Equal(res.Left, []string{"Expert RAW/d.dng"}) {
		t.Errorf("Archived = %d, Left = %q; want 2 and the dng", res.Archived, res.Left)
	}
	// a.jpg was already recorded so was never sent.
	if got, want := f.inLibrary(t), []string{"b.jpg", "c.mp4"}; !slices.Equal(got, want) {
		t.Errorf("library holds %q, want %q", got, want)
	}

	// The record survives a reload, and the left-over file is offered again.
	rec, err := LoadRecord(f.rec.Path())
	if err != nil {
		t.Fatal(err)
	}
	st, err := Scan(f.store, rec)
	if err != nil {
		t.Fatal(err)
	}
	if st.Archived != 3 || !slices.Equal(rels(st.Pending), []string{"Expert RAW/d.dng"}) {
		t.Errorf("after reload: Archived = %d, Pending = %q", st.Archived, rels(st.Pending))
	}
	// The store itself is untouched.
	if _, err := os.Stat(filepath.Join(f.store.Path, "Camera", "b.jpg")); err != nil {
		t.Errorf("archiving must not remove store files: %v", err)
	}
}

func TestRunWorksInBatchesAndReportsProgress(t *testing.T) {
	f := newFixture(t, "1.jpg", "2.jpg", "3.jpg", "4.jpg", "5.jpg")
	f.arch.BatchFiles = 2

	var seen []Progress
	if _, err := f.arch.Run(context.Background(), f.store, func(p Progress) { seen = append(seen, p) }); err != nil {
		t.Fatal(err)
	}
	var done []int
	for _, p := range seen {
		if p.Total != 5 {
			t.Errorf("Total = %d, want 5", p.Total)
		}
		done = append(done, p.Archived)
	}
	// One report before work starts, then one after each of three batches.
	if want := []int{0, 2, 4, 5}; !slices.Equal(done, want) {
		t.Errorf("Archived over time = %v, want %v", done, want)
	}
}

func TestRunStopsWhenImportFailsKeepingEarlierBatches(t *testing.T) {
	f := newFixture(t, "1.jpg", "2.jpg", "3.jpg", "4.jpg")
	f.arch.BatchFiles = 2
	// Succeeds for the first batch, then fails once 3.jpg is staged.
	f.arch.ImportCommand = `test ! -e photo-importer/phone/3.jpg || { echo "index locked" >&2; exit 1; }; ` + fakeImport

	res, err := f.arch.Run(context.Background(), f.store, nil)
	if err == nil || !strings.Contains(err.Error(), "index locked") {
		t.Fatalf("err = %v, want the import command's failure", err)
	}
	if res.Archived != 2 {
		t.Errorf("Archived = %d, want the first batch's 2", res.Archived)
	}
	st, _ := Scan(f.store, f.rec)
	if !slices.Equal(rels(st.Pending), []string{"3.jpg", "4.jpg"}) {
		t.Errorf("Pending = %q, want the failed batch", rels(st.Pending))
	}
}

func TestRunCancelledKeepsEarlierBatches(t *testing.T) {
	f := newFixture(t, "1.jpg", "2.jpg", "3.jpg", "4.jpg")
	f.arch.BatchFiles = 2
	ctx, cancel := context.WithCancel(context.Background())

	res, err := f.arch.Run(ctx, f.store, func(p Progress) {
		if p.Archived == 2 {
			cancel()
		}
	})
	if err == nil {
		t.Fatal("want an error from a cancelled run")
	}
	if res.Archived != 2 || f.rec.Len() != 2 {
		t.Errorf("Archived = %d, recorded = %d; want 2, 2", res.Archived, f.rec.Len())
	}
}

func TestRecordKeepsStoresApart(t *testing.T) {
	f := newFixture(t, "a.jpg")
	other := Store{Name: "camera", Path: f.store.Path}
	if err := f.rec.Add(other, []string{"a.jpg"}); err != nil {
		t.Fatal(err)
	}
	st, _ := Scan(f.store, f.rec)
	if st.Archived != 0 {
		t.Error("a file archived from one store counted as archived in another")
	}
}
