package main

import (
	"context"
	"errors"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type gatewaySession struct {
	*mcp.ClientSession
	token string
}

func (g *mcpGateway) connect(ctx context.Context, binding *gatewayBinding) (*gatewaySession, error) {
	token, err := g.upstreamToken(binding.Connection)
	if err != nil {
		return nil, err
	}
	return g.connectWithToken(ctx, binding, token)
}

func (g *mcpGateway) connectWithToken(ctx context.Context, binding *gatewayBinding, token string) (*gatewaySession, error) {
	c := binding.Connection
	g.mu.RLock()
	active := g.bindings[c.ID] == binding && c.Enabled && g.ctx.Err() == nil
	cached := binding.session
	g.mu.RUnlock()
	if !active {
		return nil, errors.New("MCP connection has changed; refresh and retry")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if cached != nil && cached.token == token {
		return cached, nil
	}

	// The SDK detaches the transport from its dial context. Use the gateway's
	// context as the parent so a reusable client retains no request metadata.
	dialCtx, cancel := context.WithTimeout(g.ctx, 12*time.Second)
	stop := context.AfterFunc(ctx, cancel)
	session, err := g.dial(dialCtx, c, token)
	stop()
	cancel()
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	fresh := &gatewaySession{ClientSession: session, token: token}

	g.mu.Lock()
	active = g.bindings[c.ID] == binding && g.ctx.Err() == nil
	cached = binding.session
	// An upstream session ID can refer to private server-side state. Those
	// sessions stay scoped to a single operation on the aggregate endpoint.
	if active && session.ID() == "" && (cached == nil || cached.token != token) {
		binding.session = fresh
		g.mu.Unlock()
		if cached != nil {
			go cached.Close()
		}
		return fresh, nil
	}
	g.mu.Unlock()
	if !active {
		session.Close()
		return nil, errors.New("MCP connection has changed; refresh and retry")
	}
	if session.ID() == "" {
		session.Close()
		return cached, nil
	}
	return fresh, nil
}

func (g *mcpGateway) release(binding *gatewayBinding, session *gatewaySession, err error) {
	if session.ID() != "" {
		g.closeSession(session.ClientSession)
		return
	}
	if !errors.Is(err, mcp.ErrConnectionClosed) && !errors.Is(err, mcp.ErrSessionMissing) {
		return
	}
	g.mu.Lock()
	if binding.session == session {
		binding.session = nil
	}
	g.mu.Unlock()
	go session.Close()
}

func (g *mcpGateway) closeSession(session *mcp.ClientSession) {
	// Stateful session termination makes an HTTP DELETE. Let completed calls
	// return while it runs, with bounded cleanup under a slow upstream.
	if session.ID() != "" {
		g.mu.RLock()
		if g.ctx.Err() == nil {
			select {
			case g.cleanup <- struct{}{}:
				g.cleanupWait.Go(func() {
					defer func() { <-g.cleanup }()
					session.Close()
				})
				g.mu.RUnlock()
				return
			default:
			}
		}
		g.mu.RUnlock()
	}
	session.Close()
}

func (g *mcpGateway) close() {
	g.cancel()
	g.mu.Lock()
	var sessions []*gatewaySession
	for _, binding := range g.bindings {
		if binding.session != nil {
			sessions = append(sessions, binding.session)
			binding.session = nil
		}
	}
	g.mu.Unlock()
	for _, session := range sessions {
		session.Close()
	}
	g.cleanupWait.Wait()
	g.transport.CloseIdleConnections()
}
