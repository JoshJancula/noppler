package geocode

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

const monumentCircle = `{"type":"FeatureCollection","features":[{"type":"Feature","properties":{"type":"house","housenumber":"1","name":"Soldiers and Sailors Monument","street":"Monument Circle","city":"Indianapolis","county":"Marion","state":"IN","country":"United States","postcode":"46204","countrycode":"US"}}]}`

func TestLookup(t *testing.T) {
	var hits atomic.Int32
	var gotQuery, gotAgent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		gotQuery, gotAgent = r.URL.RawQuery, r.UserAgent()
		_, _ = w.Write([]byte(monumentCircle))
	}))
	defer srv.Close()
	c := New("Noppler/test")
	c.Endpoint = srv.URL
	a, err := c.Lookup(context.Background(), 39.7684, -86.1581)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"1 Monument Circle", "Indianapolis, IN 46204", "United States"}
	if !reflect.DeepEqual(a.Lines, want) {
		t.Errorf("lines %q, want %q", a.Lines, want)
	}
	if gotQuery != "lat=39.768400&limit=1&lon=-86.158100" || gotAgent != "Noppler/test" {
		t.Errorf("query %q agent %q", gotQuery, gotAgent)
	}
	if _, err := c.Lookup(context.Background(), 39.7684, -86.1581); err != nil || hits.Load() != 1 {
		t.Errorf("a second lookup of the same position went out again (%d requests, %v)", hits.Load(), err)
	}
}

func TestLookupFailures(t *testing.T) {
	for _, c := range []struct {
		name   string
		status int
		body   string
		notFnd bool
	}{
		{"server error", 500, "", false},
		{"not json", 200, "<html>", false},
		{"nothing near", 200, `{"features":[]}`, true},
		{"no usable fields", 200, `{"features":[{"properties":{"name":"Sea"}}]}`, true},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(c.status)
			_, _ = w.Write([]byte(c.body))
		}))
		var hits atomic.Int32
		srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.WriteHeader(c.status)
			_, _ = w.Write([]byte(c.body))
		})
		cl := New("t")
		cl.Endpoint = srv.URL
		_, err := cl.Lookup(context.Background(), 1, 2)
		if err == nil || errors.Is(err, ErrNotFound) != c.notFnd {
			t.Errorf("%s: %v", c.name, err)
		}
		if _, err := cl.Lookup(context.Background(), 1, 2); c.notFnd && (!errors.Is(err, ErrNotFound) || hits.Load() != 1) {
			t.Errorf("%s: asked again (%d requests, %v)", c.name, hits.Load(), err)
		}
		srv.Close()
	}
	cl := New("t")
	cl.Endpoint = "http://127.0.0.1:1"
	_, err := cl.Lookup(context.Background(), 12.345678, 98.765432)
	if err == nil || strings.Contains(err.Error(), "12.3") {
		t.Errorf("a failed request leaked the position: %v", err)
	}
	redir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.1:1/elsewhere?"+r.URL.RawQuery, http.StatusFound)
	}))
	defer redir.Close()
	cl.Endpoint = redir.URL
	if _, err := cl.Lookup(context.Background(), 1, 2); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("a redirect was followed: %v", err)
	}
	if _, err := cl.Lookup(context.Background(), 91, 0); err == nil {
		t.Error("looked up an impossible position")
	}
}

func TestAddressLines(t *testing.T) {
	for _, c := range []struct {
		p    properties
		want []string
	}{
		{properties{HouseNumber: "5", Street: "Hauptstraße", City: "Berlin", State: "Berlin", Postcode: "10115", Country: "Deutschland", CountryCode: "DE"},
			[]string{"Hauptstraße 5", "10115 Berlin", "Deutschland"}},
		{properties{HouseNumber: "5", Street: "Avenue Anatole France", City: "Paris", State: "Île-de-France", Postcode: "75007", Country: "France", CountryCode: "FR"},
			[]string{"5 Avenue Anatole France", "75007 Paris, Île-de-France", "France"}},
		{properties{Street: "Bennelong Point", Locality: "Sydney", State: "New South Wales", Postcode: "2000", Country: "Australia", CountryCode: "AU"},
			[]string{"Bennelong Point", "Sydney, New South Wales 2000", "Australia"}},
		{properties{District: "Somewhere", Country: "Iceland", CountryCode: "IS"},
			[]string{"Somewhere", "Iceland"}},
	} {
		if got := c.p.address().Lines; !reflect.DeepEqual(got, c.want) {
			t.Errorf("%+v: %q, want %q", c.p, got, c.want)
		}
	}
}
