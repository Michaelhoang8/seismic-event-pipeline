// Package heard works out how many small earthquakes a week's list must be missing.
//
// Big ones are heard everywhere. Each step down in magnitude is about ten times as common, so counting
// the big ones says how many small ones there should have been.
package heard

import (
	"encoding/json"
	"math"
	"math/rand/v2"
	"slices"
)

// Sure is the size every network in the world can hear.
const Sure = 4.5

const tries = 4000

type Quake struct {
	Magnitude float64
	Longitude float64
	Latitude  float64
}

// Read takes earthquakes with a magnitude from a USGS feed, leaving out quarry blasts and the rest.
func Read(feed []byte) ([]Quake, error) {
	var list struct {
		Features []struct {
			Properties struct {
				Mag  *float64
				Type string
			}
			Geometry struct{ Coordinates []float64 }
		}
	}
	if err := json.Unmarshal(feed, &list); err != nil {
		return nil, err
	}
	var out []Quake
	for _, f := range list.Features {
		if f.Properties.Type == "earthquake" && f.Properties.Mag != nil {
			// Networks publish tenths or hundredths. Use tenths for all of them.
			out = append(out, Quake{math.Round(*f.Properties.Mag*10) / 10, f.Geometry.Coordinates[0], f.Geometry.Coordinates[1]})
		}
	}
	return out, nil
}

// Steepness is how many times rarer each step up is, as a power of ten. It's Aki's maximum likelihood
// estimate, with Utsu's correction for magnitudes rounded to a tenth.
func Steepness(magnitudes []float64) float64 {
	sum := 0.0
	for _, m := range magnitudes {
		sum += m
	}
	return math.Log10(math.E) / (sum/float64(len(magnitudes)) - (Sure - 0.05))
}

// AtLeast counts the ones this big or bigger.
func AtLeast(quakes []Quake, size float64) (n int) {
	for _, q := range quakes {
		if q.Magnitude > size-0.05 {
			n++
		}
	}
	return n
}

type Step struct {
	Size  float64 `json:"size"`
	Heard int     `json:"heard"`
	Guess float64 `json:"guess"` // how many there should have been
	Low   float64 `json:"low"`   // 19 times in 20 it falls between these
	High  float64 `json:"high"`
}

type Result struct {
	Quakes    int     `json:"quakes"`
	Big       int     `json:"big"`
	Steepness float64 `json:"steepness"`
	Low       float64 `json:"low"`
	High      float64 `json:"high"`
	Steps     []Step  `json:"steps"`
}

// Missed runs the numbers. The range comes from imagining the week again thousands of times: a different
// number of big ones each time, drawn from the ones that did happen.
func Missed(quakes []Quake) Result {
	var big []float64
	for _, q := range quakes {
		if q.Magnitude > Sure-0.05 {
			big = append(big, q.Magnitude)
		}
	}
	steep := Steepness(big)
	random := rand.New(rand.NewPCG(1976, 4))
	type week struct{ count, steep float64 }
	weeks := make([]week, tries)
	for i := range weeks {
		n := 0
		// A Poisson number of arrivals, counted one gap at a time.
		for t := random.ExpFloat64(); t < float64(len(big)); t += random.ExpFloat64() {
			n++
		}
		again := make([]float64, max(n, 2))
		for j := range again {
			again[j] = big[random.IntN(len(big))]
		}
		weeks[i] = week{float64(n), Steepness(again)}
	}
	middle := func(value func(week) float64) (float64, float64) {
		all := make([]float64, tries)
		for i, w := range weeks {
			all[i] = value(w)
		}
		slices.Sort(all)
		return all[tries*25/1000], all[tries*975/1000]
	}
	result := Result{Quakes: len(quakes), Big: len(big), Steepness: steep}
	result.Low, result.High = middle(func(w week) float64 { return w.steep })
	for tenths := 45; tenths >= 25; tenths-- {
		size := float64(tenths) / 10
		s := Step{Size: size, Heard: AtLeast(quakes, size), Guess: float64(len(big)) * math.Pow(10, steep*(Sure-size))}
		s.Low, s.High = middle(func(w week) float64 { return w.count * math.Pow(10, w.steep*(Sure-size)) })
		s.Guess, s.Low, s.High = math.Round(s.Guess), math.Round(s.Low), math.Round(s.High)
		result.Steps = append(result.Steps, s)
	}
	return result
}
