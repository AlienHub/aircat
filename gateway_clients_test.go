package main

import (
	"errors"
	"io"
	"syscall"
	"testing"
)

func TestClassifyGatewayClient(t *testing.T) {
	cases := []struct{ name, ua, want string }{
		{"Cursor", "", "cursor"},
		{"", "codex-cli/0.1", "codex"},
		{"pi", "", "pi"},
		{"pi-coding-agent", "", "pi"},
		{"something-else", "node", ""},
		{"", "", ""},
	}
	for _, item := range cases {
		if got := classifyGatewayClient(item.name, item.ua); got != item.want {
			t.Errorf("classify(%q, %q) = %q, want %q", item.name, item.ua, got, item.want)
		}
	}
}

func TestGatewayDialError(t *testing.T) {
	if got := gatewayDialError(errors.New("nope"), 401).Error(); got != "上游拒绝了凭据" {
		t.Fatalf("401: %s", got)
	}
	if got := gatewayDialError(errors.New("nope"), 502).Error(); got != "上游返回了 HTTP 502，没有完成 MCP 握手" {
		t.Fatalf("502: %s", got)
	}
	refused := &osError{syscall.ECONNREFUSED}
	if got := gatewayDialError(refused, 0).Error(); got != "这个地址上没有服务" {
		t.Fatalf("refused: %s", got)
	}
	if got := gatewayDialError(io.EOF, 0).Error(); got != "上游断开了连接，没有返回 MCP 响应" {
		t.Fatalf("eof: %s", got)
	}
}

type osError struct{ err syscall.Errno }

func (e *osError) Error() string { return e.err.Error() }
func (e *osError) Unwrap() error { return e.err }
