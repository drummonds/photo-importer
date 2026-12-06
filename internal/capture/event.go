package capture

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"time"
)

// Window is an event window: when the event a store covers started and
// finished, as wall-clock times. The zero Window means none is known.
type Window struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

// IsZero reports whether there is no window.
func (w Window) IsZero() bool { return w.Start.IsZero() && w.End.IsZero() }

func (w Window) validate() error {
	if w.Start.IsZero() || w.End.IsZero() {
		return errors.New("an event window needs a start and a finish")
	}
	if w.End.Before(w.Start) {
		return errors.New("the event cannot finish before it starts")
	}
	return nil
}

func (w Window) holds(t time.Time) bool { return !t.Before(w.Start) && !t.After(w.End) }

// Estimate works the event window out from the files: the 2nd to 98th
// percentile of the capture times of photos whose camera has no flag in
// rows. With no such photo there is no estimate.
func Estimate(infos []Info, rows []Row) Window {
	trusted := map[string]bool{}
	for _, r := range rows {
		trusted[r.Camera] = len(r.Flags) == 0
	}
	var times []time.Time
	for _, i := range infos {
		if trusted[i.Camera] && i.Offset != UTC && !i.Taken.IsZero() {
			times = append(times, i.Taken)
		}
	}
	if len(times) == 0 {
		return Window{}
	}
	slices.SortFunc(times, time.Time.Compare)
	last := float64(len(times) - 1)
	return Window{Start: times[int(math.Floor(0.02*last))], End: times[int(math.Ceil(0.98*last))]}
}

// InWindow returns the rows with Outside counted against the window and the
// outside flag added to each photo camera with more than half of its dated
// files outside. A zero window flags nothing.
func InWindow(rows []Row, infos []Info, w Window) []Row {
	out := slices.Clone(rows)
	if w.IsZero() {
		return out
	}
	outside := map[string]int{}
	for _, i := range infos {
		if i.Offset != UTC && !i.Taken.IsZero() && !w.holds(i.Taken) {
			outside[i.Camera]++
		}
	}
	for n := range out {
		r := &out[n]
		r.Outside = outside[r.Camera]
		if dated := r.Files - r.Undated; r.Outside*2 > dated {
			r.Flags = append(slices.Clone(r.Flags), fmt.Sprintf("%d of %d outside the event", r.Outside, dated))
		}
	}
	return out
}

// Suggest proposes a decision for a flagged camera, given the event window;
// for a camera with no flag it proposes none (the zero Decision).
func Suggest(r Row, w Window) Decision {
	if len(r.Flags) == 0 {
		return Decision{}
	}
	dated := r.Files - r.Undated
	if w.IsZero() || dated == 0 {
		return Decision{Kind: Accept}
	}
	switch {
	case dated >= 2 && r.First.Equal(r.Last):
		return Decision{Kind: Spread, Start: w.Start, Step: time.Minute}
	case !w.holds(r.First) && (r.Outside*2 > dated || slices.Contains(r.Flags, flagFuture)):
		return Decision{Kind: Shift, Shift: w.Start.Sub(r.First)}
	}
	return Decision{Kind: Accept}
}
