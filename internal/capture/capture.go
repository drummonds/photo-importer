// Package capture reads when and by which camera a photo or video was taken,
// and tabulates a set of files by camera so that wrong clocks stand out.
package capture

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	// UnknownCamera names files whose metadata gives no make or model.
	UnknownCamera = "unknown camera"
	// UTC is the Offset of a video: its container time is UTC by definition.
	UTC = "UTC"
)

// Info is what a file's metadata says about its capture.
type Info struct {
	Camera string    // make and model, "video .ext", or UnknownCamera
	Taken  time.Time // capture time as a wall clock (location UTC); zero if unknown
	Offset string    // UTC offset of Taken as written, e.g. "+02:00"; "" if none; UTC for a video
	GPS    time.Time // GPS time, UTC; zero if none
}

// Read reads the capture metadata of the file at path. A file with no
// metadata it understands is an undated unknown camera, not an error.
func Read(path string) (Info, error) {
	f, err := os.Open(path)
	if err != nil {
		return Info{}, err
	}
	defer f.Close() //nolint:errcheck // read-only file
	switch ext := strings.ToLower(filepath.Ext(path)); ext {
	case ".jpg", ".jpeg":
		return readJPEG(f), nil
	case ".mp4", ".mov", ".3gp":
		return Info{Camera: "video " + ext, Taken: movieCreation(f), Offset: UTC}, nil
	}
	return Info{Camera: UnknownCamera}, nil
}

// readJPEG finds the EXIF segment and reads it. Anything malformed yields
// what was understood up to that point.
func readJPEG(f *os.File) Info {
	info := Info{Camera: UnknownCamera}
	r := bufio.NewReader(f)
	var soi [2]byte
	if _, err := io.ReadFull(r, soi[:]); err != nil || soi != [2]byte{0xFF, 0xD8} {
		return info
	}
	for {
		var head [4]byte
		if _, err := io.ReadFull(r, head[:]); err != nil || head[0] != 0xFF {
			return info
		}
		size := int(binary.BigEndian.Uint16(head[2:])) - 2
		if head[1] == 0xDA || size < 0 { // start of scan: no metadata beyond here
			return info
		}
		if head[1] != 0xE1 {
			if _, err := r.Discard(size); err != nil {
				return info
			}
			continue
		}
		seg := make([]byte, size)
		if _, err := io.ReadFull(r, seg); err != nil {
			return info
		}
		if tiff, ok := strings.CutPrefix(string(seg), "Exif\x00\x00"); ok {
			readTIFF([]byte(tiff), &info)
			return info
		}
	}
}

const exifTime = "2006:01:02 15:04:05"

// readTIFF reads the EXIF tags this package uses from a TIFF block.
func readTIFF(b []byte, info *Info) {
	if len(b) < 8 {
		return
	}
	var bo binary.ByteOrder
	switch string(b[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return
	}
	t := tiff{b, bo}
	ifd0 := t.dir(bo.Uint32(b[4:]))
	exif := t.dir(ifd0.long(0x8769))
	gps := t.dir(ifd0.long(0x8825))

	maker, model := ifd0.text(0x010F), ifd0.text(0x0110)
	switch {
	case model == "" && maker == "":
	case maker == "" || strings.HasPrefix(strings.ToLower(model), strings.ToLower(maker)):
		info.Camera = model
	case model == "":
		info.Camera = maker
	default:
		info.Camera = maker + " " + model
	}
	for _, s := range []string{exif.text(0x9003), exif.text(0x9004), ifd0.text(0x0132)} {
		if v, err := time.Parse(exifTime, s); err == nil {
			info.Taken, info.Offset = v, exif.text(0x9011)
			break
		}
	}
	if day, err := time.Parse("2006:01:02", gps.text(0x001D)); err == nil {
		if hms := gps.rationals(0x0007); len(hms) == 3 {
			info.GPS = day.Add(time.Duration((hms[0]*3600 + hms[1]*60 + hms[2]) * float64(time.Second)))
		}
	}
}

type tiff struct {
	b  []byte
	bo binary.ByteOrder
}

// entry is one directory entry: its type, count and the bytes of its value.
type entry struct {
	typ   uint16
	count uint32
	data  []byte
}

type directory struct {
	t       tiff
	entries map[uint16]entry
}

var typeSize = map[uint16]uint32{1: 1, 2: 1, 3: 2, 4: 4, 5: 8, 7: 1}

// dir reads the directory at offset at; at 0 or anything out of range gives
// an empty directory.
func (t tiff) dir(at uint32) directory {
	d := directory{t, map[uint16]entry{}}
	n := uint64(len(t.b))
	if at == 0 || uint64(at)+2 > n {
		return d
	}
	count := uint64(t.bo.Uint16(t.b[at:]))
	for i := range count {
		p := uint64(at) + 2 + 12*i
		if p+12 > n {
			break
		}
		e := entry{typ: t.bo.Uint16(t.b[p+2:]), count: t.bo.Uint32(t.b[p+4:])}
		size := uint64(typeSize[e.typ]) * uint64(e.count)
		if size == 0 {
			continue
		}
		start := p + 8
		if size > 4 {
			start = uint64(t.bo.Uint32(t.b[p+8:]))
		}
		if start+size > n {
			continue
		}
		e.data = t.b[start : start+size]
		d.entries[t.bo.Uint16(t.b[p:])] = e
	}
	return d
}

func (d directory) text(tag uint16) string {
	e, ok := d.entries[tag]
	if !ok || e.typ != 2 {
		return ""
	}
	s, _, _ := strings.Cut(string(e.data), "\x00")
	return strings.TrimSpace(s)
}

func (d directory) long(tag uint16) uint32 {
	if e, ok := d.entries[tag]; ok && e.typ == 4 && e.count == 1 {
		return d.t.bo.Uint32(e.data)
	}
	return 0
}

func (d directory) rationals(tag uint16) []float64 {
	e, ok := d.entries[tag]
	if !ok || e.typ != 5 {
		return nil
	}
	var out []float64
	for i := uint32(0); i < e.count; i++ {
		num, den := d.t.bo.Uint32(e.data[8*i:]), d.t.bo.Uint32(e.data[8*i+4:])
		if den == 0 {
			return nil
		}
		out = append(out, float64(num)/float64(den))
	}
	return out
}

// movieEpoch is the zero of ISO media times.
var movieEpoch = time.Date(1904, 1, 1, 0, 0, 0, 0, time.UTC)

// movieCreation is the creation time in an ISO media file's movie header
// (moov/mvhd), or zero if there is none.
func movieCreation(f io.ReadSeeker) time.Time {
	moov, err := findBox(f, "moov", -1)
	if err != nil {
		return time.Time{}
	}
	mvhd, err := findBox(f, "mvhd", moov)
	if err != nil || mvhd < 12 {
		return time.Time{}
	}
	var b [12]byte
	if _, err := io.ReadFull(f, b[:]); err != nil {
		return time.Time{}
	}
	secs := uint64(binary.BigEndian.Uint32(b[4:]))
	if b[0] == 1 { // version 1: 64-bit times
		secs = binary.BigEndian.Uint64(b[4:])
	}
	if secs == 0 {
		return time.Time{}
	}
	return movieEpoch.Add(time.Duration(secs) * time.Second)
}

// findBox scans sibling boxes from the current position, within limit bytes
// (-1: to the end of the file), and leaves f at the start of the body of the
// first box of the kind, returning the body's length.
func findBox(f io.ReadSeeker, kind string, limit int64) (int64, error) {
	for limit < 0 || limit >= 8 {
		var head [16]byte
		if _, err := io.ReadFull(f, head[:8]); err != nil {
			return 0, err
		}
		size, used := int64(binary.BigEndian.Uint32(head[:4])), int64(8)
		switch size {
		case 1:
			if _, err := io.ReadFull(f, head[8:]); err != nil {
				return 0, err
			}
			size, used = int64(binary.BigEndian.Uint64(head[8:])), 16
		case 0:
			return 0, errors.New("box runs to the end of the file")
		}
		if size < used {
			return 0, fmt.Errorf("malformed %q box", head[4:8])
		}
		if string(head[4:8]) == kind {
			return size - used, nil
		}
		if _, err := f.Seek(size-used, io.SeekCurrent); err != nil {
			return 0, err
		}
		if limit >= 0 {
			limit -= size
		}
	}
	return 0, fmt.Errorf("no %s box", kind)
}

// Row is one camera's files in a table of capture times.
type Row struct {
	Camera      string
	Files       int
	Undated     int
	First, Last time.Time // range of the dated files' capture times
	Offsets     string    // the UTC offsets seen: "+02:00", "none", or each with its count
	Flags       []string  // what looks wrong, per the stories' rules
	Outside     int       // dated files outside the event window; set by InWindow

	// Set by Review.
	Decision          Decision  // the camera's decision; zero Kind if none
	Suggestion        Decision  // proposed for an undecided camera; zero Kind if none
	Undecided         bool      // flagged, with no decision
	NewFirst, NewLast time.Time // the range once corrected; zero if unchanged
}

const (
	none       = "none"
	flagFuture = "dated in the future"
)

// Table groups the files by camera, most files first, and flags cameras
// whose times look wrong as seen at now.
func Table(infos []Info, now time.Time) []Row {
	byCamera := map[string][]Info{}
	storeOffsets := map[string]int{}
	for _, i := range infos {
		byCamera[i.Camera] = append(byCamera[i.Camera], i)
		if i.Offset != "" && i.Offset != UTC {
			storeOffsets[i.Offset]++
		}
	}
	usual := commonest(storeOffsets)

	rows := make([]Row, 0, len(byCamera))
	for camera, files := range byCamera {
		r := Row{Camera: camera, Files: len(files)}
		offsets := map[string]int{}
		var gpsDay string
		future := false
		for _, i := range files {
			o := i.Offset
			if o == "" {
				o = none
			}
			offsets[o]++
			if i.Taken.IsZero() {
				r.Undated++
				continue
			}
			if r.First.IsZero() || i.Taken.Before(r.First) {
				r.First = i.Taken
			}
			if i.Taken.After(r.Last) {
				r.Last = i.Taken
			}
			future = future || i.Taken.After(now.Add(24*time.Hour))
			if gpsDay == "" && !i.GPS.IsZero() {
				if d := i.Taken.Add(-offsetDuration(i.Offset)).Sub(i.GPS); d > 24*time.Hour || d < -24*time.Hour {
					gpsDay = i.GPS.Format("2006-01-02")
				}
			}
		}
		r.Offsets = describe(offsets)

		dated := r.Files - r.Undated
		if r.Undated > 0 {
			r.Flags = append(r.Flags, fmt.Sprintf("%d undated", r.Undated))
		}
		if future {
			r.Flags = append(r.Flags, flagFuture)
		}
		if dated >= 2 && r.First.Equal(r.Last) {
			r.Flags = append(r.Flags, "all at the same second")
		}
		if offsets[none] > 0 && dated > 0 {
			r.Flags = append(r.Flags, "no UTC offset")
		}
		for o := range offsets {
			if usual != "" && o != none && o != UTC && o != usual {
				r.Flags = append(r.Flags, "offset differs from the store's "+usual)
				break
			}
		}
		if gpsDay != "" {
			r.Flags = append(r.Flags, "GPS time disagrees: "+gpsDay)
		}
		rows = append(rows, r)
	}
	sort.Slice(rows, func(a, b int) bool {
		if rows[a].Files != rows[b].Files {
			return rows[a].Files > rows[b].Files
		}
		return rows[a].Camera < rows[b].Camera
	})
	return rows
}

// byCount orders the keys of a tally, largest count first, then by key.
func byCount(tally map[string]int) []string {
	keys := make([]string, 0, len(tally))
	for k := range tally {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(a, b int) bool {
		if tally[keys[a]] != tally[keys[b]] {
			return tally[keys[a]] > tally[keys[b]]
		}
		return keys[a] < keys[b]
	})
	return keys
}

func commonest(tally map[string]int) string {
	if keys := byCount(tally); len(keys) > 0 {
		return keys[0]
	}
	return ""
}

func describe(offsets map[string]int) string {
	keys := byCount(offsets)
	if len(keys) == 1 {
		return keys[0]
	}
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = fmt.Sprintf("%s ×%d", k, offsets[k])
	}
	return strings.Join(parts, ", ")
}

// offsetDuration parses "+02:00"; anything else is zero.
func offsetDuration(s string) time.Duration {
	if len(s) != 6 || (s[0] != '+' && s[0] != '-') || s[3] != ':' {
		return 0
	}
	var h, m int
	if _, err := fmt.Sscanf(s[1:], "%d:%d", &h, &m); err != nil {
		return 0
	}
	d := time.Duration(h)*time.Hour + time.Duration(m)*time.Minute
	if s[0] == '-' {
		return -d
	}
	return d
}
