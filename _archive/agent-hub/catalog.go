package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	manifestSchema = "https://agent-plugins.org/schemas/1.0.0/plugin.schema.json"
	maxPackageSize = 4 << 20
	maxRequestSize = 2 * maxPackageSize
)

var (
	packageName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	versionName = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
	envName     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	errConflict = errors.New("this package version already has different content")
)

type manifest struct {
	Schema      string `json:"$schema"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description"`
}

type tokenReference struct {
	Header   string `json:"header"`
	Scheme   string `json:"scheme"`
	TokenEnv string `json:"token_env_var"`
}

type mcpSource struct {
	Type           string          `json:"type"`
	Transport      string          `json:"transport,omitempty"`
	URL            string          `json:"url,omitempty"`
	Authentication *tokenReference `json:"authentication,omitempty"`
	Connection     string          `json:"connection,omitempty"`
	Tools          []string        `json:"tools,omitempty"`
}

type mcpSources struct {
	Servers map[string]mcpSource `json:"mcp_servers"`
}

type agentPackage struct {
	Manifest manifest          `json:"manifest"`
	Role     string            `json:"role"`
	MCP      mcpSources        `json:"mcp"`
	Skills   map[string][]byte `json:"skills,omitempty"`
}

type catalog struct {
	dir string
}

func validateRef(name, version string) error {
	if len(name) > 64 || len(version) > 32 || !packageName.MatchString(name) || !versionName.MatchString(version) {
		return errors.New("expected a kebab-case package name and a MAJOR.MINOR.PATCH version")
	}
	return nil
}

func (p agentPackage) validate() error {
	if err := validateRef(p.Manifest.Name, p.Manifest.Version); err != nil {
		return err
	}
	if p.Manifest.Schema != manifestSchema || strings.TrimSpace(p.Manifest.Description) == "" || strings.TrimSpace(p.Role) == "" {
		return errors.New("plugin.json must declare the Agent Plugins 1.0.0 schema and a description, and role.md must contain a role")
	}
	if !utf8.ValidString(p.Role) {
		return errors.New("role.md must be UTF-8")
	}
	size := len(p.Role)
	for name, server := range p.MCP.Servers {
		if !packageName.MatchString(name) {
			return fmt.Errorf("MCP %q must have a kebab-case name", name)
		}
		if server.Type == "gateway" {
			if !packageName.MatchString(server.Connection) || len(server.Connection) > 40 || server.URL != "" || server.Transport != "" || server.Authentication != nil {
				return fmt.Errorf("MCP %q must declare a gateway connection", name)
			}
			if direct, ok := p.MCP.Servers["aircat"]; ok && direct.Type != "gateway" {
				return errors.New("the aircat MCP name is reserved when using the gateway")
			}
			tools := make(map[string]bool)
			for _, tool := range server.Tools {
				alias := gatewayAlias(server.Connection, tool)
				if !gatewayToolName.MatchString(tool) || tools[alias] {
					return fmt.Errorf("invalid or conflicting gateway tool %q", tool)
				}
				tools[alias] = true
				size += len(tool)
			}
			continue
		}
		if server.Type != "remote" || server.Transport != "http" || server.Connection != "" || len(server.Tools) != 0 {
			return fmt.Errorf("MCP %q must have a kebab-case name and use remote HTTP", name)
		}
		if _, err := serviceURL(server.URL, false); err != nil {
			return fmt.Errorf("MCP %q: %w", name, err)
		}
		if auth := server.Authentication; auth != nil {
			if auth.Header != "Authorization" || auth.Scheme != "Bearer" || !envName.MatchString(auth.TokenEnv) {
				return fmt.Errorf("MCP %q requires an Authorization Bearer environment variable reference", name)
			}
		}
		size += len(server.URL)
	}
	for filename, content := range p.Skills {
		skill, _, ok := strings.Cut(filename, "/")
		if !ok || !packageName.MatchString(skill) || !fs.ValidPath(filename) || strings.Contains(filename, "\\") {
			return fmt.Errorf("invalid skill path %q", filename)
		}
		if len(bytes.TrimSpace(p.Skills[skill+"/SKILL.md"])) == 0 {
			return fmt.Errorf("skill %q is missing SKILL.md", skill)
		}
		size += len(content)
	}
	if size > maxPackageSize {
		return fmt.Errorf("package exceeds %d bytes", maxPackageSize)
	}
	return nil
}

func (p agentPackage) skillNames() []string {
	names := []string{}
	for filename := range p.Skills {
		if name, ok := strings.CutSuffix(filename, "/SKILL.md"); ok && !strings.Contains(name, "/") {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

func readSource(dir string) (agentPackage, error) {
	var p agentPackage
	for _, item := range []struct {
		name string
		dest any
	}{{"plugin.json", &p.Manifest}, {"mcp.json", &p.MCP}} {
		content, err := readFile(filepath.Join(dir, item.name), maxPackageSize)
		if err != nil {
			return p, err
		}
		if err := decodeJSON(bytes.NewReader(content), item.dest); err != nil {
			return p, fmt.Errorf("%s: %w", item.name, err)
		}
	}
	role, err := readFile(filepath.Join(dir, "role.md"), maxPackageSize)
	if err != nil {
		return p, err
	}
	p.Role = string(role)
	p.Skills = make(map[string][]byte)
	skillDir := filepath.Join(dir, "skills")
	remaining := maxPackageSize - len(role)
	err = filepath.WalkDir(skillDir, func(filename string, entry fs.DirEntry, err error) error {
		if filename == skillDir && errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil || entry.IsDir() {
			return err
		}
		relative, err := filepath.Rel(skillDir, filename)
		if err != nil {
			return err
		}
		content, err := readFile(filename, remaining)
		if err != nil {
			return err
		}
		remaining -= len(content)
		p.Skills[filepath.ToSlash(relative)] = content
		return nil
	})
	if err != nil {
		return p, err
	}
	return p, p.validate()
}

func (c catalog) put(p agentPackage) error {
	if err := p.validate(); err != nil {
		return err
	}
	body, err := json.Marshal(p)
	if err != nil {
		return err
	}
	filename := c.filename(p.Manifest.Name, p.Manifest.Version)
	if err := os.MkdirAll(filepath.Dir(filename), 0o700); err != nil {
		return err
	}
	err = writeNewFile(filename, body)
	if !errors.Is(err, fs.ErrExist) {
		return err
	}
	var existing agentPackage
	existing, err = c.get(p.Manifest.Name, p.Manifest.Version)
	if err != nil {
		return err
	}
	previous, err := json.Marshal(existing)
	if err != nil {
		return err
	}
	if !bytes.Equal(body, previous) {
		return errConflict
	}
	return nil
}

func (c catalog) get(name, version string) (agentPackage, error) {
	var p agentPackage
	if err := validateRef(name, version); err != nil {
		return p, err
	}
	body, err := readFile(c.filename(name, version), maxRequestSize)
	if err != nil {
		return p, err
	}
	err = decodeJSON(bytes.NewReader(body), &p)
	return p, err
}

func (c catalog) list() ([]manifest, error) {
	result := []manifest{}
	names, err := os.ReadDir(c.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		if !name.IsDir() || !packageName.MatchString(name.Name()) {
			continue
		}
		versions, err := os.ReadDir(filepath.Join(c.dir, name.Name()))
		if err != nil {
			return nil, err
		}
		for _, entry := range versions {
			version, ok := strings.CutSuffix(entry.Name(), ".json")
			if entry.IsDir() || !ok || !versionName.MatchString(version) {
				continue
			}
			p, err := c.get(name.Name(), version)
			if err != nil {
				return nil, err
			}
			result = append(result, p.Manifest)
		}
	}
	return result, nil
}

func (c catalog) filename(name, version string) string {
	return filepath.Join(c.dir, name, version+".json")
}

func readFile(filename string, limit int) ([]byte, error) {
	info, err := os.Lstat(filename)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > int64(limit) {
		return nil, fmt.Errorf("%s must be a regular file of at most %d bytes", filename, limit)
	}
	file, err := os.Open(filename)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err == nil && len(body) > limit {
		return nil, fmt.Errorf("%s exceeds %d bytes", filename, limit)
	}
	return body, err
}

func writeNewFile(filename string, body []byte) error {
	file, err := os.CreateTemp(filepath.Dir(filename), ".agenthub-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(body)
	closeErr := file.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return err
	}
	return os.Link(file.Name(), filename)
}

func decodeJSON(reader io.Reader, result any) error {
	decoder := json.NewDecoder(reader)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(result); err != nil {
		return err
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
		return errors.New("expected one JSON document")
	}
	return nil
}

func serviceURL(value string, allowHTTP bool) (*url.URL, error) {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Hostname() == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return nil, errors.New("expected an absolute URL without credentials, query or fragment")
	}
	if parsed.Scheme != "https" && !(parsed.Scheme == "http" && (allowHTTP || isLoopback(parsed.Hostname()))) {
		return nil, errors.New("expected HTTPS or loopback HTTP")
	}
	return parsed, nil
}
