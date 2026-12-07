package api

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"strings"

	"github.com/amanverasia/dht-tracker/observatory/internal/wire"
)

var badgeMetrics = map[string]bool{"nodes": true, "torrents": true, "qps": true, "bytes": true}

func formatCompactCount(n float64) string {
	switch {
	case n >= 1e9:
		return fmt.Sprintf("%.2fB", n/1e9)
	case n >= 1e6:
		return fmt.Sprintf("%.2fM", n/1e6)
	case n >= 1e3:
		return fmt.Sprintf("%.1fk", n/1e3)
	default:
		return fmt.Sprintf("%.0f", n)
	}
}

func formatCompactBytes(b int64) string {
	const unit = 1024.0
	f := float64(b)
	switch {
	case f >= unit*unit*unit*unit:
		return fmt.Sprintf("%.2f TiB", f/(unit*unit*unit*unit))
	case f >= unit*unit*unit:
		return fmt.Sprintf("%.1f GiB", f/(unit*unit*unit))
	case f >= unit*unit:
		return fmt.Sprintf("%.1f MiB", f/(unit*unit))
	case f >= unit:
		return fmt.Sprintf("%.1f KiB", f/unit)
	default:
		return fmt.Sprintf("%d B", b)
	}
}

func renderBadgeSVG(label, value string) string {
	el, ev := html.EscapeString(label), html.EscapeString(value)
	lw := max(48, len(label)*7+16)
	vw := max(48, len(value)*7+16)
	tw := lw + vw
	lx := lw / 2
	vx := lw + vw/2
	// Hex colors without colons or dotted quads to stay safe from IP regexes.
	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="20" role="img" aria-label="%s %s">`+
		`<linearGradient id="g" x2="0" y2="100%%"><stop offset="0" stop-color="#fff" stop-opacity=".12"/><stop offset="1" stop-opacity=".12"/></linearGradient>`+
		`<clipPath id="r"><rect width="%d" height="20" rx="3" fill="#fff"/></clipPath>`+
		`<g clip-path="url(#r)">`+
		`<rect width="%d" height="20" fill="#1b1917"/>`+
		`<rect x="%d" width="%d" height="20" fill="#a8431e"/>`+
		`<rect width="%d" height="20" fill="url(#g)"/>`+
		`</g>`+
		`<g fill="#f7f4ed" text-anchor="middle" font-family="ui-monospace,SFMono-Regular,Menlo,monospace" font-size="11">`+
		`<text x="%d" y="14">%s</text>`+
		`<text x="%d" y="14" font-weight="600">%s</text>`+
		`</g></svg>`,
		tw, el, ev, tw, lw, lw, vw, tw, lx, el, vx, ev)
}

func (s *Server) handleBadge(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	metric := q.Get("metric")
	if metric == "" {
		metric = "nodes"
	}
	if !badgeMetrics[metric] {
		bad(w, "metric must be nodes, torrents, qps or bytes")
		return
	}
	label := strings.TrimSpace(q.Get("label"))
	if len([]rune(label)) > 32 {
		bad(w, "label must be 32 characters or fewer")
		return
	}
	for _, r := range label {
		if r < 0x20 || r == 0x7f {
			bad(w, "label cannot contain control characters")
			return
		}
	}
	defaultLabels := map[string]string{
		"nodes":    "dht alive",
		"torrents": "48h torrents",
		"qps":      "dht queries/s",
		"bytes":    "indexed bytes",
	}
	if label == "" {
		label = defaultLabels[metric]
	}

	body, err := s.short.get(r.Context(), "badge:kpi", func(context.Context) (any, error) {
		var frame wire.Frame
		_ = json.Unmarshal(s.live.LiveLiteJSON(), &frame)
		return frame.KPI, nil
	})
	if err != nil {
		serverError(w)
		return
	}
	var kpi wire.KPI
	_ = json.Unmarshal(body, &kpi)
	var val string
	switch metric {
	case "nodes":
		val = formatCompactCount(float64(kpi.NodesAlive))
	case "torrents":
		val = formatCompactCount(float64(kpi.TorrentsInWindow))
	case "qps":
		val = fmt.Sprintf("%.0f/s", kpi.QueriesPerSec)
	case "bytes":
		val = formatCompactBytes(kpi.BytesIndexed)
	}
	w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=60")
	w.Write([]byte(renderBadgeSVG(label, val)))
}
