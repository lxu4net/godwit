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
	canClose  bool
	bridge    *bridge
	reported  map[string]bool
	packets   chan packet
	pending   atomic.Bool
	ended     atomic.Bool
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

// read keeps draining stdout between requests. ACP notifications have a
// session ID but no prompt ID. Text or tool activity after a final response
// makes the session unusable, so it cannot become the next turn's output.
func (c *client) read(ctx context.Context, out *os.File) {
	defer close(c.packets)
	defer c.ended.Store(true)
	in := bufio.NewScanner(out)
	in.Buffer(make([]byte, 4096), 8<<20)
	for in.Scan() {
		var x packet
		if json.Unmarshal(in.Bytes(), &x) != nil {
			return
		}
		if !c.pending.Load() {
			if x.Method != "session/update" || len(x.ID) > 0 {
				return
			}
			switch x.Params.Update.SessionUpdate {
			case "agent_message_chunk", "tool_call", "tool_call_update":
				return
			}
			continue // harmless session metadata
		}
		if x.Method == "" {
			c.pending.Store(false)
		}
		select {
		case c.packets <- x:
		case <-ctx.Done():
			return
		}
	}
}

func (c *client) call(method string, args obj, dst any) (err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf("ACP %s: %w", method, err)
		}
	}()
	if c.ended.Load() {
		return failed
	}
	c.seq++
	c.pending.Store(true)
	if c.write(obj{"jsonrpc": "2.0", "id": c.seq, "method": method, "params": args}) != nil {
		return failed
	}
	for x := range c.packets {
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

// Session has a single owner at a time. Between prompts the agent and its
// MCP connection stay alive, but neither has a callback into a Wit run.
type Session struct {
	c        *client
	done     chan struct{}
	cancel   context.CancelFunc
	shutdown func()
}

func (s *Session) Alive() bool {
	select {
	case <-s.done:
		return false
	default:
	}
	return !s.c.ended.Load() && (s.c.bridge == nil || !s.c.bridge.ended.Load())
}

func (s *Session) Close() {
	if s.shutdown != nil {
		s.shutdown()
		s.shutdown = nil
	}
}

func (p Profile) Timeout() time.Duration {
	if p.TimeoutSeconds <= 0 {
		return 3 * time.Minute
	}
	return time.Duration(p.TimeoutSeconds) * time.Second
}

// Open creates an isolated process. The opening turn's cancellation applies
// through initialization; later prompts have their own deadlines.
func (p Profile) Open(ctx context.Context, tools []Tool) (*Session, error) {
	return p.open(ctx, tools, nil)
}

func (p Profile) open(ctx context.Context, tools []Tool, discover *Catalog) (*Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	life, cancel := context.WithCancel(context.Background())
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	ok := false
	var cleanup []func()
	release := func() {
		cancel()
		for i := len(cleanup) - 1; i >= 0; i-- {
			cleanup[i]()
		}
	}
	defer func() {
		if !ok {
			release()
		}
	}()
	dir, err := os.MkdirTemp("", "godwit-acp-")
	if err != nil {
		return nil, err
	}
	cleanup = append(cleanup, func() { _ = os.RemoveAll(dir) })
	cmd, err := p.command(life, dir)
	if err != nil {
		return nil, err
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	cleanup = append(cleanup, func() { _ = in.Close() })
	// Own stdout so Wait can reap an agent that exits while idle without
	// closing the scanner before it has consumed the final response.
	out, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd.Stdout = w
	defer w.Close()
	cleanup = append(cleanup, func() { _ = out.Close() })
	// Once Wait reaps the direct child exec no longer invokes cmd.Cancel.
	// Descendants may still hold stdout, so cancellation owns the read end too.
	context.AfterFunc(life, func() { _ = out.Close() })
	c := &client{packets: make(chan packet), out: json.NewEncoder(in)}
	if len(tools) > 0 {
		c.bridge, err = serve(life, tools)
		if err != nil {
			return nil, err
		}
		cleanup = append(cleanup, c.bridge.stop)
	}
	cmd.Cancel = func() error {
		timer := time.AfterFunc(300*time.Millisecond, func() { _ = cmd.Process.Kill(); _ = out.Close() })
		defer timer.Stop()
		if sid, yes := c.sessionID.Load().(string); yes && c.mu.TryLock() {
			_ = c.out.Encode(obj{"jsonrpc": "2.0", "method": "session/cancel", "params": obj{"sessionId": sid}})
			c.mu.Unlock()
		}
		_ = in.Close()
		_ = out.Close()
		return nil
	}
	cmd.WaitDelay = 500 * time.Millisecond
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start ACP agent %s: %w", p.ID, err)
	}
	_ = w.Close()
	s := &Session{c: c, cancel: cancel, done: make(chan struct{})}
	go c.read(life, out)
	go func() { _ = cmd.Wait(); close(s.done) }()
	cleanup = append(cleanup, func() { <-s.done })
	if err = c.initialize(p, dir, discover); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	if !stop() {
		return nil, ctx.Err()
	}
	s.shutdown = func() {
		if life.Err() == nil && s.Alive() {
			timer := time.AfterFunc(500*time.Millisecond, cancel)
			if c.canClose {
				_ = c.write(obj{"jsonrpc": "2.0", "id": c.seq + 1, "method": "session/close", "params": obj{"sessionId": c.sid}})
			}
			_ = in.Close()
			<-s.done
			timer.Stop()
		}
		release()
	}
	ok = true
	return s, nil
}

func (s *Session) Prompt(ctx context.Context, prompt string, emit func(string) error, tools []Tool) error {
	if emit == nil {
		return errors.New("missing ACP output handler")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	c := s.c
	stop := context.AfterFunc(ctx, s.cancel)
	defer stop()
	c.size = 0
	c.emit = emit
	c.reported = make(map[string]bool)
	defer func() { c.emit = nil; c.reported = nil }()
	if c.bridge != nil {
		c.bridge.bind(ctx, tools)
		defer c.bridge.unbind()
	}
	var res struct{ StopReason string }
	err := c.call("session/prompt", obj{"sessionId": c.sid, "prompt": []obj{{"type": "text", "text": prompt}}}, &res)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	if res.StopReason != "end_turn" || c.size == 0 {
		return errors.New("ACP agent did not complete a text reply")
	}
	return nil
}

func (p Profile) Generate(ctx context.Context, prompt string, emit func(string) error) error {
	return p.GenerateWithTools(ctx, prompt, emit, nil)
}

func (p Profile) Discover(ctx context.Context) (Catalog, error) {
	ctx, cancel := context.WithTimeout(ctx, p.Timeout())
	defer cancel()
	var catalog Catalog
	s, err := p.open(ctx, nil, &catalog)
	if s != nil {
		s.Close()
	}
	return catalog, err
}

func (p Profile) GenerateWithTools(ctx context.Context, prompt string, emit func(string) error, tools []Tool) error {
	ctx, cancel := context.WithTimeout(ctx, p.Timeout())
	defer cancel()
	s, err := p.Open(ctx, tools)
	if err != nil {
		return err
	}
	defer s.Close()
	return s.Prompt(ctx, prompt, emit, tools)
}
