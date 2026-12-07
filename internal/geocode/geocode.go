// Package geocode looks up the street address at a position online, through
// Photon (https://photon.komoot.io/), which serves OpenStreetMap data. It
// sends the exact position to that service, so callers must only use it when
// the user asks, after telling them so. Positions and addresses are never
// logged.
package geocode

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// DefaultEndpoint is Photon's public reverse geocoder. The operators can ask
// apps to move elsewhere, so it is one value a release can change.
const DefaultEndpoint = "https://photon.komoot.io/reverse"

// Address is the nearest address OpenStreetMap knows to a position, as
// lines for an envelope: street, town, country. Any line can be missing.
type Address struct {
	Lines []string
}

// ErrNotFound means the service answered but knows no address near the
// position.
var ErrNotFound = errors.New("geocode: no address found")

// Client looks up addresses and remembers them, so asking again for the
// same position sends nothing.
type Client struct {
	Endpoint  string
	UserAgent string
	HTTP      *http.Client

	mu    sync.Mutex
	cache map[[2]int64]Address
}

// New returns a client for DefaultEndpoint.
func New(userAgent string) *Client {
	return &Client{Endpoint: DefaultEndpoint, UserAgent: userAgent, HTTP: &http.Client{
		Timeout: 15 * time.Second,
		// A redirect would carry the position to a host the user wasn't told about.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// Lookup returns the address nearest lat, lon.
func (c *Client) Lookup(ctx context.Context, lat, lon float64) (Address, error) {
	if math.IsNaN(lat) || math.IsNaN(lon) || math.Abs(lat) > 90 || math.Abs(lon) > 180 {
		return Address{}, fmt.Errorf("geocode: position out of range")
	}
	key := [2]int64{int64(math.Round(lat * 1e6)), int64(math.Round(lon * 1e6))}
	c.mu.Lock()
	a, ok := c.cache[key]
	c.mu.Unlock()
	if ok {
		return found(a)
	}
	q := url.Values{}
	q.Set("lat", fmt.Sprintf("%.6f", lat))
	q.Set("lon", fmt.Sprintf("%.6f", lon))
	q.Set("limit", "1")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Endpoint+"?"+q.Encode(), nil)
	if err != nil {
		// The error text holds the URL, and so the position; keep it out.
		return Address{}, errors.New("geocode: bad request")
	}
	req.Header.Set("User-Agent", c.UserAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return Address{}, errors.New("geocode: request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Address{}, fmt.Errorf("geocode: status %d", resp.StatusCode)
	}
	var body struct {
		Features []struct {
			Properties properties `json:"properties"`
		} `json:"features"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 1<<20)).Decode(&body); err != nil {
		return Address{}, errors.New("geocode: unreadable answer")
	}
	if len(body.Features) > 0 {
		a = body.Features[0].Properties.address()
	}
	// Not found is remembered too, so a position is never sent twice.
	c.mu.Lock()
	if c.cache == nil {
		c.cache = map[[2]int64]Address{}
	}
	c.cache[key] = a
	c.mu.Unlock()
	return found(a)
}

func found(a Address) (Address, error) {
	if len(a.Lines) == 0 {
		return Address{}, ErrNotFound
	}
	return a, nil
}

type properties struct {
	HouseNumber string `json:"housenumber"`
	Street      string `json:"street"`
	Locality    string `json:"locality"`
	District    string `json:"district"`
	City        string `json:"city"`
	State       string `json:"state"`
	Postcode    string `json:"postcode"`
	Country     string `json:"country"`
	CountryCode string `json:"countrycode"`
}

// numberFirst are countries whose addresses put the house number before the
// street ("1 Monument Circle"); elsewhere it follows ("Hauptstraße 5").
var numberFirst = map[string]bool{
	"US": true, "CA": true, "GB": true, "IE": true, "AU": true, "NZ": true, "FR": true,
	"LU": true, "IN": true, "ZA": true, "PH": true, "SG": true, "MY": true, "IL": true,
}

// postcodeAfterRegion are countries that write "Town, Region Postcode";
// elsewhere it is "Postcode Town".
var postcodeAfterRegion = map[string]bool{"US": true, "CA": true, "AU": true}

// address turns Photon's fields into envelope lines. The POI name is left
// out: Photon matches the nearest feature, which can be a neighbour's shop.
func (p properties) address() Address {
	var lines []string
	street := p.Street
	if street != "" && p.HouseNumber != "" {
		if numberFirst[strings.ToUpper(p.CountryCode)] {
			street = p.HouseNumber + " " + street
		} else {
			street = street + " " + p.HouseNumber
		}
	}
	if street != "" {
		lines = append(lines, street)
	}
	town := p.City
	if town == "" {
		town = cmp.Or(p.Locality, p.District)
	}
	var townLine string
	if postcodeAfterRegion[strings.ToUpper(p.CountryCode)] {
		townLine = join(", ", town, strings.TrimSpace(p.State+" "+p.Postcode))
	} else {
		townLine = strings.TrimSpace(p.Postcode + " " + town)
		if p.State != "" && p.State != town {
			townLine = join(", ", townLine, p.State)
		}
	}
	if townLine != "" {
		lines = append(lines, townLine)
	}
	if p.Country != "" {
		lines = append(lines, p.Country)
	}
	return Address{Lines: lines}
}

func join(sep string, parts ...string) string {
	var out []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, sep)
}
