// Package archive moves photos from a store on this machine into the
// PhotoLibrary on the NAS: it stages a store's unarchived media in the
// PhotoInbox in batches, runs the import command after each batch, and
// records the files the import took.
package archive

import (
	"bufio"
	"context"
	"crypto/sha1" //nolint:gosec // matching PhotoPrism's file hash, not security
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"git.bytestone.uk/hum3/photo-importer/internal/photoinbox"
)

// Store is a named folder of photos on this machine.
type Store struct {
	Name string
	Path string

	// Exclude patterns keep files out of the archive. A pattern without a
	// slash is matched against file names; one ending in a slash against the
	// names of the folders a file is beneath.
	Exclude []string
}

// Validate reports a malformed exclude pattern.
func (s Store) Validate() error {
	for _, p := range s.Exclude {
		if _, err := path.Match(strings.TrimSuffix(p, "/"), ""); err != nil || p == "" || p == "/" {
			return fmt.Errorf("store %s: malformed exclude pattern %q", s.Name, p)
		}
	}
	return nil
}

// filtered reports whether the store's exclude patterns match the file rel
// (slash-separated, below the store).
func (s Store) filtered(rel string) bool {
	parts := strings.Split(rel, "/")
	name, folders := parts[len(parts)-1], parts[:len(parts)-1]
	for _, p := range s.Exclude {
		if folder, ok := strings.CutSuffix(p, "/"); ok {
			for _, f := range folders {
				if m, _ := path.Match(folder, f); m {
					return true
				}
			}
		} else if m, _ := path.Match(p, name); m {
			return true
		}
	}
	return false
}

// File is a media file in a store.
type File struct {
	Rel  string // path below the store, slash-separated
	Size int64
	Mod  time.Time // last modified
}

var mediaExt = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".heic": true, ".heif": true,
	".webp": true, ".tif": true, ".tiff": true, ".dng": true, ".cr2": true, ".nef": true,
	".arw": true, ".mp4": true, ".mov": true, ".avi": true, ".3gp": true,
}

// Status accounts for every file in a store:
//
//	Files = NotMedia + Filtered + Media
//	Media = Archived + len(Pending)
type Status struct {
	Files        int    // regular files beneath the store
	NotMedia     int    // not a photo or video, or a dotfile, or beneath a dot folder
	Filtered     int    // media files the store's exclude patterns match
	Media        int    // the other media files: those that belong in the library
	Archived     int    // of Media, how many the archive record holds
	Verified     int    // of Archived, how many have a known library path
	Pending      []File // the rest of Media, sorted by path
	PendingBytes int64
}

// Scan walks the store and accounts for each file.
func Scan(store Store, rec *Record) (Status, error) {
	var st Status
	err := filepath.WalkDir(store.Path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(store.Path, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		st.Files++
		hidden := strings.HasPrefix(rel, ".") || strings.Contains(rel, "/.")
		switch {
		case hidden || !mediaExt[strings.ToLower(filepath.Ext(d.Name()))]:
			st.NotMedia++
			return nil
		case store.filtered(rel):
			st.Filtered++
			return nil
		}
		st.Media++
		if e, ok := rec.Get(store, rel); ok {
			st.Archived++
			if e.Verified() {
				st.Verified++
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		st.Pending = append(st.Pending, File{Rel: rel, Size: info.Size(), Mod: info.ModTime()})
		st.PendingBytes += info.Size()
		return nil
	})
	if err != nil {
		return Status{}, fmt.Errorf("scan store %s: %w", store.Name, err)
	}
	sort.Slice(st.Pending, func(i, j int) bool { return st.Pending[i].Rel < st.Pending[j].Rel })
	return st, nil
}

// Media lists the store's media files that belong in the library (those not
// filtered), sorted by path.
func Media(store Store) ([]File, error) {
	var out []File
	err := filepath.WalkDir(store.Path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(store.Path, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		hidden := strings.HasPrefix(rel, ".") || strings.Contains(rel, "/.")
		if hidden || !mediaExt[strings.ToLower(filepath.Ext(d.Name()))] || store.filtered(rel) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		out = append(out, File{Rel: rel, Size: info.Size(), Mod: info.ModTime()})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("scan store %s: %w", store.Name, err)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Rel < out[j].Rel })
	return out, nil
}

// Entry is one line of the archive record: a store file an archive run has
// dealt with.
type Entry struct {
	Store, Rel  string    // the source: store name and path below the store
	SHA1        string    // identity of what was sent; "" on lines older than the field
	LibraryPath string    // where PhotoPrism filed it, below the PhotoLibrary
	SourceSHA1  string    // the store file's SHA-1 when a corrected copy was sent; else ""
	At          time.Time // when the line was written; zero on older lines
}

// Verified reports whether the file was found in the library index.
func (e Entry) Verified() bool { return e.LibraryPath != "" }

func (e Entry) key() string { return e.Store + "/" + e.Rel }

// line is the entry as the record stores it: tab-separated source, SHA-1,
// library path, time and source SHA-1.
func (e Entry) line() string {
	at := ""
	if !e.At.IsZero() {
		at = e.At.UTC().Format(time.RFC3339)
	}
	return strings.Join([]string{e.key(), e.SHA1, e.LibraryPath, at, e.SourceSHA1}, "\t") + "\n"
}

// Record is the archive record, an append-only text file of entries. A line
// holding only "store/path" is an entry with nothing else known; a later
// line for the same source replaces an earlier one.
type Record struct {
	path    string
	mu      sync.Mutex
	entries map[string]Entry
}

// LoadRecord reads the record at path. A missing file is an empty record.
func LoadRecord(path string) (*Record, error) {
	r := &Record{path: path, entries: map[string]Entry{}}
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close() //nolint:errcheck // read-only file
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		fields := strings.Split(sc.Text(), "\t")
		if fields[0] == "" {
			continue
		}
		e := Entry{}
		e.Store, e.Rel, _ = strings.Cut(fields[0], "/")
		if len(fields) > 1 {
			e.SHA1 = fields[1]
		}
		if len(fields) > 2 {
			e.LibraryPath = fields[2]
		}
		if len(fields) > 3 && fields[3] != "" {
			if e.At, err = time.Parse(time.RFC3339, fields[3]); err != nil {
				return nil, fmt.Errorf("archive record %s: %w", path, err)
			}
		}
		if len(fields) > 4 {
			e.SourceSHA1 = fields[4]
		}
		r.entries[fields[0]] = e
	}
	return r, sc.Err()
}

// Path is the record's file.
func (r *Record) Path() string { return r.path }

// Len is the number of files recorded.
func (r *Record) Len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.entries)
}

// Get is the record's entry for the store's file rel.
func (r *Record) Get(store Store, rel string) (Entry, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.entries[store.Name+"/"+rel]
	return e, ok
}

// Unverified lists the store's entries with no library path, by path.
func (r *Record) Unverified(store Store) []Entry {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []Entry
	for _, e := range r.entries {
		if e.Store == store.Name && !e.Verified() {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Rel < out[j].Rel })
	return out
}

// Add records the store's files rels as archived with nothing else known.
// Files already recorded are left as they are.
func (r *Record) Add(store Store, rels []string) error {
	var fresh []Entry
	for _, rel := range rels {
		if _, ok := r.Get(store, rel); !ok {
			fresh = append(fresh, Entry{Store: store.Name, Rel: rel})
		}
	}
	return r.Put(fresh)
}

// Put records the entries, on disk first, replacing any earlier entry for
// the same source.
func (r *Record) Put(entries []Entry) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	var b strings.Builder
	var fresh []Entry
	for _, e := range entries {
		if line := e.line(); strings.Count(line, "\t") == 4 && !strings.ContainsAny(strings.TrimSuffix(line, "\n"), "\r\n") {
			fresh = append(fresh, e)
			b.WriteString(line)
		}
	}
	if len(fresh) == 0 {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(r.path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(r.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(b.String()); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	for _, e := range fresh {
		r.entries[e.key()] = e
	}
	return nil
}

// Archiver archives stores through one PhotoInbox.
type Archiver struct {
	Inbox         photoinbox.Inbox
	ImportCommand string // run in the PhotoInbox after each batch is staged
	Record        *Record

	// IndexCommand, when set, is run in the PhotoInbox once per run to list
	// the library index; files already in it are recorded without being sent.
	IndexCommand string

	// A batch closes at whichever limit it reaches first. Zero means the
	// default: 200 files, 2 GiB.
	BatchFiles int
	BatchBytes int64

	Now func() time.Time // the clock for record lines; nil means time.Now

	// Corrector, when set, is given each batch before it is hashed and may
	// write a corrected copy of any of its files under dir (same path below
	// it), reporting which. Those copies are archived in place of the store
	// files, which are never changed.
	Corrector func(store Store, rels []string, dir string) (corrected map[string]bool, err error)
}

// Progress is the state of a run, reported before the first batch and after
// each one.
type Progress struct {
	Total    int // files the run set out to archive
	Archived int // taken by the import so far
	Left     int // staged but still in staging after their import
	Already  int // not sent: already in the library
	Verified int // archived by an earlier run, now found in the library
}

// Done is how many of Total the run has dealt with.
func (p Progress) Done() int { return p.Archived + p.Left + p.Already }

// Result is what a run achieved.
type Result struct {
	Archived int      // files the import took
	Left     []string // files still in staging after their import
	Already  int      // files not sent because the library already held them
	Verified int      // files an earlier run archived, now found in the library
}

// Run archives everything pending in the store, after checking the store's
// earlier unverified record lines against the library index. It stops at the
// first failure or when ctx is cancelled; batches completed by then stay
// recorded.
func (a *Archiver) Run(ctx context.Context, store Store, progress func(Progress)) (Result, error) {
	var res Result
	st, err := Scan(store, a.Record)
	if err != nil {
		return res, err
	}
	report := func() {
		if progress != nil {
			progress(Progress{Total: len(st.Pending), Archived: res.Archived, Left: len(res.Left), Already: res.Already, Verified: res.Verified})
		}
	}
	var index photoinbox.Index
	if a.IndexCommand != "" {
		if index, err = a.Inbox.Index(ctx, a.IndexCommand); err != nil {
			return res, err
		}
		if err := a.verify(ctx, store, index, &res, report); err != nil {
			return res, err
		}
	}
	report()
	for _, batch := range a.batches(st.Pending) {
		if err := ctx.Err(); err != nil {
			return res, fmt.Errorf("archive %s: %w", store.Name, err)
		}
		copies, corrected, err := a.correct(store, batch)
		if err != nil {
			return res, err
		}
		err = a.archiveBatch(ctx, store, batch, copies, corrected, &index, &res)
		if copies != "" {
			_ = os.RemoveAll(copies)
		}
		if err != nil {
			return res, err
		}
		report()
	}
	return res, nil
}

// correct asks the Corrector for corrected copies of the batch, in a new
// temporary folder it returns ("" when there is no Corrector).
func (a *Archiver) correct(store Store, batch []string) (dir string, corrected map[string]bool, err error) {
	if a.Corrector == nil {
		return "", nil, nil
	}
	if dir, err = os.MkdirTemp("", "photo-importer-corrected-"); err != nil {
		return "", nil, err
	}
	if corrected, err = a.Corrector(store, batch, dir); err != nil {
		_ = os.RemoveAll(dir)
		return "", nil, fmt.Errorf("correct capture times: %w", err)
	}
	return dir, corrected, nil
}

// archiveBatch checks one batch against the index, sends what the library
// lacks and records the outcome. It replaces *index with the fresh listing
// it takes after an import.
func (a *Archiver) archiveBatch(ctx context.Context, store Store, batch []string, copies string, corrected map[string]bool, indexp *photoinbox.Index, res *Result) error {
	index := *indexp
	entries, err := a.identify(store, batch, copies, corrected)
	if err != nil {
		return err
	}
	var send []Entry
	var already []Entry
	for _, e := range entries {
		if index.Has(e.SHA1) {
			e.LibraryPath = index.Path(e.SHA1)
			already = append(already, e)
		} else {
			send = append(send, e)
		}
	}
	if err := a.Record.Put(already); err != nil {
		return fmt.Errorf("archive record: %w", err)
	}
	res.Already += len(already)
	if len(send) == 0 {
		return nil
	}
	var plain, fixed []string
	for _, e := range send {
		if corrected[e.Rel] {
			fixed = append(fixed, e.Rel)
		} else {
			plain = append(plain, e.Rel)
		}
	}
	if len(plain) > 0 {
		if err := a.Inbox.Stage(ctx, store.Path, store.Name, plain); err != nil {
			return err
		}
	}
	if len(fixed) > 0 {
		if err := a.Inbox.Stage(ctx, copies, store.Name, fixed); err != nil {
			return err
		}
	}
	if _, err := a.Inbox.Import(ctx, a.ImportCommand); err != nil {
		return err
	}
	staged, err := a.Inbox.Staged(ctx, store.Name)
	if err != nil {
		return err
	}
	if a.IndexCommand != "" {
		// What the import filed is in a fresh listing. Failing to get
		// one leaves the batch archived but unverified.
		if fresh, err := a.Inbox.Index(ctx, a.IndexCommand); err == nil {
			index, *indexp = fresh, fresh
		}
	}
	var taken []Entry
	for _, e := range send {
		if _, still := slices.BinarySearch(staged, e.Rel); still {
			res.Left = append(res.Left, e.Rel)
			continue
		}
		e.LibraryPath = index.Path(e.SHA1)
		taken = append(taken, e)
	}
	if err := a.Record.Put(taken); err != nil {
		return fmt.Errorf("archive record: %w", err)
	}
	res.Archived += len(taken)
	return nil
}

func (a *Archiver) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

// identify hashes each of the batch's files into a record entry: the
// corrected copy under copies where there is one, and then the store file
// too, so that the original stays identifiable.
func (a *Archiver) identify(store Store, batch []string, copies string, corrected map[string]bool) ([]Entry, error) {
	entries := make([]Entry, 0, len(batch))
	for _, rel := range batch {
		e := Entry{Store: store.Name, Rel: rel, At: a.now()}
		src := filepath.Join(store.Path, filepath.FromSlash(rel))
		var err error
		if corrected[rel] {
			if e.SourceSHA1, err = sha1File(src); err != nil {
				return nil, fmt.Errorf("hash %s: %w", rel, err)
			}
			src = filepath.Join(copies, filepath.FromSlash(rel))
		}
		if e.SHA1, err = sha1File(src); err != nil {
			return nil, fmt.Errorf("hash %s: %w", rel, err)
		}
		entries = append(entries, e)
	}
	return entries, nil
}

// verify checks the store's unverified record entries against the index,
// hashing those with no SHA-1 whose source file is still there, and records
// the ones the library holds.
func (a *Archiver) verify(ctx context.Context, store Store, index photoinbox.Index, res *Result, report func()) error {
	var found []Entry
	flush := func() error {
		if err := a.Record.Put(found); err != nil {
			return fmt.Errorf("archive record: %w", err)
		}
		res.Verified += len(found)
		found = found[:0]
		report()
		return nil
	}
	for _, e := range a.Record.Unverified(store) {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("verify %s: %w", store.Name, err)
		}
		if e.SHA1 == "" {
			sum, err := sha1File(filepath.Join(store.Path, filepath.FromSlash(e.Rel)))
			if err != nil {
				continue // the source file has gone: nothing to check
			}
			e.SHA1 = sum
		}
		if p := index.Path(e.SHA1); p != "" {
			e.LibraryPath, e.At = p, a.now()
			found = append(found, e)
		}
		if len(found) >= a.batchFiles() {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	return flush()
}

func sha1File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close() //nolint:errcheck // read-only file
	h := sha1.New() //nolint:gosec // matching PhotoPrism's file hash, not security
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (a *Archiver) batchFiles() int {
	if a.BatchFiles == 0 {
		return 200
	}
	return a.BatchFiles
}

func (a *Archiver) batches(files []File) [][]string {
	maxFiles, maxBytes := a.batchFiles(), a.BatchBytes
	if maxBytes == 0 {
		maxBytes = 2 << 30
	}
	var out [][]string
	var cur []string
	var size int64
	for _, f := range files {
		if len(cur) > 0 && (len(cur) >= maxFiles || size+f.Size > maxBytes) {
			out, cur, size = append(out, cur), nil, 0
		}
		cur = append(cur, f.Rel)
		size += f.Size
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}
