package legacy

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWriteAppErrorsAddCodeOnlyWhenSet(t *testing.T) {
	coded := NewCodedError(ErrorKindConflict, "product_in_use", "product is used in diary entries")
	plain := NewError(ErrorKindValidation, "Invalid request body")

	tests := []struct {
		name       string
		write      func(w http.ResponseWriter, err error)
		err        error
		wantStatus int
		wantText   string
		textField  string
		wantCode   string
	}{
		{
			name: "result error with code",
			write: func(w http.ResponseWriter, err error) {
				WriteAppResultError(w, err, http.StatusInternalServerError, "")
			},
			err:        coded,
			wantStatus: http.StatusConflict,
			textField:  "error",
			wantText:   "product is used in diary entries",
			wantCode:   "product_in_use",
		},
		{
			name: "result error without code",
			write: func(w http.ResponseWriter, err error) {
				WriteAppResultError(w, err, http.StatusInternalServerError, "")
			},
			err:        plain,
			wantStatus: http.StatusBadRequest,
			textField:  "error",
			wantText:   "Invalid request body",
		},
		{
			name: "success error with code",
			write: func(w http.ResponseWriter, err error) {
				WriteAppSuccessError(w, err, http.StatusInternalServerError, "")
			},
			err:        coded,
			wantStatus: http.StatusConflict,
			textField:  "error",
			wantText:   "product is used in diary entries",
			wantCode:   "product_in_use",
		},
		{
			name: "message error with code",
			write: func(w http.ResponseWriter, err error) {
				WriteAppMessageError(w, err, http.StatusInternalServerError, "")
			},
			err:        coded,
			wantStatus: http.StatusConflict,
			textField:  "message",
			wantText:   "product is used in diary entries",
			wantCode:   "product_in_use",
		},
		{
			name: "detail error with code",
			write: func(w http.ResponseWriter, err error) {
				WriteAppDetailError(w, err, http.StatusInternalServerError, "")
			},
			err:        coded,
			wantStatus: http.StatusConflict,
			textField:  "detail",
			wantText:   "product is used in diary entries",
			wantCode:   "product_in_use",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			tt.write(recorder, tt.err)

			if recorder.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", recorder.Code, tt.wantStatus)
			}
			var body map[string]any
			if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
				t.Fatalf("Unmarshal() error = %v", err)
			}
			if body[tt.textField] != tt.wantText {
				t.Fatalf("%s = %v, want %q", tt.textField, body[tt.textField], tt.wantText)
			}
			code, hasCode := body["code"]
			if tt.wantCode == "" && hasCode {
				t.Fatalf("code = %v, want no code field", code)
			}
			if tt.wantCode != "" && code != tt.wantCode {
				t.Fatalf("code = %v, want %q", code, tt.wantCode)
			}
		})
	}
}
