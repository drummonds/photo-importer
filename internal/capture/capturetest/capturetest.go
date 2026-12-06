// Package capturetest builds small media files with chosen capture metadata,
// for tests.
package capturetest

import (
	"bytes"
	"encoding/binary"
	"slices"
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

// Photo describes the metadata of a test JPEG; empty fields are left out.
type Photo struct {
	Make, Model, Taken, Offset, Modified string
	GPSDate                              string
	GPSTime                              [3]uint32
}

// JPEG is a minimal JPEG file carrying the metadata in an EXIF segment.
func (p Photo) JPEG() []byte {
	var exifTags, gpsTags, ifd0 []tag
	if p.Taken != "" {
		exifTags = append(exifTags, ascii(0x9003, p.Taken))
	}
	if p.Offset != "" {
		exifTags = append(exifTags, ascii(0x9011, p.Offset))
	}
	if p.GPSDate != "" {
		gpsTags = append(gpsTags, rationals(0x0007, p.GPSTime[0], p.GPSTime[1], p.GPSTime[2]), ascii(0x001D, p.GPSDate))
	}
	if p.Make != "" {
		ifd0 = append(ifd0, ascii(0x010F, p.Make))
	}
	if p.Model != "" {
		ifd0 = append(ifd0, ascii(0x0110, p.Model))
	}
	if p.Modified != "" {
		ifd0 = append(ifd0, ascii(0x0132, p.Modified))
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

// box is an ISO media box.
func box(kind string, body []byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, uint32(len(body)+8))
	return append(append(b, kind...), body...)
}

// Video is a minimal ISO media file whose movie header has the creation
// time, in seconds since 1904.
func Video(creation uint32) []byte {
	mvhd := append([]byte{0, 0, 0, 0}, binary.BigEndian.AppendUint32(nil, creation)...)
	mvhd = append(mvhd, make([]byte, 92)...)
	return slices.Concat(box("ftyp", []byte("isom")), box("mdat", make([]byte, 300)), box("moov", slices.Concat(box("udta", nil), box("mvhd", mvhd))))
}
