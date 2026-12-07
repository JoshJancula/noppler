package desktop

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/JoshJancula/noppler/internal/geocode"
)

type fakeAddresses struct {
	addr geocode.Address
	err  error
	got  [][2]float64
}

func (f *fakeAddresses) Lookup(_ context.Context, lat, lon float64) (geocode.Address, error) {
	f.got = append(f.got, [2]float64{lat, lon})
	return f.addr, f.err
}

func TestLookupAddress(t *testing.T) {
	s := New(Dependencies{Getenv: func(string) string { return "" }})
	f := &fakeAddresses{addr: geocode.Address{Lines: []string{"1 Monument Circle", "Indianapolis, IN 46204", "United States"}}}
	s.addresses = f
	got, err := s.LookupAddress(39.7684, -86.1581)
	if err != nil || !got.Found || !reflect.DeepEqual(got.Lines, f.addr.Lines) {
		t.Fatalf("%+v %v", got, err)
	}
	if !reflect.DeepEqual(f.got, [][2]float64{{39.7684, -86.1581}}) {
		t.Errorf("looked up %v", f.got)
	}

	f.err = geocode.ErrNotFound
	if got, err := s.LookupAddress(1, 2); err != nil || got.Found {
		t.Errorf("nothing nearby: %+v %v", got, err)
	}
	f.err = errors.New("geocode: request failed")
	if _, err := s.LookupAddress(1, 2); err == nil {
		t.Error("a failed lookup was not reported")
	}
	n := len(f.got)
	if _, err := s.LookupAddress(95, 0); err == nil || len(f.got) != n {
		t.Error("an impossible position was sent")
	}
}
