package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"reflect"
	"slices"
	"strings"
	"syscall"
)

const (
	piRoleFile = "APPEND_SYSTEM.md"
	piMCPFile  = "mcp.json"
)

func installPi(project string, archive []byte) error {
	files, err := readPiArchive(archive)
	if err != nil {
		return err
	}
	projectRoot, err := os.OpenRoot(project)
	if err != nil {
		return err
	}
	defer projectRoot.Close()
	if err := projectRoot.Mkdir(".pi", 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	dir, err := projectRoot.Lstat(".pi")
	if err != nil {
		return err
	}
	if !dir.IsDir() {
		return errors.New(".pi must be a directory")
	}
	pi, err := projectRoot.OpenRoot(".pi")
	if err != nil {
		return err
	}
	defer pi.Close()
	lock, err := pi.Open(".")
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("lock project Pi configuration: %w", err)
	}

	existingMCP, err := readPiFile(pi, piMCPFile)
	if err != nil {
		return err
	}
	mergedMCP, err := mergePiMCP(existingMCP, files[piMCPFile])
	if err != nil {
		return err
	}
	delete(files, piMCPFile)

	var pending []string
	for _, name := range slices.Sorted(maps.Keys(files)) {
		existing, err := readPiFile(pi, name)
		if err != nil {
			return err
		}
		if existing == nil {
			pending = append(pending, name)
		} else if !bytes.Equal(existing, files[name]) {
			return fmt.Errorf("conflict at .pi/%s", name)
		}
	}
	var created []string
	rollback := func(cause error) error {
		for _, name := range created {
			cause = errors.Join(cause, pi.Remove(name))
		}
		return cause
	}
	for _, name := range pending {
		if err := pi.MkdirAll(path.Dir(name), 0o755); err != nil {
			return rollback(err)
		}
		if err := writePiFile(pi, name, files[name], false); err != nil {
			return rollback(err)
		}
		created = append(created, name)
	}
	if !bytes.Equal(existingMCP, mergedMCP) {
		current, err := readPiFile(pi, piMCPFile)
		if err != nil {
			return rollback(err)
		}
		if !bytes.Equal(current, existingMCP) {
			return rollback(errors.New(".pi/mcp.json changed during install; retry"))
		}
		if err := writePiFile(pi, piMCPFile, mergedMCP, existingMCP != nil); err != nil {
			return rollback(err)
		}
	}
	return nil
}

func readPiArchive(body []byte) (map[string][]byte, error) {
	archive, err := readArchive(body, maxRequestSize)
	if err != nil {
		return nil, err
	}
	files := make(map[string][]byte, len(archive))
	for filename, data := range archive {
		name, hasPrefix := strings.CutPrefix(filename, ".pi/")
		if !hasPrefix || (name != piRoleFile && name != piMCPFile && !strings.HasPrefix(name, "skills/")) {
			return nil, fmt.Errorf("unexpected Pi archive entry %q", filename)
		}
		files[name] = data
	}
	if len(bytes.TrimSpace(files[piRoleFile])) == 0 || len(bytes.TrimSpace(files[piMCPFile])) == 0 {
		return nil, errors.New("Pi archive is missing its role or MCP configuration")
	}
	for name := range files {
		if skillPath, ok := strings.CutPrefix(name, "skills/"); ok {
			skill, _, nested := strings.Cut(skillPath, "/")
			if !nested || !packageName.MatchString(skill) || len(bytes.TrimSpace(files["skills/"+skill+"/SKILL.md"])) == 0 {
				return nil, fmt.Errorf("invalid Skill entry %q", name)
			}
		}
	}
	return files, nil
}

func readPiFile(pi *os.Root, name string) ([]byte, error) {
	return readInstallFile(pi, name, ".pi/")
}

func readInstallFile(root *os.Root, name, labelPrefix string) ([]byte, error) {
	for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
		info, err := root.Lstat(parent)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("%s%s must be a directory", labelPrefix, parent)
		}
	}
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxRequestSize {
		return nil, fmt.Errorf("%s%s must be a regular file of at most %d bytes", labelPrefix, name, maxRequestSize)
	}
	reader, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	data, err := io.ReadAll(io.LimitReader(reader, maxRequestSize+1))
	if len(data) > maxRequestSize {
		return nil, fmt.Errorf("%s%s exceeds %d bytes", labelPrefix, name, maxRequestSize)
	}
	return data, err
}

func writePiFile(pi *os.Root, name string, data []byte, replace bool) error {
	return writeInstallFile(pi, name, data, replace, 0o600)
}

func writeInstallFile(root *os.Root, name string, data []byte, replace bool, mode fs.FileMode) error {
	temporary := path.Join(path.Dir(name), ".agenthub-"+rand.Text())
	file, err := root.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	defer root.Remove(temporary)
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	if replace {
		return root.Rename(temporary, name)
	}
	return root.Link(temporary, name)
}

func mergePiMCP(existing, incoming []byte) ([]byte, error) {
	var add piMCPConfig
	if err := decodeJSON(bytes.NewReader(incoming), &add); err != nil || add.Servers == nil {
		return nil, errors.New("invalid mcp.json in Pi archive")
	}
	for name, server := range add.Servers {
		if _, err := serviceURL(server.URL, false); err != nil || !packageName.MatchString(name) {
			return nil, fmt.Errorf("invalid MCP server %q in Pi archive", name)
		}
		for header, value := range server.Headers {
			env, hasStart := strings.CutPrefix(value, "Bearer ${")
			env, hasEnd := strings.CutSuffix(env, "}")
			if header != "Authorization" || !hasStart || !hasEnd || !envName.MatchString(env) {
				return nil, fmt.Errorf("invalid MCP authentication reference for %q", name)
			}
		}
	}
	if existing == nil {
		return incoming, nil
	}
	var document map[string]json.RawMessage
	if err := json.Unmarshal(existing, &document); err != nil || document == nil {
		return nil, errors.New("existing .pi/mcp.json must contain a JSON object")
	}
	servers := make(map[string]json.RawMessage)
	if raw, present := document["mcpServers"]; present {
		if err := json.Unmarshal(raw, &servers); err != nil || servers == nil {
			return nil, errors.New("existing .pi/mcp.json mcpServers must be a JSON object")
		}
	}
	changed := false
	for _, name := range slices.Sorted(maps.Keys(add.Servers)) {
		candidate, err := json.Marshal(add.Servers[name])
		if err != nil {
			return nil, err
		}
		if previous, present := servers[name]; present {
			if !sameJSON(previous, candidate) {
				return nil, fmt.Errorf("conflict for MCP server %q in .pi/mcp.json", name)
			}
			continue
		}
		servers[name] = candidate
		changed = true
	}
	if !changed {
		return existing, nil
	}
	encoded, err := json.Marshal(servers)
	if err != nil {
		return nil, err
	}
	document["mcpServers"] = encoded
	body, err := json.MarshalIndent(document, "", "  ")
	return append(body, '\n'), err
}

func sameJSON(left, right []byte) bool {
	var a, b any
	for _, item := range []struct {
		data []byte
		dest *any
	}{{left, &a}, {right, &b}} {
		decoder := json.NewDecoder(bytes.NewReader(item.data))
		decoder.UseNumber()
		if err := decoder.Decode(item.dest); err != nil {
			return false
		}
	}
	return reflect.DeepEqual(a, b)
}
