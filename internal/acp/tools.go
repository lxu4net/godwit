package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Tool is scoped to a single prompt. The caller owns validation, masking,
// permission decisions, interruption and the conversation ledger.
type Tool struct {
	Name, Description string
	Schema            map[string]any
	Call              func(context.Context, json.RawMessage) (text string, failed bool)
}

const RelayCommand = "acp-session-stdio"

// Relay is a byte pipe. It never starts a second Godwit backend or opens a
// mailbox. The parent owns a single-use socket under a private directory.
func Relay(socket string) error {
	if filepath.Base(socket) != "mcp.sock" || !strings.HasPrefix(filepath.Base(filepath.Dir(socket)), "godwit-wit-") {
		return errors.New("invalid ACP session socket")
	}
	c, err := net.Dial("unix", socket)
	if err != nil {
		return err
	}
	defer c.Close()
	go func() { _, _ = io.Copy(c, os.Stdin); _ = c.Close() }()
	_, err = io.Copy(os.Stdout, c)
	return err
}

type bridge struct {
	config obj
	active atomic.Bool
	names  map[string]bool
	stop   func()
}

// Serve only this prompt's tool list, never Godwit's general Local API or
// standalone MCP endpoint. An agent starts the stdio relay via session/new.
func serve(parent context.Context, tools []Tool) (*bridge, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "godwit-wit-")
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "mcp.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	b := &bridge{config: obj{"name": "godwit", "command": exe, "args": []string{RelayCommand, path}, "env": []any{}}, names: map[string]bool{}}
	server := mcp.NewServer(&mcp.Implementation{Name: "godwit", Version: "1"}, nil)
	var mu sync.Mutex
	for _, t := range tools {
		b.names[t.Name] = true
		err = registerTool(server, &mcp.Tool{Name: t.Name, Description: t.Description, InputSchema: t.Schema}, func(callCtx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			mu.Lock()
			defer mu.Unlock()
			if !b.active.Load() || ctx.Err() != nil || callCtx.Err() != nil {
				return nil, errors.New("inactive Wit turn")
			}
			args := req.Params.Arguments
			if len(args) == 0 {
				args = json.RawMessage("{}")
			}
			text, failed := t.Call(callCtx, args)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}, IsError: failed}, nil
		})
		if err != nil {
			cancel()
			_ = ln.Close()
			_ = os.RemoveAll(dir)
			return nil, err
		}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		_ = ln.Close()
		closeOnCancel := context.AfterFunc(ctx, func() { _ = c.Close() })
		defer closeOnCancel()
		_ = server.Run(ctx, &mcp.IOTransport{Reader: c, Writer: c, MaxLineLength: 2 << 20})
	}()
	b.stop = func() {
		b.active.Store(false)
		cancel()
		_ = ln.Close()
		<-done
		mu.Lock() // drain any handler before returning the completed turn
		mu.Unlock()
		_ = os.RemoveAll(dir)
	}
	return b, nil
}

// ACP notifications only report progress. Tool execution happens solely
// through MCP, never from a title, a text chunk or an approval request.
func (b *bridge) known(title string) bool {
	if title == "search_mcp_tools" { // agent-side MCP discovery
		return true
	}
	for _, prefix := range []string{"godwit_", "godwit.", "godwit/", "godwit:", "mcp__godwit__", ""} {
		if name, ok := strings.CutPrefix(title, prefix); ok && b.names[strings.TrimSpace(name)] {
			return true
		}
	}
	return false
}

// The SDK panics on invalid input schemas. A malformed extension tool must
// fail this request without bringing down the mail backend.
func registerTool(s *mcp.Server, tool *mcp.Tool, h mcp.ToolHandler) (err error) {
	defer func() {
		if recover() != nil {
			err = fmt.Errorf("invalid MCP schema for %s", tool.Name)
		}
	}()
	s.AddTool(tool, h)
	return nil
}
