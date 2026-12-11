package main

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (g *mcpGateway) current(ctx context.Context) *mcp.Server {
	return g.serverFor(ctx, "")
}

func (g *mcpGateway) serverFor(ctx context.Context, client string) *mcp.Server {
	g.mu.RLock()
	warm, remaining := g.warm, time.Until(g.warmUntil)
	g.mu.RUnlock()
	if warm != nil && remaining > 0 {
		select {
		case <-warm:
		case <-time.After(remaining):
		case <-ctx.Done():
		}
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	if server := g.clientServers[client]; server != nil {
		return server
	}
	return g.server
}

func (g *mcpGateway) finishWarmupLocked(found bool) {
	if g.warm == nil {
		return
	}
	if !found {
		for _, binding := range g.bindings {
			if binding.checking {
				return
			}
		}
	}
	close(g.warm)
	g.warm = nil
}

func (g *mcpGateway) runDiscovery() {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-g.ctx.Done():
			return
		case <-ticker.C:
			g.refresh("", false)
		}
	}
}

func (g *mcpGateway) refresh(id string, force bool) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if id != "" {
		binding := g.bindings[id]
		if binding == nil || !binding.Connection.Enabled {
			return false
		}
		g.scheduleLocked(binding, force)
		return true
	}
	for _, binding := range g.bindings {
		g.scheduleLocked(binding, force)
	}
	return true
}

func (g *mcpGateway) scheduleLocked(binding *gatewayBinding, force bool) {
	if !binding.Connection.Enabled || binding.checking || g.ctx.Err() != nil ||
		(!force && time.Now().Before(binding.nextRefresh)) {
		return
	}
	binding.checking = true
	go g.discover(binding)
}

func (g *mcpGateway) discover(binding *gatewayBinding) {
	select {
	case <-g.ctx.Done():
		return
	case g.discovery <- struct{}{}:
	}
	defer func() { <-g.discovery }()
	start := time.Now()
	ctx, cancel := context.WithTimeout(g.ctx, 12*time.Second)
	defer cancel()
	var features gatewayFeatures
	var session *mcp.ClientSession
	token, err := g.upstreamToken(binding.Connection)
	credentialReady := err == nil
	if credentialReady {
		// A new handshake picks up capability changes and bypasses SDK list caches.
		session, err = g.dial(ctx, binding.Connection, token)
		if err == nil {
			features, err = readGatewayFeatures(ctx, session)
		}
	}
	defer func() {
		if session != nil {
			g.closeSession(session)
		}
	}()

	g.mu.Lock()
	defer g.mu.Unlock()
	if g.bindings[binding.Connection.ID] != binding || g.ctx.Err() != nil {
		return
	}
	binding.checking = false
	binding.checkedAt = time.Now().UTC()
	binding.latency = time.Since(start)
	binding.nextRefresh = binding.checkedAt.Add(gatewayRefreshInterval)
	binding.issue = ""
	binding.credentialFailed = !credentialReady
	if err != nil {
		binding.issue = discoveryIssue(err)
	} else {
		features.keepLastGood(binding.features)
		changed := !reflect.DeepEqual(binding.features, features)
		cached := binding.session
		if session.ID() == "" && (cached == nil || cached.token != token || changed ||
			!reflect.DeepEqual(cached.InitializeResult(), session.InitializeResult())) {
			binding.session = &gatewaySession{ClientSession: session, token: token}
			session = nil
			if cached != nil {
				go cached.Close()
			}
		}
		if changed {
			binding.features = features
			binding.toolCount = usableGatewayTools(features)
			g.buildLocked()
		}
	}
	g.finishWarmupLocked(err == nil)
}

func discoveryIssue(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "读取上游 MCP 超时"
	case errors.Is(err, mcp.ErrConnectionClosed), errors.Is(err, mcp.ErrSessionMissing):
		return "上游 MCP 连接已中断，稍后重试"
	default:
		return err.Error()
	}
}

func (g *mcpGateway) probe(ctx context.Context, c gatewayConnection, supplied *string) (gatewayFeatures, error) {
	var token string
	if supplied != nil {
		token = *supplied
	} else {
		var err error
		if token, err = g.upstreamToken(c); err != nil {
			return gatewayFeatures{}, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	session, err := g.dial(ctx, c, token)
	if err != nil {
		return gatewayFeatures{}, errors.New(discoveryIssue(err))
	}
	defer g.closeSession(session)
	features, err := readGatewayFeatures(ctx, session)
	if err != nil {
		return features, errors.New(discoveryIssue(err))
	}
	return features, nil
}

func readGatewayFeatures(ctx context.Context, session *mcp.ClientSession) (gatewayFeatures, error) {
	caps := session.InitializeResult().Capabilities
	if caps == nil || (caps.Tools == nil && caps.Prompts == nil && caps.Resources == nil) {
		if err := session.Ping(ctx, nil); err != nil {
			if ctx.Err() != nil {
				return gatewayFeatures{}, ctx.Err()
			}
			if errors.Is(err, mcp.ErrConnectionClosed) || errors.Is(err, mcp.ErrSessionMissing) {
				return gatewayFeatures{}, err
			}
			return gatewayFeatures{}, errors.New("上游 MCP 未响应连通性检查")
		}
		return gatewayFeatures{}, nil
	}
	var features gatewayFeatures
	var problems [4]error
	var wait sync.WaitGroup
	if caps.Tools != nil {
		wait.Go(func() { features.Tools, problems[0] = discoverItems(session.Tools(ctx, nil)) })
	}
	if caps.Prompts != nil {
		wait.Go(func() { features.Prompts, problems[1] = discoverItems(session.Prompts(ctx, nil)) })
	}
	if caps.Resources != nil {
		wait.Go(func() { features.Resources, problems[2] = discoverItems(session.Resources(ctx, nil)) })
		wait.Go(func() { features.Templates, problems[3] = discoverItems(session.ResourceTemplates(ctx, nil)) })
	}
	wait.Wait()
	if ctx.Err() != nil {
		return features, ctx.Err()
	}
	for i, err := range problems {
		if errors.Is(err, mcp.ErrConnectionClosed) || errors.Is(err, mcp.ErrSessionMissing) {
			return features, err
		}
		if err != nil {
			features.Warnings = append(features.Warnings, gatewayCapabilityNames[i])
		}
	}
	return features, nil
}

var gatewayCapabilityNames = [...]string{"tools", "prompts", "resources", "resource templates"}

func (f *gatewayFeatures) keepLastGood(previous gatewayFeatures) {
	// If a whole capability listing fails, retain its last known complete list.
	for _, warning := range f.Warnings {
		switch warning {
		case "tools":
			f.Tools = previous.Tools
		case "prompts":
			f.Prompts = previous.Prompts
		case "resources":
			f.Resources = previous.Resources
		case "resource templates":
			f.Templates = previous.Templates
		}
	}
}

func discoverItems[T any](items func(func(*T, error) bool)) ([]*T, error) {
	var list []*T
	for item, err := range items {
		if err != nil {
			return nil, err
		}
		list = append(list, item)
	}
	return list, nil
}

func (h hub) gatewayRefresh(w http.ResponseWriter, r *http.Request) {
	var request struct {
		ID string `json:"id"`
	}
	if !readJSONRequest(w, r, &request) {
		return
	}
	if !h.gateway.refresh(request.ID, true) {
		writeError(w, http.StatusNotFound, "找不到已启用的上游连接")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "checking"})
}

func clipText(value string, limit int) string {
	value = strings.Join(strings.Fields(value), " ")
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit-1]) + "…"
}

type gatewayToolView struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Clients     map[string]bool `json:"clients"`
}

func (h hub) gatewayToolCatalog(w http.ResponseWriter, r *http.Request) {
	g := h.gateway
	g.mu.RLock()
	binding := g.bindings[r.PathValue("id")]
	if binding == nil {
		g.mu.RUnlock()
		writeError(w, http.StatusNotFound, "找不到上游连接")
		return
	}
	tools := make([]gatewayToolView, 0, len(binding.features.Tools))
	for _, tool := range binding.features.Tools {
		if !gatewaySchemaOK(tool) || !gatewayToolName.MatchString(tool.Name) {
			continue
		}
		tools = append(tools, gatewayToolView{
			Name: tool.Name, Description: clipText(tool.Description, 280), Clients: g.toolClients(binding.Connection.ID, tool.Name),
		})
	}
	issue := binding.issue
	access := g.upstreamClients(binding.Connection.ID)
	g.mu.RUnlock()
	slices.SortFunc(tools, func(a, b gatewayToolView) int { return cmp.Compare(a.Name, b.Name) })
	writeJSON(w, http.StatusOK, map[string]any{"tools": tools, "issue": issue, "access": access})
}

func (h hub) gatewaySetTool(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Client  string `json:"client"`
		Enabled bool   `json:"enabled"`
	}
	if !readJSONRequest(w, r, &request) {
		return
	}
	clients, err := h.gateway.setToolExposure(request.Client, r.PathValue("id"), r.PathValue("name"), request.Enabled)
	if errors.Is(err, errUpstreamMissing) {
		writeError(w, http.StatusNotFound, "找不到上游连接")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"name": r.PathValue("name"), "clients": clients})
}

func (h hub) gatewaySetAccess(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Client  string `json:"client"`
		Enabled bool   `json:"enabled"`
	}
	if !readJSONRequest(w, r, &request) {
		return
	}
	access, err := h.gateway.setUpstreamOpen(request.Client, r.PathValue("id"), request.Enabled)
	if errors.Is(err, errUpstreamMissing) {
		writeError(w, http.StatusNotFound, "找不到上游连接")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"access": access})
}

func usableGatewayTools(features gatewayFeatures) int {
	count := 0
	for _, tool := range features.Tools {
		if gatewaySchemaOK(tool) {
			count++
		}
	}
	return count
}

func (h hub) gatewayState(w http.ResponseWriter, r *http.Request) {
	type connectionView struct {
		gatewayConnectionView
		CredentialReady bool       `json:"credential_ready"`
		Status          string     `json:"status"`
		Checking        bool       `json:"checking"`
		Tools           int        `json:"tool_count"`
		Prompts         int        `json:"prompt_count"`
		Resources       int        `json:"resource_count"`
		CheckedAt       *time.Time `json:"checked_at,omitempty"`
		Latency         *int64     `json:"latency_ms,omitempty"`
		Issue           string     `json:"issue,omitempty"`
		Warnings        []string   `json:"warnings,omitempty"`
	}
	g := h.gateway
	g.mu.RLock()
	connections := make([]connectionView, 0, len(g.bindings))
	for _, binding := range g.bindings {
		c, items := binding.Connection, binding.features
		credentialReady := g.keychain != nil && !binding.credentialFailed
		if c.KeychainRef == "" {
			_, err := g.upstreamToken(c)
			credentialReady = err == nil
		}
		status := "ready"
		switch {
		case !c.Enabled:
			status = "disabled"
		case !credentialReady:
			status = "credential"
		case binding.issue != "":
			status = "unavailable"
		case len(items.Warnings) > 0:
			status = "degraded"
		case binding.checkedAt.IsZero():
			status = "pending"
		}
		row := connectionView{
			gatewayConnectionView: c.view(), CredentialReady: credentialReady, Status: status, Checking: binding.checking,
			Tools: binding.toolCount, Prompts: len(items.Prompts), Resources: len(items.Resources) + len(items.Templates),
			Issue: binding.issue, Warnings: items.Warnings,
		}
		if !binding.checkedAt.IsZero() {
			checkedAt := binding.checkedAt
			row.CheckedAt = &checkedAt
			ms := binding.latency.Milliseconds()
			row.Latency = &ms
		}
		connections = append(connections, row)
	}
	g.mu.RUnlock()
	slices.SortFunc(connections, func(a, b connectionView) int { return cmp.Compare(a.ID, b.ID) })
	calls, stats := g.callSnapshot()
	writeJSON(w, http.StatusOK, map[string]any{
		"connections": connections, "calls": calls, "stats": stats, "clients": g.clientSnapshot(), "has_client_token": g.token != "",
		"public_url": h.publicURL, "supports_keychain": h.canEditUpstreamKeys(r), "builtins": builtinUpstreams,
	})
}
