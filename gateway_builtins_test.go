package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestBuiltinUpstreamsAreConnectable(t *testing.T) {
	seen := map[string]bool{}
	for _, item := range builtinUpstreams {
		if item.Name == "" || item.Summary == "" || seen[item.ID] {
			t.Fatalf("incomplete or duplicate builtin %#v", item)
		}
		seen[item.ID] = true
		connection := gatewayConnection{ID: item.ID, URL: item.URL, Enabled: true}
		switch item.Auth {
		case "none":
			if item.TokenHint != "" || item.TokenEnv != "" {
				t.Fatalf("%s does not use a token", item.ID)
			}
		case "keychain":
			if item.TokenHint == "" || item.TokenEnv == "" {
				t.Fatalf("%s needs a token hint and environment name", item.ID)
			}
			connection.TokenEnv = item.TokenEnv
		default:
			t.Fatalf("%s has unsupported auth %q", item.ID, item.Auth)
		}
		if err := validateGatewayConnection(connection); err != nil {
			t.Fatal(item.ID, err)
		}
	}
	for _, id := range []string{"notion", "github", "figma", "linear", "stripe"} {
		if !seen[id] {
			t.Fatalf("missing builtin %s", id)
		}
	}
}

func TestGatewayStateListsBuiltins(t *testing.T) {
	gateway, err := openGateway(t.TempDir(), "gateway-token")
	if err != nil {
		t.Fatal(err)
	}
	defer gateway.close()
	server := httptest.NewServer(hub{admin: "admin", gateway: gateway}.routes())
	defer server.Close()
	request, err := http.NewRequest(http.MethodGet, server.URL+"/v1/mcp/gateway", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer admin")
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("gateway status %d: %s", response.StatusCode, body)
	}
	var state struct {
		Builtins []builtinUpstream `json:"builtins"`
	}
	if err := json.Unmarshal(body, &state); err != nil {
		t.Fatal(err)
	}
	if len(state.Builtins) != len(builtinUpstreams) || state.Builtins[0].URL != "https://mcp.notion.com/mcp" {
		t.Fatalf("builtins = %#v", state.Builtins)
	}
}
