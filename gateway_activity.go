package main

import (
	"context"
	"errors"
	"slices"
)

type gatewayCallStats struct {
	SampleCount int   `json:"sample_count"`
	Errors      int   `json:"errors"`
	P95MS       int64 `json:"p95_ms"`
}

func gatewayCallFailure(ctx context.Context, fallback string) string {
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return "timeout"
	case errors.Is(ctx.Err(), context.Canceled):
		return "cancelled"
	default:
		return fallback
	}
}

func (g *mcpGateway) recordCall(call gatewayCall) {
	g.callsMu.Lock()
	defer g.callsMu.Unlock()
	g.calls[g.callNext] = call
	g.callNext = (g.callNext + 1) % len(g.calls)
	g.callCount = min(g.callCount+1, len(g.calls))
}

func (g *mcpGateway) callSnapshot() ([]gatewayCall, gatewayCallStats) {
	g.callsMu.Lock()
	calls := make([]gatewayCall, g.callCount)
	for i := range calls {
		calls[i] = g.calls[(g.callNext+len(g.calls)-1-i)%len(g.calls)]
	}
	g.callsMu.Unlock()
	stats := gatewayCallStats{SampleCount: len(calls)}
	var samples [50]int64
	for i, call := range calls {
		samples[i] = call.DurationMS
		if call.Outcome != "ok" {
			stats.Errors++
		}
	}
	if count := len(calls); count > 0 {
		slices.Sort(samples[:count])
		stats.P95MS = samples[(95*count+99)/100-1]
	}
	return calls, stats
}
