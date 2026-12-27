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
