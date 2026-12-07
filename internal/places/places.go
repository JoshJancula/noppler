// Package places names the town nearest to a position, offline, from
// GeoNames data embedded in the binary (see NOTICE). It works from town
// centres, not boundaries, so near a border the town, or even the region,
// can be a neighbour's.
package places

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"math"
	"strconv"
	"strings"
	"sync"
)

//go:embed places.tsv.gz
var placesGz []byte

//go:embed countries.tsv
var countriesTSV string

// MaxKm is how far the nearest place may be before Nearest gives up: past
// it (open sea, ice, desert) a town name would mislead more than help.
const MaxKm = 100

// Place is the populated place nearest a position.
type Place struct {
	Name string
	// Region is the state, province or other first-level division; it can
	// be empty.
	Region  string
	Country string
	// Km is the distance from the position to the place's centre.
	Km float64
	// Within is true when the position is likely inside the place: within
	// a kilometre of its centre, or within a city's reach (cityKm).
	Within bool
}

type place struct {
	name, region string
	lat, lon     float64
	cc           string
	pop          int
}

// cityKm is roughly how far a city of pop people reaches from its centre:
// about 6 km for Paris, 4 km for Indianapolis, under 1 km for a town of
// 50,000.
func cityKm(pop int) float64 { return math.Sqrt(float64(pop)) / 250 }

// bigger is how many times more people a city must have than the nearest
// place to win inside its reach: Paris over Neuilly-sur-Seine (35x), but
// not Boston over Cambridge (5x) or New York over Brooklyn (3x).
const bigger = 20

type index struct {
	places    []place
	cells     map[int][]int32
	countries map[string]string
}

var (
	once sync.Once
	idx  *index
)

func load() *index {
	once.Do(func() {
		x := &index{cells: map[int][]int32{}, countries: map[string]string{}}
		for l := range strings.Lines(countriesTSV) {
			l = strings.TrimRight(l, "\r\n")
			if cc, name, ok := strings.Cut(l, "\t"); ok {
				x.countries[cc] = name
			}
		}
		zr, err := gzip.NewReader(bytes.NewReader(placesGz))
		if err != nil {
			panic("places: embedded data: " + err.Error())
		}
		sc := bufio.NewScanner(zr)
		for sc.Scan() {
			f := strings.Split(sc.Text(), "\t")
			if len(f) != 6 {
				continue
			}
			lat, _ := strconv.Atoi(f[1])
			lon, _ := strconv.Atoi(f[2])
			pop, _ := strconv.Atoi(f[5])
			p := place{name: f[0], lat: float64(lat) / 1e4, lon: float64(lon) / 1e4, cc: f[3], region: f[4], pop: pop}
			k := cell(int(math.Floor(p.lat)), int(math.Floor(p.lon)))
			x.cells[k] = append(x.cells[k], int32(len(x.places)))
			x.places = append(x.places, p)
		}
		if err := sc.Err(); err != nil {
			panic("places: embedded data: " + err.Error())
		}
		idx = x
	})
	return idx
}

// cell keys a 1-degree square; longitude wraps.
func cell(lat, lon int) int {
	lon = ((lon+180)%360+360)%360 - 180
	return (lat+90)*360 + (lon + 180)
}

const earthKm = 6371.0

func distanceKm(lat1, lon1, lat2, lon2 float64) float64 {
	const r = math.Pi / 180
	dlat := (lat2 - lat1) * r
	dlon := (lon2 - lon1) * r
	a := math.Sin(dlat/2)*math.Sin(dlat/2) + math.Cos(lat1*r)*math.Cos(lat2*r)*math.Sin(dlon/2)*math.Sin(dlon/2)
	return 2 * earthKm * math.Asin(math.Min(1, math.Sqrt(a)))
}

// Nearest returns the populated place closest to lat, lon, or false when
// none is within MaxKm or the position is not valid. Inside a big city's
// reach (cityKm) the city wins over a much smaller place whose centre
// happens to be nearer.
func Nearest(lat, lon float64) (Place, bool) {
	if math.IsNaN(lat) || math.IsNaN(lon) || math.Abs(lat) > 90 || math.Abs(lon) > 180 {
		return Place{}, false
	}
	x := load()
	// Every cell that could hold a place within MaxKm: one degree of
	// latitude is about 111 km, a degree of longitude shrinks with cos(lat).
	dlat := int(math.Ceil(MaxKm/111.0)) + 1
	cos := math.Max(math.Cos(math.Min(89, math.Abs(lat)+float64(dlat))*math.Pi/180), 0.01)
	dlon := min(int(math.Ceil(MaxKm/(111.0*cos)))+1, 180)
	clat, clon := int(math.Floor(lat)), int(math.Floor(lon))
	best, bestKm := -1, math.Inf(1)
	city, cityDist := -1, 0.0
	for a := clat - dlat; a <= clat+dlat; a++ {
		if a < -90 || a > 89 {
			continue
		}
		for o := clon - dlon; o <= clon+dlon; o++ {
			for _, i := range x.cells[cell(a, o)] {
				p := x.places[i]
				d := distanceKm(lat, lon, p.lat, p.lon)
				if d < bestKm {
					best, bestKm = int(i), d
				}
				if d <= cityKm(p.pop) && (city < 0 || p.pop > x.places[city].pop) {
					city, cityDist = int(i), d
				}
			}
		}
	}
	if best < 0 || bestKm > MaxKm {
		return Place{}, false
	}
	// A nearest place with no population listed (some GeoNames entries) counts
	// as small, so a city whose reach covers the point wins.
	if city >= 0 && x.places[city].pop >= bigger*x.places[best].pop {
		best, bestKm = city, cityDist
	}
	p := x.places[best]
	region := p.region
	if region == p.name {
		region = ""
	}
	within := bestKm < 1 || bestKm <= cityKm(p.pop)
	return Place{Name: p.name, Region: region, Country: x.countries[p.cc], Km: bestKm, Within: within}, true
}
