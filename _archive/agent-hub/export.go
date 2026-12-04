package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"slices"
	"strconv"
	"strings"
)

func (p agentPackage) exportSource() ([]byte, error) {
	files := map[string][]byte{"role.md": []byte(p.Role)}
	for name, value := range map[string]any{"plugin.json": p.Manifest, "mcp.json": p.MCP} {
		body, err := json.MarshalIndent(value, "", "  ")
		if err != nil {
			return nil, err
		}
		files[name] = append(body, '\n')
	}
	for filename, content := range p.Skills {
		files["skills/"+filename] = content
	}
	return zipFiles(files)
}

func readSourceArchive(body []byte) (agentPackage, error) {
	var p agentPackage
	files, err := readArchive(body, maxRequestSize)
	if err != nil {
		return p, err
	}
	p.Role = string(files["role.md"])
	if err := decodeJSON(bytes.NewReader(files["plugin.json"]), &p.Manifest); err != nil {
		return p, fmt.Errorf("plugin.json: %w", err)
	}
	if err := decodeJSON(bytes.NewReader(files["mcp.json"]), &p.MCP); err != nil {
		return p, fmt.Errorf("mcp.json: %w", err)
	}
	p.Skills = make(map[string][]byte)
	for filename, content := range files {
		switch filename {
		case "role.md", "plugin.json", "mcp.json":
		default:
			relative, ok := strings.CutPrefix(filename, "skills/")
			if !ok {
				return p, fmt.Errorf("unexpected source archive file %q", filename)
			}
			p.Skills[relative] = content
		}
	}
	return p, p.validate()
}

func readArchive(body []byte, remaining int) (map[string][]byte, error) {
	archive, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		return nil, err
	}
	files := make(map[string][]byte, len(archive.File))
	for _, file := range archive.File {
		name := strings.TrimSuffix(file.Name, "/")
		if name == "." || !fs.ValidPath(name) || strings.Contains(name, "\\") {
			return nil, fmt.Errorf("invalid ZIP entry %q", file.Name)
		}
		if file.Mode().IsDir() {
			continue
		}
		if !file.Mode().IsRegular() {
			return nil, fmt.Errorf("unexpected ZIP entry %q", file.Name)
		}
		if _, exists := files[name]; exists {
			return nil, fmt.Errorf("duplicate ZIP entry %q", file.Name)
		}
		reader, err := file.Open()
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(io.LimitReader(reader, int64(remaining)+1))
		if err := errors.Join(err, reader.Close()); err != nil {
			return nil, err
		}
		if len(data) > remaining {
			return nil, errors.New("ZIP exceeds the uncompressed size limit")
		}
		remaining -= len(data)
		files[name] = data
	}
	return files, nil
}

type piMCPServer struct {
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers,omitempty"`
}

type piMCPConfig struct {
	Servers map[string]piMCPServer `json:"mcpServers"`
}

func (p agentPackage) runtimeMCP(publicURL string) (map[string]mcpSource, error) {
	servers := make(map[string]mcpSource)
	for name, server := range p.MCP.Servers {
		if server.Type != "gateway" {
			servers[name] = server
			continue
		}
		if publicURL == "" {
			return nil, errors.New("set AGENTHUB_PUBLIC_URL to an AirCat address that the client can reach")
		}
		servers["aircat"] = mcpSource{Type: "remote", Transport: "http", URL: strings.TrimRight(publicURL, "/") + "/mcp", Connection: "aircat",
			Authentication: &tokenReference{Header: "Authorization", Scheme: "Bearer", TokenEnv: gatewayClientTokenEnv}}
	}
	return servers, nil
}

func (p agentPackage) exportClient(kind, publicURL string) ([]byte, error) {
	servers, err := p.runtimeMCP(publicURL)
	if err != nil {
		return nil, err
	}
	if kind == "codex" {
		var config strings.Builder
		for _, name := range slices.Sorted(maps.Keys(servers)) {
			server := servers[name]
			fmt.Fprintf(&config, "[mcp_servers.%s]\nurl = %s\n", name, strconv.Quote(server.URL))
			if auth := server.Authentication; auth != nil {
				fmt.Fprintf(&config, "bearer_token_env_var = %s\n", strconv.Quote(auth.TokenEnv))
			}
			config.WriteByte('\n')
		}
		return zipFiles(p.clientFiles("AGENTS.md", ".agents/skills/", ".codex/config.toml", []byte(config.String())))
	}
	config := piMCPConfig{Servers: make(map[string]piMCPServer)}
	for name, server := range servers {
		entry := piMCPServer{URL: server.URL}
		if auth := server.Authentication; auth != nil {
			envRef := auth.TokenEnv
			if kind == "cursor" {
				envRef = "env:" + envRef
			}
			entry.Headers = map[string]string{auth.Header: auth.Scheme + " ${" + envRef + "}"}
		}
		config.Servers[name] = entry
	}
	mcpJSON, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return nil, err
	}
	mcpJSON = append(mcpJSON, '\n')
	if kind == "cursor" {
		return zipFiles(p.clientFiles("AGENTS.md", ".agents/skills/", ".cursor/mcp.json", mcpJSON))
	}
	return zipFiles(p.clientFiles(".pi/"+piRoleFile, ".pi/skills/", ".pi/"+piMCPFile, mcpJSON))
}

func (p agentPackage) clientFiles(role, skills, config string, mcp []byte) map[string][]byte {
	files := map[string][]byte{role: []byte(p.Role), config: mcp}
	for filename, content := range p.Skills {
		files[skills+filename] = content
	}
	return files
}

func (p agentPackage) exportSkill(name string) ([]byte, error) {
	files := make(map[string][]byte)
	for filename, content := range p.Skills {
		if relative, ok := strings.CutPrefix(filename, name+"/"); ok {
			files[relative] = content
		}
	}
	return zipFiles(files)
}

func zipFiles(files map[string][]byte) ([]byte, error) {
	var body bytes.Buffer
	writer := zip.NewWriter(&body)
	for _, filename := range slices.Sorted(maps.Keys(files)) {
		item, err := writer.Create(filename)
		if err != nil {
			return nil, err
		}
		if _, err := item.Write(files[filename]); err != nil {
			return nil, err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return body.Bytes(), nil
}
