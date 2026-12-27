// Package acp runs a trusted local Agent Client Protocol command over stdio.
package acp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// Profile is loaded only from the user's local file. A model reference
// selects a profile by ID, never a command, arguments or environment.
type Profile struct {
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	Command        string            `json:"command"`
	Args           []string          `json:"args"`
	Env            map[string]string `json:"env"`
	Mode           string            `json:"mode"`
	Model          string            `json:"model"`
	TimeoutSeconds int               `json:"timeoutSeconds"`
}

var validID = regexp.MustCompile("^[a-z0-9]+(-[a-z0-9]+)*$")
var validKey = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_]*$")

func Load(path string) ([]Profile, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 1<<20 || (runtime.GOOS != "windows" && info.Mode().Perm()&0022 != 0) {
		return nil, errors.New("acp.json must be a regular file up to 1 MiB writable only by its owner")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, errors.New("acp.json changed while opening")
	}
	data, err := io.ReadAll(io.LimitReader(file, (1<<20)+1))
	if len(data) > 1<<20 {
		return nil, errors.New("acp.json exceeds 1 MiB")
	}
	if err != nil {
		return nil, err
	}
	var cfg struct {
		Agents []Profile `json:"agents"`
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(&cfg) != nil || d.Decode(new(any)) != io.EOF || cfg.Agents == nil {
		return nil, errors.New("invalid acp.json (expected agents array)")
	}
	seen := map[string]bool{}
	for i, p := range cfg.Agents {
		if !validID.MatchString(p.ID) || seen[p.ID] || !filepath.IsAbs(p.Command) || p.TimeoutSeconds < 0 || p.TimeoutSeconds > 3600 {
			return nil, fmt.Errorf("invalid acp.json profile #%d (check id, absolute command and timeoutSeconds)", i+1)
		}
		seen[p.ID] = true
		for k, v := range p.Env {
			if !validKey.MatchString(k) || strings.ContainsRune(v, 0) {
				return nil, fmt.Errorf("invalid environment in profile #%d", i+1)
			}
		}
	}
	return cfg.Agents, nil
}
