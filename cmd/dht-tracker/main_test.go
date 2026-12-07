package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/amanverasia/dht-tracker/internal/probe"
)

func TestFeedAllowsOnlyConfiguredBrowserOrigin(t *testing.T) {
	var latest atomic.Pointer[probe.Report]
	latest.Store(&probe.Report{Target: "sample"})
	const origin = "https://amanverasia.github.io"
	mux := routes(nil, "127.0.0.1:8090", origin, &latest, nil)

	for _, client := range []string{origin, "https://unrelated.example"} {
		request := httptest.NewRequest(http.MethodGet, "/api/latest", nil)
		request.Header.Set("Origin", client)
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, request)
		want := ""
		if client == origin {
			want = origin
		}
		if response.Code != http.StatusOK || response.Header().Get("Access-Control-Allow-Origin") != want ||
			response.Header().Get("Vary") != "Origin" {
			t.Fatalf("unexpected response to %q: %d %v", client, response.Code, response.Header())
		}
	}
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/probe", nil))
	if response.Code != http.StatusNotFound {
		t.Fatalf("feed mode exposed the on-demand probe: HTTP %d", response.Code)
	}
}

func TestLocalProbeRequiresBrowserOriginAndHeader(t *testing.T) {
	const address = "127.0.0.1:8090"
	mux := routes([]byte(`<body data-local="false">`), address, "", nil, func(context.Context) (probe.Report, error) {
		return probe.Report{Target: "sample"}, nil
	})

	response := httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "http://"+address+"/", nil))
	if !strings.Contains(response.Body.String(), `data-local="true"`) {
		t.Fatal("local controls were not enabled")
	}
	for _, origin := range []string{"https://unrelated.example", "http://" + address} {
		request := httptest.NewRequest(http.MethodPost, "http://"+address+"/api/probe", nil)
		request.Header.Set("Origin", origin)
		request.Header.Set("X-DHT-Tracker", "probe")
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, request)
		want := http.StatusForbidden
		if origin == "http://"+address {
			want = http.StatusOK
		}
		if response.Code != want {
			t.Fatalf("unexpected response to %q: HTTP %d, want %d", origin, response.Code, want)
		}
	}
}
