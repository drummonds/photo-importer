package serve

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.bytestone.uk/hum3/photo-importer/internal/archive"
	"git.bytestone.uk/hum3/photo-importer/internal/capture"
	"git.bytestone.uk/hum3/photo-importer/internal/capture/capturetest"
	"git.bytestone.uk/hum3/photo-importer/internal/photoinbox"
)

type fixture struct {
	srv     *Server
	ts      *httptest.Server
	store   archive.Store
	library string
}

// The fake import moves staged jpgs flat into $LIBRARY, after waiting for
// $GATE to exist when one is set, so a test can hold a run open.
const fakeImport = `while test -n "$GATE" && test ! -e "$GATE"; do sleep 0.02; done; ` +
	`find photo-importer -type f -name '*.jpg' -exec mv {} "$LIBRARY"/ \;`

func newFixture(t *testing.T, configured bool, files ...string) *fixture {
	t.Helper()
	f := &fixture{store: archive.Store{Name: "phone", Path: t.TempDir()}, library: t.TempDir()}
	t.Setenv("LIBRARY", f.library)
	for _, rel := range files {
		p := filepath.Join(f.store.Path, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, 1024), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	rec, err := archive.LoadRecord(filepath.Join(t.TempDir(), "archived.txt"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{Stores: []archive.Store{f.store}, Record: rec, Library: "nas:/volume1/PhotoLibrary"}
	if configured {
		cfg.Archiver = &archive.Archiver{Inbox: photoinbox.Inbox{Path: t.TempDir()}, ImportCommand: fakeImport, Record: rec}
	}
	f.srv, err = New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	f.ts = httptest.NewServer(f.srv.Handler())
	t.Cleanup(f.ts.Close)
	return f
}

func (f *fixture) page(t *testing.T) string {
	t.Helper()
	resp, err := http.Get(f.ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close() //nolint:errcheck
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET / = %d: %s", resp.StatusCode, b)
	}
	return string(b)
}

func (f *fixture) post(t *testing.T, path string, form url.Values) int {
	t.Helper()
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.PostForm(f.ts.URL+path, form)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func mustContain(t *testing.T, page string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(page, w) {
			t.Errorf("page lacks %q", w)
		}
	}
}

func TestPageShowsLocationsAndStoreCounts(t *testing.T) {
	f := newFixture(t, true, "Camera/a.jpg", "Camera/b.jpg", "Camera/c.jpg", "notes.txt")
	if err := f.srv.cfg.Record.Add(f.store, []string{"Camera/a.jpg"}); err != nil {
		t.Fatal(err)
	}
	page := f.page(t)
	mustContain(t, page,
		"nas:/volume1/PhotoLibrary",       // where the PhotoLibrary is
		f.srv.cfg.Archiver.Inbox.String(), // where the PhotoInbox is
		"phone", f.store.Path,             // the store
		`data-media="3"`, `data-archived="1"`, `data-pending="2"`, "2.0 KB",
		`action="/archive"`, // idle with files to archive: a button
	)
	if strings.Contains(page, `http-equiv="refresh"`) {
		t.Error("idle page must not refresh itself")
	}
}

func TestPageWithoutNASSaysWhatToSetAndOffersNoArchive(t *testing.T) {
	f := newFixture(t, false, "a.jpg")
	page := f.page(t)
	mustContain(t, page, "nas.ssh", "nas.photo_inbox", "nas.import_command", `data-pending="1"`)
	if strings.Contains(page, `action="/archive"`) {
		t.Error("archive button offered with no NAS configured")
	}
	if got := f.post(t, "/archive", url.Values{"store": {"phone"}}); got != http.StatusConflict {
		t.Errorf("POST /archive = %d, want 409", got)
	}
}

func TestNothingToArchiveOffersNoButton(t *testing.T) {
	f := newFixture(t, true, "notes.txt")
	if strings.Contains(f.page(t), `action="/archive"`) {
		t.Error("archive button offered for a store with nothing pending")
	}
}

func TestArchiveRunsShowsProgressThenResult(t *testing.T) {
	gate := filepath.Join(t.TempDir(), "gate")
	t.Setenv("GATE", gate)
	f := newFixture(t, true, "a.jpg", "b.jpg")

	if got := f.post(t, "/archive", url.Values{"store": {"phone"}}); got != http.StatusSeeOther {
		t.Fatalf("POST /archive = %d, want 303", got)
	}
	// Held open at the import: the page reports the run and refreshes.
	page := f.page(t)
	mustContain(t, page, `http-equiv="refresh"`, "Archiving phone", "0 of 2", `action="/cancel"`)
	if strings.Contains(page, `action="/archive"`) {
		t.Error("archive button offered during a run")
	}
	// Only one run at a time.
	if got := f.post(t, "/archive", url.Values{"store": {"phone"}}); got != http.StatusConflict {
		t.Errorf("second POST /archive = %d, want 409", got)
	}

	if err := os.WriteFile(gate, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	f.srv.Wait()
	page = f.page(t)
	mustContain(t, page, "archived 2 file(s)", `data-archived="2"`, `data-pending="0"`)
	if strings.Contains(page, `http-equiv="refresh"`) {
		t.Error("finished page must not refresh itself")
	}
	if es, _ := os.ReadDir(f.library); len(es) != 2 {
		t.Errorf("library holds %d files, want 2", len(es))
	}
}

func TestFailedRunShowsError(t *testing.T) {
	f := newFixture(t, true, "a.jpg")
	f.srv.cfg.Archiver.ImportCommand = `echo "index locked" >&2; exit 1`
	f.post(t, "/archive", url.Values{"store": {"phone"}})
	f.srv.Wait()
	mustContain(t, f.page(t), "index locked", `data-pending="1"`)
}

func TestCancelStopsTheRun(t *testing.T) {
	t.Setenv("GATE", filepath.Join(t.TempDir(), "never"))
	f := newFixture(t, true, "a.jpg")
	f.post(t, "/archive", url.Values{"store": {"phone"}})
	if got := f.post(t, "/cancel", nil); got != http.StatusSeeOther {
		t.Fatalf("POST /cancel = %d, want 303", got)
	}
	f.srv.Wait()
	mustContain(t, f.page(t), "cancelled", `data-pending="1"`)
}

func TestUnknownStoreRefused(t *testing.T) {
	f := newFixture(t, true, "a.jpg")
	if got := f.post(t, "/archive", url.Values{"store": {"nope"}}); got != http.StatusNotFound {
		t.Errorf("POST /archive = %d, want 404", got)
	}
}

func TestStoreNamesMustBeUsable(t *testing.T) {
	for _, stores := range [][]archive.Store{
		{{Name: "a/b", Path: "/x"}},
		{{Name: "", Path: "/x"}},
		{{Name: "a", Path: "/x"}, {Name: "a", Path: "/y"}},
	} {
		if _, err := New(Config{Stores: stores}); err == nil {
			t.Errorf("New accepted stores %+v", stores)
		}
	}
}

func TestFaviconIsThePersonSVG(t *testing.T) {
	f := newFixture(t, true)
	mustContain(t, f.page(t), `<link rel="icon" href="/favicon.svg" type="image/svg+xml">`)
	for _, p := range []string{"/favicon.svg", "/favicon.ico"} {
		resp, err := http.Get(f.ts.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if ct := resp.Header.Get("Content-Type"); resp.StatusCode != 200 || ct != "image/svg+xml" || !strings.Contains(string(b), "<title>Person</title>") {
			t.Errorf("GET %s = %d %q, want the person SVG", p, resp.StatusCode, ct)
		}
	}
}

// sized is a fixture whose PhotoLibrary size is measured by a function the
// test controls: each measurement waits for a value on the channel.
func sized(t *testing.T) (*fixture, chan int64) {
	t.Helper()
	f := newFixture(t, true, "a.jpg")
	library := make(chan int64)
	cfg := f.srv.cfg
	cfg.LibrarySize = func(context.Context) (int64, error) { return <-library, nil }
	cfg.InboxSize = func(context.Context) (int64, error) { return 0, errors.New("ssh: no route") }
	var err error
	if f.srv, err = New(cfg); err != nil {
		t.Fatal(err)
	}
	f.ts.Config.Handler = f.srv.Handler()
	return f, library
}

func TestSizesAreMeasuredInTheBackground(t *testing.T) {
	f, library := sized(t)

	// Never measured: says so, and the page keeps refreshing.
	mustContain(t, f.page(t), "measuring…", `http-equiv="refresh"`)

	library <- 3 << 30
	f.srv.Wait()
	page := f.page(t)
	mustContain(t, page, "3.0 GB", // the PhotoLibrary
		"unknown", "ssh: no route") // the PhotoInbox could not be measured
	if strings.Contains(page, `http-equiv="refresh"`) || strings.Contains(page, "measuring…") {
		t.Error("page still measuring after sizes are known")
	}
}

func TestSizesAreMeasuredAgainAfterARun(t *testing.T) {
	f, library := sized(t)
	library <- 3 << 30
	f.srv.Wait()

	f.post(t, "/archive", url.Values{"store": {"phone"}})
	// The run ends and a new measurement starts; until it reports, the page
	// shows the previous size and refreshes.
	library <- 4 << 30 // accepted only once the second measurement is under way
	f.srv.Wait()
	mustContain(t, f.page(t), "4.0 GB", "archived 1 file(s)")
}

func TestPreviousSizeShownWhileMeasuringAgain(t *testing.T) {
	f, library := sized(t)
	library <- 3 << 30
	f.srv.Wait()
	f.post(t, "/archive", url.Values{"store": {"phone"}})
	for strings.Contains(f.page(t), "Archiving phone") {
		time.Sleep(10 * time.Millisecond)
	}
	mustContain(t, f.page(t), "3.0 GB", `http-equiv="refresh"`)
	library <- 4 << 30
	f.srv.Wait()
}

func TestNoSizeWhenFolderNotMeasurable(t *testing.T) {
	f := newFixture(t, true, "a.jpg") // no size functions configured
	page := f.page(t)
	if strings.Contains(page, "measuring…") || strings.Contains(page, "unknown") || strings.Contains(page, `http-equiv="refresh"`) {
		t.Error("page reports a size state for folders that cannot be measured")
	}
}

func TestResultCountsFilesAlreadyInTheLibrary(t *testing.T) {
	f := newFixture(t, true, "a.jpg", "b.jpg") // both 1024 zero bytes
	if err := os.WriteFile(filepath.Join(f.store.Path, "c.jpg"), []byte("beach"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The library already holds the zero-byte photo.
	if err := os.WriteFile(filepath.Join(f.library, "old.jpg"), make([]byte, 1024), 0o644); err != nil {
		t.Fatal(err)
	}
	f.srv.cfg.Archiver.IndexCommand = `sha1sum "$LIBRARY"/*`

	f.post(t, "/archive", url.Values{"store": {"phone"}})
	f.srv.Wait()
	mustContain(t, f.page(t), "archived 1 file(s)", "2 already in the library", `data-archived="3"`)
}

func TestPageShowsFilteredCount(t *testing.T) {
	f := newFixture(t, true, "a.jpg", "IMG-20240219-WA0017.jpg", "Screenshots/s.jpg")
	f.srv.cfg.Stores[0].Exclude = []string{"*-WA[0-9]*", "Screenshots/"}
	mustContain(t, f.page(t), `data-media="1"`, `data-filtered="2"`, `data-pending="1"`)
}

func TestMalformedExcludePatternRefused(t *testing.T) {
	_, err := New(Config{Stores: []archive.Store{{Name: "phone", Path: "/x", Exclude: []string{"["}}}})
	if err == nil {
		t.Error("New accepted a malformed exclude pattern")
	}
}

// withInbox gives the fixture a PhotoInbox holding the given files.
func withInbox(t *testing.T, f *fixture, files ...string) string {
	t.Helper()
	root := t.TempDir()
	for _, rel := range files {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, 1024), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := f.srv.cfg
	cfg.Inbox = &photoinbox.Inbox{Path: root}
	var err error
	if f.srv, err = New(cfg); err != nil {
		t.Fatal(err)
	}
	f.ts.Config.Handler = f.srv.Handler()
	return root
}

func (f *fixture) get(t *testing.T, path string) string {
	t.Helper()
	resp, err := http.Get(f.ts.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close() //nolint:errcheck
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s = %d: %s", path, resp.StatusCode, b)
	}
	return string(b)
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestMenuLinksArchiveAndCleanup(t *testing.T) {
	f := newFixture(t, true)
	mustContain(t, f.page(t), `href="/"`, `href="/cleanup"`, "PhotoInbox cleanup")
}

func TestCleanupPageListsJunkOnlyFoldersAndRemovesThem(t *testing.T) {
	f := newFixture(t, true)
	root := withInbox(t, f, "2004/France/Thumbs.db", "2004/France/sub/Picasa.ini", "2005/IMG_1.JPG", "2005/Thumbs.db")

	page := f.get(t, "/cleanup")
	mustContain(t, page, "<code>2004</code>", "3 junk-only folder(s)", "1 tree(s)", "2 junk file(s)", "2.0 KB", "permanent", `action="/cleanup"`)
	if strings.Contains(page, "2005") {
		t.Error("a folder holding a photo is listed for removal")
	}
	if !exists(filepath.Join(root, "2004")) {
		t.Fatal("viewing the page removed something")
	}

	if got := f.post(t, "/cleanup", nil); got != http.StatusSeeOther {
		t.Fatalf("POST /cleanup = %d, want 303", got)
	}
	f.srv.Wait()
	if exists(filepath.Join(root, "2004")) || !exists(filepath.Join(root, "2005", "Thumbs.db")) {
		t.Error("want 2004 removed and 2005 untouched")
	}
	page = f.get(t, "/cleanup")
	mustContain(t, page, "Removed 3 folder(s)", "no junk-only folders")
	if strings.Contains(page, `action="/cleanup"`) {
		t.Error("remove button offered with nothing to remove")
	}
}

func TestCleanupRemovesOnlyWhatWasListed(t *testing.T) {
	f := newFixture(t, true)
	root := withInbox(t, f, "a/Thumbs.db")
	f.get(t, "/cleanup") // lists a
	// b becomes junk-only after the page was shown: it was not listed.
	if err := os.MkdirAll(filepath.Join(root, "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.post(t, "/cleanup", nil)
	if exists(filepath.Join(root, "a")) || !exists(filepath.Join(root, "b")) {
		t.Error("want a removed and the unlisted b kept")
	}
	// The listing was used up: a second request removes nothing.
	if got := f.post(t, "/cleanup", nil); got != http.StatusSeeOther || !exists(filepath.Join(root, "b")) {
		t.Errorf("second POST = %d; b exists = %v", got, exists(filepath.Join(root, "b")))
	}
}

func TestCleanupWithoutInboxSaysWhatToSet(t *testing.T) {
	f := newFixture(t, false)
	page := f.get(t, "/cleanup")
	mustContain(t, page, "nas.ssh", "nas.photo_inbox")
	if strings.Contains(page, `action="/cleanup"`) {
		t.Error("remove button offered with no PhotoInbox configured")
	}
	if got := f.post(t, "/cleanup", nil); got != http.StatusConflict {
		t.Errorf("POST /cleanup = %d, want 409", got)
	}
}

func TestCleanupShowsListingError(t *testing.T) {
	f := newFixture(t, true)
	root := withInbox(t, f)
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
	page := f.get(t, "/cleanup")
	mustContain(t, page, "list "+root)
	if strings.Contains(page, `action="/cleanup"`) {
		t.Error("remove button offered when the PhotoInbox cannot be listed")
	}
}

func TestCleanupRefusedDuringArchiveRun(t *testing.T) {
	gate := filepath.Join(t.TempDir(), "gate")
	t.Setenv("GATE", gate)
	f := newFixture(t, true, "a.jpg")
	root := withInbox(t, f, "junk/Thumbs.db")
	f.get(t, "/cleanup")
	f.post(t, "/archive", url.Values{"store": {"phone"}})
	if got := f.post(t, "/cleanup", nil); got != http.StatusConflict {
		t.Errorf("POST /cleanup during a run = %d, want 409", got)
	}
	if !exists(filepath.Join(root, "junk")) {
		t.Error("cleanup ran during an archive run")
	}
	_ = os.WriteFile(gate, nil, 0o644)
	f.srv.Wait()
}

func TestCleanupFailureIsShownAndPhotoKept(t *testing.T) {
	f := newFixture(t, true)
	root := withInbox(t, f, "a/Thumbs.db")
	f.get(t, "/cleanup") // lists a
	// A photo lands in a before the removal is requested.
	if err := os.WriteFile(filepath.Join(root, "a", "new.jpg"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.post(t, "/cleanup", nil)
	if !exists(filepath.Join(root, "a", "new.jpg")) {
		t.Fatal("cleanup removed a photo that arrived after the listing")
	}
	mustContain(t, f.get(t, "/cleanup"), "Cleanup failed", "not empty")
}

func TestStorePanelAccountsForEveryFile(t *testing.T) {
	f := newFixture(t, true, "a.jpg", "b.jpg", "IMG-20240219-WA0017.jpg", "notes.txt", ".nomedia")
	f.srv.cfg.Stores[0].Exclude = []string{"*-WA[0-9]*"}
	if err := f.srv.cfg.Record.Add(f.store, []string{"a.jpg"}); err != nil {
		t.Fatal(err)
	}
	mustContain(t, f.page(t),
		`data-files="5"`, `data-notmedia="2"`, `data-filtered="1"`, `data-media="2"`, `data-archived="1"`, `data-pending="1"`,
		// each number says what it is
		"Files in the store", "Not photos or videos", "Filtered by exclude patterns",
		"Media for the PhotoLibrary", "Archived", "To archive")
}

// photoprismIndex lists $LIBRARY as PhotoPrism does: path;mime;size;SHA-1.
const photoprismIndex = `cd "$LIBRARY" && for f in *; do echo "2024/01/$f;image/jpeg;1 MB;$(sha1sum < "$f" | cut -c1-40)"; done`

func TestPanelSplitsArchivedIntoVerifiedAndNot(t *testing.T) {
	f := newFixture(t, true, "a.jpg", "b.jpg")
	if err := f.srv.cfg.Record.Put([]archive.Entry{
		{Store: "phone", Rel: "a.jpg", SHA1: "aa", LibraryPath: "2024/01/a.jpg"},
		{Store: "phone", Rel: "b.jpg"},
	}); err != nil {
		t.Fatal(err)
	}
	mustContain(t, f.page(t), `data-archived="2"`, `data-verified="1"`, `data-unverified="1"`,
		"Verified in the library", "Not verified")
}

func TestVerifyButtonChecksEarlierArchivedFiles(t *testing.T) {
	f := newFixture(t, true, "a.jpg") // 1024 zero bytes
	if err := os.WriteFile(filepath.Join(f.library, "20240101_ABCD.jpg"), make([]byte, 1024), 0o644); err != nil {
		t.Fatal(err)
	}
	f.srv.cfg.Archiver.IndexCommand = photoprismIndex
	if err := f.srv.cfg.Record.Add(f.store, []string{"a.jpg"}); err != nil {
		t.Fatal(err)
	}
	// Nothing to send, but one line to verify: the button says so.
	mustContain(t, f.page(t), "Verify 1 file(s)")

	f.post(t, "/archive", url.Values{"store": {"phone"}})
	f.srv.Wait()
	page := f.page(t)
	mustContain(t, page, "verified 1 file(s) in the library", `data-verified="1"`, `data-unverified="0"`)
	if strings.Contains(page, "Verify 1 file(s)") {
		t.Error("Verify button still offered")
	}
}

func TestNoVerifyButtonWithoutAnIndexCommand(t *testing.T) {
	f := newFixture(t, true, "a.jpg")
	if err := f.srv.cfg.Record.Add(f.store, []string{"a.jpg"}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(f.page(t), "Verify 1 file(s)") {
		t.Error("Verify offered though no index command is configured")
	}
}

func (f *fixture) status(t *testing.T, path string) (int, string) {
	t.Helper()
	resp, err := http.Get(f.ts.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close() //nolint:errcheck
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestCaptureTimesPageListsCamerasOfAStore(t *testing.T) {
	// Fixture files are zero bytes with no metadata; the clip has no movie header.
	f := newFixture(t, true, "a.jpg", "b.jpg", "clip.mp4", "notes.txt")
	mustContain(t, f.page(t), `href="/times?store=phone"`)

	code, page := f.status(t, "/times?store=phone")
	if code != http.StatusOK {
		t.Fatalf("GET /times = %d: %s", code, page)
	}
	mustContain(t, page, "Capture times", "phone", `data-camera="unknown camera" data-files="2"`,
		`data-camera="video .mp4" data-files="1"`, "2 undated", "1 undated")
}

func TestCaptureTimesOfUnknownStoreIsNotFound(t *testing.T) {
	f := newFixture(t, true, "a.jpg")
	if code, _ := f.status(t, "/times?store=nope"); code != http.StatusNotFound {
		t.Errorf("GET /times?store=nope = %d, want 404", code)
	}
}

// gated is a fixture with the capture-time gate on and the given photos in
// its store.
func gated(t *testing.T, photos map[string]capturetest.Photo) *fixture {
	t.Helper()
	f := newFixture(t, true)
	for name, p := range photos {
		if err := os.WriteFile(filepath.Join(f.store.Path, name), p.JPEG(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	d, err := capture.LoadDecisions(filepath.Join(t.TempDir(), "capture-decisions.json"))
	if err != nil {
		t.Fatal(err)
	}
	f.srv.cfg.Decisions = d
	f.srv.cfg.CacheDir = t.TempDir()
	return f
}

func TestGateHoldsArchiveUntilEveryFlaggedCameraHasADecision(t *testing.T) {
	f := gated(t, map[string]capturetest.Photo{
		"good.jpg":  {Model: "Good", Taken: "2026:08:01 10:00:00", Offset: "+02:00"},
		"fast1.jpg": {Model: "Fast", Taken: "2073:03:04 04:00:00", Offset: "+02:00"},
		"fast2.jpg": {Model: "Fast", Taken: "2073:03:04 06:00:00", Offset: "+02:00"},
	})
	page := f.page(t)
	mustContain(t, page, `data-undecided="1"`, "1 camera(s) to decide")
	if strings.Contains(page, "Archive 3 file(s)") {
		t.Error("Archive offered while the gate is closed")
	}
	if code := f.post(t, "/archive", url.Values{"store": {"phone"}}); code != http.StatusConflict {
		t.Errorf("POST /archive with the gate closed = %d, want 409", code)
	}
	_, times := f.status(t, "/times?store=phone")
	mustContain(t, times, "1 flagged camera(s) still to decide", `data-camera="Fast" data-files="2" data-undecided="true"`)

	// Deciding: the first Fast photo was really taken on 1 August at 14:00.
	if code := f.post(t, "/times/decide", url.Values{"store": {"phone"}, "camera": {"Fast"}, "kind": {"shift"}, "first": {"2026-08-01T14:00"}}); code != http.StatusSeeOther {
		t.Fatalf("POST /times/decide = %d", code)
	}
	_, times = f.status(t, "/times?store=phone")
	mustContain(t, times, "Ready to archive", "2026-08-01 14:00:00", "2026-08-01 16:00:00", `data-undecided="false"`)
	mustContain(t, f.page(t), `data-undecided="0"`, "Archive 3 file(s)")

	f.post(t, "/archive", url.Values{"store": {"phone"}})
	f.srv.Wait()
	mustContain(t, f.page(t), "archived 3 file(s)")
}

func TestDecisionsCanBeAcceptSpreadOrCleared(t *testing.T) {
	f := gated(t, map[string]capturetest.Photo{
		"a.jpg": {Model: "Lost", Taken: "2026:08:03 19:57:16"},
		"b.jpg": {Model: "Lost", Taken: "2026:08:03 19:57:16"},
	})
	decide := func(v url.Values) int {
		v.Set("store", "phone")
		v.Set("camera", "Lost")
		return f.post(t, "/times/decide", v)
	}
	if code := decide(url.Values{"kind": {"spread"}, "first": {"2026-08-01T12:00:00"}, "step": {"90"}, "offset": {"+02:00"}}); code != http.StatusSeeOther {
		t.Fatalf("spread = %d", code)
	}
	got, _ := f.srv.cfg.Decisions.Get("phone", "Lost")
	want := capture.Decision{Kind: capture.Spread, Start: time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC), Step: 90 * time.Second, Offset: "+02:00"}
	if got != want {
		t.Errorf("decision = %+v, want %+v", got, want)
	}
	_, times := f.status(t, "/times?store=phone")
	mustContain(t, times, "2026-08-01 12:00:00", "2026-08-01 12:01:30")

	if code := decide(url.Values{"kind": {"accept"}}); code != http.StatusSeeOther {
		t.Fatalf("accept = %d", code)
	}
	if got, _ := f.srv.cfg.Decisions.Get("phone", "Lost"); got.Kind != capture.Accept {
		t.Errorf("decision = %+v", got)
	}
	if code := decide(url.Values{"kind": {"clear"}}); code != http.StatusSeeOther {
		t.Fatalf("clear = %d", code)
	}
	if _, ok := f.srv.cfg.Decisions.Get("phone", "Lost"); ok {
		t.Error("decision not cleared")
	}
	// Refused: no time given, a malformed offset, an unknown camera.
	for name, v := range map[string]url.Values{
		"shift with no time": {"kind": {"shift"}},
		"malformed offset":   {"kind": {"shift"}, "first": {"2026-08-01T12:00"}, "offset": {"two"}},
		"unknown kind":       {"kind": {"guess"}},
	} {
		if code := decide(v); code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", name, code)
		}
	}
	if code := f.post(t, "/times/decide", url.Values{"store": {"phone"}, "camera": {"Nope"}, "kind": {"accept"}}); code != http.StatusNotFound {
		t.Errorf("unknown camera: %d, want 404", code)
	}
}

func TestWithoutDecisionsThereIsNoGate(t *testing.T) {
	f := newFixture(t, true, "a.jpg") // undated, so flagged; but no gate is configured
	mustContain(t, f.page(t), "Archive 1 file(s)")
}

func TestTimesPageOpensWithTheEventWindowAndSuggestsFixes(t *testing.T) {
	photos := map[string]capturetest.Photo{
		"late.jpg": {Model: "Late", Taken: "2026:08:09 19:23:00", Offset: "+02:00"},
		"h1.jpg":   {Model: "Lost", Taken: "2026:08:02 12:00:00", Offset: "+02:00"},
		"h2.jpg":   {Model: "Lost", Taken: "2026:08:02 12:00:00", Offset: "+02:00"},
	}
	// Sixty good photos an hour apart from 1 August 10:00: enough for the
	// estimate to leave out the one late photo.
	for i := range 60 {
		taken := time.Date(2026, 8, 1, 10+i, 0, 0, 0, time.UTC).Format("2006:01:02 15:04:05")
		photos[fmt.Sprintf("g%02d.jpg", i)] = capturetest.Photo{Model: "Good", Taken: taken, Offset: "+02:00"}
	}
	f := gated(t, photos)
	_, page := f.status(t, "/times?store=phone")
	// Estimated from Good, the only camera with no flag.
	mustContain(t, page, `data-event-start="2026-08-01 11:00:00" data-event-end="2026-08-03 21:00:00" data-event-set="false"`,
		"estimated", "1 of 1 outside the event", "2 flagged camera(s) still to decide",
		// Late: shift to the event start. Lost: spread from it, a minute apart.
		`data-camera="Late" data-files="1" data-undecided="true" data-suggested="shift"`,
		`data-camera="Lost" data-files="2" data-undecided="true" data-suggested="spread"`,
		`value="2026-08-01T11:00:00"`, `value="60"`)

	// Setting the window to take in the late photo clears its flag.
	if code := f.post(t, "/times/event", url.Values{"store": {"phone"}, "start": {"2026-08-01T00:00"}, "end": {"2026-08-10T00:00"}}); code != http.StatusSeeOther {
		t.Fatalf("POST /times/event = %d", code)
	}
	_, page = f.status(t, "/times?store=phone")
	mustContain(t, page, `data-event-start="2026-08-01 00:00:00" data-event-end="2026-08-10 00:00:00" data-event-set="true"`,
		"1 flagged camera(s) still to decide")
	if strings.Contains(page, "outside the event") {
		t.Error("Late still flagged outside the widened window")
	}

	if code := f.post(t, "/times/event", url.Values{"store": {"phone"}, "start": {"2026-08-10T00:00"}, "end": {"2026-08-01T00:00"}}); code != http.StatusBadRequest {
		t.Errorf("backwards window = %d, want 400", code)
	}
	if code := f.post(t, "/times/event", url.Values{"store": {"phone"}, "clear": {"1"}}); code != http.StatusSeeOther {
		t.Fatalf("clear = %d", code)
	}
	_, page = f.status(t, "/times?store=phone")
	mustContain(t, page, `data-event-set="false"`, "2 flagged camera(s) still to decide")
}

func realJPEG(t *testing.T, path string) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 64, 32))
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCameraPhotosPageShowsItsFilesAndCorrectedTimes(t *testing.T) {
	f := gated(t, map[string]capturetest.Photo{
		"good.jpg":  {Model: "Good", Taken: "2026:08:01 10:00:00", Offset: "+02:00"},
		"fast2.jpg": {Model: "Fast", Taken: "2073:03:04 06:00:00", Offset: "+02:00"},
		"fast1.jpg": {Model: "Fast", Taken: "2073:03:04 04:00:00", Offset: "+02:00"},
	})
	_, times := f.status(t, "/times?store=phone")
	mustContain(t, times, `href="/times/photos?store=phone&amp;camera=Fast"`)

	code, page := f.status(t, "/times/photos?store=phone&camera=Fast")
	if code != http.StatusOK {
		t.Fatalf("GET photos = %d: %s", code, page)
	}
	mustContain(t, page, `data-photo="fast1.jpg"`, `data-photo="fast2.jpg"`, "2073-03-04 04:00:00",
		`src="/thumb?store=phone&amp;rel=fast1.jpg"`, `href="/photo?store=phone&amp;rel=fast1.jpg"`)
	if strings.Contains(page, "good.jpg") || strings.Index(page, `data-photo="fast1.jpg"`) > strings.Index(page, `data-photo="fast2.jpg"`) {
		t.Error("page lists another camera's file, or not in name order")
	}
	if strings.Contains(page, "becomes") {
		t.Error("corrected time shown with no decision")
	}

	f.post(t, "/times/decide", url.Values{"store": {"phone"}, "camera": {"Fast"}, "kind": {"spread"}, "first": {"2026-08-01T14:00"}, "step": {"90"}})
	_, page = f.status(t, "/times/photos?store=phone&camera=Fast")
	mustContain(t, page, "becomes 2026-08-01 14:00:00", "becomes 2026-08-01 14:01:30")

	if code, _ := f.status(t, "/times/photos?store=phone&camera=Nope"); code != http.StatusNotFound {
		t.Errorf("unknown camera = %d, want 404", code)
	}
}

func TestThumbAndPhotoAreServedOnlyFromTheStore(t *testing.T) {
	f := gated(t, nil)
	realJPEG(t, filepath.Join(f.store.Path, "pic.jpg"))
	if err := os.WriteFile(filepath.Join(f.store.Path, "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	get := func(path string) (int, string, []byte) {
		t.Helper()
		resp, err := http.Get(f.ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close() //nolint:errcheck
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header.Get("Content-Type"), b
	}
	code, ctype, body := get("/thumb?store=phone&rel=pic.jpg")
	if code != http.StatusOK || ctype != "image/jpeg" {
		t.Fatalf("thumb = %d %s", code, ctype)
	}
	if img, err := jpeg.Decode(bytes.NewReader(body)); err != nil || img.Bounds().Dx() > 320 {
		t.Errorf("thumbnail: %v", err)
	}
	want, _ := os.ReadFile(filepath.Join(f.store.Path, "pic.jpg"))
	if code, _, body := get("/photo?store=phone&rel=pic.jpg"); code != http.StatusOK || !bytes.Equal(body, want) {
		t.Errorf("photo = %d, %d bytes", code, len(body))
	}
	for _, path := range []string{
		"/photo?store=phone&rel=../outside.jpg", "/thumb?store=phone&rel=/etc/passwd.jpg",
		"/photo?store=phone&rel=notes.txt", "/photo?store=nope&rel=pic.jpg", "/thumb?store=phone&rel=missing.jpg",
	} {
		if code, _, _ := get(path); code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, code)
		}
	}
}
