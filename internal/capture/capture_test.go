package capture

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"git.bytestone.uk/hum3/photo-importer/internal/capture/capturetest"
)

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
	p := write(t, "a.jpg", capturetest.Photo{Make: "samsung", Model: "SM-G998B", Taken: "2026:07:25 09:23:49", Offset: "+02:00",
		GPSDate: "2026:07:25", GPSTime: [3]uint32{7, 23, 40}}.JPEG())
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
		photo capturetest.Photo
		want  Info
	}{
		"model repeats the make": {capturetest.Photo{Make: "Canon", Model: "Canon IXUS 185", Taken: "2026:07:31 17:35:35"},
			Info{Camera: "Canon IXUS 185", Taken: at("2026-07-31 17:35:35")}},
		"only a modified time": {capturetest.Photo{Make: "Apple", Model: "iPad", Modified: "2026:07:16 09:05:09"},
			Info{Camera: "Apple iPad", Taken: at("2026-07-16 09:05:09")}},
		"no metadata at all": {capturetest.Photo{}, Info{Camera: UnknownCamera}},
		"unparsable time":    {capturetest.Photo{Model: "X", Taken: "0000:00:00 00:00:00"}, Info{Camera: "X"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := Read(write(t, "a.JPEG", c.photo.JPEG()))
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

func TestReadVideoCreationTime(t *testing.T) {
	// Seconds from 1904-01-01 to 2026-08-02 01:55:37 UTC.
	secs := uint32(at("2026-08-02 01:55:37").Unix() + 2082844800)
	for name, want := range map[string]string{"clip.mp4": "video .mp4", "clip.MOV": "video .mov"} {
		got, err := Read(write(t, name, capturetest.Video(secs)))
		if err != nil {
			t.Fatal(err)
		}
		if w := (Info{Camera: want, Taken: at("2026-08-02 01:55:37"), Offset: UTC}); got != w {
			t.Errorf("Read = %+v\nwant   %+v", got, w)
		}
	}
	// A creation time of zero means the recorder did not set one.
	if got, _ := Read(write(t, "clip.mp4", capturetest.Video(0))); !got.Taken.IsZero() {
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
