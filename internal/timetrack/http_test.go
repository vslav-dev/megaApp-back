package timetrack

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"megaapp-back/internal/auth"
	"megaapp-back/internal/platform/sqlite"

	"github.com/go-chi/chi/v5"
)

func TestTimetrackRoutesCrud(t *testing.T) {
	db := openTimetrackTestDB(t)
	insertTimetrackTestUser(t, db, 1, "alice")

	authRepo := auth.NewRepository(db, sqlite.WriteDB{DB: db})
	authService := auth.NewService(authRepo, auth.SessionConfig{})
	handler := NewHandler(newTestService(db))

	router := chi.NewRouter()
	RegisterRoutes(router, authService, handler)
	server := httptest.NewServer(router)
	defer server.Close()

	session, err := authService.CreateSession(t.Context(), 1)
	if err != nil {
		t.Fatalf("CreateSession() error = %v", err)
	}
	sessionCookie := session.Cookie

	catalog := assertTimetrackJSON(t, http.MethodGet, server.URL+"/api/time/catalog", sessionCookie, nil, http.StatusOK)
	assertTimetrackEmptyCatalog(t, catalog)
	assertTimetrackEmptyListData(t, assertTimetrackJSON(t, http.MethodGet, server.URL+"/api/time/entries", sessionCookie, nil, http.StatusOK))

	gameID := decodeCreatedID(t, assertTimetrackJSON(t, http.MethodPost, server.URL+"/api/time/activities", sessionCookie, map[string]any{
		"name":  "Game",
		"color": "#336699",
	}, http.StatusCreated))
	assertTimetrackStatus(t, http.MethodPut, server.URL+"/api/time/activities/"+itoa(gameID), sessionCookie, map[string]any{
		"name":  "Game (updated)",
		"color": "#336699",
	}, http.StatusOK)

	mediaID := decodeCreatedID(t, assertTimetrackJSON(t, http.MethodPost, server.URL+"/api/time/activities", sessionCookie, map[string]any{
		"name":  "Media",
		"color": "#993366",
	}, http.StatusCreated))

	atsID := decodeCreatedID(t, assertTimetrackJSON(t, http.MethodPost, server.URL+"/api/time/variants", sessionCookie, map[string]any{
		"activityId": gameID,
		"name":       "ATS",
	}, http.StatusCreated))
	youtubeID := decodeCreatedID(t, assertTimetrackJSON(t, http.MethodPost, server.URL+"/api/time/variants", sessionCookie, map[string]any{
		"activityId":   mediaID,
		"name":         "Youtube",
		"isBackground": true,
	}, http.StatusCreated))
	assertTimetrackStatus(t, http.MethodPut, server.URL+"/api/time/variants/"+itoa(atsID), sessionCookie, map[string]any{
		"activityId": gameID,
		"name":       "ATS (updated)",
	}, http.StatusOK)

	createEntryBody := map[string]any{
		"operationId":         "op-create",
		"variantId":           atsID,
		"backgroundVariantId": youtubeID,
		"startAt":             "2026-07-06T09:00:00",
		"endAt":               "2026-07-06T12:00:00",
	}
	entryID := decodeCreatedID(t, assertTimetrackJSON(t, http.MethodPost, server.URL+"/api/time/entries", sessionCookie, createEntryBody, http.StatusCreated))

	// A sync-engine retry with the same operationId replays the original result instead of
	// tripping over its own entry as an overlap.
	replayedID := decodeCreatedID(t, assertTimetrackJSON(t, http.MethodPost, server.URL+"/api/time/entries", sessionCookie, createEntryBody, http.StatusCreated))
	if replayedID != entryID {
		t.Fatalf("replayed create id = %d, want %d", replayedID, entryID)
	}

	delete(createEntryBody, "operationId")
	assertTimetrackStatus(t, http.MethodPost, server.URL+"/api/time/entries", sessionCookie, createEntryBody, http.StatusBadRequest)

	assertTimetrackStatus(t, http.MethodPost, server.URL+"/api/time/entries", sessionCookie, map[string]any{
		"operationId": "op-overlap",
		"variantId":   youtubeID,
		"startAt":     "2026-07-06T11:00:00",
		"endAt":       "2026-07-06T13:00:00",
	}, http.StatusConflict)

	entries := assertTimetrackJSON(t, http.MethodGet, server.URL+"/api/time/entries?start=2026-07-01T00:00:00", sessionCookie, nil, http.StatusOK)
	assertTimetrackEntryJSON(t, entries, map[string]any{
		"variantId":           float64(atsID),
		"backgroundVariantId": float64(youtubeID),
	})

	assertTimetrackStatus(t, http.MethodPatch, server.URL+"/api/time/entries/"+itoa(entryID)+"/time", sessionCookie, map[string]any{
		"operationId": "op-time",
		"startAt":     "2026-07-06T09:30:00",
		"endAt":       "2026-07-06T12:30:00",
	}, http.StatusOK)

	assertTimetrackStatus(t, http.MethodPatch, server.URL+"/api/time/entries/"+itoa(entryID)+"/selection", sessionCookie, map[string]any{
		"operationId": "op-selection",
		"variantId":   youtubeID,
	}, http.StatusOK)

	entries = assertTimetrackJSON(t, http.MethodGet, server.URL+"/api/time/entries", sessionCookie, nil, http.StatusOK)
	assertTimetrackEntryJSON(t, entries, map[string]any{
		"variantId":           float64(youtubeID),
		"backgroundVariantId": nil,
		"startAt":             "2026-07-06T09:30:00",
	})

	// After the selection change no entry uses ATS any more, so it can be deleted.
	assertTimetrackStatus(t, http.MethodDelete, server.URL+"/api/time/variants/"+itoa(atsID), sessionCookie, nil, http.StatusOK)

	deleteEntryBody := map[string]any{"operationId": "op-delete"}
	assertTimetrackStatus(t, http.MethodDelete, server.URL+"/api/time/entries/"+itoa(entryID), sessionCookie, deleteEntryBody, http.StatusOK)
	// Retried delete of an already-deleted entry: replayed success, not 404.
	assertTimetrackStatus(t, http.MethodDelete, server.URL+"/api/time/entries/"+itoa(entryID), sessionCookie, deleteEntryBody, http.StatusOK)
	assertTimetrackStatus(t, http.MethodDelete, server.URL+"/api/time/variants/"+itoa(youtubeID), sessionCookie, nil, http.StatusOK)
}

// assertTimetrackEntryJSON checks the fields of the only entry in a GET /entries payload; a nil
// want means the field must be JSON null, not missing.
func assertTimetrackEntryJSON(t *testing.T, payload map[string]any, want map[string]any) {
	t.Helper()
	list, ok := payload["data"].([]any)
	if !ok || len(list) != 1 {
		t.Fatalf("payload data = %#v, want one entry", payload["data"])
	}
	entry := list[0].(map[string]any)
	for key, value := range want {
		got, present := entry[key]
		if !present || got != value {
			t.Fatalf("entry[%q] = %#v (present %v), want %#v", key, got, present, value)
		}
	}
}

// assertTimetrackEmptyCatalog catches nil-slice-marshals-to-JSON-null regressions
// across both catalog collections.
func assertTimetrackEmptyCatalog(t *testing.T, payload map[string]any) {
	t.Helper()
	data, ok := payload["data"].(map[string]any)
	if !ok {
		t.Fatalf("payload missing data object: %+v", payload)
	}
	for _, key := range []string{"activities", "variants"} {
		if _, ok := data[key].([]any); !ok {
			t.Fatalf("payload data[%q] = %#v (%T), want empty []any, not null", key, data[key], data[key])
		}
	}
}

// assertTimetrackEmptyListData catches nil-slice-marshals-to-JSON-null regressions:
// the frontend spreads/iterates `data` directly, so an empty list must be `[]`, never `null`.
func assertTimetrackEmptyListData(t *testing.T, payload map[string]any) {
	t.Helper()
	if _, ok := payload["data"].([]any); !ok {
		t.Fatalf(`payload["data"] = %#v (%T), want empty []any, not null`, payload["data"], payload["data"])
	}
}

func decodeCreatedID(t *testing.T, payload map[string]any) int64 {
	t.Helper()
	data, ok := payload["data"].(map[string]any)
	if !ok {
		t.Fatalf("payload missing data object: %+v", payload)
	}
	id, ok := data["id"].(float64)
	if !ok {
		t.Fatalf("payload data missing numeric id: %+v", data)
	}
	return int64(id)
}

func itoa(id int64) string {
	return strconv.FormatInt(id, 10)
}

func assertTimetrackStatus(t *testing.T, method string, url string, sessionCookie string, body any, wantStatus int) {
	t.Helper()
	assertTimetrackJSON(t, method, url, sessionCookie, body, wantStatus)
}

func assertTimetrackJSON(t *testing.T, method string, url string, sessionCookie string, body any, wantStatus int) map[string]any {
	t.Helper()

	var requestBody *bytes.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("json.Marshal() error = %v", err)
		}
		requestBody = bytes.NewReader(encoded)
	} else {
		requestBody = bytes.NewReader(nil)
	}

	request, err := http.NewRequest(method, url, requestBody)
	if err != nil {
		t.Fatalf("http.NewRequest() error = %v", err)
	}
	request.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: sessionCookie})
	request.Header.Set("Content-Type", "application/json")

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("Do() error = %v", err)
	}
	defer response.Body.Close()

	var payload map[string]any
	_ = json.NewDecoder(response.Body).Decode(&payload)

	if response.StatusCode != wantStatus {
		t.Fatalf("%s %s status = %d, want %d, body = %+v", method, url, response.StatusCode, wantStatus, payload)
	}
	return payload
}
