package ginadapter

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRouterContract(t *testing.T) {
	router := NewGinRouter()
	RegisterHTTP(router, http.MethodGet, "/ok", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{http.MethodGet, "/ok", http.StatusNoContent},
		{http.MethodPost, "/ok", http.StatusMethodNotAllowed},
		{http.MethodGet, "/missing", http.StatusNotFound},
	} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		if w.Code != tc.status {
			t.Fatalf("%s %s: got %d want %d", tc.method, tc.path, w.Code, tc.status)
		}
	}
}
