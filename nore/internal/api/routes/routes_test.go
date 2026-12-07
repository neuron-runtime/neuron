package routes

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestBuildRoutesRegistersWithoutConflict guards the route table's HTTP
// pattern graph. Go's ServeMux panics when two registered patterns conflict
// (for example a literal and a wildcard that neither dominate nor exclude one
// another), and that panic only fires at startup, so an unguarded new route
// turns into a runtime crash rather than a test failure.
func TestBuildRoutesDoesNotPanic(t *testing.T) {
	mux := http.NewServeMux()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("BuildRoutes panicked registering routes: %v", r)
		}
	}()
	_ = BuildRoutes(mux, nil, nil, nil, "")
}

func TestExecutionResultRouteRequiresToken(t *testing.T) {
	mux := http.NewServeMux()
	handler := BuildRoutes(mux, nil, nil, nil, "secret")

	req := httptest.NewRequest(http.MethodGet, "/v1/instances/inst_123/executions/exec_123/result", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated result request status = %d, want 401 (body %s)", rec.Code, rec.Body.String())
	}
}

func TestUnscopedExecutionResultRouteIsNotRegistered(t *testing.T) {
	mux := http.NewServeMux()
	handler := BuildRoutes(mux, nil, nil, nil, "secret")

	req := httptest.NewRequest(http.MethodGet, "/v1/executions/exec_123/result", nil)
	req.Header.Set("Authorization", "Bearer secret")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("unscoped result request status = %d, want 404 (body %s)", rec.Code, rec.Body.String())
	}
}
