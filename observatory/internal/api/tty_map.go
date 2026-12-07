package api

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/wire"
)

// Simplified continent and major island polygons (lon, lat degrees) for the
// terminal Braille map so earth geometry + the live solar terminator render
// cleanly with zero external shapefile dependencies.
var worldPolygons = [][][2]float64{
	// North America
	{{-168, 65}, {-156, 71}, {-135, 70}, {-120, 74}, {-95, 72}, {-80, 62}, {-64, 60}, {-53, 47}, {-66, 44}, {-75, 35}, {-81, 25}, {-90, 29}, {-97, 26}, {-90, 20}, {-83, 10}, {-78, 8}, {-85, 11}, {-93, 15}, {-105, 20}, {-113, 30}, {-117, 32}, {-124, 41}, {-125, 49}, {-136, 58}, {-152, 60}, {-163, 55}, {-166, 60}},
	// Greenland
	{{-56, 60}, {-42, 60}, {-22, 70}, {-18, 81}, {-45, 83}, {-68, 78}, {-54, 68}},
	// South America
	{{-78, 9}, {-71, 12}, {-62, 10}, {-50, 1}, {-35, -6}, {-38, -14}, {-41, -22}, {-52, -33}, {-65, -42}, {-67, -55}, {-74, -52}, {-73, -40}, {-70, -18}, {-81, -5}, {-79, 2}},
	// UK & Ireland
	{{-10, 52}, {-6, 55}, {-5, 58}, {-2, 58}, {1, 52}, {-5, 50}},
	// Europe
	{{-9, 37}, {-9, 43}, {-2, 43}, {-4, 48}, {2, 51}, {8, 54}, {10, 57}, {5, 61}, {16, 69}, {28, 71}, {44, 68}, {58, 68}, {60, 52}, {45, 44}, {38, 45}, {28, 41}, {23, 37}, {18, 40}, {14, 45}, {12, 42}, {16, 38}, {9, 44}, {3, 43}, {0, 38}, {-5, 36}},
	// Africa
	{{-17, 15}, {-13, 28}, {-6, 36}, {10, 37}, {12, 33}, {25, 32}, {33, 31}, {43, 12}, {51, 12}, {41, -2}, {40, -15}, {33, -26}, {20, -35}, {15, -26}, {12, -12}, {9, 4}, {3, 6}, {-8, 4}, {-16, 11}},
	// Madagascar
	{{44, -25}, {49, -12}, {50, -18}, {47, -25}},
	// Eurasia / Asia
	{{36, 36}, {35, 31}, {43, 13}, {59, 22}, {56, 26}, {68, 24}, {77, 8}, {81, 16}, {90, 22}, {98, 16}, {104, 2}, {104, 10}, {109, 13}, {106, 21}, {121, 24}, {122, 31}, {118, 39}, {127, 35}, {129, 41}, {141, 53}, {136, 60}, {162, 60}, {178, 66}, {160, 70}, {135, 72}, {104, 77}, {72, 72}, {60, 68}, {60, 52}, {48, 42}, {40, 42}},
	// Japan
	{{130, 32}, {136, 34}, {141, 38}, {145, 44}, {140, 42}, {135, 35}},
	// Indonesia / Borneo / Sumatra
	{{95, 5}, {105, -6}, {104, -1}},
	{{109, 2}, {117, 5}, {117, -3}, {111, -3}},
	{{114, -7}, {126, -8}, {122, -6}},
	// New Guinea
	{{132, -2}, {148, -9}, {142, -3}},
	// Australia
	{{114, -22}, {122, -17}, {130, -12}, {136, -12}, {142, -11}, {153, -27}, {150, -37}, {140, -38}, {131, -32}, {115, -34}, {114, -27}},
	// New Zealand
	{{167, -46}, {178, -37}, {174, -41}},
}

func pointInPoly(lon, lat float64, poly [][2]float64) bool {
	inside := false
	j := len(poly) - 1
	for i := range poly {
		xi, yi := poly[i][0], poly[i][1]
		xj, yj := poly[j][0], poly[j][1]
		if ((yi > lat) != (yj > lat)) && (lon < (xj-xi)*(lat-yi)/(yj-yi)+xi) {
			inside = !inside
		}
		j = i
	}
	return inside
}

func isLand(lon, lat float64) bool {
	for _, poly := range worldPolygons {
		if pointInPoly(lon, lat, poly) {
			return true
		}
	}
	return false
}

// subsolar returns the approximate subsolar (lat, lon) in degrees for UTC time t.
func subsolar(t time.Time) (lat, lon float64) {
	u := t.UTC()
	dayOfYear := float64(u.YearDay())
	hours := float64(u.Hour()) + float64(u.Minute())/60.0 + float64(u.Second())/3600.0
	gamma := (2 * math.Pi / 365.0) * (dayOfYear - 1 + (hours-12)/24.0)
	declRad := 0.006918 - 0.399912*math.Cos(gamma) + 0.070257*math.Sin(gamma) -
		0.006758*math.Cos(2*gamma) + 0.000907*math.Sin(2*gamma) -
		0.002697*math.Cos(3*gamma) + 0.00148*math.Sin(3*gamma)
	eqTimeMin := 229.18 * (0.000075 + 0.001868*math.Cos(gamma) - 0.032077*math.Sin(gamma) -
		0.014615*math.Cos(2*gamma) - 0.04089*math.Sin(2*gamma))
	lat = declRad * 180 / math.Pi
	// Solar noon moves 15 deg westward per hour from Greenwich (eqTime adjusted).
	lon = -(hours-12)*15.0 - eqTimeMin*0.25
	for lon > 180 {
		lon -= 360
	}
	for lon < -180 {
		lon += 360
	}
	return lat, lon
}

func solarCosZenith(lat, lon, subLat, subLon float64) float64 {
	toRad := math.Pi / 180
	latR, lonR := lat*toRad, lon*toRad
	sLatR, sLonR := subLat*toRad, subLon*toRad
	return math.Sin(latR)*math.Sin(sLatR) + math.Cos(latR)*math.Cos(sLatR)*math.Cos(lonR-sLonR)
}

func renderBrailleWorldMap(cities []struct {
	lat, lon float64
	count    int64
}, at time.Time, cols, rows int, st ansiStyle) ([]string, float64, float64) {
	c := newBraille(cols, rows)
	subLat, subLon := subsolar(at)
	wpx := cols * 2
	hpx := rows * 4
	for py := 0; py < hpx; py++ {
		lat := 82.0 - (float64(py)/float64(max(1, hpx-1)))*140.0 // 82N .. 58S
		for px := 0; px < wpx; px++ {
			lon := -180.0 + (float64(px)/float64(max(1, wpx-1)))*360.0
			cosZ := solarCosZenith(lat, lon, subLat, subLon)
			if isLand(lon, lat) {
				if cosZ >= 0 {
					c.set(px, py, 2) // sunlit land: blue
				} else {
					c.set(px, py, 1) // night land: muted/ink
				}
			} else if math.Abs(cosZ) < 0.045 && (px+py)%2 == 0 {
				c.set(px, py, 1) // subtle solar terminator curve over oceans
			}
		}
	}
	// Highlight busiest DHT city clusters in rust.
	for i := 0; i < len(cities) && i < 60; i++ {
		ct := cities[i]
		px := int(math.Round(((ct.lon + 180.0) / 360.0) * float64(wpx-1)))
		py := int(math.Round(((82.0 - ct.lat) / 140.0) * float64(hpx-1)))
		for dy := -1; dy <= 1; dy++ {
			for dx := -1; dx <= 1; dx++ {
				if dx*dx+dy*dy <= 1 {
					c.set(px+dx, py+dy, 3)
				}
			}
		}
	}
	lines := c.renderLines(st)
	// Place subsolar indicator character directly when inside canvas.
	sx := min(max(int(math.Round(((subLon+180.0)/360.0)*float64(cols-1))), 0), cols-1)
	sy := min(max(int(math.Round(((82.0-subLat)/140.0)*float64(rows-1))), 0), rows-1)
	runes := []rune(lines[sy])
	if sx >= 0 && sx < len(runes) && st.Reset == "" {
		runes[sx] = '*'
		lines[sy] = string(runes)
	}
	return lines, subLat, subLon
}

func (s *Server) handleTerminalMap(w http.ResponseWriter, r *http.Request) {
	width, ok := parseTermWidth(r, 80)
	if !ok {
		bad(w, "width must be 40-200")
		return
	}
	st := paletteFor(r)
	plain := isPlainReq(r)
	s.writeCachedTTY(w, r, s.term, fmt.Sprintf("map:%d:%t", width, plain), "public, max-age=10", func(ctx context.Context) (string, error) {
		var co wire.Countries
		if src, ok := s.live.(interface{ CountriesJSON() []byte }); ok {
			_ = json.Unmarshal(src.CountriesJSON(), &co)
		}
		var cities []struct {
			lat, lon float64
			count    int64
		}
		if raw, err := s.latestSnapshotRaw(ctx); err == nil && len(raw) > 0 {
			var snap struct {
				Cities []struct {
					Lat   float64 `json:"lat"`
					Lon   float64 `json:"lon"`
					Count int64   `json:"count"`
				} `json:"cities"`
			}
			if json.Unmarshal(raw, &snap) == nil {
				for _, c := range snap.Cities {
					if c.Lat != 0 || c.Lon != 0 {
						cities = append(cities, struct {
							lat, lon float64
							count    int64
						}{c.Lat, c.Lon, c.Count})
					}
				}
			}
		}
		cols := min(72, width-4)
		lines, subLat, subLon := renderBrailleWorldMap(cities, time.Now(), cols, 20, st)
		ns := "N"
		if subLat < 0 {
			ns = "S"
		}
		ew := "E"
		if subLon < 0 {
			ew = "W"
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%s%sWORLD MAP + REAL-TIME SOLAR TERMINATOR%s  ·  Solar noon %.0f°%s %.0f°%s · %s\n",
			st.Bold, st.Blue, st.Reset, math.Abs(subLat), ns, math.Abs(subLon), ew, utcStamp(time.Now()))
		fmt.Fprintf(&b, "╭%s╮\n", strings.Repeat("─", cols))
		for _, l := range lines {
			fmt.Fprintf(&b, "│%s│\n", l)
		}
		fmt.Fprintf(&b, "╰%s╯\n", strings.Repeat("─", cols))
		fmt.Fprintf(&b, "  %sBlue%s = sunlit land · %sDim%s = night hemisphere · %sRust%s = dense DHT cities · … = terminator\n",
			st.Blue, st.Reset, st.Dim, st.Reset, st.Rust, st.Reset)
		if len(co.Countries) > 0 {
			parts := make([]string, 0, 5)
			tot := max(int64(1), co.Total)
			for i := 0; i < len(co.Countries) && i < 5; i++ {
				c := co.Countries[i]
				parts = append(parts, fmt.Sprintf("%s %s (%.0f%%)", sanitizeTTY(c.Key), formatCompactCount(float64(c.Count)), 100*float64(c.Count)/float64(tot)))
			}
			fmt.Fprintf(&b, "  Top: %s\n", strings.Join(parts, " · "))
		}
		return b.String(), nil
	})
}
