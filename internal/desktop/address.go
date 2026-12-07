package desktop

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"math"
	"time"

	"github.com/JoshJancula/noppler/internal/geocode"
)

// addressLooker finds the address at a position; *geocode.Client in the
// app, a fake in tests.
type addressLooker interface {
	Lookup(ctx context.Context, lat, lon float64) (geocode.Address, error)
}

// AddressDTO is the nearest address to a position, as envelope lines.
// Found is false when the service knows none nearby.
type AddressDTO struct {
	Found bool
	Lines []string
}

// LookupAddress asks Photon (OpenStreetMap data) for the address at lat,
// lon. It sends the exact position over the network, so the UI calls it
// only when the user clicks for it, after saying so. Neither the position
// nor the address is logged.
func (s *Service) LookupAddress(lat, lon float64) (AddressDTO, error) {
	if math.IsNaN(lat) || math.IsNaN(lon) || math.Abs(lat) > 90 || math.Abs(lon) > 180 {
		return AddressDTO{}, s.errorf("error.map_position")
	}
	s.mu.Lock()
	if s.addresses == nil {
		s.addresses = geocode.New("Noppler/" + cmp.Or(s.deps.Version, "dev") + " (+https://github.com/JoshJancula/noppler)")
	}
	look := s.addresses
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(s.ctx(), 20*time.Second)
	defer cancel()
	a, err := look.Lookup(ctx, lat, lon)
	slog.Info("address lookup", "found", err == nil)
	if errors.Is(err, geocode.ErrNotFound) {
		return AddressDTO{}, nil
	}
	if err != nil {
		slog.Warn("address lookup failed", "err", err)
		return AddressDTO{}, s.errorf("error.address_lookup")
	}
	return AddressDTO{Found: true, Lines: a.Lines}, nil
}
