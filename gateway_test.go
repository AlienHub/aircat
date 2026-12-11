package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestGatewayHTTPFlow(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	t.Setenv("TEST_MCP_UPSTREAM_SECRET", "upstream-only")
	var reads, writes atomic.Int32
	var delayDelete atomic.Bool
	releaseDelete := make(chan struct{})
	upstream := mcp.NewServer(&mcp.Implementation{Name: "test-upstream", Version: "1"}, nil)
	for name, counter := range map[string]*atomic.Int32{"task_get": &reads, "task_create": &writes} {
		mcp.AddTool(upstream, &mcp.Tool{Name: name}, func(_ context.Context, _ *mcp.CallToolRequest, args struct {
			ID string `json:"id"`
		}) (*mcp.CallToolResult, map[string]string, error) {
			counter.Add(1)
			return nil, map[string]string{"id": args.ID, "status": "todo"}, nil
		})
	}
	upstream.AddPrompt(&mcp.Prompt{Name: "brief"}, func(_ context.Context, _ *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		return &mcp.GetPromptResult{Description: "upstream prompt", Messages: []*mcp.PromptMessage{{Role: "user", Content: &mcp.TextContent{Text: "Prepare a brief"}}}}, nil
	})
	readResource := func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: req.Params.URI, MIMEType: "text/plain", Text: "upstream resource"}}}, nil
	}
	upstream.AddResource(&mcp.Resource{Name: "status", URI: "notes://status"}, readResource)
	upstream.AddResourceTemplate(&mcp.ResourceTemplate{Name: "notes", URITemplate: "notes://status/{id}"}, readResource)
	upstreamHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return upstream }, &mcp.StreamableHTTPOptions{JSONResponse: true})
	upstreamHTTP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer upstream-only" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodDelete && delayDelete.Load() {
			select {
			case <-releaseDelete:
			case <-r.Context().Done():
				return
			}
		}
		upstreamHandler.ServeHTTP(w, r)
	}))
	defer upstreamHTTP.Close()
	data := t.TempDir()
	legacy := `{"devboard":{"connection":{"id":"devboard","url":` + `"` + upstreamHTTP.URL + `","token_env":"TEST_MCP_UPSTREAM_SECRET","enabled":true,"tools":["task_get"]},"tool_schemas":[]}}`
	if err := os.WriteFile(data+"/mcp-gateway.json", []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	gateway, err := openGateway(data, "gateway-client")
	if err != nil {
		t.Fatal(err)
	}
	defer gateway.close()
	defer close(releaseDelete)
	server := httptest.NewServer(hub{admin: "admin", gateway: gateway}.routes())
	defer server.Close()
	c := gatewayConnection{ID: "devboard", URL: upstreamHTTP.URL, TokenEnv: "TEST_MCP_UPSTREAM_SECRET", Enabled: true}
	put := func(token string, want int) {
		t.Helper()
		body, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		r, err := http.NewRequestWithContext(ctx, http.MethodPut, server.URL+"/v1/mcp/connections/devboard", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != want {
			var result any
			_ = json.NewDecoder(res.Body).Decode(&result)
			t.Fatalf("save returned %d, expected %d: %v", res.StatusCode, want, result)
		}
	}
	put("gateway-client", http.StatusUnauthorized)
	for _, path := range []string{"/mcp", "/mcp/devboard"} {
		for _, token := range []string{"", "reader", "admin"} {
			r, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+path, nil)
			if err != nil {
				t.Fatal(err)
			}
			if token != "" {
				r.Header.Set("Authorization", "Bearer "+token)
			}
			res, err := server.Client().Do(r)
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			if res.StatusCode != http.StatusUnauthorized || res.Header.Get("WWW-Authenticate") != "Bearer" {
				t.Fatalf("%s accepted a request without the gateway token: %d", path, res.StatusCode)
			}
		}
	}
	connect := func(path, token string) *mcp.ClientSession {
		t.Helper()
		return dialGateway(t, ctx, server.URL+path, token, "")
	}
	connectNamed := func(path, token, clientName string) *mcp.ClientSession {
		t.Helper()
		return dialGateway(t, ctx, server.URL+path, token, clientName)
	}
	names := func(s *mcp.ClientSession) []string {
		t.Helper()
		tools, err := s.ListTools(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		var result []string
		for _, tool := range tools.Tools {
			result = append(result, tool.Name)
		}
		return result
	}
	client := connect("/mcp", "gateway-client")
	if got := names(client); !slices.Equal(got, []string{"devboard__task_create", "devboard__task_get"}) {
		t.Fatalf("tools visible to gateway client: %v", got)
	}
	catalogReq, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/v1/mcp/connections/devboard/tools", nil)
	if err != nil {
		t.Fatal(err)
	}
	catalogReq.Header.Set("Authorization", "Bearer admin")
	catalogRes, err := http.DefaultClient.Do(catalogReq)
	if err != nil {
		t.Fatal(err)
	}
	defer catalogRes.Body.Close()
	var catalog struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.NewDecoder(catalogRes.Body).Decode(&catalog); err != nil || catalogRes.StatusCode != http.StatusOK {
		t.Fatalf("tool catalog: %d %v", catalogRes.StatusCode, err)
	}
	gotTools := make([]string, len(catalog.Tools))
	for i, tool := range catalog.Tools {
		gotTools[i] = tool.Name
	}
	if !slices.Equal(gotTools, []string{"task_create", "task_get"}) {
		t.Fatalf("tool catalog: %v", gotTools)
	}
	missing, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/v1/mcp/connections/missing/tools", nil)
	if err != nil {
		t.Fatal(err)
	}
	missing.Header.Set("Authorization", "Bearer admin")
	missingRes, err := http.DefaultClient.Do(missing)
	if err != nil {
		t.Fatal(err)
	}
	missingRes.Body.Close()
	if missingRes.StatusCode != http.StatusNotFound {
		t.Fatalf("missing tool catalog: %d", missingRes.StatusCode)
	}
	put("admin", http.StatusOK)
	persisted, err := os.ReadFile(gateway.filename)
	if err != nil || bytes.Contains(persisted, []byte("upstream-only")) || bytes.Contains(persisted, []byte("gateway-client")) || bytes.Contains(persisted, []byte("tool_schemas")) {
		t.Fatalf("unexpected persisted gateway fields: %v", err)
	}
	if _, err := openGateway(data, "gateway-client"); err != nil {
		t.Fatalf("reloaded config: %v", err)
	}
	call := func(s *mcp.ClientSession, tool string, wantOK bool) {
		t.Helper()
		result, err := s.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: map[string]string{"id": "TEST-1"}})
		ok := err == nil && result != nil && !result.IsError
		if ok != wantOK {
			t.Fatalf("call %s: %v / %v", tool, result, err)
		}
		if wantOK && result.StructuredContent.(map[string]any)["id"] != "TEST-1" {
			t.Fatalf("proxy changed structured result: %v", result)
		}
	}
	const parallelClients = 4
	responses := make(chan error, parallelClients)
	for range parallelClients {
		session := connect("/mcp", "gateway-client")
		go func() {
			result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "devboard__task_get", Arguments: map[string]string{"id": "TEST-1"}})
			if err != nil || result == nil || result.IsError {
				responses <- fmt.Errorf("result: %v, error: %w", result, err)
				return
			}
			responses <- nil
		}()
	}
	for range parallelClients {
		if err := <-responses; err != nil {
			t.Fatalf("parallel gateway call failed: %v", err)
		}
	}
	call(client, "devboard__task_get", true)
	call(client, "devboard__task_create", true)
	upstream.RemoveTools("task_create")
	gateway.refresh("devboard", true)
	waitForGatewayDiscovery(t, gateway, "devboard")
	if got := names(client); slices.Contains(got, "devboard__task_create") {
		t.Fatalf("tools did not reflect upstream removal: %v", got)
	}
	call(client, "devboard__task_create", false)
	prompt, err := client.GetPrompt(ctx, &mcp.GetPromptParams{Name: "devboard__brief"})
	if err != nil || prompt.Description != "upstream prompt" {
		t.Fatalf("aggregate prompt: %v / %v", prompt, err)
	}
	uri := "aircat://devboard/notes://status/TEST-1"
	resource, err := client.ReadResource(ctx, &mcp.ReadResourceParams{URI: uri})
	if err != nil || resource.Contents[0].URI != uri || resource.Contents[0].Text != "upstream resource" {
		t.Fatalf("aggregate resource: %v / %v", resource, err)
	}
	native := connect("/mcp/devboard", "gateway-client")
	if native.InitializeResult().ServerInfo.Name != "test-upstream" || !slices.Contains(names(native), "task_get") {
		t.Fatal("native endpoint changed upstream identity or tool names")
	}
	call(native, "task_get", true)
	resource, err = native.ReadResource(ctx, &mcp.ReadResourceParams{URI: "notes://status"})
	if err != nil || resource.Contents[0].URI != "notes://status" {
		t.Fatalf("native resource: %v / %v", resource, err)
	}
	delayDelete.Store(true)
	callCtx, cancelCall := context.WithTimeout(ctx, time.Second)
	result, err := client.CallTool(callCtx, &mcp.CallToolParams{Name: "devboard__task_get", Arguments: map[string]string{"id": "TEST-1"}})
	cancelCall()
	delayDelete.Store(false)
	if err != nil || result.IsError {
		t.Fatalf("completed tool call waited for session deletion: %v / %v", result, err)
	}
	readsBeforeGrant := reads.Load()
	hide, err := http.NewRequestWithContext(ctx, http.MethodPut, server.URL+"/v1/mcp/connections/devboard/tools/task_get", strings.NewReader(`{"client":"cursor","enabled":false}`))
	if err != nil {
		t.Fatal(err)
	}
	hide.Header.Set("Authorization", "Bearer admin")
	hide.Header.Set("Content-Type", "application/json")
	hideRes, err := http.DefaultClient.Do(hide)
	if err != nil {
		t.Fatal(err)
	}
	hideBody, _ := io.ReadAll(hideRes.Body)
	hideRes.Body.Close()
	if hideRes.StatusCode != http.StatusOK {
		t.Fatalf("hide tool: %d %s", hideRes.StatusCode, hideBody)
	}
	cursor := connectNamed("/mcp", "gateway-client", "cursor")
	if got := names(cursor); slices.Contains(got, "devboard__task_get") {
		t.Fatalf("cursor still sees a hidden tool: %v", got)
	}
	call(cursor, "devboard__task_get", false)
	if reads.Load() != readsBeforeGrant {
		t.Fatal("hidden tool reached the upstream")
	}
	if got := names(client); !slices.Contains(got, "devboard__task_get") {
		t.Fatalf("unnamed client lost a tool: %v", got)
	}
	closeUpstream, err := http.NewRequestWithContext(ctx, http.MethodPut, server.URL+"/v1/mcp/connections/devboard/access", strings.NewReader(`{"client":"codex","enabled":false}`))
	if err != nil {
		t.Fatal(err)
	}
	closeUpstream.Header.Set("Authorization", "Bearer admin")
	closeUpstream.Header.Set("Content-Type", "application/json")
	closeRes, err := http.DefaultClient.Do(closeUpstream)
	if err != nil {
		t.Fatal(err)
	}
	closeRes.Body.Close()
	if closeRes.StatusCode != http.StatusOK {
		t.Fatalf("close upstream: %d", closeRes.StatusCode)
	}
	codex := connectNamed("/mcp", "gateway-client", "codex")
	if got := names(codex); len(got) != 0 {
		t.Fatalf("codex still sees a closed upstream: %v", got)
	}
	if got := names(client); !slices.Contains(got, "devboard__task_get") {
		t.Fatalf("closing one client hid the tool from everyone: %v", got)
	}
	c.Enabled = false
	put("admin", http.StatusOK)
	call(client, "devboard__task_get", false)
	if reads.Load() != 3+parallelClients || writes.Load() != 1 {
		t.Fatal("unexpected number of forwarded calls")
	}
}

type clientHeaderTransport struct {
	base   http.RoundTripper
	client string
}

func (t clientHeaderTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.client != "" {
		req = req.Clone(req.Context())
		req.Header.Set(gatewayClientHeader, t.client)
	}
	return t.base.RoundTrip(req)
}

func dialGateway(t *testing.T, ctx context.Context, endpoint, token, clientName string) *mcp.ClientSession {
	t.Helper()
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: endpoint, HTTPClient: &http.Client{Transport: clientHeaderTransport{
			base: upstreamTransport{endpoint: endpoint, token: token}, client: clientName,
		}}, DisableStandaloneSSE: true,
	}, &mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	return session
}

func waitForGatewayDiscovery(t *testing.T, g *mcpGateway, id string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		g.mu.RLock()
		binding := g.bindings[id]
		done := binding != nil && !binding.checking && !binding.checkedAt.IsZero()
		g.mu.RUnlock()
		if done {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("discovery did not complete for %s", id)
}

func TestGatewayDiscoveryDoesNotBlockHealthyUpstreams(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	block := make(chan struct{})
	var unavailable atomic.Bool
	var calls atomic.Int32
	var handshakes atomic.Int32
	upstream := mcp.NewServer(&mcp.Implementation{Name: "stateless", Version: "1"}, nil)
	upstream.AddTool(&mcp.Tool{Name: "echo", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			calls.Add(1)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
		})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return upstream },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	fast := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if unavailable.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		var request struct{ Method string }
		body, _ := io.ReadAll(r.Body)
		if json.Unmarshal(body, &request) == nil && request.Method == "initialize" {
			handshakes.Add(1)
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		handler.ServeHTTP(w, r)
	}))
	defer fast.Close()
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-block:
			handler.ServeHTTP(w, r)
		case <-r.Context().Done():
		}
	}))
	defer slow.Close()
	defer close(block)
	dir := t.TempDir()
	g, err := openGateway(dir, "gateway-token")
	if err != nil {
		t.Fatal(err)
	}
	defer g.close()
	for id, endpoint := range map[string]string{"fast": fast.URL, "slow": slow.URL} {
		if err := g.save(gatewayConnection{ID: id, URL: endpoint, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	server := httptest.NewServer(hub{gateway: g, admin: "admin"}.routes())
	defer server.Close()
	waitForGatewayDiscovery(t, g, "fast")
	endpoint := server.URL + "/mcp"
	client, err := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: endpoint, HTTPClient: &http.Client{Transport: upstreamTransport{endpoint: endpoint, token: "gateway-token"}}, DisableStandaloneSSE: true,
	}, &mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	request := func(method, path, token string, want int) []byte {
		t.Helper()
		r, err := http.NewRequestWithContext(ctx, method, server.URL+path, strings.NewReader(`{"id":"fast"}`))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		res, err := server.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != want {
			t.Fatalf("%s %s: %d, %s, %v", method, path, res.StatusCode, data, err)
		}
		return data
	}
	if data := request(http.MethodGet, "/v1/mcp/gateway", "admin", http.StatusOK); !bytes.Contains(data, []byte(`"id":"slow"`)) || !bytes.Contains(data, []byte(`"checking":true`)) {
		t.Fatalf("pending check missing from status: %s", data)
	}
	request(http.MethodPost, "/v1/mcp/refresh", "gateway-token", http.StatusUnauthorized)
	for range 5 {
		result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "fast__echo"})
		if err != nil || result.IsError {
			t.Fatalf("tool call while unrelated upstream is blocked: %v, %v", result, err)
		}
	}
	if got := handshakes.Load(); got != 1 {
		t.Fatalf("warm calls caused %d handshakes, want 1 total", got)
	}
	unavailable.Store(true)
	request(http.MethodPost, "/v1/mcp/refresh", "admin", http.StatusAccepted)
	waitForGatewayDiscovery(t, g, "fast")
	tools, err := client.ListTools(ctx, nil)
	if err != nil || !slices.ContainsFunc(tools.Tools, func(tool *mcp.Tool) bool { return tool.Name == "fast__echo" }) {
		t.Fatalf("last successful catalog was lost: %v, %v", tools, err)
	}
	if data := request(http.MethodGet, "/v1/mcp/gateway", "admin", http.StatusOK); !bytes.Contains(data, []byte(`"status":"unavailable"`)) {
		t.Fatalf("failure was not reported: %s", data)
	}
	unavailable.Store(false)
	request(http.MethodPost, "/v1/mcp/refresh", "admin", http.StatusAccepted)
	waitForGatewayDiscovery(t, g, "fast")
	if data := request(http.MethodGet, "/v1/mcp/gateway", "admin", http.StatusOK); !bytes.Contains(data, []byte(`"status":"ready"`)) || !bytes.Contains(data, []byte(`"sample_count":5`)) {
		t.Fatalf("recovery or call metrics missing: %s", data)
	}
	if calls.Load() != 5 {
		t.Fatalf("unexpected forwarded call count: %d", calls.Load())
	}
}
