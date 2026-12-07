//go:build ignore

// gen writes places.tsv.gz and countries.tsv from GeoNames dumps.
//
//	go run internal/places/gen.go <dir>
//
// <dir> holds cities500.txt (unzipped), admin1CodesASCII.txt and
// countryInfo.txt from https://download.geonames.org/export/dump/. Record the
// files' date and checksums in NOTICE when regenerating.
package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// keep are the populated-place feature codes worth naming. Sections of a
// city (PPLX, such as "Paris 16 Passy"), and abandoned, historical or
// destroyed places are left out.
var keep = map[string]bool{
	"PPL": true, "PPLA": true, "PPLA2": true, "PPLA3": true, "PPLA4": true, "PPLA5": true,
	"PPLC": true, "PPLG": true, "PPLL": true, "PPLS": true, "PPLF": true, "PPLR": true, "STLMT": true,
}

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: go run internal/places/gen.go <geonames-dir>")
	}
	dir := os.Args[1]
	admin := map[string]string{}
	eachLine(filepath.Join(dir, "admin1CodesASCII.txt"), func(f []string) {
		if len(f) >= 2 {
			admin[f[0]] = f[1]
		}
	})
	var countries []string
	eachLine(filepath.Join(dir, "countryInfo.txt"), func(f []string) {
		if len(f) >= 5 && !strings.HasPrefix(f[0], "#") {
			countries = append(countries, f[0]+"\t"+f[4])
		}
	})
	slices.Sort(countries)
	type city struct {
		name, cc, admin string
		lat, lon        float64
		pop             int
	}
	var all []city
	eachLine(filepath.Join(dir, "cities500.txt"), func(f []string) {
		if len(f) < 15 || !keep[f[7]] {
			return
		}
		lat, err1 := strconv.ParseFloat(f[4], 64)
		lon, err2 := strconv.ParseFloat(f[5], 64)
		if err1 != nil || err2 != nil || strings.ContainsAny(f[1], "\t\n") {
			return
		}
		pop, _ := strconv.Atoi(f[14])
		all = append(all, city{f[1], f[8], admin[f[8]+"."+f[10]], lat, lon, pop})
	})
	// Some cities' districts are listed as towns named after the city and a
	// number ("Paris 16 Passy", "Lyon 03"). Leave them out when the city
	// itself is near, so a point there is named after the city.
	byName := map[string][]city{}
	for _, c := range all {
		byName[c.cc+"\x00"+c.name] = append(byName[c.cc+"\x00"+c.name], c)
	}
	district := regexp.MustCompile(`^(.+?) \d{1,2}(?:e|er)?\b`)
	var rows []string
	dropped := 0
	for _, c := range all {
		if m := district.FindStringSubmatch(c.name); m != nil {
			near := false
			for _, p := range byName[c.cc+"\x00"+m[1]] {
				near = near || math.Hypot(p.lat-c.lat, (p.lon-c.lon)*math.Cos(c.lat*math.Pi/180))*111 < 20
			}
			if near {
				dropped++
				continue
			}
		}
		rows = append(rows, fmt.Sprintf("%s\t%d\t%d\t%s\t%s\t%d", c.name,
			int(math.Round(c.lat*1e4)), int(math.Round(c.lon*1e4)), c.cc, c.admin, c.pop))
	}
	fmt.Printf("dropped %d city districts\n", dropped)
	slices.Sort(rows)
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	_, err := zw.Write([]byte(strings.Join(rows, "\n") + "\n"))
	must(err)
	must(zw.Close())
	must(os.WriteFile("internal/places/places.tsv.gz", buf.Bytes(), 0o644))
	must(os.WriteFile("internal/places/countries.tsv", []byte(strings.Join(countries, "\n")+"\n"), 0o644))
	fmt.Printf("%d places (%d bytes gzipped), %d countries\n", len(rows), buf.Len(), len(countries))
}

func eachLine(path string, fn func([]string)) {
	f, err := os.Open(path)
	must(err)
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		fn(strings.Split(sc.Text(), "\t"))
	}
	must(sc.Err())
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
