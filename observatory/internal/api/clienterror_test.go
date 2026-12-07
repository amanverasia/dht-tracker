package api

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/amanverasia/dht-tracker/observatory/internal/store"
)

// logSink captures slog output for the test.
type logSink struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *logSink) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}
func (l *logSink) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.buf.String() }

func clientErrorServer(t *testing.T) (http.Handler, *logSink) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "ce.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	sink := &logSink{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(sink, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return New(Config{}, st, liveStub{}, NewHub(2), staticFS).Handler(), sink
}

var visitorSeq int

// postClientError sends a report as a fresh visitor, unless hdr names one.
func postClientError(h http.Handler, body string, hdr map[string]string) *httptest.ResponseRecorder {
	visitorSeq++
	r := httptest.NewRequest(http.MethodPost, "/api/client-error", strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:5555" // the tunnel connector, whose CF-Connecting-IP is trusted
	r.Header.Set("User-Agent", "Mozilla/5.0 (secret-agent)")
	r.Header.Set("Referer", "https://dht-tracker.esdy.cc/#search=private%20term")
	r.Header.Set("CF-Connecting-IP", "198.51.100."+strconv.Itoa(visitorSeq%250+1))
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestClientErrorLogsOneLineWithoutVisitorData(t *testing.T) {
	h, sink := clientErrorServer(t)
	w := postClientError(h, `{"kind":"lens","route":"graph","msg":"graph failed at https://dht-tracker.esdy.cc/assets/graph.js?q=secret from 203.0.113.77\nINFO forged line"}`, map[string]string{"Sec-Fetch-Site": "same-origin"})
	if w.Code != http.StatusNoContent {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	out := sink.String()
	if n := strings.Count(strings.TrimSpace(out), "\n") + 1; n != 1 {
		t.Fatalf("want exactly one log line, got %d:\n%s", n, out)
	}
	for _, leak := range []string{"203.0.113.77", "secret", "private", "Mozilla", "secret-agent"} {
		if strings.Contains(out, leak) {
			t.Fatalf("log leaks %q: %s", leak, out)
		}
	}
	for _, want := range []string{"client error", "kind=lens", "route=graph", "[addr]"} {
		if !strings.Contains(out, want) {
			t.Fatalf("log missing %q: %s", want, out)
		}
	}
	if strings.Contains(out, "\nINFO forged") {
		t.Fatal("newline injection produced a second log record")
	}
}

func TestClientErrorValidationAndLimits(t *testing.T) {
	h, sink := clientErrorServer(t)
	if w := postClientError(h, `{"kind":"bogus","msg":"x"}`, nil); w.Code != 400 {
		t.Fatalf("bad kind = %d", w.Code)
	}
	if w := postClientError(h, `not json`, nil); w.Code != 400 {
		t.Fatalf("bad json = %d", w.Code)
	}
	if w := postClientError(h, `{"kind":"error","msg":"`+strings.Repeat("a", 5000)+`"}`, nil); w.Code != 400 {
		t.Fatalf("oversized body = %d", w.Code)
	}
	if w := postClientError(h, `{"kind":"error","msg":"x"}`, map[string]string{"Sec-Fetch-Site": "cross-site"}); w.Code != 403 {
		t.Fatalf("cross-site = %d", w.Code)
	}
	r := httptest.NewRequest(http.MethodPost, "/api/client-error?x=1", strings.NewReader(`{"kind":"error"}`))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 400 {
		t.Fatalf("unknown query parameter = %d", w.Code)
	}
	if strings.Contains(sink.String(), "client error") {
		t.Fatal("rejected requests were logged")
	}
	// An unknown route is filed under "other", not stored as sent.
	postClientError(h, `{"kind":"error","route":"x\ny","msg":"m"}`, nil)
	if !strings.Contains(sink.String(), "route=other") {
		t.Fatalf("route not normalised: %s", sink.String())
	}
	// One visitor is held to a handful of reports a minute.
	limited := false
	for i := 0; i < 12; i++ {
		if postClientError(h, `{"kind":"error","msg":"again"}`, map[string]string{"CF-Connecting-IP": "192.0.2.9"}).Code == http.StatusTooManyRequests {
			limited = true
		}
	}
	if !limited {
		t.Fatal("no per-visitor limit")
	}
}

func TestCleanClientMessage(t *testing.T) {
	cases := map[string]string{
		"plain message":                     "plain message",
		"a\r\nb\tc":                         "a b c",
		"load https://x.test/a.js?q=1#frag": "load https://x.test/a.js",
		"hash " + strings.Repeat("ab", 20):  "hash [hash]",
		"from 10.1.2.3 and 2001:db8::1:2":   "from [addr] and [addr]",
		"zero\u200bwidth \x00 nul":          "zerowidth nul",
	}
	for in, want := range cases {
		if got := cleanClientMessage(in); got != want {
			t.Errorf("cleanClientMessage(%q) = %q, want %q", in, got, want)
		}
	}
	if got := cleanClientMessage(strings.Repeat("é", 500)); len([]rune(got)) != clientErrorMaxMsg+1 {
		t.Errorf("not truncated: %d runes", len([]rune(got)))
	}
}
