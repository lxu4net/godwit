package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type obj = map[string]any

var failed = errors.New("invalid ACP response or agent disconnected")
var denied = errors.New("ACP tool or permission request refused")
var unsupported = errors.New("ACP agent did not confirm the requested mode or model")

func (p Profile) command(ctx context.Context, dir string) (*exec.Cmd, error) {
	u, err := user.Current()
	if err != nil || !filepath.IsAbs(u.HomeDir) || !filepath.IsAbs(p.Command) {
		return nil, errors.New("invalid ACP executable or home directory")
	}
	c := exec.CommandContext(ctx, p.Command, p.Args...)
	c.Dir = dir
	c.Env = []string{"PATH=" + filepath.Dir(p.Command) + ":/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin", "HOME=" + u.HomeDir, "USER=" + u.Username, "LANG=en_US.UTF-8", "NO_COLOR=1"}
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "no_proxy", "all_proxy"} {
		if v, ok := os.LookupEnv(k); ok {
			c.Env = append(c.Env, k+"="+v)
		}
	}
	for k, v := range p.Env {
		c.Env = append(c.Env, k+"="+v)
	}
	return c, nil
}

type client struct {
	bridge    *bridge
	reported  map[string]bool
	in        *bufio.Scanner
	out       *json.Encoder
	seq       int
	sid       string
	sessionID atomic.Value
	mu        sync.Mutex
	emit      func(string) error
	size      int
}

type packet struct {
	ID     json.RawMessage
	Method string
	Params struct {
		SessionID string
		Update    struct {
			SessionUpdate     string
			ToolCallID, Title string
			Content           json.RawMessage
		}
	}
	Result json.RawMessage
	Error  json.RawMessage
}

func (c *client) write(v any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.out.Encode(v)
}

func (c *client) call(method string, args obj, dst any) (err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf("ACP %s: %w", method, err)
		}
	}()
	c.seq++
	if c.write(obj{"jsonrpc": "2.0", "id": c.seq, "method": method, "params": args}) != nil {
		return failed
	}
	for c.in.Scan() {
		var x packet
		if json.Unmarshal(c.in.Bytes(), &x) != nil {
			return failed
		}
		if x.Method != "" {
			if len(x.ID) > 0 {
				// Never grant permissions, open files, or run terminal commands.
				if x.Method == "session/request_permission" {
					_ = c.write(obj{"jsonrpc": "2.0", "id": x.ID, "result": obj{"outcome": obj{"outcome": "cancelled"}}})
				} else {
					_ = c.write(obj{"jsonrpc": "2.0", "id": x.ID, "error": obj{"code": -32601, "message": "unsupported"}})
				}
				return denied
			}
			if x.Method != "session/update" || c.sid == "" || x.Params.SessionID != c.sid {
				continue
			}
			u := x.Params.Update
			switch u.SessionUpdate {
			case "tool_call", "tool_call_update":
				if method != "session/prompt" || c.bridge == nil || u.ToolCallID == "" {
					return denied
				}
				if u.SessionUpdate == "tool_call" {
					if !c.bridge.known(u.Title) || len(c.reported) >= 256 {
						return denied
					}
					c.reported[u.ToolCallID] = true
				} else if !c.reported[u.ToolCallID] {
					return denied
				}
			case "agent_message_chunk":
				var block struct{ Type, Text string }
				if json.Unmarshal(u.Content, &block) != nil {
					return failed
				}
				if method != "session/prompt" || block.Type != "text" || block.Text == "" {
					continue
				}
				c.size += len(block.Text)
				if c.size > 4<<20 {
					return errors.New("ACP response exceeded 4 MiB")
				}
				if err := c.emit(block.Text); err != nil {
					return err
				}
			}
			continue
		}
		var id int
		if len(x.Error) > 0 && string(x.Error) != "null" {
			var rpc struct {
				Code    int
				Message string
			}
			_ = json.Unmarshal(x.Error, &rpc)
			if rpc.Code == -32000 && strings.HasPrefix(rpc.Message, "Authentication required") {
				return errors.New("authenticate the agent in its CLI first")
			}
			return fmt.Errorf("agent error %d", rpc.Code)
		}
		if json.Unmarshal(x.ID, &id) != nil || id != c.seq || len(x.Result) == 0 {
			return failed
		}
		if dst != nil && json.Unmarshal(x.Result, dst) != nil {
			return failed
		}
		return nil
	}
	return failed
}

// Each run gets its own session and empty working directory. File and terminal
// capabilities are empty. The executable itself must be trusted and configured independently.
func (p Profile) run(ctx context.Context, prompt string, emit func(string) error, discover *Catalog, tools []Tool) error {
	d := time.Duration(p.TimeoutSeconds) * time.Second
	if d == 0 {
		d = 3 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "godwit-acp-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	cmd, err := p.command(ctx, dir)
	if err != nil {
		return err
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	defer out.Close()
	c := client{in: bufio.NewScanner(out), out: json.NewEncoder(in), emit: emit}
	if len(tools) > 0 {
		c.bridge, err = serve(ctx, tools)
		if err != nil {
			return err
		}
		defer c.bridge.stop()
		c.reported = make(map[string]bool)
	}
	c.in.Buffer(make([]byte, 4096), 8<<20)
	cmd.Cancel = func() error {
		// Bound the notification even if the child has stopped reading stdin.
		timer := time.AfterFunc(300*time.Millisecond, func() { _ = cmd.Process.Kill(); _ = out.Close() })
		defer timer.Stop()
		if sid, ok := c.sessionID.Load().(string); ok && c.mu.TryLock() {
			_ = c.out.Encode(obj{"jsonrpc": "2.0", "method": "session/cancel", "params": obj{"sessionId": sid}})
			c.mu.Unlock()
		}
		_ = in.Close()
		_ = out.Close()
		return nil
	}
	cmd.WaitDelay = 500 * time.Millisecond
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start ACP agent %s: %w", p.ID, err)
	}
	err = c.talk(p, dir, prompt, discover)
	_ = in.Close()
	_ = out.Close()
	timer := time.AfterFunc(time.Second, func() { _ = cmd.Process.Kill() })
	_ = cmd.Wait()
	timer.Stop()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func (p Profile) Generate(ctx context.Context, prompt string, emit func(string) error) error {
	if emit == nil {
		return errors.New("missing ACP output handler")
	}
	return p.run(ctx, prompt, emit, nil, nil)
}

func (p Profile) Discover(ctx context.Context) (Catalog, error) {
	var catalog Catalog
	err := p.run(ctx, "", nil, &catalog, nil)
	return catalog, err
}

func (p Profile) GenerateWithTools(ctx context.Context, prompt string, emit func(string) error, tools []Tool) error {
	if emit == nil {
		return errors.New("missing ACP output handler")
	}
	return p.run(ctx, prompt, emit, nil, tools)
}
