package api

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/taylor840326/server-node-checker/pkg/state"
)

func newTestServer(t *testing.T) (*Server, *state.Store) {
	t.Helper()
	store := state.NewStore("example", "1.0.0", "demo", "fast")
	srv := New(store, Options{User: "admin", Password: "s3cret", Addr: "127.0.0.1:0"})
	return srv, store
}

func doReq(t *testing.T, h http.Handler, method, path string, auth bool) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	req.RemoteAddr = "10.0.0.5:12345"
	if auth {
		req.SetBasicAuth("admin", "s3cret")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHealthz(t *testing.T) {
	srv, _ := newTestServer(t)
	rec := doReq(t, srv.Handler(), http.MethodGet, "/api/v1/healthz", false)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Errorf("content-type = %q", ct)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["status"] != "ok" {
		t.Errorf("body = %v", body)
	}
	// POST not allowed.
	rec = doReq(t, srv.Handler(), http.MethodPost, "/api/v1/healthz", false)
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET" {
		t.Errorf("POST healthz = %d allow=%q", rec.Code, rec.Header().Get("Allow"))
	}
}

func TestAuth(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()

	// No credentials.
	rec := doReq(t, h, http.MethodGet, "/api/v1/status", false)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status without auth = %d", rec.Code)
	}
	if got := rec.Header().Get("WWW-Authenticate"); !strings.Contains(got, "Basic") {
		t.Errorf("WWW-Authenticate = %q", got)
	}
	var eb struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &eb); err != nil || eb.Error != "unauthorized" {
		t.Errorf("error body = %s (%v)", rec.Body.String(), err)
	}

	// Wrong password.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	req.RemoteAddr = "10.0.0.5:12345"
	req.SetBasicAuth("admin", "wrong")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("wrong password status = %d", rec.Code)
	}

	// Correct credentials.
	rec = doReq(t, h, http.MethodGet, "/api/v1/status", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("authorized status = %d", rec.Code)
	}
	var snap state.Snapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	if snap.Scenario.Name != "example" || snap.SchemaVersion != "1" {
		t.Errorf("snapshot = %+v", snap)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q", got)
	}
	// The index page is protected too.
	if rec := doReq(t, h, http.MethodGet, "/", false); rec.Code != http.StatusUnauthorized {
		t.Errorf("index without auth = %d", rec.Code)
	}
	if rec := doReq(t, h, http.MethodGet, "/", true); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Server Node Checker") {
		t.Errorf("index with auth = %d", rec.Code)
	}
}

func TestSecurityHeaders(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()
	rec := doReq(t, h, http.MethodGet, "/api/v1/status", true)
	want := map[string]string{
		"X-Content-Type-Options": "nosniff",
		"X-Frame-Options":        "DENY",
		"Referrer-Policy":        "no-referrer",
	}
	for k, v := range want {
		if got := rec.Header().Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Errorf("CSP = %q", csp)
	}
}

func TestUnknownPaths(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()
	// Unknown API endpoint: 404 JSON.
	rec := doReq(t, h, http.MethodGet, "/api/v1/nope", true)
	if rec.Code != http.StatusNotFound {
		t.Errorf("unknown API = %d", rec.Code)
	}
	var eb struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &eb); err != nil || eb.Error != "not_found" {
		t.Errorf("error body = %s", rec.Body.String())
	}
	// Unknown non-API path: plain 404.
	if rec := doReq(t, h, http.MethodGet, "/whatever", true); rec.Code != http.StatusNotFound {
		t.Errorf("unknown path = %d", rec.Code)
	}
}

func TestStatusMethodNotAllowed(t *testing.T) {
	srv, _ := newTestServer(t)
	rec := doReq(t, srv.Handler(), http.MethodPost, "/api/v1/status", true)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST status = %d", rec.Code)
	}
}

func TestRateLimit(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()
	limited := false
	for i := 0; i < 60; i++ {
		rec := doReq(t, h, http.MethodGet, "/api/v1/status", true)
		if rec.Code == http.StatusTooManyRequests {
			limited = true
			if rec.Header().Get("Retry-After") == "" {
				t.Errorf("429 without Retry-After")
			}
			break
		}
	}
	if !limited {
		t.Error("rate limiter did not trigger after 60 rapid requests")
	}
	// /api/v1/healthz is exempt from the limiter.
	if rec := doReq(t, h, http.MethodGet, "/api/v1/healthz", false); rec.Code != http.StatusOK {
		t.Errorf("healthz after rate limit = %d", rec.Code)
	}
}

func TestEventsSSE(t *testing.T) {
	store := state.NewStore("example", "1.0.0", "demo", "fast")
	srv := New(store, Options{User: "admin", Password: "s3cret"})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/v1/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.SetBasicAuth("admin", "s3cret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("events status = %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Errorf("content-type = %q", ct)
	}
	if cc := resp.Header.Get("Cache-Control"); !strings.Contains(cc, "no-cache") {
		t.Errorf("cache-control = %q", cc)
	}

	// First event is the initial snapshot.
	sc := bufio.NewScanner(resp.Body)
	var event, data string
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "event: ") {
			event = strings.TrimPrefix(line, "event: ")
		}
		if strings.HasPrefix(line, "data: ") {
			data = strings.TrimPrefix(line, "data: ")
			break
		}
	}
	if err := sc.Err(); err != nil && err != io.EOF {
		t.Fatalf("scan: %v", err)
	}
	if event != "status" || data == "" {
		t.Fatalf("first SSE event = %q / %q", event, data)
	}
	var snap state.Snapshot
	if err := json.Unmarshal([]byte(data), &snap); err != nil || snap.Scenario.Name != "example" {
		t.Errorf("SSE snapshot = %q (%v)", data, err)
	}
}

func TestAuthDisabledWhenPasswordEmpty(t *testing.T) {
	store := state.NewStore("example", "1.0.0", "", "fast")
	srv := New(store, Options{})
	if rec := doReq(t, srv.Handler(), http.MethodGet, "/api/v1/status", false); rec.Code != http.StatusOK {
		t.Errorf("no-password status = %d", rec.Code)
	}
}

func TestJSONErrorShape(t *testing.T) {
	srv, _ := newTestServer(t)
	rec := doReq(t, srv.Handler(), http.MethodPost, "/api/v1/healthz", false)
	var eb struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &eb); err != nil {
		t.Fatal(err)
	}
	if eb.Error != "method_not_allowed" || eb.Message == "" {
		t.Errorf("error = %+v", eb)
	}
}
