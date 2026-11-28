// Package layout is irista's justified-grid algorithm (rowLayoutService, Aug 2019
// build). It must stay identical to web/static/js/reirista.js Layout.rows and
// tools/layout.py, so the server's first paint matches the browser's re-layout.
package layout

import "math"

const (
	GridBreakpoint   = 1024
	GridColumns      = 12
	SmallGridColumns = 10
	SinglePortrait   = 6
	SingleLandscape  = 10
	Panorama         = 2.5

	// ServerWidth is the width the server lays out for: the 1024px desktop floor.
	// The browser script re-runs the layout at the real width when it differs.
	ServerWidth = 1024
)

// Mode selects irista's two variants.
type Mode string

const (
	Gallery Mode = "gallery" // calcLayout: shared albums
	Image   Mode = "image"   // calcImageLayout: library timeline
)

// Row is a run of consecutive items laid out together.
type Row struct {
	Start, Count int
	Sum          float64 // sum of aspect ratios in the row
	AR           float64 // effective aspect ratio (Sum, or clamped up to MinAR)
	Single       bool    // the gallery's only item: centred at a fixed column width
}

func Margin(w int) int {
	switch {
	case w < 415:
		return 8
	case w < 769:
		return 12
	}
	return 16
}

func MinAR(w int) float64 {
	switch {
	case w < 415:
		return 0
	case w < 769:
		return 1
	case w < 1025:
		return 3
	case w < 1281:
		return 4
	case w < 1441:
		return 5
	}
	return 5.5
}

// SingleWidth is the width irista gave a gallery's only photo.
func SingleWidth(ar float64, w int) float64 {
	cols := float64(SmallGridColumns)
	if w >= GridBreakpoint {
		cols = GridColumns
	}
	if ar > Panorama {
		return float64(w)
	}
	if ar >= 1 {
		return float64(w) * SingleLandscape / cols
	}
	return float64(w) * SinglePortrait / cols
}

// Rows splits aspect ratios into rows for container width w.
func Rows(ars []float64, w int, mode Mode) []Row {
	lo := MinAR(w)
	hi := 3 * lo
	image := mode == Image
	n := len(ars)
	var out []Row
	start, sum := 0, 0.0
	for i := 0; i < n; i++ {
		a := ars[i]
		if a == 0 {
			a = 0.2
		}
		sum += a
		if sum >= lo || i == n-1 {
			count := i - start + 1
			var eff float64
			if image {
				if sum <= hi {
					eff = math.Max(sum, lo)
				} else {
					if count > 1 {
						sum -= a
						count--
						i--
					}
					eff = sum
				}
			} else {
				if sum > hi && count > 1 {
					sum -= a
					count--
					i--
				}
				eff = sum
				if start > 0 { // irista never clamps the first row
					eff = math.Max(sum, lo)
				}
			}
			out = append(out, Row{Start: start, Count: count, Sum: sum, AR: eff,
				Single: !image && count == 1 && n == 1})
			start = i + 1
			sum = 0
		}
	}
	return out
}
