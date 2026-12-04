package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDevBoardPiExport(t *testing.T) {
	p, err := readSource("devboard-assistant")
	if err != nil {
		t.Fatal(err)
	}
	body, err := p.exportClient("pi", "")
	if err != nil {
		t.Fatal(err)
	}
	archive, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	role, err := archive.Open(".pi/APPEND_SYSTEM.md")
	if err != nil {
		t.Fatal(err)
	}
	defer role.Close()
	content, err := io.ReadAll(role)
	if err != nil || string(content) != p.Role {
		t.Fatal("Pi export changed the source role")
	}
	config, err := archive.Open(".pi/mcp.json")
	if err != nil {
		t.Fatal(err)
	}
	defer config.Close()
	var mcp struct {
		Servers map[string]struct {
			Headers map[string]string
		} `json:"mcpServers"`
	}
	if err := json.NewDecoder(config).Decode(&mcp); err != nil {
		t.Fatal(err)
	}
	if mcp.Servers["devboard"].Headers["Authorization"] != "Bearer ${DEVBOARD_MCP_TOKEN}" {
		t.Fatal("Pi export must use its native Authorization environment reference")
	}
}

func TestCatalogVersionIsImmutable(t *testing.T) {
	p, err := readSource("devboard-assistant")
	if err != nil {
		t.Fatal(err)
	}
	c := catalog{dir: t.TempDir()}
	for range 2 {
		if err := c.put(p); err != nil {
			t.Fatal(err)
		}
	}
	original := p.Role
	p.Role += "\nChanged."
	if err := c.put(p); !errors.Is(err, errConflict) {
		t.Fatalf("expected conflict, got %v", err)
	}
	saved, err := c.get(p.Manifest.Name, p.Manifest.Version)
	if err != nil || saved.Role != original {
		t.Fatalf("previous version was not preserved, err=%v", err)
	}
}

func TestDirectoryTokenCannotWrite(t *testing.T) {
	h := hub{catalog: catalog{dir: t.TempDir()}, admin: "admin-test", reader: "reader-test"}
	req := httptest.NewRequest(http.MethodPost, "/v1/agents", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer reader-test")
	res := httptest.NewRecorder()
	h.routes().ServeHTTP(res, req)
	if res.Code != http.StatusUnauthorized {
		t.Fatalf("read token got write status %d", res.Code)
	}
}
