package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const gatewayClientHeader = "X-AirCat-Client"

var gatewayClients = []string{"cursor", "codex", "pi"}

type gatewayUpstreamGrant struct {
	Open     bool     `json:"open"`
	Selected bool     `json:"selected,omitempty"`
	Tools    []string `json:"tools,omitempty"`
}

type gatewayClientTools struct {
	Selected  bool                             `json:"selected,omitempty"`
	Tools     map[string][]string              `json:"tools,omitempty"`
	Upstreams map[string]*gatewayUpstreamGrant `json:"upstreams,omitempty"`
}

type gatewayToolAccess struct {
	Clients map[string]*gatewayClientTools `json:"clients,omitempty"`
}

func knownGatewayClient(id string) string {
	id = strings.ToLower(strings.TrimSpace(id))
	if slices.Contains(gatewayClients, id) {
		return id
	}
	return ""
}

func gatewayClientID(header, userAgent, name string) string {
	if id := knownGatewayClient(header); id != "" {
		return id
	}
	return classifyGatewayClient(name, userAgent)
}

func (g *mcpGateway) loadToolAccess() error {
	g.toolsFile = filepath.Join(filepath.Dir(g.filename), "mcp-gateway-tools.json")
	body, err := readFile(g.toolsFile, maxRequestSize)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var access gatewayToolAccess
	if err := json.Unmarshal(body, &access); err != nil {
		return errors.New("invalid gateway tool access")
	}
	if access.Clients == nil {
		g.access = access
		return nil
	}
	kept := map[string]*gatewayClientTools{}
	for id, entry := range access.Clients {
		client := knownGatewayClient(id)
		if client == "" || entry == nil {
			return errors.New("invalid gateway tool access")
		}
		for upstream, names := range entry.Tools {
			if err := normalizeToolNames(upstream, names); err != nil {
				return err
			}
			slices.Sort(names)
			entry.Tools[upstream] = slices.Compact(names)
		}
		for upstream, grant := range entry.Upstreams {
			if grant == nil {
				return errors.New("invalid gateway tool access")
			}
			if err := normalizeToolNames(upstream, grant.Tools); err != nil {
				return err
			}
			slices.Sort(grant.Tools)
			grant.Tools = slices.Compact(grant.Tools)
		}
		kept[client] = entry
	}
	access.Clients = kept
	g.access = access
	return nil
}

func normalizeToolNames(upstream string, names []string) error {
	if !gatewayConnectionID.MatchString(upstream) {
		return errors.New("invalid gateway tool access")
	}
	for _, name := range names {
		if !gatewayToolName.MatchString(name) {
			return errors.New("invalid gateway tool access")
		}
	}
	return nil
}

func (g *mcpGateway) toolExposed(client, upstream, name string) bool {
	if client == "" || g.access.Clients == nil {
		return true
	}
	entry := g.access.Clients[client]
	if entry == nil {
		return true
	}
	if grant := entry.Upstreams[upstream]; grant != nil {
		if !grant.Open {
			return false
		}
		if !grant.Selected {
			return true
		}
		return slices.Contains(grant.Tools, name)
	}
	if entry.Selected {
		return slices.Contains(entry.Tools[upstream], name)
	}
	return true
}

func (entry *gatewayClientTools) restricted() bool {
	if entry == nil {
		return false
	}
	if entry.Selected {
		return true
	}
	for _, grant := range entry.Upstreams {
		if grant != nil && (!grant.Open || grant.Selected) {
			return true
		}
	}
	return false
}

func (entry *gatewayClientTools) upstreamOpen(upstream string) bool {
	if entry == nil {
		return true
	}
	if grant := entry.Upstreams[upstream]; grant != nil {
		return grant.Open
	}
	if entry.Selected {
		return len(entry.Tools[upstream]) > 0
	}
	return true
}

func (g *mcpGateway) toolClients(upstream, name string) map[string]bool {
	clients := make(map[string]bool, len(gatewayClients))
	for _, client := range gatewayClients {
		clients[client] = g.toolExposed(client, upstream, name)
	}
	return clients
}

func (g *mcpGateway) upstreamClients(upstream string) map[string]bool {
	clients := make(map[string]bool, len(gatewayClients))
	for _, id := range gatewayClients {
		entry := g.access.Clients[id]
		clients[id] = entry.upstreamOpen(upstream)
	}
	return clients
}

func cloneToolAccess(access gatewayToolAccess) gatewayToolAccess {
	if access.Clients == nil {
		return gatewayToolAccess{}
	}
	clients := make(map[string]*gatewayClientTools, len(access.Clients))
	for id, entry := range access.Clients {
		if entry == nil {
			continue
		}
		tools := make(map[string][]string, len(entry.Tools))
		for upstream, names := range entry.Tools {
			tools[upstream] = slices.Clone(names)
		}
		upstreams := make(map[string]*gatewayUpstreamGrant, len(entry.Upstreams))
		for upstream, grant := range entry.Upstreams {
			if grant == nil {
				continue
			}
			upstreams[upstream] = &gatewayUpstreamGrant{Open: grant.Open, Selected: grant.Selected, Tools: slices.Clone(grant.Tools)}
		}
		clients[id] = &gatewayClientTools{Selected: entry.Selected, Tools: tools, Upstreams: upstreams}
	}
	return gatewayToolAccess{Clients: clients}
}

func (g *mcpGateway) upstreamToolNames(upstream string) []string {
	binding := g.bindings[upstream]
	if binding == nil {
		return nil
	}
	var names []string
	for _, tool := range binding.features.Tools {
		if gatewaySchemaOK(tool) && gatewayToolName.MatchString(tool.Name) {
			names = append(names, tool.Name)
		}
	}
	slices.Sort(names)
	return names
}

func ensureClient(access *gatewayToolAccess, client string) *gatewayClientTools {
	if access.Clients == nil {
		access.Clients = map[string]*gatewayClientTools{}
	}
	entry := access.Clients[client]
	if entry == nil {
		entry = &gatewayClientTools{}
		access.Clients[client] = entry
	}
	if entry.Upstreams == nil {
		entry.Upstreams = map[string]*gatewayUpstreamGrant{}
	}
	return entry
}

func (entry *gatewayClientTools) grant(upstream string) *gatewayUpstreamGrant {
	if grant := entry.Upstreams[upstream]; grant != nil {
		return grant
	}
	grant := &gatewayUpstreamGrant{Open: entry.upstreamOpen(upstream)}
	if entry.Selected {
		grant.Selected = true
		grant.Tools = slices.Clone(entry.Tools[upstream])
	}
	entry.Upstreams[upstream] = grant
	return grant
}

func (g *mcpGateway) setToolExposure(client, upstream, name string, enabled bool) (map[string]bool, error) {
	client = knownGatewayClient(client)
	if client == "" || !gatewayConnectionID.MatchString(upstream) || !gatewayToolName.MatchString(name) {
		return nil, errors.New("未知的客户端或工具")
	}
	g.saveMu.Lock()
	defer g.saveMu.Unlock()
	g.mu.RLock()
	if g.bindings[upstream] == nil {
		g.mu.RUnlock()
		return nil, errUpstreamMissing
	}
	next := cloneToolAccess(g.access)
	entry := ensureClient(&next, client)
	if !entry.upstreamOpen(upstream) {
		g.mu.RUnlock()
		return nil, errors.New("先开放这个客户端")
	}
	grant := entry.grant(upstream)
	unchanged := false
	if !grant.Selected {
		if enabled {
			unchanged = true
		} else {
			grant.Open = true
			grant.Selected = true
			grant.Tools = slices.DeleteFunc(g.upstreamToolNames(upstream), func(item string) bool { return item == name })
		}
	} else if enabled {
		if !slices.Contains(grant.Tools, name) {
			grant.Tools = append(grant.Tools, name)
			slices.Sort(grant.Tools)
		}
	} else {
		grant.Tools = slices.DeleteFunc(grant.Tools, func(item string) bool { return item == name })
	}
	g.mu.RUnlock()
	if unchanged {
		g.mu.RLock()
		defer g.mu.RUnlock()
		return g.toolClients(upstream, name), nil
	}
	data, err := json.MarshalIndent(next, "", "  ")
	if err != nil || len(data) > maxRequestSize {
		return nil, errors.New("工具开关无法保存")
	}
	if err := writeGatewayFile(g.toolsFile, append(data, '\n')); err != nil {
		return nil, errors.New("工具开关无法保存")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.access = next
	if g.server != nil {
		g.buildLocked()
	}
	return g.toolClients(upstream, name), nil
}

func (g *mcpGateway) setUpstreamOpen(client, upstream string, open bool) (map[string]bool, error) {
	client = knownGatewayClient(client)
	if client == "" || !gatewayConnectionID.MatchString(upstream) {
		return nil, errors.New("未知的客户端")
	}
	g.saveMu.Lock()
	defer g.saveMu.Unlock()
	g.mu.RLock()
	if g.bindings[upstream] == nil {
		g.mu.RUnlock()
		return nil, errUpstreamMissing
	}
	next := cloneToolAccess(g.access)
	entry := ensureClient(&next, client)
	if entry.upstreamOpen(upstream) == open {
		g.mu.RUnlock()
		g.mu.RLock()
		defer g.mu.RUnlock()
		return g.upstreamClients(upstream), nil
	}
	grant := entry.grant(upstream)
	grant.Open = open
	g.mu.RUnlock()
	data, err := json.MarshalIndent(next, "", "  ")
	if err != nil || len(data) > maxRequestSize {
		return nil, errors.New("工具开关无法保存")
	}
	if err := writeGatewayFile(g.toolsFile, append(data, '\n')); err != nil {
		return nil, errors.New("工具开关无法保存")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.access = next
	if g.server != nil {
		g.buildLocked()
	}
	return g.upstreamClients(upstream), nil
}
