package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

func TestStatic(t *testing.T) {
	ui := fstest.MapFS{
		"index.html":    {Data: []byte("<html>app</html>")},
		"assets/app.js": {Data: []byte("console.log(1)")},
	}
	tests := []struct {
		method, path string
		status       int
		body         string
	}{
		{"GET", "/", http.StatusOK, "<html>app</html>"},
		{"GET", "/runs/abc", http.StatusOK, "<html>app</html>"},
		{"GET", "/index.html", http.StatusOK, "<html>app</html>"},
		{"GET", "/assets/app.js", http.StatusOK, "console.log(1)"},
		{"GET", "/assets/missing.js", http.StatusNotFound, ""},
		{"GET", "/favicon.ico", http.StatusNotFound, ""},
		{"POST", "/runs/abc", http.StatusMethodNotAllowed, ""},
	}
	handler := newStatic(ui)
	for _, test := range tests {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(test.method, test.path, nil))
		if response.Code != test.status || (test.body != "" && response.Body.String() != test.body) {
			t.Errorf("%s %s = %d %q, want %d %q", test.method, test.path, response.Code, response.Body, test.status, test.body)
		}
	}

	response := httptest.NewRecorder()
	newStatic(nil).ServeHTTP(response, httptest.NewRequest("GET", "/", nil))
	if response.Code != http.StatusNotFound {
		t.Errorf("unbuilt UI returned %d", response.Code)
	}
}
