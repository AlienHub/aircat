package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
	"syscall"
)

func installClientFiles(client, project, name, version string, source io.Reader) error {
	rolePath, skillsDir := "AGENTS.md", ".agents/skills"
	switch client {
	case "pi":
		rolePath, skillsDir = ".pi/"+piRoleFile, ".pi/skills"
	case "codex", "cursor":
	default:
		return errors.New("unsupported Agent client")
	}
	data, err := io.ReadAll(io.LimitReader(source, maxRequestSize+1))
	if err != nil || len(data) > maxRequestSize {
		return errors.New("could not read the AirCat source package")
	}
	p, err := readSourceArchive(data)
	if err != nil {
		return err
	}
	if p.Manifest.Name != name || p.Manifest.Version != version {
		return errors.New("the archive does not match the selected Agent package")
	}
	root, err := os.OpenRoot(project)
	if err != nil {
		return err
	}
	defer root.Close()
	lock, err := root.Open(".")
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("lock Agent workspace: %w", err)
	}

	role, err := readInstallFile(root, rolePath, "")
	if err != nil {
		return err
	}
	merged, err := mergeInstalledRole(role, p)
	if err != nil {
		return fmt.Errorf("%s: %w", rolePath, err)
	}
	var files []clientFileChange
	if !bytes.Equal(role, merged) {
		mode := fs.FileMode(0o644)
		if role != nil {
			info, err := root.Lstat(rolePath)
			if err != nil {
				return err
			}
			mode = info.Mode().Perm()
		}
		files = append(files, clientFileChange{rolePath, role, merged, mode})
	}
	for _, filename := range slices.Sorted(maps.Keys(p.Skills)) {
		target := path.Join(skillsDir, filename)
		existing, err := readInstallFile(root, target, "")
		if err != nil {
			return err
		}
		content := p.Skills[filename]
		if existing == nil {
			files = append(files, clientFileChange{target, nil, content, 0o644})
		} else if !bytes.Equal(existing, content) {
			return fmt.Errorf("%s 已有不同内容，请使用独立工作区", target)
		}
	}
	return applyClientFiles(root, files)
}

func mergeInstalledRole(existing []byte, p agentPackage) ([]byte, error) {
	const opening = "<!-- aircat:agent "
	const closing = "<!-- /aircat:agent -->"
	if strings.Contains(p.Role, opening) || strings.Contains(p.Role, closing) {
		return nil, errors.New("角色指令包含 AirCat 保留的安装标记")
	}
	if bytes.Equal(bytes.TrimSpace(existing), bytes.TrimSpace([]byte(p.Role))) {
		return existing, nil
	}
	block := fmt.Sprintf("%s%s@%s -->\n%s\n%s\n", opening, p.Manifest.Name, p.Manifest.Version, strings.TrimRight(p.Role, "\r\n"), closing)
	if bytes.Contains(existing, []byte(block)) {
		return existing, nil
	}
	if bytes.Contains(existing, []byte(opening)) || bytes.Contains(existing, []byte(closing)) {
		return nil, errors.New("此工作区已有 AirCat 角色，请使用独立工作区安装此版本")
	}
	if len(existing) == 0 {
		return []byte(block), nil
	}
	separator := "\n\n"
	if bytes.HasSuffix(existing, []byte("\n")) {
		separator = "\n"
	}
	merged := []byte(string(existing) + separator + block)
	if len(merged) > maxRequestSize {
		return nil, errors.New("合并后的角色文件过大，请使用独立工作区")
	}
	return merged, nil
}

type clientFileChange struct {
	name     string
	previous []byte
	next     []byte
	mode     fs.FileMode
}

func applyClientFiles(root *os.Root, files []clientFileChange) error {
	for index, file := range files {
		err := file.apply(root)
		if err == nil {
			continue
		}
		for _, applied := range slices.Backward(files[:index]) {
			rollback := clientFileChange{applied.name, applied.next, applied.previous, applied.mode}
			err = errors.Join(err, rollback.apply(root))
		}
		return err
	}
	return nil
}

func (file clientFileChange) apply(root *os.Root) error {
	current, err := readInstallFile(root, file.name, "")
	if err != nil {
		return err
	}
	if (current == nil) != (file.previous == nil) || !bytes.Equal(current, file.previous) {
		return fmt.Errorf("%s 在安装时被修改，请重试", file.name)
	}
	if file.next == nil {
		return root.Remove(file.name)
	}
	if err := root.MkdirAll(path.Dir(file.name), 0o755); err != nil {
		return err
	}
	return writeInstallFile(root, file.name, file.next, current != nil, file.mode)
}
