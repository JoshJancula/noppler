package places

import (
	"math"
	"testing"
)

func TestNearest(t *testing.T) {
	for _, c := range []struct {
		name     string
		lat, lon float64
		want     string
		maxKm    float64
	}{
		{"Monument Circle", 39.7684, -86.1581, "Indianapolis, Indiana, United States", 2},
		{"Eiffel Tower", 48.8584, 2.2945, "Paris, Île-de-France, France", 5},
		{"Sydney Opera House", -33.8568, 151.2153, "Sydney, New South Wales, Australia", 3},
		{"Suva, beside the antimeridian", -18.1416, 178.4419, "Suva, Central, Fiji", 3},
		// Inside a big city: the city, not a small neighbour or a suburb.
		{"Times Square", 40.7580, -73.9855, "New York City, New York, United States", 6},
		{"Taveuni, across the antimeridian", -16.8333, -179.9667, "", MaxKm},
		// The town is on the other side of 180 degrees, both ways round.
		{"East of the line, town to the west", 66.3232, 179.6, "Egvekinot, Chukotka, Russia", 70},
		{"West of the line, town to the east", 63.0610, -179.9, "Beringovskiy, Chukotka, Russia", 50},
	} {
		p, ok := Nearest(c.lat, c.lon)
		if !ok {
			t.Errorf("%s: nothing found", c.name)
			continue
		}
		got := p.Name + ", " + p.Region + ", " + p.Country
		if c.want != "" && got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		if p.Km > c.maxKm {
			t.Errorf("%s: %s is %.1f km away", c.name, got, p.Km)
		}
		if c.name == "Eiffel Tower" && !p.Within {
			t.Errorf("%s: not within %s at %.1f km", c.name, got, p.Km)
		}
	}
}

// A city next to a bigger one keeps its own name.
func TestNearestKeepsNeighbourCities(t *testing.T) {
	for _, c := range []struct {
		name     string
		lat, lon float64
		notCity  string
	}{
		{"Cambridge City Hall", 42.3670, -71.1057, "Boston"},
	} {
		if p, ok := Nearest(c.lat, c.lon); !ok || p.Name == c.notCity {
			t.Errorf("%s: %+v, want somewhere other than %s", c.name, p, c.notCity)
		}
	}
}

func TestNearestNothingClose(t *testing.T) {
	for _, c := range [][2]float64{{0, -30}, {90, 0}, {-89.9, 0}, {math.NaN(), 0}, {91, 0}, {0, 181}} {
		if p, ok := Nearest(c[0], c[1]); ok {
			t.Errorf("%v: got %+v, want nothing", c, p)
		}
	}
}

func TestDistanceKm(t *testing.T) {
	// Paris to London, about 344 km.
	if d := distanceKm(48.8566, 2.3522, 51.5074, -0.1278); math.Abs(d-344) > 3 {
		t.Errorf("Paris-London %.1f km", d)
	}
}

func BenchmarkNearest(b *testing.B) {
	load()
	for i := 0; b.Loop(); i++ {
		Nearest(39.7684+float64(i%100)/100, -86.1581)
	}
}
