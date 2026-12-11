package main

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const maxRequestSize = 8 << 20

type hub struct {
	publicURL string
	admin     string
	gateway   *mcpGateway
}

func (h hub) routes() http.Handler {
	mux := http.NewServeMux()
	h.registerWeb(mux)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	if h.gateway != nil {
		mux.Handle("GET /v1/mcp/gateway", h.authorizeAdmin(http.HandlerFunc(h.gatewayState)))
		mux.Handle("POST /v1/mcp/refresh", h.authorizeAdmin(http.HandlerFunc(h.gatewayRefresh)))
		mux.Handle("POST /v1/mcp/probe", h.authorizeAdmin(http.HandlerFunc(h.gatewayProbe)))
		mux.Handle("PUT /v1/mcp/connections/{id}", h.authorizeAdmin(http.HandlerFunc(h.gatewaySave)))
		mux.Handle("GET /v1/mcp/connections/{id}/tools", h.authorizeAdmin(http.HandlerFunc(h.gatewayToolCatalog)))
		mux.Handle("PUT /v1/mcp/connections/{id}/access", h.authorizeAdmin(http.HandlerFunc(h.gatewaySetAccess)))
		mux.Handle("PUT /v1/mcp/connections/{id}/tools/{name}", h.authorizeAdmin(http.HandlerFunc(h.gatewaySetTool)))
		mux.HandleFunc("/mcp/{id}", h.gateway.forward)
		mux.Handle("/mcp", h.gateway.aggregateHandler())
	}
	return http.NewCrossOriginProtection().Handler(mux)
}

func (g *mcpGateway) aggregateHandler() http.Handler {
	g.start()
	handler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		return g.serverFor(r.Context(), gatewayClientID(r.Header.Get(gatewayClientHeader), r.UserAgent(), ""))
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, PropagateRequestCancellation: true})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !g.requireClientToken(w, r) {
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		g.noteClient(gatewayClientID(r.Header.Get(gatewayClientHeader), r.UserAgent(), ""))
		handler.ServeHTTP(w, r)
	})
}

func bearerMatches(r *http.Request, expected string) bool {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return ok && expected != "" && subtle.ConstantTimeCompare([]byte(token), []byte(expected)) == 1
}

func (h hub) authorizeAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h.admin != "" && !bearerMatches(r, h.admin) {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeError(w, http.StatusUnauthorized, "valid AirCat management token required")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func readJSONRequest(w http.ResponseWriter, r *http.Request, target any) bool {
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if media != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "expected application/json")
		return false
	}
	if err := decodeJSON(http.MaxBytesReader(w, r.Body, maxRequestSize), target); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, result any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(result)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func isLoopback(host string) bool {
	return strings.EqualFold(host, "localhost") || net.ParseIP(host).IsLoopback()
}

func readFile(filename string, limit int) ([]byte, error) {
	info, err := os.Lstat(filename)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > int64(limit) {
		return nil, fmt.Errorf("%s must be a regular file of at most %d bytes", filename, limit)
	}
	file, err := os.Open(filename)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err == nil && len(body) > limit {
		return nil, fmt.Errorf("%s exceeds %d bytes", filename, limit)
	}
	return body, err
}

func decodeJSON(reader io.Reader, result any) error {
	decoder := json.NewDecoder(reader)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(result); err != nil {
		return err
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
		return errors.New("expected one JSON document")
	}
	return nil
}

func serviceURL(value string) (*url.URL, error) {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Hostname() == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return nil, errors.New("expected an absolute URL without credentials, query or fragment")
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return nil, errors.New("expected an HTTP or HTTPS URL")
	}
	return parsed, nil
}
