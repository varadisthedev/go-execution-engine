package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestDocumentationRoutes(t *testing.T) {
	handler := New(Config{APIKey: "private-test-key"}, fakeExecutor{})
	for _, route := range []struct{ path, contentType, contains string }{
		{"/", "text/html", "Code Execution Engine"},
		{"/docs", "text/html", "/openapi.json"},
		{"/docs/swagger.js", "application/javascript", "supportedSubmitMethods: []"},
		{"/openapi.json", "application/json", "InternalApiKey"},
	} {
		res := call(handler, http.MethodGet, route.path, "", "")
		if res.Code != http.StatusOK || !strings.HasPrefix(res.Header().Get("Content-Type"), route.contentType) ||
			!strings.Contains(res.Body.String(), route.contains) || strings.Contains(res.Body.String(), "private-test-key") {
			t.Fatalf("%s: unexpected response status or body", route.path)
		}
	}
	spec := call(handler, http.MethodGet, "/openapi.json", "", "")
	if !json.Valid(spec.Body.Bytes()) {
		t.Fatal("invalid OpenAPI JSON")
	}
	if res := call(handler, http.MethodHead, "/", "", ""); res.Code != http.StatusOK || res.Body.Len() != 0 {
		t.Fatal("HEAD / should return headers only")
	}
	if res := call(handler, http.MethodGet, "/unknown", "", ""); res.Code != http.StatusNotFound {
		t.Fatal("unknown GET should still return 404")
	}
	if res := call(handler, http.MethodPost, "/execute", "", "{}"); res.Code != http.StatusUnauthorized {
		t.Fatal("execution must still require an API key")
	}
}
