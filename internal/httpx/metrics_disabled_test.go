package httpx

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The test server runs with METRICS_ENABLED=false: the app starts without Flatline settings,
// shuts down cleanly and has no metrics routes.
func TestAppStartsWithMetricsDisabled(t *testing.T) {
	cfg := appTestConfig(t.TempDir())
	cfg.MetricsEnabled = false
	cfg.FlatlineBaseURL = ""
	prepareAppTestFiles(t, cfg)

	app, err := NewApp(context.Background(), cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("NewApp() error = %v", err)
	}

	for method, path := range map[string]string{
		http.MethodPost: "/api/metrics/history",
		http.MethodGet:  "/api/metrics/catalog",
	} {
		recorder := httptest.NewRecorder()
		app.Handler.ServeHTTP(recorder, httptest.NewRequest(method, path, nil))
		if recorder.Code != http.StatusNotFound && recorder.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s %s status = %d, want 404", method, path, recorder.Code)
		}
	}

	if err := app.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown() error = %v", err)
	}
}
