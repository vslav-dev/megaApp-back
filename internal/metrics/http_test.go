package metrics

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"megaapp-back/internal/auth"

	"github.com/go-chi/chi/v5"
)

func TestCatalogHandler(t *testing.T) {
	authService, _, wsServer, authDB := newMetricsTestEnv(t)
	defer wsServer.Close()
	adminCookie := issueMetricsSession(t, authService, registerAdminUser(t, authService, authDB, "admin"))
	plainCookie := issueMetricsSession(t, authService, registerUser(t, authService, "plain"))

	const etag, body = `"v1"`, `{"services":[]}`
	flatline := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/metrics/catalog" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("ETag", etag)
		if r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer flatline.Close()
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer broken.Close()

	tests := []struct {
		name        string
		flatlineURL string
		cookie      string
		ifNoneMatch string
		wantStatus  int
		wantBody    string
	}{
		{name: "signed out", flatlineURL: flatline.URL, wantStatus: http.StatusUnauthorized},
		{name: "not an admin", flatlineURL: flatline.URL, cookie: plainCookie, wantStatus: http.StatusForbidden},
		{name: "full answer", flatlineURL: flatline.URL, cookie: adminCookie, wantStatus: http.StatusOK, wantBody: body},
		{name: "older version", flatlineURL: flatline.URL, cookie: adminCookie, ifNoneMatch: `"v0"`, wantStatus: http.StatusOK, wantBody: body},
		{name: "same version", flatlineURL: flatline.URL, cookie: adminCookie, ifNoneMatch: etag, wantStatus: http.StatusNotModified},
		{name: "Flatline without the route", flatlineURL: broken.URL, cookie: adminCookie, wantStatus: http.StatusBadGateway},
		{name: "Flatline is down", flatlineURL: "http://127.0.0.1:1", cookie: adminCookie, wantStatus: http.StatusBadGateway},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := NewService(MainServiceName, fixedMetricsClock{now: time.Now()}, authService)
			router := chi.NewRouter()
			RegisterRoutes(router, authService, NewHandler(service, NewFlatlineClient(tt.flatlineURL, time.Second)))

			req := httptest.NewRequest(http.MethodGet, "/api/metrics/catalog", nil)
			if tt.cookie != "" {
				req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: tt.cookie})
			}
			if tt.ifNoneMatch != "" {
				req.Header.Set("If-None-Match", tt.ifNoneMatch)
			}
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, req)

			if recorder.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d: %s", recorder.Code, tt.wantStatus, recorder.Body.String())
			}
			if tt.wantStatus != http.StatusOK && tt.wantStatus != http.StatusNotModified {
				return
			}
			if recorder.Body.String() != tt.wantBody {
				t.Fatalf("body = %q, want %q", recorder.Body.String(), tt.wantBody)
			}
			if got := recorder.Header().Get("ETag"); got != etag {
				t.Fatalf("ETag = %q, want %q", got, etag)
			}
			if got := recorder.Header().Get("Cache-Control"); got != "private, no-cache" {
				t.Fatalf("Cache-Control = %q", got)
			}
		})
	}
}
