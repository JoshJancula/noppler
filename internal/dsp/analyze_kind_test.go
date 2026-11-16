package dsp

import "testing"

// The cases are the readings the detector gives for the synthetic car,
// propeller, jet and helicopter scenes, a real clip's sharp bend, and the
// unclear middle ground. Speed and distance ranges decide clarity.
func TestPassKind(t *testing.T) {
	type r = [4]float64 // speed lo, hi (m/s), distance lo, hi (m)
	for _, tc := range []struct {
		name   string
		p      PassFinding
		r      r
		kind   PassKind
		likely bool
	}{
		{"car", PassFinding{Harmonics: 10, FundamentalHz: 45, BendSec: 1.04, Lines: []float64{316, 722}}, r{21.1, 22.2, 7.9, 10.8}, PassRoad, true},
		{"propeller", PassFinding{Harmonics: 8, FundamentalHz: 110, BendSec: 3.5, Lines: []float64{550, 1321}}, r{44.9, 44.9, 59.6, 59.6}, PassPropeller, true},
		{"jet", PassFinding{Harmonics: 3, FundamentalHz: 433, BendSec: 6.6, Lines: []float64{1301, 2602, 3902}}, r{119, 119, 292, 292}, PassJet, true},
		{"helicopter", PassFinding{Harmonics: 8, FundamentalHz: 17, DenseComb: true, BendSec: 5.8, Lines: []float64{357, 510}}, r{34, 36, 74, 84}, PassHelicopter, true},
		{"jet tones, speed unclear", PassFinding{Harmonics: 2, BendSec: 3, Lines: []float64{1300, 2600}}, r{20, 120, 50, 300}, PassJet, false},
		{"close car with a prop-like tone", PassFinding{FundamentalHz: 100, BendSec: 1.2, Lines: []float64{400}}, r{24, 26, 11, 13}, PassRoad, false},
		{"sharp bend (recorded clip)", PassFinding{Harmonics: 5, FundamentalHz: 357, BendSec: 0.29, Lines: []float64{715, 1072, 1430}}, r{42.5, 131, 1.7, 9.7}, PassUnknown, false},
		{"possible pass with jet-like tones", PassFinding{Harmonics: 2, BendSec: 0.2, Possible: true, Lines: []float64{1300, 2600}}, r{100, 300, 1, 5}, PassUnknown, false},
		{"distant aircraft, part of the pass", PassFinding{Slow: true, Partial: true, Harmonics: 5, FundamentalHz: 41, BendSec: 120, Lines: []float64{83, 165, 247}}, r{150, 165, 5900, 7500}, PassAircraft, false},
		{"distant propeller, whole pass", PassFinding{Slow: true, Harmonics: 8, FundamentalHz: 90, BendSec: 116, Lines: []float64{90, 180, 270}}, r{66, 72, 2700, 3100}, PassPropeller, true},
		{"short clip, wide speed range", PassFinding{FundamentalHz: 45, BendSec: 1.3, Lines: []float64{316}}, r{22, 59, 2.3, 11}, PassUnknown, false},
		{"too fast for road, no telling tone", PassFinding{FundamentalHz: 40, BendSec: 1.5, Lines: []float64{320}}, r{50, 60, 18, 22}, PassUnknown, false},
		{"straddles the road limit", PassFinding{FundamentalHz: 40, BendSec: 1.5, Lines: []float64{320}}, r{30, 45, 10, 20}, PassUnknown, false},
	} {
		p := tc.p
		p.SpeedLoMS, p.SpeedHiMS, p.DistanceLoM, p.DistanceHiM = tc.r[0], tc.r[1], tc.r[2], tc.r[3]
		p.SpeedMS, p.DistanceM = tc.r[0], tc.r[2]
		p.SpeedClear, p.DistanceClear = passClear(p)
		kind, likely := passKind(p)
		if kind != tc.kind || likely != tc.likely {
			t.Errorf("%s: got %s (likely %v), want %s (likely %v)", tc.name, kind, likely, tc.kind, tc.likely)
		}
	}
}

func TestPassClear(t *testing.T) {
	base := PassFinding{SpeedLoMS: 21, SpeedHiMS: 23, DistanceLoM: 8, DistanceHiM: 11, BendSec: 1}
	if s, d := passClear(base); !s || !d {
		t.Errorf("narrow ranges and a slow bend: speed %v distance %v, want both clear", s, d)
	}
	sharp := base
	sharp.BendSec = 0.3
	if s, d := passClear(sharp); s || d {
		t.Error("a bend under half a second could be an engine dropping revs: speed must be unclear")
	}
	wide := base
	wide.SpeedHiMS = 60
	if s, _ := passClear(wide); s {
		t.Error("a speed range of 21-60 m/s must be unclear")
	}
	far := base
	far.DistanceHiM = 100
	if s, d := passClear(far); !s || d {
		t.Errorf("wide distance range: speed %v distance %v, want speed only", s, d)
	}
}

func TestMergePassesFoldsOneSource(t *testing.T) {
	got := mergePasses([]dopGuess{
		{t0: 9.0, beta: 45.0 / speedOfSound, z: 10, lines: []float64{332, 553}},
		{t0: 9.1, beta: 45.1 / speedOfSound, z: 33, lines: []float64{549, 1319}},
		{t0: 21.0, beta: 21.7 / speedOfSound, z: 18, lines: []float64{315}},
	}, 0, 30)
	if len(got) != 2 {
		t.Fatalf("got %d passes, want 2", len(got))
	}
	if got[0].z != 33 || len(got[0].lines) != 4 {
		t.Errorf("merged pass kept z %.0f and %d lines", got[0].z, len(got[0].lines))
	}
}
