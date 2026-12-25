package heard

import (
	"encoding/json"
	"math"
	"math/rand/v2"
	"os"
	"testing"
)

func made(random *rand.Rand, n int, steep float64) []Quake {
	out := make([]Quake, n)
	for i := range out {
		m := Sure - 0.05 + random.ExpFloat64()*math.Log10(math.E)/steep
		out[i] = Quake{Magnitude: math.Round(m*10) / 10}
	}
	return out
}

func TestItFindsTheSteepnessItWasGiven(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	for _, steep := range []float64{0.7, 1, 1.3} {
		if got := Missed(made(random, 40000, steep)).Steepness; math.Abs(got-steep) > 0.02 {
			t.Fatalf("made with %.1f, got %.3f", steep, got)
		}
	}
}

func TestTheRangeHoldsTheTruthAboutNineteenTimesInTwenty(t *testing.T) {
	random := rand.New(rand.NewPCG(3, 4))
	right, weeks := 0, 60
	for range weeks {
		n := 0
		for at := random.ExpFloat64(); at < 86; at += random.ExpFloat64() {
			n++
		}
		steps := Missed(made(random, n, 1)).Steps
		three := steps[15] // 3.0
		if truth := 86 * math.Pow(10, 1.5); three.Size != 3 {
			t.Fatal(three)
		} else if three.Low <= truth && truth <= three.High {
			right++
		}
	}
	if right < 51 {
		t.Fatalf("right %d of %d weeks", right, weeks)
	}
}

func TestTheCommittedResultsAreCurrent(t *testing.T) {
	feed, err := os.ReadFile("../../data/usgs-week.geojson")
	if err != nil {
		t.Fatal(err)
	}
	quakes, err := Read(feed)
	if err != nil {
		t.Fatal(err)
	}
	var saved Result
	text, err := os.ReadFile("../../jelly/results.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(text, &saved); err != nil {
		t.Fatal(err)
	}
	now := Missed(quakes)
	if now.Quakes != saved.Quakes || now.Big != saved.Big || math.Abs(now.Steepness-saved.Steepness) > 1e-9 {
		t.Fatal(now, saved)
	}
	for i, s := range now.Steps {
		if s != saved.Steps[i] {
			t.Fatal(s, saved.Steps[i])
		}
	}
}
