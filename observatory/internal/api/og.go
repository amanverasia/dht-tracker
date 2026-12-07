package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/wire"
)

const (
	ogWidth  = 1200
	ogHeight = 630
	ogTTL    = 5 * time.Minute
)

var (
	ogColBg    = color.RGBA{R: 0xf4, G: 0xf1, B: 0xea, A: 0xff}
	ogColPaper = color.RGBA{R: 0xfa, G: 0xf8, B: 0xf3, A: 0xff}
	ogColHair  = color.RGBA{R: 0xd8, G: 0xd2, B: 0xc4, A: 0xff}
	ogColInk   = color.RGBA{R: 0x1c, G: 0x1b, B: 0x19, A: 0xff}
	ogColMuted = color.RGBA{R: 0x6b, G: 0x66, B: 0x5c, A: 0xff}
	ogColBlue  = color.RGBA{R: 0x2b, G: 0x4c, B: 0x7e, A: 0xff}
	ogColRust  = color.RGBA{R: 0xc2, G: 0x41, B: 0x0c, A: 0xff}
)

type ogSnapshot struct {
	Frame     wire.Frame
	Countries []wire.CountryInfo
	Weather   string
	StampUTC  string
}

func (s *Server) collectOGSnapshot() ogSnapshot {
	snap := ogSnapshot{StampUTC: time.Now().UTC().Format("15:04") + " UTC"}
	if s.live != nil {
		_ = json.Unmarshal(s.live.LiveLiteJSON(), &snap.Frame)
		if cs, ok := s.live.(interface{ CountriesJSON() []byte }); ok {
			var cw wire.Countries
			if json.Unmarshal(cs.CountriesJSON(), &cw) == nil {
				snap.Countries = cw.Countries
			}
		}
		if ks, ok := s.live.(interface{ KeyspaceJSON() []byte }); ok {
			var kw wire.Keyspace
			if json.Unmarshal(ks.KeyspaceJSON(), &kw) == nil {
				snap.Weather = kw.Weather
			}
		}
	}
	if len(snap.Frame.Ring.Slices) == 0 {
		snap.Frame.Ring.Slices = make([]int, 360)
	}
	return snap
}

func (s *Server) handleOGPNG(w http.ResponseWriter, r *http.Request) {
	b, err := s.og.getBytes(r.Context(), "png", func(context.Context) ([]byte, error) {
		return renderOGPNG(s.collectOGSnapshot())
	})
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		serverError(w)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.Write(b)
}

func (s *Server) handleOGSVG(w http.ResponseWriter, r *http.Request) {
	b, err := s.og.getBytes(r.Context(), "svg", func(context.Context) ([]byte, error) {
		return renderOGSVG(s.collectOGSnapshot()), nil
	})
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		serverError(w)
		return
	}
	w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.Write(b)
}

func renderOGSVG(snap ogSnapshot) []byte {
	var buf strings.Builder
	kpi := snap.Frame.KPI
	respPct := fmt.Sprintf("%.0f%%", kpi.ResponseRate*100)
	topC := "COLLECTING COUNTRIES"
	if len(snap.Countries) > 0 {
		parts := make([]string, 0, 3)
		for i := 0; i < len(snap.Countries) && i < 3; i++ {
			c := snap.Countries[i]
			parts = append(parts, fmt.Sprintf("%s %s", c.Key, formatCompactCount(float64(c.Count))))
		}
		topC = strings.Join(parts, "  ·  ")
	}

	cx, cy, rBase := 275.0, 315.0, 152.0
	maxAmp := 44.0
	nSlices := len(snap.Frame.Ring.Slices)
	if nSlices == 0 {
		nSlices = 360
	}
	var ringPts strings.Builder
	for i := 0; i < nSlices; i++ {
		ang := -math.Pi/2 + (2*math.Pi*float64(i))/float64(nSlices)
		val := 0.0
		if i < len(snap.Frame.Ring.Slices) {
			val = float64(snap.Frame.Ring.Slices[i]) / 255.0
		}
		rad := rBase + 3 + val*maxAmp
		x := cx + rad*math.Cos(ang)
		y := cy + rad*math.Sin(ang)
		if i == 0 {
			fmt.Fprintf(&ringPts, "M%.1f,%.1f", x, y)
		} else {
			fmt.Fprintf(&ringPts, "L%.1f,%.1f", x, y)
		}
	}
	ringPts.WriteString("Z")

	var sparkBars strings.Builder
	pts := snap.Frame.Spark.Queries
	if len(pts) > 36 {
		pts = pts[len(pts)-36:]
	}
	maxQ := 1.0
	for _, p := range pts {
		if p.V > maxQ {
			maxQ = p.V
		}
	}
	bw := 15.0
	for i, p := range pts {
		bh := math.Max(3.0, (p.V/maxQ)*46.0)
		x := 536.0 + float64(i)*16.0
		y := 520.0 - bh
		fmt.Fprintf(&sparkBars, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="1" fill="#2b4c7e" opacity="0.85"/>`, x, y, bw-3, bh)
	}

	buf.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="1200" height="630" viewBox="0 0 1200 630">`)
	buf.WriteString(`<rect width="1200" height="630" fill="#f4f1ea"/>`)
	buf.WriteString(`<rect x="28" y="28" width="1144" height="574" rx="8" fill="#faf8f3" stroke="#d8d2c4" stroke-width="2"/>`)
	fmt.Fprintf(&buf, `<path d="%s" fill="#1c1b19" fill-opacity="0.9"/>`, ringPts.String())
	fmt.Fprintf(&buf, `<circle cx="%.1f" cy="%.1f" r="%.1f" fill="#faf8f3" stroke="#1c1b19" stroke-width="2"/>`, cx, cy, rBase)
	fmt.Fprintf(&buf, `<text x="%.1f" y="%.1f" text-anchor="middle" font-family="ui-monospace,Menlo,monospace" font-size="14" fill="#6b665c">0x00..</text>`, cx, cy-rBase-maxAmp-16)
	fmt.Fprintf(&buf, `<text x="%.1f" y="%.1f" text-anchor="middle" font-family="ui-monospace,Menlo,monospace" font-size="14" fill="#6b665c">0x80..</text>`, cx, cy+rBase+maxAmp+28)
	buf.WriteString(`<text x="536" y="102" font-family="Georgia,serif" font-size="38" font-weight="600" fill="#1c1b19">Estudely DHT Tracker</text>`)
	buf.WriteString(`<text x="536" y="132" font-family="ui-monospace,Menlo,monospace" font-size="14" letter-spacing="1.5" fill="#6b665c">BITTORRENT MAINLINE DHT · LIVE KEYSPACE TELEMETRY</text>`)

	cards := [][3]string{
		{"ALIVE NODES", formatCompactCount(float64(kpi.NodesAlive)), "#2b4c7e"},
		{"QUERIES / SEC", fmt.Sprintf("%.0f/s", kpi.QueriesPerSec), "#1c1b19"},
		{"48H TORRENTS", formatCompactCount(float64(kpi.TorrentsInWindow)), "#1c1b19"},
		{"INDEXED / RESP", fmt.Sprintf("%s · %s", formatCompactBytes(kpi.BytesIndexed), respPct), "#c2410c"},
	}
	for i, c := range cards {
		col := i % 2
		row := i / 2
		x := 536 + col*300
		y := 168 + row*116
		fmt.Fprintf(&buf, `<rect x="%d" y="%d" width="280" height="98" rx="6" fill="#f4f1ea" stroke="#d8d2c4"/>`, x, y)
		fmt.Fprintf(&buf, `<text x="%d" y="%d" font-family="ui-monospace,Menlo,monospace" font-size="12" letter-spacing="1" fill="#6b665c">%s</text>`, x+18, y+28, html.EscapeString(c[0]))
		fmt.Fprintf(&buf, `<text x="%d" y="%d" font-family="ui-monospace,Menlo,monospace" font-size="28" font-weight="600" fill="%s">%s</text>`, x+18, y+70, c[2], html.EscapeString(c[1]))
	}

	buf.WriteString(`<text x="536" y="458" font-family="ui-monospace,Menlo,monospace" font-size="12" letter-spacing="1" fill="#6b665c">QUERIES / SECOND (2M WINDOW)</text>`)
	buf.WriteString(sparkBars.String())
	fmt.Fprintf(&buf, `<text x="536" y="556" font-family="ui-monospace,Menlo,monospace" font-size="14" fill="#1c1b19">%s</text>`, html.EscapeString(topC))
	fmt.Fprintf(&buf, `<text x="536" y="582" font-family="ui-monospace,Menlo,monospace" font-size="12" fill="#6b665c">dht-tracker.esdy.cc · curl dht-tracker.esdy.cc · %s</text>`, html.EscapeString(snap.StampUTC))
	buf.WriteString(`</svg>`)
	return []byte(buf.String())
}

func renderOGPNG(snap ogSnapshot) ([]byte, error) {
	img := image.NewRGBA(image.Rect(0, 0, ogWidth, ogHeight))
	draw.Draw(img, img.Bounds(), &image.Uniform{C: ogColBg}, image.Point{}, draw.Src)

	// Card panel and hairline border.
	fillRect(img, 28, 28, ogWidth-28, ogHeight-28, ogColPaper)
	strokeRect(img, 28, 28, ogWidth-28, ogHeight-28, 2, ogColHair)

	// Left: live 360-slice Ring.
	cx, cy, rBase := 275.0, 315.0, 148.0
	maxAmp := 44.0
	n := len(snap.Frame.Ring.Slices)
	if n == 0 {
		n = 360
	}
	for i := 0; i < n; i++ {
		ang := -math.Pi/2 + (2*math.Pi*float64(i))/float64(n)
		val := 0.0
		if i < len(snap.Frame.Ring.Slices) {
			val = float64(snap.Frame.Ring.Slices[i]) / 255.0
		}
		outer := rBase + 3 + val*maxAmp
		drawThickLine(img,
			cx+rBase*math.Cos(ang), cy+rBase*math.Sin(ang),
			cx+outer*math.Cos(ang), cy+outer*math.Sin(ang),
			1.6, ogColInk)
	}
	drawCircleStroke(img, cx, cy, rBase, 2, ogColInk)
	for _, tk := range snap.Frame.Ring.Ticks {
		ang := -math.Pi/2 + (2*math.Pi*float64(tk))/360.0
		drawThickLine(img,
			cx+(rBase-2)*math.Cos(ang), cy+(rBase-2)*math.Sin(ang),
			cx+(rBase-16)*math.Cos(ang), cy+(rBase-16)*math.Sin(ang),
			2.0, ogColRust)
	}
	drawBitmapText(img, int(cx)-30, int(cy-rBase-maxAmp)-30, 2, "0X00..", ogColMuted)
	drawBitmapText(img, int(cx)-30, int(cy+rBase+maxAmp)+18, 2, "0X80..", ogColMuted)

	// Right: Header + KPIs + Sparkline + Countries.
	drawBitmapText(img, 536, 70, 4, "ESTUDELY DHT OBSERVATORY", ogColInk)
	drawBitmapText(img, 536, 114, 2, "BITTORRENT MAINLINE DHT - LIVE", ogColMuted)

	kpi := snap.Frame.KPI
	cards := [][3]string{
		{"ALIVE NODES", strings.ToUpper(formatCompactCount(float64(kpi.NodesAlive))), "blue"},
		{"QUERIES / SEC", fmt.Sprintf("%.0F/S", kpi.QueriesPerSec), "ink"},
		{"48H TORRENTS", strings.ToUpper(formatCompactCount(float64(kpi.TorrentsInWindow))), "ink"},
		{"RESPONSE / DATA", fmt.Sprintf("%.0F%% / %s", kpi.ResponseRate*100, strings.ToUpper(formatCompactBytes(kpi.BytesIndexed))), "rust"},
	}
	for i, c := range cards {
		col := i % 2
		row := i / 2
		x0 := 536 + col*300
		y0 := 156 + row*114
		fillRect(img, x0, y0, x0+282, y0+96, ogColBg)
		strokeRect(img, x0, y0, x0+282, y0+96, 1, ogColHair)
		drawBitmapText(img, x0+16, y0+16, 2, c[0], ogColMuted)
		colFG := ogColInk
		if c[2] == "blue" {
			colFG = ogColBlue
		} else if c[2] == "rust" {
			colFG = ogColRust
		}
		drawBitmapText(img, x0+16, y0+48, 3, c[1], colFG)
	}

	drawBitmapText(img, 536, 408, 2, "QUERIES/S - LAST 2 MINUTES", ogColMuted)
	pts := snap.Frame.Spark.Queries
	if len(pts) > 40 {
		pts = pts[len(pts)-40:]
	}
	maxQ := 1.0
	for _, p := range pts {
		if p.V > maxQ {
			maxQ = p.V
		}
	}
	for i, p := range pts {
		bh := int(math.Max(3, (p.V/maxQ)*64))
		x := 536 + i*15
		fillRect(img, x, 496-bh, x+11, 496, ogColBlue)
	}
	drawThickLine(img, 536, 497, 1136, 497, 1, ogColHair)

	topC := "COLLECTING SNAPSHOT DATA"
	if len(snap.Countries) > 0 {
		parts := make([]string, 0, 3)
		for i := 0; i < len(snap.Countries) && i < 3; i++ {
			c := snap.Countries[i]
			parts = append(parts, fmt.Sprintf("%s %s", strings.ToUpper(c.Key), strings.ToUpper(formatCompactCount(float64(c.Count)))))
		}
		topC = "TOP COUNTRIES: " + strings.Join(parts, "  ")
	}
	drawBitmapText(img, 536, 520, 2, topC, ogColInk)
	drawBitmapText(img, 536, 554, 2, "DHT.ESDY.CC   CURL DHT.ESDY.CC   "+strings.ToUpper(snap.StampUTC), ogColMuted)

	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func fillRect(img *image.RGBA, x0, y0, x1, y1 int, c color.RGBA) {
	b := img.Bounds()
	r := image.Rect(max(x0, b.Min.X), max(y0, b.Min.Y), min(x1, b.Max.X), min(y1, b.Max.Y))
	if !r.Empty() {
		draw.Draw(img, r, &image.Uniform{C: c}, image.Point{}, draw.Src)
	}
}

func strokeRect(img *image.RGBA, x0, y0, x1, y1, w int, c color.RGBA) {
	fillRect(img, x0, y0, x1, y0+w, c)
	fillRect(img, x0, y1-w, x1, y1, c)
	fillRect(img, x0, y0, x0+w, y1, c)
	fillRect(img, x1-w, y0, x1, y1, c)
}

func drawCircleStroke(img *image.RGBA, cx, cy, r, w float64, c color.RGBA) {
	steps := int(math.Ceil(2 * math.Pi * r))
	for i := 0; i <= steps; i++ {
		ang := (2 * math.Pi * float64(i)) / float64(steps)
		x := cx + r*math.Cos(ang)
		y := cy + r*math.Sin(ang)
		fillRect(img, int(x-w/2), int(y-w/2), int(x+w/2)+1, int(y+w/2)+1, c)
	}
}

func drawThickLine(img *image.RGBA, x0, y0, x1, y1, r float64, c color.RGBA) {
	dx, dy := x1-x0, y1-y0
	steps := int(math.Ceil(math.Hypot(dx, dy))) + 1
	ri := int(math.Ceil(r / 2))
	for i := 0; i <= steps; i++ {
		t := float64(i) / float64(steps)
		x := int(math.Round(x0 + dx*t))
		y := int(math.Round(y0 + dy*t))
		fillRect(img, x-ri, y-ri, x+ri+1, y+ri+1, c)
	}
}

var font5x7 = map[rune][7]uint8{
	' ': {0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00},
	'.': {0x00, 0x00, 0x00, 0x00, 0x00, 0x0c, 0x0c},
	':': {0x00, 0x0c, 0x0c, 0x00, 0x0c, 0x0c, 0x00},
	'-': {0x00, 0x00, 0x00, 0x1f, 0x00, 0x00, 0x00},
	'/': {0x01, 0x02, 0x04, 0x04, 0x08, 0x10, 0x00},
	'%': {0x19, 0x1a, 0x04, 0x04, 0x0b, 0x13, 0x00},
	'+': {0x00, 0x04, 0x04, 0x1f, 0x04, 0x04, 0x00},
	'0': {0x0e, 0x11, 0x13, 0x15, 0x19, 0x11, 0x0e},
	'1': {0x04, 0x0c, 0x04, 0x04, 0x04, 0x04, 0x0e},
	'2': {0x0e, 0x11, 0x01, 0x02, 0x04, 0x08, 0x1f},
	'3': {0x1f, 0x02, 0x04, 0x02, 0x01, 0x11, 0x0e},
	'4': {0x02, 0x06, 0x0a, 0x12, 0x1f, 0x02, 0x02},
	'5': {0x1f, 0x10, 0x1e, 0x01, 0x01, 0x11, 0x0e},
	'6': {0x06, 0x08, 0x10, 0x1e, 0x11, 0x11, 0x0e},
	'7': {0x1f, 0x01, 0x02, 0x04, 0x08, 0x08, 0x08},
	'8': {0x0e, 0x11, 0x11, 0x0e, 0x11, 0x11, 0x0e},
	'9': {0x0e, 0x11, 0x11, 0x0f, 0x01, 0x02, 0x0c},
	'A': {0x0e, 0x11, 0x11, 0x1f, 0x11, 0x11, 0x11},
	'B': {0x1e, 0x11, 0x11, 0x1e, 0x11, 0x11, 0x1e},
	'C': {0x0e, 0x11, 0x10, 0x10, 0x10, 0x11, 0x0e},
	'D': {0x1e, 0x11, 0x11, 0x11, 0x11, 0x11, 0x1e},
	'E': {0x1f, 0x10, 0x10, 0x1e, 0x10, 0x10, 0x1f},
	'F': {0x1f, 0x10, 0x10, 0x1e, 0x10, 0x10, 0x10},
	'G': {0x0e, 0x11, 0x10, 0x17, 0x11, 0x11, 0x0f},
	'H': {0x11, 0x11, 0x11, 0x1f, 0x11, 0x11, 0x11},
	'I': {0x0e, 0x04, 0x04, 0x04, 0x04, 0x04, 0x0e},
	'J': {0x07, 0x02, 0x02, 0x02, 0x02, 0x12, 0x0c},
	'K': {0x11, 0x12, 0x14, 0x18, 0x14, 0x12, 0x11},
	'L': {0x10, 0x10, 0x10, 0x10, 0x10, 0x10, 0x1f},
	'M': {0x11, 0x1b, 0x15, 0x15, 0x11, 0x11, 0x11},
	'N': {0x11, 0x19, 0x15, 0x13, 0x11, 0x11, 0x11},
	'O': {0x0e, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0e},
	'P': {0x1e, 0x11, 0x11, 0x1e, 0x10, 0x10, 0x10},
	'Q': {0x0e, 0x11, 0x11, 0x11, 0x15, 0x12, 0x0d},
	'R': {0x1e, 0x11, 0x11, 0x1e, 0x14, 0x12, 0x11},
	'S': {0x0f, 0x10, 0x10, 0x0e, 0x01, 0x01, 0x1e},
	'T': {0x1f, 0x04, 0x04, 0x04, 0x04, 0x04, 0x04},
	'U': {0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0e},
	'V': {0x11, 0x11, 0x11, 0x11, 0x11, 0x0a, 0x04},
	'W': {0x11, 0x11, 0x11, 0x15, 0x15, 0x1b, 0x11},
	'X': {0x11, 0x11, 0x0a, 0x04, 0x0a, 0x11, 0x11},
	'Y': {0x11, 0x11, 0x0a, 0x04, 0x04, 0x04, 0x04},
	'Z': {0x1f, 0x01, 0x02, 0x04, 0x08, 0x10, 0x1f},
}

func drawBitmapText(img *image.RGBA, x, y, scale int, text string, c color.RGBA) {
	cx := x
	for _, r := range strings.ToUpper(text) {
		g, ok := font5x7[r]
		if !ok {
			g = font5x7[' ']
		}
		for row := 0; row < 7; row++ {
			bits := g[row]
			for col := 0; col < 5; col++ {
				if bits&(1<<uint(4-col)) != 0 {
					fillRect(img, cx+col*scale, y+row*scale, cx+(col+1)*scale, y+(row+1)*scale, c)
				}
			}
		}
		cx += 6 * scale
	}
}
