package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallAgentWorkspace(t *testing.T) {
	p, err := readSource("devboard-assistant")
	if err != nil {
		t.Fatal(err)
	}
	archive, err := p.exportSource()
	if err != nil {
		t.Fatal(err)
	}
	for _, client := range []struct{ name, role, skills string }{
		{"pi", ".pi/APPEND_SYSTEM.md", ".pi/skills"},
		{"codex", "AGENTS.md", ".agents/skills"},
		{"cursor", "AGENTS.md", ".agents/skills"},
	} {
		t.Run(client.name, func(t *testing.T) {
			project := t.TempDir()
			role := filepath.Join(project, client.role)
			if err := os.MkdirAll(filepath.Dir(role), 0o755); err != nil {
				t.Fatal(err)
			}
			original := []byte("# Existing project instructions\n")
			if err := os.WriteFile(role, original, 0o644); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := installClientFiles(client.name, project, p.Manifest.Name, p.Manifest.Version, bytes.NewReader(archive)); err != nil {
					t.Fatal(err)
				}
			}
			contents, err := os.ReadFile(role)
			if err != nil || !bytes.HasPrefix(contents, original) || !bytes.Contains(contents, bytes.TrimSpace([]byte(p.Role))) || bytes.Count(contents, []byte("<!-- aircat:agent ")) != 1 {
				t.Fatalf("invalid role after repeated installation: %v", err)
			}
			for name, expected := range p.Skills {
				skill, err := os.ReadFile(filepath.Join(project, client.skills, name))
				if err != nil || !bytes.Equal(skill, expected) {
					t.Fatalf("incorrect Skill %s: %v", name, err)
				}
			}
		})
	}
}

func TestInstallAgentWorkspaceLeavesRoleOnSkillConflict(t *testing.T) {
	p, err := readSource("devboard-assistant")
	if err != nil {
		t.Fatal(err)
	}
	archive, err := p.exportSource()
	if err != nil {
		t.Fatal(err)
	}
	project := t.TempDir()
	dir := filepath.Join(project, ".agents/skills/devboard-task-brief")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("Existing skill"), 0o644); err != nil {
		t.Fatal(err)
	}
	err = installClientFiles("codex", project, p.Manifest.Name, p.Manifest.Version, bytes.NewReader(archive))
	if err == nil || !strings.Contains(err.Error(), "SKILL.md") {
		t.Fatalf("expected Skill conflict, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(project, "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatalf("role unexpectedly created: %v", err)
	}
}

func TestInstallPiMergesAndCanRepeat(t *testing.T) {
	archive := devboardPiArchive(t)
	project := t.TempDir()
	dir := filepath.Join(project, ".pi")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, piMCPFile)
	original := `{"description":"preserve","mcpServers":{"existing":{"url":"https://example.com/mcp","headers":{"Authorization":"Bearer ${EXISTING_TOKEN}"}}}}`
	if err := os.WriteFile(file, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := installPi(project, archive); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var installed map[string]json.RawMessage
	if err := json.Unmarshal(before, &installed); err != nil {
		t.Fatal(err)
	}
	var servers map[string]json.RawMessage
	if err := json.Unmarshal(installed["mcpServers"], &servers); err != nil {
		t.Fatal(err)
	}
	if string(installed["description"]) != `"preserve"` || !bytes.Contains(servers["existing"], []byte("${EXISTING_TOKEN}")) ||
		!bytes.Contains(servers["devboard"], []byte("${DEVBOARD_MCP_TOKEN}")) {
		t.Fatalf("unexpected merged config: %s", before)
	}
	for _, name := range []string{piRoleFile, "skills/devboard-task-brief/SKILL.md"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := installPi(project, archive); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(file)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("repeat install changed MCP config, err=%v", err)
	}
}

func TestInstallPiStopsOnRoleConflict(t *testing.T) {
	archive := devboardPiArchive(t)
	project := t.TempDir()
	dir := filepath.Join(project, ".pi")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, piRoleFile)
	if err := os.WriteFile(file, []byte("existing role"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := installPi(project, archive); err == nil || !strings.Contains(err.Error(), "conflict") {
		t.Fatalf("expected role conflict, got %v", err)
	}
	body, err := os.ReadFile(file)
	if err != nil || string(body) != "existing role" {
		t.Fatalf("existing role changed, err=%v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("conflict left a partial installation, err=%v", err)
	}
}

func TestInstallPiStopsOnMCPConflict(t *testing.T) {
	project := t.TempDir()
	dir := filepath.Join(project, ".pi")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, piMCPFile)
	original := `{"mcpServers":{"devboard":{"url":"https://different.example/mcp"}}}`
	if err := os.WriteFile(file, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := installPi(project, devboardPiArchive(t)); err == nil || !strings.Contains(err.Error(), "devboard") {
		t.Fatalf("expected MCP conflict, got %v", err)
	}
	body, err := os.ReadFile(file)
	if err != nil || string(body) != original {
		t.Fatalf("existing MCP config changed, err=%v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("conflict left a partial installation, err=%v", err)
	}
}

func devboardPiArchive(t *testing.T) []byte {
	t.Helper()
	p, err := readSource("devboard-assistant")
	if err != nil {
		t.Fatal(err)
	}
	archive, err := p.exportClient("pi", "")
	if err != nil {
		t.Fatal(err)
	}
	return archive
}
