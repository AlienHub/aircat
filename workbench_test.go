package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWorkbenchRejectsRemovedFeatureRoutes(t *testing.T) {
	handler := (hub{admin: "admin-test"}).routes()
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/v1/agents"},
		{http.MethodPost, "/v1/agents"},
		{http.MethodPost, "/v1/agents/archive"},
		{http.MethodGet, "/v1/agents/demo/1.0.0"},
		{http.MethodGet, "/v1/agents/demo/1.0.0/pi.zip"},
		{http.MethodGet, "/v1/compose/deployments"},
		{http.MethodPost, "/v1/compose/deployments"},
		{http.MethodGet, "/v1/compose/projects"},
		{http.MethodGet, "/v1/compose/projects/demo"},
		{http.MethodGet, "/v1/compose/projects/demo/runs"},
		{http.MethodPost, "/v1/compose/projects/demo/runs"},
		{http.MethodGet, "/v1/compose/projects/demo/runs/test-run"},
	} {
		request := httptest.NewRequest(route.method, route.path, nil)
		request.Header.Set("Authorization", "Bearer admin-test")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusNotFound {
			t.Errorf("%s %s returned %d, expected 404", route.method, route.path, response.Code)
		}
	}
}
