package api

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/store"
	"github.com/amanverasia/dht-tracker/observatory/internal/wire"
)

// Feeds list recently seen torrents for readers and scripts. They are the
// most portable way out of the site, so masked items are left out entirely:
// a title that is hidden everywhere else must not be recoverable here, and
// the adult category is not available as a feed at all.

const (
	feedDefault = 50
	feedMax     = 100
	feedCache   = "public, max-age=300"
)

func (s *Server) filterVisibleFeed(ts []store.Torrent, limit int) []wire.Torrent {
	out := make([]wire.Torrent, 0, limit)
	for _, t := range ts {
		wt := wire.FromTorrent(t, false)
		if wt.Masked || wt.Category == wire.AdultCategory {
			continue
		}
		if out = append(out, wt); len(out) == limit {
			break
		}
	}
	return out
}

// feedItems resolves a feed request to unmasked torrents. A ?q= search runs
// under the search limiter and concurrency cap; masked rows (which an exact
// infohash lookup can return) are dropped afterwards.
func (s *Server) feedItems(w http.ResponseWriter, r *http.Request) ([]wire.Torrent, bool) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	cat := r.URL.Query().Get("category")
	limit, ok := intParam(r, "limit", feedDefault, feedMax)
	if !ok || badQuery(q) || !categories[cat] {
		bad(w, "bad limit, category or q")
		return nil, false
	}
	if cat == wire.AdultCategory {
		bad(w, "the adult category is not available as a feed")
		return nil, false
	}
	// Over-fetch: masked and denylisted rows are dropped after the query.
	var ts []store.Torrent
	if q != "" {
		var ok bool
		if ts, ok = s.runSearch(w, r, store.SearchOpts{Query: q, Category: cat, Limit: limit * 2}); !ok {
			return nil, false
		}
	} else {
		var err error
		if ts, err = s.st.RecentVisible(r.Context(), cat, limit*3); err != nil {
			serverError(w)
			return nil, false
		}
	}
	return s.filterVisibleFeed(ts, limit), true
}

func (s *Server) recentVisibleCached(ctx context.Context, cat string, limit int) ([]store.Torrent, error) {
	if s.st == nil {
		return nil, nil
	}
	key := fmt.Sprintf("recent-visible:%s:%d", cat, limit)
	b, err := s.hot.get(ctx, key, func(bctx context.Context) (any, error) {
		return s.st.RecentVisible(bctx, cat, limit)
	})
	if err != nil {
		return nil, err
	}
	var out []store.Torrent
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func magnetOf(t wire.Torrent) string {
	return "magnet:?xt=urn:btih:" + t.Infohash + "&dn=" + url.QueryEscape(t.Name)
}

func (s *Server) feedLink(t wire.Torrent) string { return s.cfg.PublicURL + "/#t=" + t.Infohash }

// feedSelf is the feed's own address, with the query it was asked with.
func (s *Server) feedSelf(r *http.Request) string {
	u := s.cfg.PublicURL + r.URL.Path
	if q := r.URL.Query().Encode(); q != "" {
		u += "?" + q
	}
	return u
}

func feedTitle(r *http.Request) string {
	title := "Estudely DHT Tracker: recent torrents"
	if c := r.URL.Query().Get("category"); c != "" {
		title += " (" + c + ")"
	}
	if q := strings.TrimSpace(r.URL.Query().Get("q")); q != "" {
		title += " matching “" + q + "”"
	}
	return title
}

func summary(t wire.Torrent) string {
	return t.Category + ", " + humanBytes(t.Size) + ", " + plural(t.Files, "file") + ", first seen " + time.Unix(t.FirstSeen, 0).UTC().Format("2006-01-02 15:04") + " UTC"
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return strconv.Itoa(n) + " " + noun + "s"
}

// humanBytes writes a size in decimal units with one decimal: 1.5 GB.
func humanBytes(n int64) string {
	if n < 1000 {
		return strconv.FormatInt(n, 10) + " B"
	}
	v, exp := float64(n)/1000, 0
	for v >= 1000 && exp < 4 {
		v /= 1000
		exp++
	}
	return strconv.FormatFloat(v, 'f', 1, 64) + " " + string("kMGTP"[exp]) + "B"
}

type rssFeed struct {
	XMLName xml.Name   `xml:"rss"`
	Version string     `xml:"version,attr"`
	Channel rssChannel `xml:"channel"`
}

type rssChannel struct {
	Title       string    `xml:"title"`
	Link        string    `xml:"link"`
	Description string    `xml:"description"`
	Language    string    `xml:"language"`
	Self        atomLink  `xml:"http://www.w3.org/2005/Atom link"`
	Updated     string    `xml:"lastBuildDate,omitempty"`
	Items       []rssItem `xml:"item"`
}

type atomLink struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr"`
	Type string `xml:"type,attr"`
}

type rssItem struct {
	Title       string       `xml:"title"`
	Link        string       `xml:"link"`
	GUID        rssGUID      `xml:"guid"`
	PubDate     string       `xml:"pubDate"`
	Category    string       `xml:"category"`
	Description string       `xml:"description"`
	Enclosure   rssEnclosure `xml:"enclosure"`
}

type rssGUID struct {
	Permalink string `xml:"isPermaLink,attr"`
	Value     string `xml:",chardata"`
}

type rssEnclosure struct {
	URL    string `xml:"url,attr"`
	Length int64  `xml:"length,attr"`
	Type   string `xml:"type,attr"`
}

func (s *Server) marshalFeedRSS(items []wire.Torrent, title, self string) ([]byte, error) {
	ch := rssChannel{Title: title, Link: s.cfg.PublicURL + "/", Language: "en",
		Description: "Torrents seen in the BitTorrent Mainline DHT in the last 48 hours. Adult and hidden titles are left out.",
		Self:        atomLink{Href: self, Rel: "self", Type: "application/rss+xml"}, Items: make([]rssItem, 0, len(items))}
	if len(items) > 0 {
		ch.Updated = time.Unix(items[0].FirstSeen, 0).UTC().Format(time.RFC1123Z)
	}
	for _, t := range items {
		ch.Items = append(ch.Items, rssItem{Title: t.Name, Link: s.feedLink(t), GUID: rssGUID{Permalink: "false", Value: t.Infohash},
			PubDate: time.Unix(t.FirstSeen, 0).UTC().Format(time.RFC1123Z), Category: t.Category, Description: summary(t),
			Enclosure: rssEnclosure{URL: magnetOf(t), Length: t.Size, Type: "application/x-bittorrent"}})
	}
	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	enc := xml.NewEncoder(&buf)
	enc.Indent("", " ")
	if err := enc.Encode(rssFeed{Version: "2.0", Channel: ch}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// handleFeedRSS serves /feeds/recent.xml (RSS 2.0). encoding/xml escapes
// every name, and replaces characters XML cannot hold.
func (s *Server) handleFeedRSS(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	cat := r.URL.Query().Get("category")
	limit, ok := intParam(r, "limit", feedDefault, feedMax)
	if !ok || badQuery(q) || !categories[cat] {
		bad(w, "bad limit, category or q")
		return
	}
	if cat == wire.AdultCategory {
		bad(w, "the adult category is not available as a feed")
		return
	}
	title, self := feedTitle(r), s.feedSelf(r)
	var (
		body []byte
		err  error
	)
	if q == "" {
		key := fmt.Sprintf("feed:rss:%s:%d:%s", cat, limit, r.URL.Query().Encode())
		body, err = s.hot.getBytes(r.Context(), key, func(ctx context.Context) ([]byte, error) {
			ts, err := s.st.RecentVisible(ctx, cat, limit*3)
			if err != nil {
				return nil, err
			}
			return s.marshalFeedRSS(s.filterVisibleFeed(ts, limit), title, self)
		})
	} else {
		items, ok := s.feedItems(w, r)
		if !ok {
			return
		}
		body, err = s.marshalFeedRSS(items, title, self)
	}
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		serverError(w)
		return
	}
	w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
	w.Header().Set("Cache-Control", feedCache)
	w.Write(body)
}

type jsonFeed struct {
	Version     string         `json:"version"`
	Title       string         `json:"title"`
	HomePageURL string         `json:"home_page_url"`
	FeedURL     string         `json:"feed_url"`
	Description string         `json:"description"`
	Items       []jsonFeedItem `json:"items"`
}

type jsonFeedItem struct {
	ID            string   `json:"id"`
	URL           string   `json:"url"`
	ExternalURL   string   `json:"external_url"` // the magnet link
	Title         string   `json:"title"`
	ContentText   string   `json:"content_text"`
	DatePublished string   `json:"date_published"`
	Tags          []string `json:"tags"`
}

func (s *Server) marshalFeedJSON(items []wire.Torrent, title, self string) ([]byte, error) {
	f := jsonFeed{Version: "https://jsonfeed.org/version/1.1", Title: title, HomePageURL: s.cfg.PublicURL + "/",
		FeedURL: self, Description: "Torrents seen in the BitTorrent Mainline DHT in the last 48 hours. Adult and hidden titles are left out.",
		Items: make([]jsonFeedItem, 0, len(items))}
	for _, t := range items {
		f.Items = append(f.Items, jsonFeedItem{ID: t.Infohash, URL: s.feedLink(t), ExternalURL: magnetOf(t), Title: t.Name,
			ContentText: summary(t), DatePublished: time.Unix(t.FirstSeen, 0).UTC().Format(time.RFC3339), Tags: []string{t.Category}})
	}
	raw, err := json.Marshal(f)
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}

// handleFeedJSON serves /feeds/recent.json (JSON Feed 1.1).
func (s *Server) handleFeedJSON(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	cat := r.URL.Query().Get("category")
	limit, ok := intParam(r, "limit", feedDefault, feedMax)
	if !ok || badQuery(q) || !categories[cat] {
		bad(w, "bad limit, category or q")
		return
	}
	if cat == wire.AdultCategory {
		bad(w, "the adult category is not available as a feed")
		return
	}
	title, self := feedTitle(r), s.feedSelf(r)
	var (
		body []byte
		err  error
	)
	if q == "" {
		key := fmt.Sprintf("feed:json:%s:%d:%s", cat, limit, r.URL.Query().Encode())
		body, err = s.hot.getBytes(r.Context(), key, func(ctx context.Context) ([]byte, error) {
			ts, err := s.st.RecentVisible(ctx, cat, limit*3)
			if err != nil {
				return nil, err
			}
			return s.marshalFeedJSON(s.filterVisibleFeed(ts, limit), title, self)
		})
	} else {
		items, ok := s.feedItems(w, r)
		if !ok {
			return
		}
		body, err = s.marshalFeedJSON(items, title, self)
	}
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		serverError(w)
		return
	}
	w.Header().Set("Content-Type", "application/feed+json; charset=utf-8")
	w.Header().Set("Cache-Control", feedCache)
	w.Write(body)
}
