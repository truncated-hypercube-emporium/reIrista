package layout

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func sig(rows []Row) [][3]float64 {
	var s [][3]float64
	for _, r := range rows {
		s = append(s, [3]float64{float64(r.Start), float64(r.Count), r.AR})
	}
	return s
}

func TestIristaExamples(t *testing.T) {
	// At 1024px minAR is 3: two 3:2 landscapes fill a row.
	r := Rows([]float64{1.5, 1.5, 1.5, 1.5}, 1024, Gallery)
	if len(r) != 2 || r[0].Count != 2 || r[1].Count != 2 {
		t.Fatalf("want two rows of two, got %+v", r)
	}
	// Under 415px minAR is 0: one photo per row.
	if r := Rows([]float64{1.5, 0.66, 1.0}, 320, Gallery); len(r) != 3 {
		t.Fatalf("phone: want 3 rows, got %d", len(r))
	}
	// A short last row is clamped to minAR in gallery mode (when not the first row).
	r = Rows([]float64{1.5, 1.5, 1.0}, 1024, Gallery)
	if last := r[len(r)-1]; last.AR != 3 || last.Sum != 1 {
		t.Fatalf("last row should clamp to 3, got %+v", last)
	}
	// Gallery mode never clamps the first row; image mode always does.
	if g := Rows([]float64{0.75, 0.75}, 1024, Gallery); g[0].AR != 1.5 {
		t.Fatalf("gallery first row unclamped, got %+v", g[0])
	}
	if im := Rows([]float64{0.75, 0.75}, 1024, Image); im[0].AR != 3 {
		t.Fatalf("image mode clamps, got %+v", im[0])
	}
	// The only photo in a gallery is a centred single.
	if s := Rows([]float64{1.5}, 1024, Gallery); !s[0].Single {
		t.Fatal("single photo should be Single")
	}
	// Overfull rows drop their last item back.
	r = Rows([]float64{1.5, 9.5}, 1024, Gallery)
	if r[0].Count != 1 {
		t.Fatalf("overfull row should pop, got %+v", r)
	}
}

// TestMatchesPython checks the Go port against tools/layout.py on a spread of
// widths and aspect ratios. It is skipped when python3 is unavailable.
func TestMatchesPython(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not installed")
	}
	_, file, _, _ := runtime.Caller(0)
	tools := filepath.Join(filepath.Dir(file), "..", "..", "tools")
	if _, err := os.Stat(filepath.Join(tools, "layout.py")); err != nil {
		t.Skip("tools/layout.py not found")
	}
	ars := []float64{1.5, 0.667, 1.333, 1.778, 1, 0.75, 2.9, 1.5, 1.5, 0.667, 3.2, 1.5, 0.5, 1.333, 1.5, 0, 1.778}
	widths := []int{320, 414, 600, 768, 1000, 1024, 1200, 1366, 1440, 1920}
	script := `
import json, sys
sys.path.insert(0, sys.argv[1])
import layout
ars, widths = json.loads(sys.argv[2]), json.loads(sys.argv[3])
out = {}
for mode in ("gallery", "image"):
    for w in widths:
        out["%s-%d" % (mode, w)] = [[r["start"], r["count"], r["ar"]] for r in layout.rows(ars, w, mode)]
print(json.dumps(out))`
	a, _ := json.Marshal(ars)
	ws, _ := json.Marshal(widths)
	b, err := exec.Command(py, "-I", "-c", script, tools, string(a), string(ws)).Output()
	if err != nil {
		t.Fatalf("python: %v", err)
	}
	var want map[string][][3]float64
	if err := json.Unmarshal(b, &want); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []Mode{Gallery, Image} {
		for _, w := range widths {
			key := string(mode) + "-" + itoa(w)
			got := sig(Rows(ars, w, mode))
			if len(got) != len(want[key]) {
				t.Fatalf("%s: %d rows vs python %d", key, len(got), len(want[key]))
			}
			for i := range got {
				g, p := got[i], want[key][i]
				if g[0] != p[0] || g[1] != p[1] || abs(g[2]-p[2]) > 1e-9 {
					t.Fatalf("%s row %d: go %v python %v", key, i, g, p)
				}
			}
		}
	}
}

func abs(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}

func itoa(i int) string { b, _ := json.Marshal(i); return string(b) }
