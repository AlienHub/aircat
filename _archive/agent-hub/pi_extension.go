package main

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

//go:embed pi/aircat.ts
var piExtension []byte

func installPiExtension() error {
	agentDir := os.Getenv("PI_CODING_AGENT_DIR")
	if agentDir == "" || agentDir == "~" || strings.HasPrefix(agentDir, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		switch agentDir {
		case "":
			agentDir = filepath.Join(home, ".pi", "agent")
		case "~":
			agentDir = home
		default:
			agentDir = filepath.Join(home, strings.TrimPrefix(agentDir, "~/"))
		}
	}
	dir := filepath.Join(agentDir, "extensions")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	filename := filepath.Join(dir, "aircat.ts")
	if err := writeNewFile(filename, piExtension); err != nil {
		if !errors.Is(err, fs.ErrExist) {
			return err
		}
		info, err := os.Lstat(filename)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("conflict at %s", filename)
		}
		current, err := readFile(filename, maxRequestSize)
		if err != nil {
			return err
		}
		if !bytes.Equal(current, piExtension) {
			return fmt.Errorf("conflict at %s: existing extension has different contents", filename)
		}
	}
	_, err := fmt.Fprintln(os.Stdout, filename)
	return err
}
