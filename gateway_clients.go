package main

import (
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const gatewayClientWindow = 3 * time.Minute

func classifyGatewayClient(name, userAgent string) string {
	text := strings.ToLower(name + "\n" + userAgent)
	switch {
	case strings.Contains(text, "cursor"):
		return "cursor"
	case strings.Contains(text, "codex"):
		return "codex"
	case strings.EqualFold(name, "pi") || strings.Contains(text, "pi-coding-agent"):
		return "pi"
	default:
		return ""
	}
}

func (g *mcpGateway) noteClient(id string) {
	if id == "" {
		return
	}
	g.visitorsMu.Lock()
	defer g.visitorsMu.Unlock()
	if g.visitors == nil {
		g.visitors = map[string]time.Time{}
	}
	g.visitors[id] = time.Now()
}

func (g *mcpGateway) observeRequest(method string, req mcp.Request) {
	name := ""
	if method == "initialize" {
		if params, ok := req.GetParams().(*mcp.InitializeParams); ok && params != nil && params.ClientInfo != nil {
			name = params.ClientInfo.Name
		}
	}
	ua := ""
	if extra := req.GetExtra(); extra != nil && extra.Header != nil {
		ua = extra.Header.Get("User-Agent")
	}
	g.noteClient(classifyGatewayClient(name, ua))
}

func (g *mcpGateway) clientSnapshot() []map[string]any {
	g.visitorsMu.Lock()
	defer g.visitorsMu.Unlock()
	cutoff := time.Now().Add(-gatewayClientWindow)
	rows := make([]map[string]any, 0, len(g.visitors))
	for id, seen := range g.visitors {
		if !seen.Before(cutoff) {
			rows = append(rows, map[string]any{"id": id, "connected": true})
		}
	}
	return rows
}
