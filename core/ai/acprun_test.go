package ai

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/godwit-email/godwit/core/ai/mask"
	"github.com/godwit-email/godwit/internal/acp"
	"github.com/stretchr/testify/require"
)

func TestACPChild(t *testing.T) {
	mode := os.Getenv("ACPFIXTURE")
	if mode == "" {
		return
	}
	input := bufio.NewScanner(os.Stdin)
	chosen := false
	for input.Scan() {
		var x struct {
			ID     int
			Method string
			Params struct {
				ConfigID, Value, ModelID string
				Prompt                   []struct{ Text string }
			}
		}
		if json.Unmarshal(input.Bytes(), &x) != nil {
			os.Exit(1)
		}
		var result string
		switch x.Method {
		case "initialize":
			result = `{"protocolVersion":1}`
		case "session/new":
			result = `{"sessionId":"s","configOptions":[{"id":"other","type":"boolean","currentValue":true},{"id":"which","category":"model","currentValue":"old","options":[{"group":"g","options":[{"value":"desired"}]}]}]}`
			if mode == "legacy" {
				result = `{"sessionId":"s","models":{"currentModelId":"old","availableModels":[{"modelId":"desired"}]}}`
			}
		case "session/set_model":
			chosen = x.Params.ModelID == "desired"
			result = `{}`
		case "session/set_config_option":
			chosen = x.Params.ConfigID == "which" && x.Params.Value == "desired"
			result = `{"configOptions":[{"id":"which","category":"model","currentValue":"desired"}]}`
			if mode == "wrong" {
				result = `{"configOptions":[]}`
			}
		case "session/cancel":
			if os.WriteFile(os.Getenv("ACPMARK"), []byte("cancelled"), 0600) != nil {
				os.Exit(4)
			}
			os.Exit(0)
		case "session/prompt":
			if !chosen {
				os.Exit(2)
			}
			if mode == "permission" {
				fmt.Println(`{"jsonrpc":"2.0","id":"p","method":"session/request_permission","params":{"sessionId":"s"}}`)
				continue
			}
			if mode == "mask" {
				p := x.Params.Prompt[0].Text
				if strings.Contains(p, testCard) || strings.Contains(p, testID) || !strings.Contains(p, "BANK_CARD") || !strings.Contains(p, "ID_CARD") || !strings.Contains(p, "context") {
					os.Exit(3)
				}
			}
			fmt.Println(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"hidden"}}}}`)
			fmt.Println(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"unrelated","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"wrong session"}}}}`)
			for _, word := range []string{"周五", "交付"} {
				fmt.Printf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":%q}}}}`+"\n", word)
			}
			if mode == "wait" {
				continue
			}
			result = `{"stopReason":"end_turn"}`
		default:
			os.Exit(5)
		}
		fmt.Printf("{\"jsonrpc\":\"2.0\",\"id\":%d,\"result\":%s}\n", x.ID, result)
	}
	os.Exit(0)
}

func acpFixture(t *testing.T, mode string) ResolvedModel {
	exe, err := os.Executable()
	require.NoError(t, err)
	return ResolvedModel{ServiceID: -1, Kind: KindACP, ACP: &acp.Profile{Command: exe, Args: []string{"-test.run=^TestACPChild$"}, Env: map[string]string{"ACPFIXTURE": mode}, Model: "desired", TimeoutSeconds: 5}}
}

func TestACPHistory(t *testing.T) {
	e, _ := maskedEngine(t)
	s, err := NewHistory().Send(0, Summary{}, false)
	require.NoError(t, err)
	s = s.Ask("summarize", "card "+testCard)
	evs, res := run(e, Request{Model: acpFixture(t, "mask"), System: "ID " + testID, History: s})
	require.Nil(t, res.Err)
	require.Equal(t, "周五交付", streamed(evs))
	_, _, err = s.Restore(res)
	require.NoError(t, err)
}

func TestACPTransport(t *testing.T) {
	e := newEngine(t)
	for _, mode := range []string{"legacy", "config", "permission", "wrong"} {
		t.Run(mode, func(t *testing.T) {
			evs, res := run(e, Request{Model: acpFixture(t, mode), Prompt: "test"})
			if mode == "permission" || mode == "wrong" {
				require.NotNil(t, res.Err)
				require.Empty(t, streamed(evs))
				return
			}
			require.Nil(t, res.Err)
			require.Equal(t, "周五交付", streamed(evs))
		})
	}
}

func TestACPCancel(t *testing.T) {
	f := acpFixture(t, "wait").ACP
	path := filepath.Join(t.TempDir(), "cancelled")
	f.Env["ACPMARK"] = path
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	start := time.Now()
	err := f.Generate(ctx, "test", func(s string) error { cancel(); return nil })
	require.True(t, errors.Is(err, context.Canceled))
	require.Less(t, time.Since(start), 4*time.Second)
	require.FileExists(t, path)
}

func TestACPBlockBeforeStart(t *testing.T) {
	e, m := maskedEngine(t)
	require.NoError(t, m.Configure(mask.Config{Actions: map[string]string{mask.IDs: mask.Block}}))
	model := acpFixture(t, "config")
	model.ACP.Command = filepath.Join(t.TempDir(), "must-not-start")
	evs, res := run(e, Request{Model: model, Prompt: "ID " + testID})
	require.NotNil(t, res.Err)
	require.Equal(t, CodeBlocked, res.Err.Code)
	require.Empty(t, streamed(evs))
}

func TestACPToolBoundary(t *testing.T) {
	e, m := maskedEngine(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r := &runner{ctx: ctx, e: e, ch: make(chan Event, eventBuffer+1)}
	turn := acpTurn{r: r, cancel: cancel, mask: maskHook(ctx, m, false), remaining: 4}
	count := 0
	spec := ToolSpec{Name: "example", Description: "sample " + testID, Schema: map[string]any{"type": "object", "required": []string{"id"}, "properties": map[string]any{"id": map[string]any{"type": "integer"}}},
		Gate: func(_ context.Context, b json.RawMessage) (Decision, error) {
			if strings.Contains(string(b), "42") {
				return Deny, nil
			}
			return Allow, nil
		},
		Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
			require.NotEmpty(t, CallID(ctx))
			count++
			return map[string]string{"mail": "Sample ID " + testID + " Card " + testCard}, nil
		}}
	tools, err := turn.build([]ToolSpec{spec})
	require.NoError(t, err)
	require.NotContains(t, tools[0].Description, testID)
	for _, args := range []string{`{"id":"bad"}`, `{"id":42}`} {
		_, failed := tools[0].Call(ctx, json.RawMessage(args))
		require.True(t, failed)
	}
	require.Zero(t, count)
	result, failed := tools[0].Call(ctx, json.RawMessage(`{"id":7}`))
	require.False(t, failed)
	require.Equal(t, 1, count)
	require.NotContains(t, result, testID)
	require.NotContains(t, result, testCard)
	require.Contains(t, result, "BANK_CARD")
	require.NoError(t, m.Configure(mask.Config{Actions: map[string]string{mask.IDs: mask.Block}}))
	result, failed = tools[0].Call(ctx, json.RawMessage(`{"id":8}`))
	require.True(t, failed)
	require.NotContains(t, result, testID)
	require.NotNil(t, Blocked(turn.failed))
	require.ErrorIs(t, ctx.Err(), context.Canceled)
}

func TestACPSessionLifetime(t *testing.T) {
	e, m := maskedEngine(t)
	req := Request{
		Model: acpFixture(t, "config"), Session: "a", System: "Rules",
		Tools: []ToolSpec{{Name: "lookup", Run: func(context.Context, json.RawMessage) (any, error) { return "ok", nil }}},
	}
	h := NewHistory()
	ask := func() *acpSlot {
		t.Helper()
		sent, err := h.Send(100000, Summary{}, true)
		require.NoError(t, err)
		req.History = sent.Ask("question", "private context")
		_, res := run(e, req)
		require.Nil(t, res.Err)
		h, _, err = req.History.Restore(res)
		require.NoError(t, err)
		e.mu.Lock()
		defer e.mu.Unlock()
		v := e.acp[req.Session]
		require.NotNil(t, v)
		require.NotNil(t, v.idle)
		return v
	}
	first := ask()
	second := ask()
	require.Same(t, first.idle, second.idle)
	e.expireACP("a", first) // late callback from a stopped timer
	require.Same(t, second.idle, ask().idle)
	old := second
	for _, change := range []func(){
		func() { req.Session = "b" },
		func() { h = NewHistory() },
		func() { req.System = "Different rules" },
		func() { req.Effort = "high" },
		func() { req.Tools[0].Description = "different tools" },
		func() { m.SetOn(false) },
		func() { require.NoError(t, m.Configure(mask.Config{})) },
		func() { req.Model.ACP.Name = "changed" },
		func() { e.expireACP(req.Session, old) },
		func() { e.ForgetSession(req.Session) },
		func() { e.Forget(req.Model.ServiceID) },
	} {
		change()
		next := ask()
		require.NotSame(t, old.idle, next.idle)
		old = next
	}
	for i := range maxIdleACP {
		req.Session = fmt.Sprint(i)
		ask()
	}
	require.Len(t, e.acp, maxIdleACP)
	require.Nil(t, e.acp["b"])
	e.Close()
	require.Empty(t, e.acp)
	require.Eventually(t, func() bool { return !old.idle.Alive() }, 3*time.Second, 10*time.Millisecond)
}

func TestACPLearnedNameBlocksReuse(t *testing.T) {
	e, m := maskedEngine(t)
	defer e.Close()
	require.NoError(t, m.Configure(mask.Config{Actions: map[string]string{mask.Names: mask.Block}}))
	req := Request{Model: acpFixture(t, "config"), Session: "a", System: "Rules", Tools: []ToolSpec{{Name: "lookup", Run: func(context.Context, json.RawMessage) (any, error) { return "ok", nil }}}}
	sent, err := NewHistory().Send(100000, Summary{}, true)
	require.NoError(t, err)
	req.History = sent.Ask("Who is Harper Matrix?", "")
	_, res := run(e, req)
	require.Nil(t, res.Err)
	h, _, err := req.History.Restore(res)
	require.NoError(t, err)
	rev := m.Revision()
	require.NoError(t, m.LearnNames([]string{"Harper Matrix"}))
	require.Greater(t, m.Revision(), rev)
	sent, err = h.Send(100000, Summary{}, true)
	require.NoError(t, err)
	req.History = sent.Ask("Continue", "")
	_, warm := run(e, req)
	e.ForgetSession(req.Session)
	_, cold := run(e, req)

	require.NotNil(t, cold.Err)
	require.Equal(t, CodeBlocked, cold.Err.Code)
	require.NotNil(t, warm.Err)
	require.Equal(t, CodeBlocked, warm.Err.Code)
}
