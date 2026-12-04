package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type memoryKeychain struct {
	mu   sync.Mutex
	keys map[string]string
}

func (m *memoryKeychain) add(account, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.keys[account] = key
	return nil
}

func (m *memoryKeychain) get(account string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if key, ok := m.keys[account]; ok {
		return key, nil
	}
	return "", errors.New("missing test key")
}

func (m *memoryKeychain) remove(account string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.keys, account)
	return nil
}

func TestGatewayKeychainRotation(t *testing.T) {
	const key = "fixture-original-key"
	const replacement = "fixture-replacement-key"
	mcpServer := mcp.NewServer(&mcp.Implementation{Name: "test-upstream", Version: "1"}, nil)
	upstreamHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return mcpServer }, nil)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if auth != "Bearer "+key && auth != "Bearer "+replacement {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodGet && r.Header.Get("Accept") == "text/plain" {
			_, _ = io.WriteString(w, strings.TrimPrefix(auth, "Bearer "))
			return
		}
		upstreamHandler.ServeHTTP(w, r)
	}))
	defer upstream.Close()
	dir := t.TempDir()
	g, err := openGateway(dir, "gateway-client")
	if err != nil {
		t.Fatal(err)
	}
	defer g.close()
	store := &memoryKeychain{keys: make(map[string]string)}
	g.keychain = store
	server := httptest.NewServer(hub{gateway: g, admin: "admin"}.routes())
	defer server.Close()
	request := func(method, path, token, host string, input any, status int) []byte {
		t.Helper()
		var body io.Reader
		if input != nil {
			encoded, err := json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
			body = bytes.NewReader(encoded)
		}
		r, err := http.NewRequest(method, server.URL+path, body)
		if err != nil {
			t.Fatal(err)
		}
		if host != "" {
			r.Host = host
		}
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "text/plain")
		res, err := server.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != status {
			t.Fatalf("%s %s returned %d, expected %d: %s (%v)", method, path, res.StatusCode, status, data, err)
		}
		return data
	}
	input := gatewayInput{gatewayConnection: gatewayConnection{ID: "devboard", URL: upstream.URL, Enabled: true}, AuthMode: "keychain", APIKey: newString(key)}
	const save = "/v1/mcp/connections/devboard"
	request(http.MethodPut, save, "gateway-client", "", input, http.StatusUnauthorized)
	request(http.MethodPut, save, "admin", "aircat.example", input, http.StatusForbidden)
	request(http.MethodPost, "/v1/mcp/probe", "admin", "", input, http.StatusOK)
	if g.previousConnection(input.ID).KeychainRef != "" {
		t.Fatal("testing a supplied key changed the saved connection")
	}
	reply := request(http.MethodPut, save, "admin", "", input, http.StatusOK)
	state := request(http.MethodGet, "/v1/mcp/gateway", "admin", "", nil, http.StatusOK)
	for _, body := range [][]byte{reply, state} {
		if bytes.Contains(body, []byte(key)) || bytes.Contains(body, []byte("keychain_ref")) || !bytes.Contains(body, []byte(`"has_api_key":true`)) {
			t.Fatalf("invalid public credential metadata: %s", body)
		}
	}
	if !bytes.Contains(state, []byte(`"credential_ready":true`)) {
		t.Fatalf("saved key not ready: %s", state)
	}
	stored, err := openGateway(dir, "gateway-client")
	if err != nil {
		t.Fatal(err)
	}
	persisted := stored.previousConnection(input.ID)
	config, err := os.ReadFile(g.filename)
	if err != nil || persisted.KeychainRef == "" || bytes.Contains(config, []byte(key)) {
		t.Fatalf("keychain metadata was not persisted safely: %v", err)
	}
	oldAccount := g.keyAccount(persisted)
	input.APIKey = nil
	input.URL = upstream.URL + "/different"
	request(http.MethodPut, save, "admin", "", input, http.StatusBadRequest)
	input.URL = upstream.URL
	request(http.MethodPut, save, "admin", "", input.gatewayConnection, http.StatusOK)
	if got := request(http.MethodGet, "/mcp/devboard", "gateway-client", "", nil, http.StatusOK); string(got) != key {
		t.Fatal("the saved credential was not forwarded")
	}
	input.APIKey = newString(replacement)
	request(http.MethodPut, save, "admin", "", input, http.StatusOK)
	if _, err := store.get(oldAccount); err == nil {
		t.Fatal("the previous Keychain item survived replacement")
	}
	if got := request(http.MethodGet, "/mcp/devboard", "gateway-client", "", nil, http.StatusOK); string(got) != replacement {
		t.Fatal("the replacement credential was not forwarded")
	}
	newAccount := g.keyAccount(g.previousConnection(input.ID))
	input.APIKey, input.AuthMode = nil, "none"
	request(http.MethodPut, save, "admin", "", input, http.StatusOK)
	if _, err := store.get(newAccount); err == nil || g.previousConnection(input.ID).KeychainRef != "" {
		t.Fatal("clearing authentication did not remove the Keychain item")
	}
}

func newString(value string) *string { return &value }
