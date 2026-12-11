package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yosida95/uritemplate/v3"
)

const gatewayRefreshInterval = 30 * time.Second

var gatewayConnectionID = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
var gatewayEnvName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
var gatewayToolName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)

type gatewayConnection struct {
	ID          string `json:"id,omitempty"`
	URL         string `json:"url"`
	TokenEnv    string `json:"token_env,omitempty"`
	KeychainRef string `json:"keychain_ref,omitempty"`
	Enabled     bool   `json:"enabled"`
}

type gatewayConnectionView struct {
	gatewayConnection
	HasAPIKey bool `json:"has_api_key,omitempty"`
}

func (c gatewayConnection) view() gatewayConnectionView {
	stored := c.KeychainRef != ""
	c.KeychainRef = ""
	return gatewayConnectionView{c, stored}
}

type gatewayBinding struct {
	Connection gatewayConnection `json:"connection"`

	// Runtime state is protected by mcpGateway.mu and is never persisted.
	features         gatewayFeatures
	toolCount        int
	session          *gatewaySession
	checking         bool
	checkedAt        time.Time
	latency          time.Duration
	nextRefresh      time.Time
	issue            string
	credentialFailed bool
}

type gatewayFeatures struct {
	Tools     []*mcp.Tool
	Prompts   []*mcp.Prompt
	Resources []*mcp.Resource
	Templates []*mcp.ResourceTemplate
	Warnings  []string
}

type gatewayCall struct {
	At         time.Time `json:"at"`
	Tool       string    `json:"tool"`
	Outcome    string    `json:"outcome"`
	DurationMS int64     `json:"duration_ms"`
	Reason     string    `json:"reason,omitempty"`
}

type mcpGateway struct {
	filename  string
	token     string
	keychain  upstreamKeychain
	transport *http.Transport
	ctx       context.Context
	cancel    context.CancelFunc
	discovery chan struct{}
	cleanup   chan struct{}

	credentialMu sync.Mutex
	saveMu       sync.Mutex
	mu           sync.RWMutex
	bindings     map[string]*gatewayBinding
	server       *mcp.Server
	warm         chan struct{}
	warmUntil    time.Time
	cleanupWait  sync.WaitGroup

	callsMu   sync.Mutex
	calls     [50]gatewayCall
	callCount int
	callNext  int

	visitorsMu sync.Mutex
	visitors   map[string]time.Time

	toolsFile     string
	access        gatewayToolAccess
	clientServers map[string]*mcp.Server
}

var errUpstreamMissing = errors.New("找不到上游连接")

func openGateway(dataDir, token string) (*mcpGateway, error) {
	filename, err := filepath.Abs(filepath.Join(dataDir, "mcp-gateway.json"))
	if err != nil {
		return nil, err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConns = 256
	transport.MaxIdleConnsPerHost = 32
	g := &mcpGateway{
		filename: filename, token: token, transport: transport,
		bindings: make(map[string]*gatewayBinding), discovery: make(chan struct{}, 8), cleanup: make(chan struct{}, 16),
	}
	body, err := readFile(g.filename, maxRequestSize)
	if errors.Is(err, fs.ErrNotExist) {
		g.ctx, g.cancel = context.WithCancel(context.Background())
		return g, nil
	}
	if err != nil {
		return nil, err
	}
	// Older stores include a saved tool selection and cached schemas. Only connection settings survive migration.
	if err := json.Unmarshal(body, &g.bindings); err != nil {
		return nil, fmt.Errorf("invalid gateway configuration: %w", err)
	}
	if g.bindings == nil {
		return nil, errors.New("invalid gateway configuration")
	}
	for id, b := range g.bindings {
		if b == nil || b.Connection.ID != id || validateGatewayConnection(b.Connection) != nil {
			return nil, fmt.Errorf("invalid gateway connection %q", id)
		}
	}
	if err := g.loadToolAccess(); err != nil {
		return nil, err
	}
	g.ctx, g.cancel = context.WithCancel(context.Background())
	return g, nil
}

func validateGatewayConnection(c gatewayConnection) error {
	if len(c.ID) > 40 || !gatewayConnectionID.MatchString(c.ID) {
		return errors.New("connection ID must be lower-case kebab-case")
	}
	if len(c.URL) > 2048 {
		return errors.New("upstream URL is too long")
	}
	if _, err := serviceURL(c.URL); err != nil {
		return errors.New("use an HTTP(S) MCP URL without credentials, query or fragment")
	}
	if c.TokenEnv != "" && (len(c.TokenEnv) > 120 || !gatewayEnvName.MatchString(c.TokenEnv)) {
		return errors.New("invalid upstream token environment variable")
	}
	if c.KeychainRef != "" && (c.TokenEnv != "" || !validKeychainRef(c.KeychainRef)) {
		return errors.New("invalid upstream keychain reference")
	}
	switch c.TokenEnv {
	case "AGENTHUB_ADMIN_TOKEN", "AGENTHUB_READ_TOKEN", "AGENTHUB_MCP_TOKEN":
		return errors.New("an AirCat access token cannot serve as an upstream credential")
	}
	return nil
}

func gatewayAlias(id, tool string) string {
	return id + "__" + tool
}

func gatewaySchemaOK(tool *mcp.Tool) bool {
	if tool == nil {
		return false
	}
	input, _ := tool.InputSchema.(map[string]any)
	output, _ := tool.OutputSchema.(map[string]any)
	return input["type"] == "object" && (tool.OutputSchema == nil || output["type"] == "object")
}

func (g *mcpGateway) requireClientToken(w http.ResponseWriter, r *http.Request) bool {
	if bearerMatches(r, g.token) {
		return true
	}
	w.Header().Set("WWW-Authenticate", "Bearer")
	writeError(w, http.StatusUnauthorized, "valid AirCat gateway token required")
	return false
}

func (g *mcpGateway) start() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.buildLocked()
	g.warm = make(chan struct{})
	g.warmUntil = time.Now().Add(200 * time.Millisecond)
	for _, binding := range g.bindings {
		g.scheduleLocked(binding, false)
	}
	g.finishWarmupLocked(false)
}

func (g *mcpGateway) buildLocked() {
	full := g.assembleServer(func(string, string) bool { return true })
	servers := map[string]*mcp.Server{"": full}
	for _, client := range gatewayClients {
		entry := g.access.Clients[client]
		if !entry.restricted() {
			servers[client] = full
			continue
		}
		client := client
		servers[client] = g.assembleServer(func(id, name string) bool {
			return g.toolExposed(client, id, name)
		})
	}
	g.server = full
	g.clientServers = servers
}

func (g *mcpGateway) assembleServer(allow func(upstream, name string) bool) *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{Name: "aircat-gateway", Version: "0.1.0"}, &mcp.ServerOptions{
		Capabilities: &mcp.ServerCapabilities{
			Tools: &mcp.ToolCapabilities{}, Prompts: &mcp.PromptCapabilities{}, Resources: &mcp.ResourceCapabilities{},
		},
	})
	for id, binding := range g.bindings {
		if !binding.Connection.Enabled {
			continue
		}
		features := binding.features
		for _, original := range features.Tools {
			if !gatewaySchemaOK(original) || !allow(id, original.Name) {
				continue
			}
			tool := *original
			tool.Name = gatewayAlias(id, original.Name)
			srv.AddTool(&tool, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return g.invoke(ctx, binding, original.Name, req.Params.Arguments)
			})
		}
		for _, original := range features.Prompts {
			prompt := *original
			prompt.Name = gatewayAlias(id, original.Name)
			srv.AddPrompt(&prompt, func(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
				session, err := g.connect(ctx, binding)
				if err != nil {
					return nil, err
				}
				result, err := session.GetPrompt(ctx, &mcp.GetPromptParams{Name: original.Name, Arguments: req.Params.Arguments})
				g.release(binding, session, err)
				return result, err
			})
		}
		for _, original := range features.Resources {
			resource := *original
			resource.URI = gatewayResourceURI(id, original.URI)
			if _, err := url.Parse(resource.URI); err == nil {
				srv.AddResource(&resource, g.resourceReader(binding))
			}
		}
		for _, original := range features.Templates {
			template := *original
			template.URITemplate = gatewayResourceURI(id, original.URITemplate)
			if _, err := uritemplate.New(template.URITemplate); err == nil {
				srv.AddResourceTemplate(&template, g.resourceReader(binding))
			}
		}
	}
	srv.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			g.observeRequest(method, req)
			return next(ctx, method, req)
		}
	})
	return srv
}

func gatewayResourceURI(id, uri string) string {
	return "aircat://" + id + "/" + uri
}

func (g *mcpGateway) resourceReader(binding *gatewayBinding) mcp.ResourceHandler {
	return func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		id := binding.Connection.ID
		uri := strings.TrimPrefix(req.Params.URI, gatewayResourceURI(id, ""))
		session, err := g.connect(ctx, binding)
		if err != nil {
			return nil, err
		}
		result, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: uri})
		g.release(binding, session, err)
		if err == nil && result != nil {
			for _, item := range result.Contents {
				item.URI = gatewayResourceURI(id, item.URI)
			}
		}
		return result, err
	}
}

type upstreamTransport struct {
	endpoint string
	token    string
	base     http.RoundTripper
	status   *atomic.Int32
}

func (t upstreamTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// Only the configured endpoint receives the credential. The HTTP client rejects redirects.
	if t.token != "" && req.URL.String() == t.endpoint {
		req = req.Clone(req.Context())
		req.Header.Set("Authorization", "Bearer "+t.token)
	}
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	res, err := base.RoundTrip(req)
	if res != nil && res.StatusCode >= 300 && t.status != nil {
		t.status.Store(int32(res.StatusCode))
	}
	return res, err
}

func (g *mcpGateway) dial(ctx context.Context, c gatewayConnection, token string) (*mcp.ClientSession, error) {
	endpoint, err := serviceURL(c.URL)
	if err != nil {
		return nil, errors.New("上游 URL 无效")
	}
	var status atomic.Int32
	client := newHTTPClient()
	client.Transport = upstreamTransport{endpoint: endpoint.String(), token: token, base: g.transport, status: &status}
	upstream := mcp.NewClient(&mcp.Implementation{Name: "aircat-gateway", Version: "1"}, nil)
	transport := func() *mcp.StreamableClientTransport {
		return &mcp.StreamableClientTransport{Endpoint: endpoint.String(), HTTPClient: client, MaxRetries: -1, DisableStandaloneSSE: true}
	}
	session, err := upstream.Connect(ctx, transport(), &mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
	code := status.Load()
	if err != nil && ctx.Err() == nil && code != 401 && code != 403 {
		status.Store(0)
		session, err = upstream.Connect(ctx, transport(), nil)
		if last := status.Load(); last != 0 {
			code = last
		}
	}
	if err == nil {
		return session, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return nil, gatewayDialError(err, code)
}

func gatewayDialError(err error, code int32) error {
	switch code {
	case http.StatusUnauthorized, http.StatusForbidden:
		return errors.New("上游拒绝了凭据")
	}
	if code >= 300 {
		return fmt.Errorf("上游返回了 HTTP %d，没有完成 MCP 握手", code)
	}
	if err == nil {
		return errors.New("无法完成上游 MCP 握手，请检查地址和网络")
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return errors.New("上游没有在时限内响应")
	}
	if errors.Is(err, syscall.ECONNREFUSED) || strings.Contains(strings.ToLower(err.Error()), "connection refused") {
		return errors.New("这个地址上没有服务")
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || strings.Contains(strings.ToLower(err.Error()), "eof") {
		return errors.New("上游断开了连接，没有返回 MCP 响应")
	}
	return errors.New("无法完成上游 MCP 握手，请检查地址和网络")
}

func (g *mcpGateway) save(c gatewayConnection) error {
	g.saveMu.Lock()
	defer g.saveMu.Unlock()
	g.mu.RLock()
	previous := g.bindings[c.ID]
	next := maps.Clone(g.bindings)
	g.mu.RUnlock()
	binding := &gatewayBinding{Connection: c}
	if previous != nil && previous.Connection == c {
		binding = previous
	}
	next[c.ID] = binding
	data, err := json.MarshalIndent(next, "", "  ")
	if err != nil || len(data) > maxRequestSize {
		return errors.New("gateway configuration exceeds supported size")
	}
	if err := writeGatewayFile(g.filename, data); err != nil {
		return errors.New("could not save gateway configuration")
	}
	if previous == binding {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.bindings = next
	if previous != nil && previous.session != nil {
		go previous.session.Close()
	}
	if g.server != nil {
		g.buildLocked()
		g.scheduleLocked(binding, false)
		g.finishWarmupLocked(false)
	}
	return nil
}

func writeGatewayFile(filename string, data []byte) error {
	dir := filepath.Dir(filename)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".mcp-gateway-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), filename)
}

func (g *mcpGateway) invoke(ctx context.Context, binding *gatewayBinding, name string, args json.RawMessage) (*mcp.CallToolResult, error) {
	c := binding.Connection
	start := time.Now()
	entry := gatewayCall{At: start.UTC(), Tool: gatewayAlias(c.ID, name), Outcome: "error"}
	defer func() {
		entry.DurationMS = time.Since(start).Milliseconds()
		g.recordCall(entry)
	}()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	session, err := g.connect(ctx, binding)
	if err != nil {
		entry.Reason = gatewayCallFailure(ctx, "connection")
		return nil, err
	}
	params := &mcp.CallToolParams{Name: name}
	if len(args) > 0 {
		params.Arguments = args
	}
	result, err := session.CallTool(ctx, params)
	g.release(binding, session, err)
	if err != nil || result == nil {
		entry.Reason = gatewayCallFailure(ctx, "upstream")
		return nil, errors.New("upstream MCP call failed")
	}
	if result.IsError {
		entry.Reason = "tool"
	} else {
		entry.Outcome = "ok"
	}
	for _, item := range result.Content {
		if link, ok := item.(*mcp.ResourceLink); ok {
			link.URI = gatewayResourceURI(c.ID, link.URI)
		}
	}
	return result, nil
}

func (g *mcpGateway) forward(w http.ResponseWriter, r *http.Request) {
	if !g.requireClientToken(w, r) {
		return
	}
	g.mu.RLock()
	binding := g.bindings[r.PathValue("id")]
	g.mu.RUnlock()
	if binding == nil || !binding.Connection.Enabled {
		http.NotFound(w, r)
		return
	}
	c := binding.Connection
	target, _ := url.Parse(c.URL)
	token, err := g.upstreamToken(c)
	if err != nil {
		writeError(w, http.StatusBadGateway, "upstream MCP credential is missing")
		return
	}
	proxy := httputil.ReverseProxy{
		Transport: g.transport,
		Rewrite: func(req *httputil.ProxyRequest) {
			req.Out.URL = target
			req.Out.Host = target.Host
			for _, name := range []string{"Authorization", "Proxy-Authorization", "Cookie", "Origin"} {
				req.Out.Header.Del(name)
			}
			if token != "" {
				req.Out.Header.Set("Authorization", "Bearer "+token)
			}
		},
		ModifyResponse: func(res *http.Response) error {
			if res.StatusCode >= 300 && res.StatusCode < 400 && res.Header.Get("Location") != "" {
				return errors.New("MCP upstream redirected; configure the final URL")
			}
			res.Header.Del("Set-Cookie")
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			writeError(w, http.StatusBadGateway, "upstream MCP request failed")
		},
	}
	proxy.ServeHTTP(w, r)
}

func (h hub) canEditUpstreamKeys(r *http.Request) bool {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	host := r.Host
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	return h.admin != "" && h.gateway.keychain != nil && err == nil && isLoopback(peer) && isLoopback(strings.Trim(host, "[]"))
}

func (h hub) gatewayProbe(w http.ResponseWriter, r *http.Request) {
	var input gatewayInput
	if !readJSONRequest(w, r, &input) {
		return
	}
	if input.APIKey != nil && !h.canEditUpstreamKeys(r) {
		writeError(w, http.StatusForbidden, "请在本机 AirCat 桌面端使用钥匙串")
		return
	}
	g := h.gateway
	c, err := g.prepareUpstream(input, g.previousConnection(input.ID))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	start := time.Now()
	features, err := g.probe(r.Context(), c, input.APIKey)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	names := make([]string, 0, len(features.Tools))
	for _, tool := range features.Tools {
		if gatewaySchemaOK(tool) {
			names = append(names, tool.Name)
		}
	}
	slices.Sort(names)
	writeJSON(w, http.StatusOK, map[string]any{"tools": names, "prompt_count": len(features.Prompts), "resource_count": len(features.Resources) + len(features.Templates), "warnings": features.Warnings, "latency_ms": time.Since(start).Milliseconds()})
}

func (h hub) gatewaySave(w http.ResponseWriter, r *http.Request) {
	var input gatewayInput
	if !readJSONRequest(w, r, &input) {
		return
	}
	if input.ID != r.PathValue("id") {
		writeError(w, http.StatusBadRequest, "connection ID does not match the request")
		return
	}
	g := h.gateway
	g.credentialMu.Lock()
	defer g.credentialMu.Unlock()
	previous := g.previousConnection(input.ID)
	c, err := g.prepareUpstream(input, previous)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if (input.APIKey != nil || c.KeychainRef != previous.KeychainRef) && !h.canEditUpstreamKeys(r) {
		writeError(w, http.StatusForbidden, "请在本机 AirCat 桌面端使用钥匙串")
		return
	}
	if err := g.saveUpstream(c, previous, input.APIKey); err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	saved := c.view()
	saved.HasAPIKey = saved.HasAPIKey || input.APIKey != nil
	writeJSON(w, http.StatusOK, saved)
}
