package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func BenchmarkGatewayTool(b *testing.B) {
	for _, scenario := range []struct {
		name      string
		stateless bool
		delay     time.Duration
		parallel  bool
	}{
		{"Stateless", true, 0, false},
		{"Stateless2ms", true, 2 * time.Millisecond, false},
		{"StatelessParallel", true, 0, true},
		{"Stateful", false, 0, false},
	} {
		b.Run(scenario.name, func(b *testing.B) {
			ctx := context.Background()
			upstream := mcp.NewServer(&mcp.Implementation{Name: "benchmark", Version: "1"}, nil)
			upstream.AddTool(&mcp.Tool{Name: "echo", InputSchema: map[string]any{"type": "object"}},
				func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
					return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
				})
			handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return upstream },
				&mcp.StreamableHTTPOptions{Stateless: scenario.stateless, JSONResponse: true})
			var requests atomic.Int64
			upstreamHTTP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				time.Sleep(scenario.delay)
				handler.ServeHTTP(w, r)
			}))
			defer upstreamHTTP.Close()
			dir := b.TempDir()
			g, err := openGateway(dir, "benchmark-token")
			if err != nil {
				b.Fatal(err)
			}
			defer g.close()
			if err := g.save(gatewayConnection{ID: "bench", URL: upstreamHTTP.URL, Enabled: true}); err != nil {
				b.Fatal(err)
			}
			gatewayHTTP := httptest.NewServer(hub{gateway: g}.routes())
			defer gatewayHTTP.Close()
			endpoint := gatewayHTTP.URL + "/mcp"
			client := mcp.NewClient(&mcp.Implementation{Name: "benchmark-client", Version: "1"}, nil)
			session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
				Endpoint: endpoint, HTTPClient: &http.Client{Transport: upstreamTransport{endpoint: endpoint, token: "benchmark-token"}},
				DisableStandaloneSSE: true,
			}, &mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
			if err != nil {
				b.Fatal(err)
			}
			defer session.Close()
			call := func() {
				result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "bench__echo"})
				if err != nil || result.IsError {
					b.Fatalf("tool call: %v, %v", result, err)
				}
			}
			call()
			requests.Store(0)
			if scenario.parallel {
				b.ResetTimer()
				b.RunParallel(func(pb *testing.PB) {
					for pb.Next() {
						call()
					}
				})
			} else {
				for b.Loop() {
					call()
				}
			}
			b.ReportMetric(float64(requests.Load())/float64(b.N), "upstream-req/op")
		})
	}
}
