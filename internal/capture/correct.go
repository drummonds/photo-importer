package capture

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// exifTIFF finds the TIFF block of a JPEG's EXIF segment in memory.
func exifTIFF(data []byte) (start, end int, ok bool) {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return 0, 0, false
	}
	for p := 2; p+4 <= len(data) && data[p] == 0xFF; {
		size := int(binary.BigEndian.Uint16(data[p+2:]))
		if data[p+1] == 0xDA || size < 2 || p+2+size > len(data) {
			return 0, 0, false
		}
		body := data[p+4 : p+2+size]
		if data[p+1] == 0xE1 && strings.HasPrefix(string(body[:min(6, len(body))]), "Exif\x00\x00") {
			return p + 10, p + 2 + size, true
		}
		p += 2 + size
	}
	return 0, 0, false
}

// Retime returns a copy of a JPEG with its EXIF times set to taken and, where
// the EXIF already holds a UTC offset and offset is not "", that offset. The
// values are fixed-width text overwritten in place, so nothing else in the
// file moves. ok is false when the file has no EXIF time to rewrite.
func Retime(jpeg []byte, taken time.Time, offset string) (out []byte, ok bool) {
	start, end, found := exifTIFF(jpeg)
	if !found || end-start < 8 {
		return nil, false
	}
	out = slices.Clone(jpeg)
	b := out[start:end]
	var bo binary.ByteOrder
	switch string(b[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return nil, false
	}
	t := tiff{b, bo}
	ifd0 := t.dir(bo.Uint32(b[4:]))
	exif := t.dir(ifd0.long(0x8769))
	set := func(d directory, tag uint16, text string) bool {
		e, has := d.entries[tag]
		if !has || e.typ != 2 || len(e.data) < len(text)+1 {
			return false
		}
		copy(e.data, text)
		return true
	}
	stamp := taken.Format(exifTime)
	for _, at := range []struct {
		dir            directory
		time, offsetAt uint16
	}{{exif, 0x9003, 0x9011}, {exif, 0x9004, 0x9012}, {ifd0, 0x0132, 0x9010}} {
		if !set(at.dir, at.time, stamp) {
			continue
		}
		ok = true
		if offset != "" {
			set(exif, at.offsetAt, offset)
		}
	}
	if !ok {
		return nil, false
	}
	return out, true
}

// Kind is what a decision does about a camera's capture times.
type Kind string

const (
	Accept Kind = "accept" // right as written, or cannot be bettered
	Shift  Kind = "shift"  // every time moves by a fixed amount
	Spread Kind = "spread" // new times in file-name order from a start, at a step
)

// Decision is what to do about one camera of one store.
type Decision struct {
	Kind   Kind          `json:"kind"`
	Shift  time.Duration `json:"shift,omitempty"`  // Shift: added to each capture time
	Start  time.Time     `json:"start,omitzero"`   // Spread: the first file's time
	Step   time.Duration `json:"step,omitempty"`   // Spread: between consecutive files
	Offset string        `json:"offset,omitempty"` // Shift, Spread: UTC offset to write, e.g. "+02:00"
}

var offsetForm = regexp.MustCompile(`^[+-]\d\d:\d\d$`)

func (d Decision) validate() error {
	switch d.Kind {
	case Accept, Shift:
	case Spread:
		if d.Start.IsZero() {
			return errors.New("a spread needs a start time")
		}
		if d.Step < 0 {
			return errors.New("a spread's step cannot be negative")
		}
	default:
		return fmt.Errorf("unknown decision %q", d.Kind)
	}
	if d.Offset != "" && !offsetForm.MatchString(d.Offset) {
		return fmt.Errorf("UTC offset %q is not of the form +02:00", d.Offset)
	}
	return nil
}

// Apply is the capture time the decision gives a file taken at taken that is
// number place (from 0) among its camera's correctable files by name.
func (d Decision) Apply(taken time.Time, place int) time.Time {
	switch d.Kind {
	case Shift:
		return taken.Add(d.Shift)
	case Spread:
		return d.Start.Add(time.Duration(place) * d.Step)
	}
	return taken
}

// Correctable reports whether a correction can rewrite the file's capture
// time: it must be a JPEG whose metadata holds one.
func Correctable(rel string, i Info) bool { return isJPEG(rel) && !i.Taken.IsZero() }

// corrects reports whether the decision rewrites capture times.
func (d Decision) corrects() bool { return d.Kind == Shift || d.Kind == Spread }

// Decisions holds the decision for each camera of each store, in one JSON
// file.
type Decisions struct {
	path string
	mu   sync.Mutex
	by   map[string]storeDecisions // by store name
}

// storeDecisions is what the file holds for one store.
type storeDecisions struct {
	Event   *Window             `json:"event,omitempty"` // the set event window, if any
	Cameras map[string]Decision `json:"cameras,omitempty"`
}

// LoadDecisions reads the decisions at path. A missing file holds none.
func LoadDecisions(path string) (*Decisions, error) {
	d := &Decisions{path: path, by: map[string]storeDecisions{}}
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return d, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &d.by); err != nil {
		return nil, fmt.Errorf("capture decisions %s: %w", path, err)
	}
	return d, nil
}

// Get is the decision for the store's camera.
func (d *Decisions) Get(store, camera string) (Decision, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	dec, ok := d.by[store].Cameras[camera]
	return dec, ok
}

// Event is the event window set for the store.
func (d *Decisions) Event(store string) (Window, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if w := d.by[store].Event; w != nil {
		return *w, true
	}
	return Window{}, false
}

// SetEvent sets the store's event window, on disk first. The zero Window
// clears it.
func (d *Decisions) SetEvent(store string, w Window) error {
	if !w.IsZero() {
		if err := w.validate(); err != nil {
			return err
		}
	}
	return d.change(func(next map[string]storeDecisions) {
		sd := next[store]
		sd.Event = nil
		if !w.IsZero() {
			sd.Event = &w
		}
		next[store] = sd
	})
}

// Set records the decision for the store's camera, on disk first. The zero
// Decision clears it.
func (d *Decisions) Set(store, camera string, dec Decision) error {
	if dec != (Decision{}) {
		if err := dec.validate(); err != nil {
			return err
		}
	}
	return d.change(func(next map[string]storeDecisions) {
		sd := next[store]
		if dec == (Decision{}) {
			delete(sd.Cameras, camera)
		} else {
			if sd.Cameras == nil {
				sd.Cameras = map[string]Decision{}
			}
			sd.Cameras[camera] = dec
		}
		next[store] = sd
	})
}

// change applies edit to a copy of the decisions, writes the copy to disk
// and only then adopts it.
func (d *Decisions) change(edit func(map[string]storeDecisions)) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	next := map[string]storeDecisions{}
	for s, sd := range d.by {
		c := storeDecisions{Event: sd.Event, Cameras: map[string]Decision{}}
		maps.Copy(c.Cameras, sd.Cameras)
		next[s] = c
	}
	edit(next)
	b, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(d.path), 0o755); err != nil {
		return err
	}
	tmp := d.path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, d.path); err != nil {
		return err
	}
	d.by = next
	return nil
}

// Review marks each row of a store's table with its camera's decision and
// the range its times will have once corrected, or for a flagged camera
// without one the suggestion given the event window w, and counts those
// undecided cameras: the gate is open when that is zero.
func Review(rows []Row, d *Decisions, store string, w Window) (reviewed []Row, undecided int) {
	reviewed = slices.Clone(rows)
	for i := range reviewed {
		r := &reviewed[i]
		dec, ok := d.Get(store, r.Camera)
		if !ok {
			if r.Undecided = len(r.Flags) > 0; r.Undecided {
				undecided++
				r.Suggestion = Suggest(*r, w)
			}
			continue
		}
		r.Decision = dec
		dated := r.Files - r.Undated
		switch {
		case dated == 0:
		case dec.Kind == Shift:
			r.NewFirst, r.NewLast = r.First.Add(dec.Shift), r.Last.Add(dec.Shift)
		case dec.Kind == Spread:
			r.NewFirst, r.NewLast = dec.Start, dec.Start.Add(time.Duration(dated-1)*dec.Step)
		}
	}
	return reviewed, undecided
}

func isJPEG(rel string) bool {
	ext := strings.ToLower(filepath.Ext(rel))
	return ext == ".jpg" || ext == ".jpeg"
}

// Correct writes, under dir, a corrected copy of each of the store files
// rels whose camera has a shift or spread decision, and reports which it
// wrote. root is the store's folder and all its media files (a spread places
// a file among all of its camera's, not just this batch). Files that cannot
// be corrected (undated, not JPEG) are left out: they are sent as they are.
func (d *Decisions) Correct(store, root string, all, rels []string, dir string) (map[string]bool, error) {
	corrected := map[string]bool{}
	d.mu.Lock()
	decisions := map[string]Decision{}
	spreads := false
	for camera, dec := range d.by[store].Cameras {
		if dec.corrects() {
			decisions[camera] = dec
			spreads = spreads || dec.Kind == Spread
		}
	}
	d.mu.Unlock()
	if len(decisions) == 0 {
		return corrected, nil
	}

	// place is a file's position among its camera's correctable files, by name.
	place := map[string]int{}
	if spreads {
		sorted := slices.Sorted(slices.Values(all))
		next := map[string]int{}
		for _, rel := range sorted {
			if !isJPEG(rel) {
				continue
			}
			info, err := Read(filepath.Join(root, filepath.FromSlash(rel)))
			if err != nil {
				return nil, err
			}
			if decisions[info.Camera].Kind == Spread && Correctable(rel, info) {
				place[rel] = next[info.Camera]
				next[info.Camera]++
			}
		}
	}

	for _, rel := range rels {
		if !isJPEG(rel) {
			continue
		}
		src := filepath.Join(root, filepath.FromSlash(rel))
		info, err := Read(src)
		if err != nil {
			return nil, err
		}
		dec, ok := decisions[info.Camera]
		if !ok || !Correctable(rel, info) {
			continue
		}
		n, placed := place[rel]
		if dec.Kind == Spread && !placed {
			return nil, fmt.Errorf("correct %s: not among the store's files", rel)
		}
		taken := dec.Apply(info.Taken, n)
		data, err := os.ReadFile(src)
		if err != nil {
			return nil, err
		}
		out, ok := Retime(data, taken, dec.Offset)
		if !ok {
			continue
		}
		st, err := os.Stat(src)
		if err != nil {
			return nil, err
		}
		dst := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(dst, out, 0o644); err != nil {
			return nil, err
		}
		if err := os.Chtimes(dst, st.ModTime(), st.ModTime()); err != nil {
			return nil, err
		}
		corrected[rel] = true
	}
	return corrected, nil
}
