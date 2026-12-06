package capture

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// tag is one entry of a test TIFF directory.
type tag struct {
	id, typ uint16
	count   uint32
	data    []byte
}

func ascii(id uint16, s string) tag {
	return tag{id, 2, uint32(len(s) + 1), append([]byte(s), 0)}
}

func long(id uint16, v uint32) tag {
	return tag{id, 4, 1, binary.LittleEndian.AppendUint32(nil, v)}
}

func rationals(id uint16, vs ...uint32) tag {
	var b []byte
	for _, v := range vs {
		b = binary.LittleEndian.AppendUint32(b, v)
		b = binary.LittleEndian.AppendUint32(b, 1)
	}
	return tag{id, 5, uint32(len(vs)), b}
}

// dir lays out a little-endian TIFF directory that starts at offset at.
func dir(at uint32, tags []tag) []byte {
	le := binary.LittleEndian
	b := le.AppendUint16(nil, uint16(len(tags)))
	extra := at + 2 + 12*uint32(len(tags)) + 4
	var tail []byte
	for _, t := range tags {
		b = le.AppendUint16(b, t.id)
		b = le.AppendUint16(b, t.typ)
		b = le.AppendUint32(b, t.count)
		if len(t.data) <= 4 {
			b = append(b, append(slices.Clone(t.data), 0, 0, 0, 0)[:4]...)
			continue
		}
		b = le.AppendUint32(b, extra+uint32(len(tail)))
		tail = append(tail, t.data...)
	}
	return append(le.AppendUint32(b, 0), tail...)
}

// photo describes the metadata of a test JPEG; empty fields are left out.
type photo struct {
	make, model, taken, offset, modified string
	gpsDate                              string
	gpsTime                              [3]uint32
}

func (p photo) jpeg() []byte {
	var exifTags, gpsTags, ifd0 []tag
	if p.taken != "" {
		exifTags = append(exifTags, ascii(0x9003, p.taken))
	}
	if p.offset != "" {
		exifTags = append(exifTags, ascii(0x9011, p.offset))
	}
	if p.gpsDate != "" {
		gpsTags = append(gpsTags, rationals(0x0007, p.gpsTime[0], p.gpsTime[1], p.gpsTime[2]), ascii(0x001D, p.gpsDate))
	}
	if p.make != "" {
		ifd0 = append(ifd0, ascii(0x010F, p.make))
	}
	if p.model != "" {
		ifd0 = append(ifd0, ascii(0x0110, p.model))
	}
	if p.modified != "" {
		ifd0 = append(ifd0, ascii(0x0132, p.modified))
	}
	build := func(exifAt, gpsAt uint32) []byte {
		t := slices.Clone(ifd0)
		if exifTags != nil {
			t = append(t, long(0x8769, exifAt))
		}
		if gpsTags != nil {
			t = append(t, long(0x8825, gpsAt))
		}
		return dir(8, t)
	}
	exifAt := 8 + uint32(len(build(0, 0)))
	exifDir := dir(exifAt, exifTags)
	gpsAt := exifAt + uint32(len(exifDir))
	tiff := append([]byte("II*\x00\x08\x00\x00\x00"), build(exifAt, gpsAt)...)
	tiff = append(tiff, exifDir...)
	tiff = append(tiff, dir(gpsAt, gpsTags)...)

	app1 := append([]byte("Exif\x00\x00"), tiff...)
	var b bytes.Buffer
	b.Write([]byte{0xFF, 0xD8})                 // SOI
	b.Write([]byte{0xFF, 0xE0, 0, 4, 'J', 'F'}) // an APP0 to skip
	b.Write([]byte{0xFF, 0xE1})                 // APP1
	_ = binary.Write(&b, binary.BigEndian, uint16(len(app1)+2))
	b.Write(app1)
	b.Write([]byte{0xFF, 0xDA, 0, 2, 1, 2, 3, 0xFF, 0xD9}) // SOS, data, EOI
	return b.Bytes()
}

func write(t *testing.T, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func at(s string) time.Time {
	v, err := time.Parse("2006-01-02 15:04:05", s)
	if err != nil {
		panic(err)
	}
	return v
}

func TestReadJPEG(t *testing.T) {
	p := write(t, "a.jpg", photo{make: "samsung", model: "SM-G998B", taken: "2026:07:25 09:23:49", offset: "+02:00",
		gpsDate: "2026:07:25", gpsTime: [3]uint32{7, 23, 40}}.jpeg())
	got, err := Read(p)
	if err != nil {
		t.Fatal(err)
	}
	want := Info{Camera: "samsung SM-G998B", Taken: at("2026-07-25 09:23:49"), Offset: "+02:00", GPS: at("2026-07-25 07:23:40")}
	if got != want {
		t.Errorf("Read = %+v\nwant   %+v", got, want)
	}
}

func TestReadJPEGVariants(t *testing.T) {
	cases := map[string]struct {
		photo photo
		want  Info
	}{
		"model repeats the make": {photo{make: "Canon", model: "Canon IXUS 185", taken: "2026:07:31 17:35:35"},
			Info{Camera: "Canon IXUS 185", Taken: at("2026-07-31 17:35:35")}},
		"only a modified time": {photo{make: "Apple", model: "iPad", modified: "2026:07:16 09:05:09"},
			Info{Camera: "Apple iPad", Taken: at("2026-07-16 09:05:09")}},
		"no metadata at all": {photo{}, Info{Camera: UnknownCamera}},
		"unparsable time":    {photo{model: "X", taken: "0000:00:00 00:00:00"}, Info{Camera: "X"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := Read(write(t, "a.JPEG", c.photo.jpeg()))
			if err != nil || got != c.want {
				t.Errorf("Read = %+v, %v\nwant   %+v", got, err, c.want)
			}
		})
	}
}

func TestReadFileWithoutEXIF(t *testing.T) {
	for _, name := range []string{"plain.jpg", "shot.png", "raw.dng"} {
		got, err := Read(write(t, name, []byte{0xFF, 0xD8, 0xFF, 0xD9}))
		if err != nil || got != (Info{Camera: UnknownCamera}) {
			t.Errorf("%s: Read = %+v, %v; want an undated unknown camera", name, got, err)
		}
	}
}

// box is an ISO media box.
func box(kind string, body []byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, uint32(len(body)+8))
	return append(append(b, kind...), body...)
}

func video(creation uint32) []byte {
	mvhd := append([]byte{0, 0, 0, 0}, binary.BigEndian.AppendUint32(nil, creation)...)
	mvhd = append(mvhd, make([]byte, 92)...)
	return slices.Concat(box("ftyp", []byte("isom")), box("mdat", make([]byte, 300)), box("moov", slices.Concat(box("udta", nil), box("mvhd", mvhd))))
}

func TestReadVideoCreationTime(t *testing.T) {
	// Seconds from 1904-01-01 to 2026-08-02 01:55:37 UTC.
	secs := uint32(at("2026-08-02 01:55:37").Unix() + 2082844800)
	for name, want := range map[string]string{"clip.mp4": "video .mp4", "clip.MOV": "video .mov"} {
		got, err := Read(write(t, name, video(secs)))
		if err != nil {
			t.Fatal(err)
		}
		if w := (Info{Camera: want, Taken: at("2026-08-02 01:55:37"), Offset: UTC}); got != w {
			t.Errorf("Read = %+v\nwant   %+v", got, w)
		}
	}
	// A creation time of zero means the recorder did not set one.
	if got, _ := Read(write(t, "clip.mp4", video(0))); !got.Taken.IsZero() {
		t.Errorf("zero creation time read as %v", got.Taken)
	}
}

func info(camera, taken, offset string) Info {
	i := Info{Camera: camera, Offset: offset}
	if taken != "" {
		i.Taken = at(taken)
	}
	return i
}

func TestTableGroupsByCameraAndFlags(t *testing.T) {
	now := at("2026-12-06 12:00:00")
	infos := []Info{
		info("Apple iPhone 16", "2026-08-01 10:00:00", "+02:00"),
		info("Apple iPhone 16", "2026-07-31 20:22:45", "+02:00"),
		info("Apple iPhone 16", "2026-08-02 20:38:06", "+02:00"),
		info("Apple iPhone 15 Pro", "2073-03-04 04:06:53", "+00:00"),
		info("Apple iPhone 15 Pro", "2073-03-04 22:05:16", "+00:00"),
		info("HUAWEI MAR-LX1A", "2026-08-03 19:57:16", ""),
		info("HUAWEI MAR-LX1A", "2026-08-03 19:57:16", ""),
		info(UnknownCamera, "", ""),
		info("video .mov", "2026-08-01 18:00:00", UTC),
	}
	infos[3].GPS = at("2026-08-03 19:08:45")

	rows := Table(infos, now)
	type row struct {
		camera      string
		files       int
		first, last string
		offsets     string
		flags       []string
	}
	want := []row{
		{"Apple iPhone 16", 3, "2026-07-31 20:22:45", "2026-08-02 20:38:06", "+02:00", nil},
		{"Apple iPhone 15 Pro", 2, "2073-03-04 04:06:53", "2073-03-04 22:05:16", "+00:00",
			[]string{"dated in the future", "offset differs from the store's +02:00", "GPS time disagrees: 2026-08-03"}},
		{"HUAWEI MAR-LX1A", 2, "2026-08-03 19:57:16", "2026-08-03 19:57:16", "none",
			[]string{"all at the same second", "no UTC offset"}},
		{UnknownCamera, 1, "", "", "none", []string{"1 undated"}},
		{"video .mov", 1, "2026-08-01 18:00:00", "2026-08-01 18:00:00", "UTC", nil},
	}
	if len(rows) != len(want) {
		t.Fatalf("%d rows, want %d: %+v", len(rows), len(want), rows)
	}
	for i, w := range want {
		r := rows[i]
		f := func(v time.Time) string {
			if v.IsZero() {
				return ""
			}
			return v.Format("2006-01-02 15:04:05")
		}
		got := row{r.Camera, r.Files, f(r.First), f(r.Last), r.Offsets, r.Flags}
		if got.camera != w.camera || got.files != w.files || got.first != w.first || got.last != w.last ||
			got.offsets != w.offsets || !slices.Equal(got.flags, w.flags) {
			t.Errorf("row %d = %+v\nwant    %+v", i, got, w)
		}
	}
}

func TestTableShowsMixedOffsetsWithCounts(t *testing.T) {
	rows := Table([]Info{
		info("Canon IXUS 185", "2026-07-31 17:35:35", ""),
		info("Canon IXUS 185", "2026-07-31 18:00:00", ""),
		info("Canon IXUS 185", "2026-08-01 09:00:00", "+02:00"),
		info("Apple iPhone 16", "2026-08-01 10:00:00", "+02:00"),
		info("Apple iPhone 16", "2026-08-01 10:00:01", "+02:00"),
	}, at("2026-12-06 12:00:00"))
	if rows[0].Camera != "Canon IXUS 185" || rows[0].Offsets != "none ×2, +02:00 ×1" ||
		!slices.Equal(rows[0].Flags, []string{"no UTC offset"}) {
		t.Errorf("row = %+v", rows[0])
	}
}
