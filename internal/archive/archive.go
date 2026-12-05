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
		if rec.Has(store, rel) {
			st.Archived++
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		st.Pending = append(st.Pending, File{Rel: rel, Size: info.Size()})
		st.PendingBytes += info.Size()
		return nil
	})
	if err != nil {
		return Status{}, fmt.Errorf("scan store %s: %w", store.Name, err)
	}
	sort.Slice(st.Pending, func(i, j int) bool { return st.Pending[i].Rel < st.Pending[j].Rel })
	return st, nil
}

// Record is the archive record: the store files an import is known to have
// taken. It is an append-only text file, one "store/path" per line.
type Record struct {
	path string
	mu   sync.Mutex
	keys map[string]struct{}
}

// LoadRecord reads the record at path. A missing file is an empty record.
func LoadRecord(path string) (*Record, error) {
	r := &Record{path: path, keys: map[string]struct{}{}}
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
		if line := sc.Text(); line != "" {
			r.keys[line] = struct{}{}
		}
	}
	return r, sc.Err()
}

func key(store Store, rel string) string { return store.Name + "/" + rel }

// Path is the record's file.
func (r *Record) Path() string { return r.path }

// Len is the number of files recorded.
func (r *Record) Len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.keys)
}

// Has reports whether the store's file rel is recorded as archived.
func (r *Record) Has(store Store, rel string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.keys[key(store, rel)]
	return ok
}

// Add records the store's files rels as archived, on disk first.
func (r *Record) Add(store Store, rels []string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	var b strings.Builder
	var fresh []string
	for _, rel := range rels {
		k := key(store, rel)
		if _, ok := r.keys[k]; !ok && !strings.ContainsAny(k, "\r\n") {
			fresh = append(fresh, k)
			b.WriteString(k + "\n")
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
	for _, k := range fresh {
		r.keys[k] = struct{}{}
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
}

// Progress is the state of a run, reported before the first batch and after
// each one.
type Progress struct {
	Total    int // files the run set out to archive
	Archived int // taken by the import so far
	Left     int // staged but still in staging after their import
	Already  int // not sent: already in the library
}

// Done is how many of Total the run has dealt with.
func (p Progress) Done() int { return p.Archived + p.Left + p.Already }

// Result is what a run achieved.
type Result struct {
	Archived int      // files the import took
	Left     []string // files still in staging after their import
	Already  int      // files not sent because the library already held them
}

// Run archives everything pending in the store. It stops at the first
// failure or when ctx is cancelled; batches completed by then stay recorded.
func (a *Archiver) Run(ctx context.Context, store Store, progress func(Progress)) (Result, error) {
	var res Result
	st, err := Scan(store, a.Record)
	if err != nil {
		return res, err
	}
	report := func() {
		if progress != nil {
			progress(Progress{Total: len(st.Pending), Archived: res.Archived, Left: len(res.Left), Already: res.Already})
		}
	}
	var index photoinbox.Index
	if a.IndexCommand != "" {
		if index, err = a.Inbox.Index(ctx, a.IndexCommand); err != nil {
			return res, err
		}
	}
	report()
	for _, batch := range a.batches(st.Pending) {
		if err := ctx.Err(); err != nil {
			return res, fmt.Errorf("archive %s: %w", store.Name, err)
		}
		if index != nil {
			var already []string
			if batch, already, err = splitByIndex(store, batch, index); err != nil {
				return res, err
			}
			if err := a.Record.Add(store, already); err != nil {
				return res, fmt.Errorf("archive record: %w", err)
			}
			res.Already += len(already)
			if len(batch) == 0 {
				report()
				continue
			}
		}
		if err := a.Inbox.Stage(ctx, store.Path, store.Name, batch); err != nil {
			return res, err
		}
		if _, err := a.Inbox.Import(ctx, a.ImportCommand); err != nil {
			return res, err
		}
		staged, err := a.Inbox.Staged(ctx, store.Name)
		if err != nil {
			return res, err
		}
		var taken []string
		for _, rel := range batch {
			if _, still := slices.BinarySearch(staged, rel); still {
				res.Left = append(res.Left, rel)
			} else {
				taken = append(taken, rel)
			}
		}
		if err := a.Record.Add(store, taken); err != nil {
			return res, fmt.Errorf("archive record: %w", err)
		}
		res.Archived += len(taken)
		report()
	}
	return res, nil
}

// splitByIndex hashes each of the store's files rels and separates those the
// library index already holds.
func splitByIndex(store Store, rels []string, index photoinbox.Index) (send, already []string, err error) {
	for _, rel := range rels {
		sum, err := sha1File(filepath.Join(store.Path, filepath.FromSlash(rel)))
		if err != nil {
			return nil, nil, fmt.Errorf("hash %s: %w", rel, err)
		}
		if index.Has(sum) {
			already = append(already, rel)
		} else {
			send = append(send, rel)
		}
	}
	return send, already, nil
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

func (a *Archiver) batches(files []File) [][]string {
	maxFiles, maxBytes := a.BatchFiles, a.BatchBytes
	if maxFiles == 0 {
		maxFiles = 200
	}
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
