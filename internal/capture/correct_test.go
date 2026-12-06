package capture

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"git.bytestone.uk/hum3/photo-importer/internal/capture/capturetest"
)

func readBytes(t *testing.T, name string, data []byte) Info {
	t.Helper()
	got, err := Read(write(t, name, data))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestRetimeRewritesTheCaptureTimeInPlace(t *testing.T) {
	orig := capturetest.Photo{Make: "Apple", Model: "iPhone 15 Pro", Taken: "2073:03:04 04:06:53", Offset: "+00:00"}.JPEG()
	keep := slices.Clone(orig)

	got, ok := Retime(orig, at("2026-08-01 14:30:00"), "+02:00")
	if !ok {
		t.Fatal("Retime did nothing")
	}
	if !bytes.Equal(orig, keep) {
		t.Error("Retime changed its input")
	}
	if len(got) != len(orig) {
		t.Errorf("length %d, was %d", len(got), len(orig))
	}
	want := Info{Camera: "Apple iPhone 15 Pro", Taken: at("2026-08-01 14:30:00"), Offset: "+02:00"}
	if info := readBytes(t, "a.jpg", got); info != want {
		t.Errorf("after Retime: %+v\nwant          %+v", info, want)
	}
}

func TestRetimeVariants(t *testing.T) {
	to := at("2026-08-01 14:30:00")
	cases := map[string]struct {
		photo      capturetest.Photo
		offset     string
		ok         bool
		wantOffset string
	}{
		"keeps the offset when none is given":   {capturetest.Photo{Model: "X", Taken: "2026:01:01 00:00:00", Offset: "+01:00"}, "", true, "+01:00"},
		"adds no offset where there was none":   {capturetest.Photo{Model: "X", Taken: "2026:01:01 00:00:00"}, "+02:00", true, ""},
		"modified time when it is the only one": {capturetest.Photo{Model: "X", Modified: "2026:01:01 00:00:00"}, "", true, ""},
		"nothing to rewrite":                    {capturetest.Photo{Model: "X"}, "", false, ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got, ok := Retime(c.photo.JPEG(), to, c.offset)
			if ok != c.ok {
				t.Fatalf("ok = %v, want %v", ok, c.ok)
			}
			if !ok {
				return
			}
			if info := readBytes(t, "a.jpg", got); !info.Taken.Equal(to) || info.Offset != c.wantOffset {
				t.Errorf("after Retime: %+v; want %v with offset %q", info, to, c.wantOffset)
			}
		})
	}
	if _, ok := Retime([]byte("not a jpeg"), to, ""); ok {
		t.Error("Retime claims to have rewritten a non-JPEG")
	}
}

func TestDecisionsSurviveAReload(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state", "capture-decisions.json")
	d, err := LoadDecisions(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := d.Get("lexa", "Apple iPhone 15 Pro"); ok {
		t.Error("a new file holds a decision")
	}
	shift := Decision{Kind: Shift, Shift: -3 * time.Hour, Offset: "+02:00"}
	if err := d.Set("lexa", "Apple iPhone 15 Pro", shift); err != nil {
		t.Fatal(err)
	}
	if err := d.Set("lexa", "HUAWEI MAR-LX1A", Decision{Kind: Accept}); err != nil {
		t.Fatal(err)
	}
	again, err := LoadDecisions(p)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := again.Get("lexa", "Apple iPhone 15 Pro"); !ok || got != shift {
		t.Errorf("reloaded %+v, %v", got, ok)
	}
	if _, ok := again.Get("phone", "Apple iPhone 15 Pro"); ok {
		t.Error("a decision for one store applies to another")
	}
	// Clearing a decision removes it.
	if err := again.Set("lexa", "HUAWEI MAR-LX1A", Decision{}); err != nil {
		t.Fatal(err)
	}
	if _, ok := again.Get("lexa", "HUAWEI MAR-LX1A"); ok {
		t.Error("cleared decision still held")
	}
}

func TestInvalidDecisionsAreRefused(t *testing.T) {
	d, _ := LoadDecisions(filepath.Join(t.TempDir(), "d.json"))
	for name, dec := range map[string]Decision{
		"unknown kind":         {Kind: "guess"},
		"spread with no start": {Kind: Spread, Step: time.Second},
		"negative step":        {Kind: Spread, Start: at("2026-08-01 10:00:00"), Step: -time.Second},
		"malformed offset":     {Kind: Shift, Shift: time.Hour, Offset: "2h"},
	} {
		if err := d.Set("lexa", "X", dec); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestReviewMarksDecisionsAndCorrectedRange(t *testing.T) {
	rows := []Row{
		{Camera: "A", Files: 3, First: at("2073-03-04 04:00:00"), Last: at("2073-03-04 06:00:00"), Flags: []string{"dated in the future"}},
		{Camera: "B", Files: 4, Undated: 1, First: at("2026-08-03 19:23:00"), Last: at("2026-08-03 19:25:00"), Flags: []string{"1 undated"}},
		{Camera: "C", Files: 2, First: at("2026-08-03 19:57:16"), Last: at("2026-08-03 19:57:16"), Flags: []string{"all at the same second"}},
		{Camera: "D", Files: 1, First: at("2026-08-01 10:00:00"), Last: at("2026-08-01 10:00:00")},
		{Camera: "E", Files: 1, Flags: []string{"1 undated"}},
	}
	d, _ := LoadDecisions(filepath.Join(t.TempDir(), "d.json"))
	shift := at("2026-08-01 14:00:00").Sub(at("2073-03-04 04:00:00"))
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(d.Set("lexa", "A", Decision{Kind: Shift, Shift: shift}))
	must(d.Set("lexa", "B", Decision{Kind: Spread, Start: at("2026-08-01 12:00:00"), Step: time.Minute}))
	must(d.Set("lexa", "E", Decision{Kind: Accept}))

	got, undecided := Review(rows, d, "lexa", Window{})
	if undecided != 1 { // C is flagged with no decision; D is not flagged
		t.Errorf("undecided = %d, want 1", undecided)
	}
	f := func(v time.Time) string { return v.Format("2006-01-02 15:04:05") }
	if a := got[0]; a.Decision.Kind != Shift || f(a.NewFirst) != "2026-08-01 14:00:00" || f(a.NewLast) != "2026-08-01 16:00:00" {
		t.Errorf("A = %+v", a)
	}
	// B: three dated files, a minute apart from the start.
	if b := got[1]; b.Decision.Kind != Spread || f(b.NewFirst) != "2026-08-01 12:00:00" || f(b.NewLast) != "2026-08-01 12:02:00" {
		t.Errorf("B = %+v", b)
	}
	if !got[2].Undecided || got[0].Undecided || got[3].Undecided || got[4].Undecided {
		t.Errorf("Undecided flags wrong: %+v", got)
	}
	if !got[4].NewFirst.IsZero() || got[4].Decision.Kind != Accept {
		t.Errorf("E = %+v", got[4])
	}
}

// storeOf writes the photos into a folder and returns it with their names.
func storeOf(t *testing.T, photos map[string]capturetest.Photo) (root string, names []string) {
	t.Helper()
	root = t.TempDir()
	for name, p := range photos {
		if err := os.WriteFile(filepath.Join(root, name), p.JPEG(), 0o644); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	slices.Sort(names)
	return root, names
}

func TestCorrectWritesCorrectedCopiesOnlyWhereDecided(t *testing.T) {
	root, all := storeOf(t, map[string]capturetest.Photo{
		"IMG_1.jpg":  {Model: "Lost", Taken: "2026:08:03 19:23:05"},
		"IMG_2.jpg":  {Model: "Lost", Taken: "2026:08:03 19:23:00"},
		"IMG_3.jpg":  {Model: "Lost", Taken: "2026:08:03 19:23:02"},
		"IMG_9.jpg":  {Model: "Lost"}, // undated: cannot be corrected
		"future.jpg": {Model: "Fast", Taken: "2073:03:04 04:06:53", Offset: "+00:00"},
		"fine.jpg":   {Model: "Good", Taken: "2026:08:01 10:00:00"},
		"ok.jpg":     {Model: "Odd", Taken: "2026:08:01 10:00:00"},
	})
	if err := os.WriteFile(filepath.Join(root, "clip.mp4"), capturetest.Video(1), 0o644); err != nil {
		t.Fatal(err)
	}
	all = append(all, "clip.mp4")
	old := time.Date(2026, 8, 6, 10, 0, 0, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(root, "future.jpg"), old, old); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(root, "future.jpg"))

	d, _ := LoadDecisions(filepath.Join(t.TempDir(), "d.json"))
	_ = d.Set("lexa", "Lost", Decision{Kind: Spread, Start: at("2026-08-01 12:00:00"), Step: 30 * time.Second})
	_ = d.Set("lexa", "Fast", Decision{Kind: Shift, Shift: at("2026-08-01 14:00:00").Sub(at("2073-03-04 04:06:53")), Offset: "+02:00"})
	_ = d.Set("lexa", "Odd", Decision{Kind: Accept})
	_ = d.Set("lexa", "video .mp4", Decision{Kind: Shift, Shift: time.Hour})

	// One batch: everything but IMG_1, whose place in the spread still counts.
	dir := t.TempDir()
	batch := []string{"IMG_2.jpg", "IMG_3.jpg", "IMG_9.jpg", "clip.mp4", "fine.jpg", "future.jpg", "ok.jpg"}
	corrected, err := d.Correct("lexa", root, all, batch, dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rel := range corrected {
		got = append(got, rel)
	}
	slices.Sort(got)
	if want := []string{"IMG_2.jpg", "IMG_3.jpg", "future.jpg"}; !slices.Equal(got, want) {
		t.Fatalf("corrected %q, want %q", got, want)
	}
	read := func(name string) Info {
		t.Helper()
		info, err := Read(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return info
	}
	// Spread is by file name: IMG_1 first, so IMG_2 and IMG_3 are second and third.
	if a, b := read("IMG_2.jpg").Taken, read("IMG_3.jpg").Taken; !a.Equal(at("2026-08-01 12:00:30")) || !b.Equal(at("2026-08-01 12:01:00")) {
		t.Errorf("IMG_2 = %v, IMG_3 = %v", a, b)
	}
	if f := read("future.jpg"); !f.Taken.Equal(at("2026-08-01 14:00:00")) || f.Offset != "+02:00" {
		t.Errorf("future.jpg = %+v", f)
	}
	// The store file is untouched and the copy keeps its modification time.
	if after, _ := os.ReadFile(filepath.Join(root, "future.jpg")); !bytes.Equal(before, after) {
		t.Error("the store file was changed")
	}
	if st, _ := os.Stat(filepath.Join(dir, "future.jpg")); !st.ModTime().Equal(old) {
		t.Errorf("copy's mtime = %v, want %v", st.ModTime(), old)
	}
}

func TestCorrectWithNoDecisionsReadsNothing(t *testing.T) {
	d, _ := LoadDecisions(filepath.Join(t.TempDir(), "d.json"))
	_ = d.Set("lexa", "X", Decision{Kind: Accept})
	corrected, err := d.Correct("lexa", "/does/not/exist", []string{"a.jpg"}, []string{"a.jpg"}, t.TempDir())
	if err != nil || len(corrected) != 0 {
		t.Errorf("Correct = %v, %v; want nothing and no error", corrected, err)
	}
}

func TestEstimateIsTheBulkOfTheUnflaggedCamerasPhotos(t *testing.T) {
	var infos []Info
	// A hundred good photos a minute apart, one stray early and one stray late.
	for i := range 100 {
		infos = append(infos, Info{Camera: "Good", Taken: at("2026-08-01 10:00:00").Add(time.Duration(i) * time.Minute), Offset: "+02:00"})
	}
	infos = append(infos,
		Info{Camera: "Good", Taken: at("2026-07-16 09:00:00"), Offset: "+02:00"},
		Info{Camera: "Good", Taken: at("2026-08-20 09:00:00"), Offset: "+02:00"},
		Info{Camera: "Fast", Taken: at("2073-03-04 04:00:00"), Offset: "+02:00"},  // flagged: not counted
		Info{Camera: "video .mov", Taken: at("2026-09-01 10:00:00"), Offset: UTC}, // UTC: not counted
		Info{Camera: "Good"}, // undated
	)
	rows := Table(infos, at("2026-12-06 12:00:00"))
	w := Estimate(infos, rows)
	f := func(v time.Time) string { return v.Format("2006-01-02 15:04:05") }
	// 102 dated photos of Good; undated makes Good flagged? No: undated is a flag, so use a clean camera.
	_ = f
	if !w.IsZero() {
		t.Errorf("Good has an undated file, so no camera is unflagged: window = %+v", w)
	}

	infos = infos[:len(infos)-1]
	rows = Table(infos, at("2026-12-06 12:00:00"))
	w = Estimate(infos, rows)
	if f(w.Start) != "2026-08-01 10:01:00" || f(w.End) != "2026-08-01 11:38:00" {
		t.Errorf("window = %s to %s", f(w.Start), f(w.End))
	}
}

func TestInWindowFlagsCamerasMostlyOutside(t *testing.T) {
	infos := []Info{
		info("Good", "2026-08-01 10:00:00", "+02:00"),
		info("Good", "2026-08-01 12:00:00", "+02:00"),
		info("Good", "2026-07-25 09:00:00", "+02:00"), // a stray: one of three
		info("Late", "2026-08-03 19:23:00", "+02:00"),
		info("Late", "2026-08-03 19:25:00", "+02:00"),
		info("Late", "2026-08-01 11:00:00", "+02:00"),
		info("Half", "2026-08-01 11:00:00", "+02:00"),
		info("Half", "2026-08-09 11:00:00", "+02:00"),
		info("video .mov", "2026-09-01 10:00:00", UTC),
	}
	rows := Table(infos, at("2026-12-06 12:00:00"))
	w := Window{Start: at("2026-08-01 00:00:00"), End: at("2026-08-02 23:59:59")}
	got := map[string][]string{}
	for _, r := range InWindow(rows, infos, w) {
		got[r.Camera] = r.Flags
	}
	if len(got["Good"]) != 0 || len(got["Half"]) != 0 || len(got["video .mov"]) != 0 {
		t.Errorf("flags = %v", got)
	}
	if !slices.Equal(got["Late"], []string{"2 of 3 outside the event"}) {
		t.Errorf("Late flags = %v", got["Late"])
	}
	// No window: nothing is flagged, and the rows passed in are not altered.
	for _, r := range InWindow(rows, infos, Window{}) {
		if len(r.Flags) != 0 {
			t.Errorf("%s flagged with no window: %v", r.Camera, r.Flags)
		}
	}
	for _, r := range rows {
		if len(r.Flags) != 0 {
			t.Errorf("InWindow altered its input: %s %v", r.Camera, r.Flags)
		}
	}
}

func TestSuggest(t *testing.T) {
	w := Window{Start: at("2026-07-31 12:00:00"), End: at("2026-08-02 20:00:00")}
	cases := map[string]struct {
		row  Row
		w    Window
		want Decision
	}{
		"same second: spread from the start": {Row{Files: 8, First: at("2026-08-03 19:57:16"), Last: at("2026-08-03 19:57:16"), Flags: []string{"all at the same second", "no UTC offset"}}, w,
			Decision{Kind: Spread, Start: w.Start, Step: time.Minute}},
		"future: shift to the start": {Row{Files: 2, First: at("2073-03-04 04:00:00"), Last: at("2073-03-04 06:00:00"), Flags: []string{"dated in the future"}}, w,
			Decision{Kind: Shift, Shift: w.Start.Sub(at("2073-03-04 04:00:00"))}},
		"outside: shift to the start": {Row{Files: 3, Outside: 2, First: at("2026-08-03 19:23:00"), Last: at("2026-08-03 19:25:00"), Flags: []string{"2 of 3 outside the event"}}, w,
			Decision{Kind: Shift, Shift: w.Start.Sub(at("2026-08-03 19:23:00"))}},
		"offset only: accept": {Row{Files: 3, First: at("2026-08-01 10:00:00"), Last: at("2026-08-01 11:00:00"), Flags: []string{"no UTC offset"}}, w, Decision{Kind: Accept}},
		"no window: accept":   {Row{Files: 2, First: at("2073-03-04 04:00:00"), Last: at("2073-03-04 06:00:00"), Flags: []string{"dated in the future"}}, Window{}, Decision{Kind: Accept}},
		"not flagged: none":   {Row{Files: 3, First: at("2026-08-01 10:00:00"), Last: at("2026-08-01 11:00:00")}, w, Decision{}},
	}
	for name, c := range cases {
		if got := Suggest(c.row, c.w); got != c.want {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
}

func TestEventWindowIsKeptWithTheDecisions(t *testing.T) {
	p := filepath.Join(t.TempDir(), "d.json")
	d, _ := LoadDecisions(p)
	if _, ok := d.Event("lexa"); ok {
		t.Error("a new file holds an event window")
	}
	w := Window{Start: at("2026-07-31 12:00:00"), End: at("2026-08-02 20:00:00")}
	if err := d.SetEvent("lexa", w); err != nil {
		t.Fatal(err)
	}
	if err := d.Set("lexa", "X", Decision{Kind: Accept}); err != nil {
		t.Fatal(err)
	}
	if err := d.SetEvent("lexa", Window{Start: w.End, End: w.Start}); err == nil {
		t.Error("a window that finishes before it starts was accepted")
	}
	again, _ := LoadDecisions(p)
	if got, ok := again.Event("lexa"); !ok || !got.Start.Equal(w.Start) || !got.End.Equal(w.End) {
		t.Errorf("reloaded %+v, %v", got, ok)
	}
	if _, ok := again.Get("lexa", "X"); !ok {
		t.Error("decision lost")
	}
	if err := again.SetEvent("lexa", Window{}); err != nil {
		t.Fatal(err)
	}
	if _, ok := again.Event("lexa"); ok {
		t.Error("cleared window still held")
	}
}

func TestDecisionApply(t *testing.T) {
	taken := at("2073-03-04 04:00:00")
	shift := Decision{Kind: Shift, Shift: -time.Hour}
	spread := Decision{Kind: Spread, Start: at("2026-08-01 12:00:00"), Step: 30 * time.Second}
	if got := shift.Apply(taken, 5); !got.Equal(at("2073-03-04 03:00:00")) {
		t.Errorf("shift = %v", got)
	}
	if got := spread.Apply(taken, 2); !got.Equal(at("2026-08-01 12:01:00")) {
		t.Errorf("spread = %v", got)
	}
	if got := (Decision{Kind: Accept}).Apply(taken, 2); !got.Equal(taken) {
		t.Errorf("accept = %v", got)
	}
}
