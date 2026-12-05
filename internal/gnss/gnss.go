// Package gnss reads the device's GPS fix and computes great-circle distance,
// the inputs for distance-aware topology decisions. It does not drive the GPS
// hardware: on the target a vendor daemon (/usr/sbin/gps) owns the UART and
// parses NMEA, publishing the current fix to a text file; gnss consumes that
// file. This keeps wmeshd off the UART (two readers corrupt a tty) while still
// being low-level in the sense that matters — no gpsd, no library, just the
// parsed fix and haversine. It is pure Go and unit-tested without hardware.
package gnss

import (
	"errors"
	"math"
	"os"
	"strconv"
	"strings"
	"time"
)

// maxFixAge bounds how old the published fix may be and still count as valid:
// a file older than this is not a recent position and must not drive topology.
// The vendor daemon may leave its no-fix file unchanged while still running.
const maxFixAge = 5 * time.Second

// Fix is a GPS position. Present reports whether GPS hardware/daemon is there at
// all (the file exists and is fresh); Valid additionally requires a matching,
// checksummed GGA with quality code 1..5, satellites and HDOP. Some receivers
// can still report dead reckoning under quality 1, so Valid is not proof of
// satellite-only positioning or a horizontal error bound. Lat/Lon are degrees.
type Fix struct {
	Lat, Lon float64
	AltM     float64
	// HDOP is dimensionless geometry dilution, not an error radius in metres.
	// Zero means the receiver did not provide a usable value.
	HDOP         float64
	Satellites   uint8
	Quality      uint8
	QualityKnown bool // true only when a checksummed GGA quality field parsed
	Present      bool
	Valid        bool
	Age          time.Duration
}

// ErrNoFile is returned when the vendor fix file is absent (no GPS subsystem).
var ErrNoFile = errors.New("gnss: vendor fix file not found")

// ReadVendorFix parses the vendor gps daemon's published fix file, whose parsed
// line reads "latitude=<v>, longitude=<v>, altitude=<v>" with "NA"/empty when
// there is no lock. Present is set when the file exists and is fresh. Valid
// additionally requires a checksummed GGA fix with quality 1..5, satellites and
// usable HDOP that agrees with the parsed coordinates. A coordinate-only file
// is not qualified for distance or topology decisions.
func ReadVendorFix(path string) (Fix, error) {
	info, err := os.Stat(path)
	if err != nil {
		return Fix{}, ErrNoFile
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return Fix{}, err
	}
	var f Fix
	f.Age = time.Since(info.ModTime())
	f.Present = f.Age >= 0 && f.Age <= maxFixAge
	fields := parseKV(string(b))
	lat, latOK := parseCoord(fields["latitude"])
	lon, lonOK := parseCoord(fields["longitude"])
	alt, _ := parseCoord(fields["altitude"])
	f.Lat, f.Lon, f.AltM = lat, lon, alt
	gga := parseGGA(string(b))
	f.Quality, f.Satellites, f.HDOP, f.QualityKnown = gga.Quality, gga.Satellites, gga.HDOP, gga.QualityKnown
	f.Valid = f.Present && latOK && lonOK && lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180 &&
		gga.QualityKnown && gga.Quality >= 1 && gga.Quality <= 5 && gga.Satellites != 0 && gga.HDOP > 0 && gga.HasCoord &&
		math.Abs(f.Lat-gga.Lat) <= 1e-5 && math.Abs(f.Lon-gga.Lon) <= 1e-5
	return f, nil
}

type ggaData struct {
	Quality, Satellites           uint8
	HDOP, Lat, Lon                float64
	HasCoord, Found, QualityKnown bool
}

// parseGGA reads the receiver's NMEA GGA echo. HDOP is field eight; it is
// accepted only with a nonzero fix quality and at least one satellite.
func parseGGA(s string) ggaData {
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "$") {
			continue
		}
		parts := strings.Split(line, ",")
		if len(parts) < 9 || !strings.HasSuffix(parts[0], "GGA") {
			continue
		}
		g := ggaData{Found: true}
		if !nmeaChecksumOK(line) {
			return g
		}
		q, qerr := strconv.ParseUint(parts[6], 10, 8)
		n, nerr := strconv.ParseUint(parts[7], 10, 8)
		if qerr != nil || nerr != nil {
			return g
		}
		g.Quality, g.Satellites = uint8(q), uint8(n)
		g.QualityKnown = true
		lat, latOK := parseNMEACoord(parts[2], parts[3], true)
		lon, lonOK := parseNMEACoord(parts[4], parts[5], false)
		g.Lat, g.Lon, g.HasCoord = lat, lon, latOK && lonOK
		if g.Quality > 0 && g.Satellites > 0 {
			if v, err := strconv.ParseFloat(parts[8], 64); err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) && v > 0 && v < 99.99 {
				g.HDOP = v
			}
		}
		return g
	}
	return ggaData{}
}

func parseNMEACoord(raw, hemisphere string, latitude bool) (float64, bool) {
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0, false
	}
	degrees := math.Floor(v / 100)
	minutes := v - degrees*100
	if minutes < 0 || minutes >= 60 {
		return 0, false
	}
	coord := degrees + minutes/60
	if latitude {
		if coord > 90 {
			return 0, false
		}
		switch hemisphere {
		case "N":
		case "S":
			coord = -coord
		default:
			return 0, false
		}
	} else {
		if coord > 180 {
			return 0, false
		}
		switch hemisphere {
		case "E":
		case "W":
			coord = -coord
		default:
			return 0, false
		}
	}
	return coord, true
}

func nmeaChecksumOK(line string) bool {
	end := strings.IndexByte(line, '*')
	if end < 0 || end+3 != len(line) {
		return false
	}
	want, err := strconv.ParseUint(line[end+1:], 16, 8)
	if err != nil {
		return false
	}
	var got byte
	for i := 1; i < end; i++ {
		got ^= line[i]
	}
	return got == byte(want)
}

// parseKV collects key=value pairs from the "latitude=..., longitude=..." line,
// tolerating the raw NMEA lines (which contain no '=' in key position we read).
func parseKV(s string) map[string]string {
	out := make(map[string]string, 3)
	for _, line := range strings.Split(s, "\n") {
		for _, tok := range strings.Split(line, ",") {
			tok = strings.TrimSpace(tok)
			eq := strings.IndexByte(tok, '=')
			if eq <= 0 {
				continue
			}
			key := strings.TrimSpace(tok[:eq])
			val := strings.TrimSpace(tok[eq+1:])
			if key == "latitude" || key == "longitude" || key == "altitude" {
				out[key] = val
			}
		}
	}
	return out
}

// parseCoord parses a coordinate value, treating "NA"/""/non-numeric as absent.
func parseCoord(s string) (float64, bool) {
	if s == "" || strings.EqualFold(s, "NA") {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

const earthRadiusM = 6371000.0

// Distance returns the great-circle distance in metres between two fixes using
// the haversine formula. It returns 0 if either fix is not Valid.
func Distance(a, b Fix) float64 {
	if !a.Valid || !b.Valid {
		return 0
	}
	φ1 := a.Lat * math.Pi / 180
	φ2 := b.Lat * math.Pi / 180
	dφ := (b.Lat - a.Lat) * math.Pi / 180
	dλ := (b.Lon - a.Lon) * math.Pi / 180
	h := math.Sin(dφ/2)*math.Sin(dφ/2) +
		math.Cos(φ1)*math.Cos(φ2)*math.Sin(dλ/2)*math.Sin(dλ/2)
	return 2 * earthRadiusM * math.Asin(math.Min(1, math.Sqrt(h)))
}
