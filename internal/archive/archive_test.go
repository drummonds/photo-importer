package archive

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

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

// writeAs writes a store file whose content, and so SHA-1, is its own.
func (f *fixture) writeAs(t *testing.T, rel, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.store.Path, rel), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The fake index hashes whatever the library holds, as PhotoPrism's would.
// It prints PhotoPrism's listing: library path;mime;size;SHA-1.
const fakeIndex = `cd "$LIBRARY" && for f in *; do echo "2024/01/$f;image/jpeg;1 MB;$(sha1sum < "$f" | cut -c1-40)"; done`

// indexed is a fixture whose library already holds one photo, with content
// "sunset", under PhotoPrism's own name for it.
func indexed(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	f.arch.IndexCommand = fakeIndex
	if err := os.WriteFile(filepath.Join(f.library, "20240101_000000_ABCD.jpg"), []byte("sunset"), 0o644); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestRunSkipsFilesAlreadyInTheLibrary(t *testing.T) {
	f := indexed(t)
	f.writeAs(t, "a.jpg", "sunset") // already in the library under another name
	f.writeAs(t, "b.jpg", "beach")

	var last Progress
	res, err := f.arch.Run(context.Background(), f.store, func(p Progress) { last = p })
	if err != nil {
		t.Fatal(err)
	}
	if res.Already != 1 || res.Archived != 1 || last.Already != 1 {
		t.Errorf("Already = %d, Archived = %d, last progress %+v; want 1, 1", res.Already, res.Archived, last)
	}
	// a.jpg was never sent: the library gained only b.jpg.
	if got, want := f.inLibrary(t), []string{"20240101_000000_ABCD.jpg", "b.jpg"}; !slices.Equal(got, want) {
		t.Errorf("library holds %q, want %q", got, want)
	}
	// Both are now archived.
	st, _ := Scan(f.store, f.rec)
	if st.Archived != 2 || len(st.Pending) != 0 {
		t.Errorf("Archived = %d, Pending = %q; want 2 and none", st.Archived, rels(st.Pending))
	}
}

func TestRunWithoutIndexCommandSendsEverything(t *testing.T) {
	f := indexed(t)
	f.arch.IndexCommand = ""
	f.writeAs(t, "a.jpg", "sunset")

	res, err := f.arch.Run(context.Background(), f.store, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Already != 0 || res.Archived != 1 {
		t.Errorf("Already = %d, Archived = %d; want 0, 1", res.Already, res.Archived)
	}
}

func TestRunStopsBeforeStagingWhenIndexUnavailable(t *testing.T) {
	for name, cmd := range map[string]string{
		"command fails":  `echo "database down" >&2; exit 1`,
		"prints no hash": `echo "File Name;Checksum"`,
	} {
		t.Run(name, func(t *testing.T) {
			f := indexed(t)
			f.arch.IndexCommand = cmd
			f.writeAs(t, "a.jpg", "sunset")
			f.writeAs(t, "b.jpg", "beach")

			if _, err := f.arch.Run(context.Background(), f.store, nil); err == nil {
				t.Fatal("want an error")
			}
			if staged, _ := f.inbox.Staged(context.Background(), f.store.Name); len(staged) != 0 {
				t.Errorf("staged %q despite no index", staged)
			}
			if f.rec.Len() != 0 {
				t.Errorf("recorded %d file(s) despite no index", f.rec.Len())
			}
		})
	}
}

func TestRunChecksABatchAtATime(t *testing.T) {
	f := indexed(t)
	f.arch.BatchFiles = 2
	for _, n := range []string{"1.jpg", "2.jpg", "3.jpg", "4.jpg"} {
		f.writeAs(t, n, "sunset") // all already in the library
	}
	ctx, cancel := context.WithCancel(context.Background())
	_, err := f.arch.Run(ctx, f.store, func(p Progress) {
		if p.Already == 2 {
			cancel()
		}
	})
	if err == nil {
		t.Fatal("want an error from a cancelled run")
	}
	if f.rec.Len() != 2 {
		t.Errorf("recorded %d, want the first batch's 2", f.rec.Len())
	}
}

func TestScanFiltersByExcludePatterns(t *testing.T) {
	f := newFixture(t,
		"Camera/20260101_120000.jpg",
		"Africa/IMG-20240219-WA0017.jpg", // WhatsApp name, any folder
		"VID-20240219-WA0001.mp4",
		"Screenshots/Screenshot_1.jpg", // folder, at any depth
		"Old/Screenshots/deep/x.jpg",
		"Camera/Screenshots.jpg",  // a file, not a folder, of that name
		"Screenshots2/y.jpg",      // a different folder name
		"Africa/notes-WA0001.txt", // not media: never counted
	)
	f.store.Exclude = []string{"*-WA[0-9]*", "Screenshots/"}
	// One filtered file was archived by an earlier run: it is still only filtered.
	if err := f.rec.Add(f.store, []string{"Africa/IMG-20240219-WA0017.jpg"}); err != nil {
		t.Fatal(err)
	}

	st, err := Scan(f.store, f.rec)
	if err != nil {
		t.Fatal(err)
	}
	if st.Filtered != 4 || st.Media != 3 || st.Archived != 0 {
		t.Errorf("Filtered = %d, Media = %d, Archived = %d; want 4, 3, 0", st.Filtered, st.Media, st.Archived)
	}
	want := []string{"Camera/20260101_120000.jpg", "Camera/Screenshots.jpg", "Screenshots2/y.jpg"}
	if got := rels(st.Pending); !slices.Equal(got, want) {
		t.Errorf("Pending = %q, want %q", got, want)
	}
}

func TestRunNeverStagesFilteredFiles(t *testing.T) {
	f := newFixture(t, "a.jpg", "IMG-20240219-WA0017.jpg", "Screenshots/s.jpg")
	f.store.Exclude = []string{"*-WA[0-9]*", "Screenshots/"}
	res, err := f.arch.Run(context.Background(), f.store, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.inLibrary(t); res.Archived != 1 || !slices.Equal(got, []string{"a.jpg"}) {
		t.Errorf("Archived = %d, library holds %q; want only a.jpg", res.Archived, got)
	}
}

func TestMalformedExcludePatternIsReported(t *testing.T) {
	err := Store{Name: "phone", Exclude: []string{"*.jpg", "["}}.Validate()
	if err == nil || !strings.Contains(err.Error(), `"["`) {
		t.Errorf("Validate = %v, want an error naming the pattern", err)
	}
	if err := (Store{Name: "phone", Exclude: []string{"*-WA[0-9]*", "Screenshots/"}}).Validate(); err != nil {
		t.Errorf("Validate rejected good patterns: %v", err)
	}
}

func TestScanAccountsForEveryFile(t *testing.T) {
	f := newFixture(t,
		"Camera/a.jpg", "Camera/b.jpg", "Camera/c.mp4",
		"IMG-20240219-WA0017.jpg",
		"notes.txt", ".nomedia", "Camera/.hidden.jpg", "CozyMag/.cache/x.jpg", "CozyMag/.cache/deep/y.bin")
	f.store.Exclude = []string{"*-WA[0-9]*"}
	if err := f.rec.Add(f.store, []string{"Camera/a.jpg"}); err != nil {
		t.Fatal(err)
	}
	st, err := Scan(f.store, f.rec)
	if err != nil {
		t.Fatal(err)
	}
	if st.Files != 9 || st.NotMedia != 5 || st.Filtered != 1 || st.Media != 3 || st.Archived != 1 || len(st.Pending) != 2 {
		t.Errorf("Files %d, NotMedia %d, Filtered %d, Media %d, Archived %d, Pending %d; want 9, 5, 1, 3, 1, 2",
			st.Files, st.NotMedia, st.Filtered, st.Media, st.Archived, len(st.Pending))
	}
	if st.Files != st.NotMedia+st.Filtered+st.Media || st.Media != st.Archived+len(st.Pending) {
		t.Error("the numbers do not add up")
	}
}

func sha1Of(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "x")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	sum, err := sha1File(p)
	if err != nil {
		t.Fatal(err)
	}
	return sum
}

func (f *fixture) entry(t *testing.T, rel string) Entry {
	t.Helper()
	e, ok := f.rec.Get(f.store, rel)
	if !ok {
		t.Fatalf("%s is not in the archive record", rel)
	}
	return e
}

func TestRunRecordsIdentitySourceAndLibraryPath(t *testing.T) {
	f := indexed(t)
	at := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	f.arch.Now = func() time.Time { return at }
	f.writeAs(t, "a.jpg", "sunset") // already in the library
	f.writeAs(t, "b.jpg", "beach")  // sent; the fake import files it as b.jpg

	if _, err := f.arch.Run(context.Background(), f.store, nil); err != nil {
		t.Fatal(err)
	}
	a, b := f.entry(t, "a.jpg"), f.entry(t, "b.jpg")
	if a.SHA1 != sha1Of(t, "sunset") || a.LibraryPath != "2024/01/20240101_000000_ABCD.jpg" {
		t.Errorf("a.jpg recorded as %+v", a)
	}
	if b.SHA1 != sha1Of(t, "beach") || b.LibraryPath != "2024/01/b.jpg" {
		t.Errorf("b.jpg recorded as %+v", b)
	}
	if !a.At.Equal(at) || a.Store != "phone" || a.Rel != "a.jpg" || !a.Verified() || !b.Verified() {
		t.Errorf("a.jpg = %+v, b.jpg = %+v", a, b)
	}

	// The record survives a reload, line for line.
	again, err := LoadRecord(f.rec.Path())
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := again.Get(f.store, "b.jpg"); got != b {
		t.Errorf("reloaded %+v, want %+v", got, b)
	}
}

func TestSentFileMissingFromIndexIsArchivedButNotVerified(t *testing.T) {
	f := indexed(t)
	// This index never changes: it knows only the sunset.
	f.arch.IndexCommand = `echo "2024/01/s.jpg;image/jpeg;1 MB;` + sha1Of(t, "sunset") + `"`
	f.writeAs(t, "b.jpg", "beach")

	if _, err := f.arch.Run(context.Background(), f.store, nil); err != nil {
		t.Fatal(err)
	}
	b := f.entry(t, "b.jpg")
	if b.Verified() || b.SHA1 != sha1Of(t, "beach") {
		t.Errorf("b.jpg recorded as %+v; want its SHA-1 and no library path", b)
	}
	st, _ := Scan(f.store, f.rec)
	if st.Archived != 1 || st.Verified != 0 {
		t.Errorf("Archived = %d, Verified = %d; want 1, 0", st.Archived, st.Verified)
	}
}

func TestWithoutIndexCommandRecordsSHA1Unverified(t *testing.T) {
	f := newFixture(t)
	f.writeAs(t, "b.jpg", "beach")
	if _, err := f.arch.Run(context.Background(), f.store, nil); err != nil {
		t.Fatal(err)
	}
	if b := f.entry(t, "b.jpg"); b.Verified() || b.SHA1 != sha1Of(t, "beach") {
		t.Errorf("b.jpg recorded as %+v", b)
	}
}

func TestOldOneFieldLinesLoadAsArchivedNotVerified(t *testing.T) {
	f := newFixture(t, "Camera/a.jpg")
	if err := os.MkdirAll(filepath.Dir(f.rec.Path()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.rec.Path(), []byte("phone/Camera/a.jpg\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec, err := LoadRecord(f.rec.Path())
	if err != nil {
		t.Fatal(err)
	}
	st, _ := Scan(f.store, rec)
	if st.Archived != 1 || st.Verified != 0 || len(st.Pending) != 0 {
		t.Errorf("Archived = %d, Verified = %d, Pending = %d; want 1, 0, 0", st.Archived, st.Verified, len(st.Pending))
	}
}

func TestRunVerifiesEarlierUnverifiedLines(t *testing.T) {
	f := indexed(t)
	f.writeAs(t, "a.jpg", "sunset") // in the library
	f.writeAs(t, "b.jpg", "beach")  // recorded, but the library does not hold it
	if err := f.rec.Add(f.store, []string{"a.jpg", "b.jpg", "gone.jpg"}); err != nil {
		t.Fatal(err)
	}

	var last Progress
	res, err := f.arch.Run(context.Background(), f.store, func(p Progress) { last = p })
	if err != nil {
		t.Fatal(err)
	}
	if res.Verified != 1 || last.Verified != 1 || res.Archived != 0 {
		t.Errorf("Verified = %d (progress %d), Archived = %d; want 1, 1, 0", res.Verified, last.Verified, res.Archived)
	}
	if a := f.entry(t, "a.jpg"); a.LibraryPath != "2024/01/20240101_000000_ABCD.jpg" || a.SHA1 != sha1Of(t, "sunset") {
		t.Errorf("a.jpg = %+v", a)
	}
	// Nothing was sent: b.jpg stays archived, unverified; gone.jpg is left alone.
	if got := f.inLibrary(t); len(got) != 1 {
		t.Errorf("library holds %q", got)
	}
	if f.entry(t, "b.jpg").Verified() || f.entry(t, "gone.jpg").Verified() {
		t.Error("b.jpg or gone.jpg verified without being in the library")
	}
	st, _ := Scan(f.store, f.rec)
	if st.Archived != 2 || st.Verified != 1 {
		t.Errorf("Archived = %d, Verified = %d; want 2, 1", st.Archived, st.Verified)
	}
	if n := len(f.rec.Unverified(f.store)); n != 2 {
		t.Errorf("Unverified = %d, want 2", n)
	}
}

func TestMediaListsWhatBelongsInTheLibrary(t *testing.T) {
	f := newFixture(t, "Camera/b.jpg", "Camera/a.mp4", "notes.txt", ".nomedia", "IMG-20240219-WA0017.jpg")
	f.store.Exclude = []string{"*-WA[0-9]*"}
	got, err := Media(f.store)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"Camera/a.mp4", "Camera/b.jpg"}; !slices.Equal(rels(got), want) {
		t.Errorf("Media = %q, want %q", rels(got), want)
	}
}

func TestRunSendsCorrectedCopiesAndKeepsTheOriginalsIdentity(t *testing.T) {
	f := indexed(t)
	f.writeAs(t, "a.jpg", "apple")
	f.writeAs(t, "b.jpg", "beach")
	f.arch.Now = func() time.Time { return time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC) }
	var dirs []string
	f.arch.Corrector = func(store Store, rels []string, dir string) (map[string]bool, error) {
		dirs = append(dirs, dir)
		if !slices.Contains(rels, "b.jpg") {
			return nil, nil
		}
		return map[string]bool{"b.jpg": true}, os.WriteFile(filepath.Join(dir, "b.jpg"), []byte("beach, retimed"), 0o644)
	}

	if _, err := f.arch.Run(context.Background(), f.store, nil); err != nil {
		t.Fatal(err)
	}
	// The library holds the corrected copy; the store file is as it was.
	if got, _ := os.ReadFile(filepath.Join(f.library, "b.jpg")); string(got) != "beach, retimed" {
		t.Errorf("library b.jpg = %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(f.store.Path, "b.jpg")); string(got) != "beach" {
		t.Errorf("store b.jpg = %q", got)
	}
	// The record identifies both what was sent and the original.
	b := f.entry(t, "b.jpg")
	if b.SHA1 != sha1Of(t, "beach, retimed") || b.SourceSHA1 != sha1Of(t, "beach") || !b.Verified() {
		t.Errorf("b.jpg recorded as %+v", b)
	}
	if a := f.entry(t, "a.jpg"); a.SHA1 != sha1Of(t, "apple") || a.SourceSHA1 != "" {
		t.Errorf("a.jpg recorded as %+v", a)
	}
	again, _ := LoadRecord(f.rec.Path())
	if got, _ := again.Get(f.store, "b.jpg"); got != b {
		t.Errorf("reloaded %+v, want %+v", got, b)
	}
	for _, d := range dirs {
		if _, err := os.Stat(d); !os.IsNotExist(err) {
			t.Errorf("corrected copies left behind in %s", d)
		}
	}

	// A second run finds the corrected copy already in the library.
	f.rec, _ = LoadRecord(filepath.Join(t.TempDir(), "fresh.txt"))
	f.arch.Record = f.rec
	res, err := f.arch.Run(context.Background(), f.store, nil)
	if err != nil || res.Already != 2 || res.Archived != 0 {
		t.Errorf("second run: %+v, %v; want both already in the library", res, err)
	}
	if b := f.entry(t, "b.jpg"); b.SourceSHA1 != sha1Of(t, "beach") {
		t.Errorf("second run recorded b.jpg as %+v", b)
	}
}

func TestRunStopsWhenCorrectionFails(t *testing.T) {
	f := newFixture(t, "a.jpg")
	f.arch.Corrector = func(Store, []string, string) (map[string]bool, error) {
		return nil, os.ErrPermission
	}
	if _, err := f.arch.Run(context.Background(), f.store, nil); err == nil {
		t.Fatal("want an error")
	}
	if len(f.inLibrary(t)) != 0 || f.rec.Len() != 0 {
		t.Error("files were sent or recorded despite the failed correction")
	}
}
