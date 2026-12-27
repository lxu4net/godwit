package core

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestACPAgentHelper(t *testing.T) {
	if os.Getenv("GODWIT_TEST_AGENT") != "yes" {
		return
	}
	input := bufio.NewScanner(os.Stdin)
	for input.Scan() {
		var req struct {
			ID     int
			Method string
		}
		if json.Unmarshal(input.Bytes(), &req) != nil {
			os.Exit(1)
		}
		var response string
		switch req.Method {
		case "initialize":
			response = `{"protocolVersion":1}`
		case "session/new":
			response = `{"sessionId":"sample"}`
		case "session/prompt":
			fmt.Println(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"sample","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"- 周五"}}}}`)
			response = `{"stopReason":"end_turn"}`
		default:
			os.Exit(2)
		}
		fmt.Printf("{\"jsonrpc\":\"2.0\",\"id\":%d,\"result\":%s}\n", req.ID, response)
	}
	os.Exit(0)
}

func TestACPModelSummary(t *testing.T) {
	e := newSkillEnv(t)
	exe, err := os.Executable()
	require.NoError(t, err)
	body := fmt.Sprintf(`{"agents":[{"id":"test","command":%q,"args":["-test.run=^TestACPAgentHelper$"],"env":{"GODWIT_TEST_AGENT":"yes"}}]}`, exe)
	require.NoError(t, os.WriteFile(filepath.Join(e.s.dataDir, "acp.json"), []byte(body), 0600))
	ms, err := e.s.ListPluginModels(t.Context())
	require.NoError(t, err)
	b, _ := json.Marshal(ms)
	require.False(t, strings.Contains(string(b), "GODWIT_TEST_AGENT"))
	require.Contains(t, string(b), "godwit-acp")
	st, err := e.s.GetSettings(t.Context())
	require.NoError(t, err)
	st.DefaultModel = "plugin/godwit-acp/test"
	_, err = e.s.SetSettings(t.Context(), st)
	require.NoError(t, err)
	evs := e.run(t, "summarize", Target{Kind: "message", ID: e.msg})
	require.Equal(t, []string{"- 周五"}, texts(evs), "%+v", evs)
	require.Empty(t, e.srv.Requests())
	_, err = e.s.resolvePluginModel(t.Context(), acpPrefix+"unconfigured")
	require.ErrorIs(t, err, ErrModelNotFound)
}

func TestACPOptIn(t *testing.T) {
	s := newSkillEnv(t).s
	require.Empty(t, s.acpCatalog().Models)
	path := filepath.Join(s.dataDir, "acp.json")
	body := fmt.Sprintf(`{"agents":[{"id":"text","command":%q}]}`, filepath.Join(t.TempDir(), "not-installed"))
	require.NoError(t, os.WriteFile(path, []byte(body), 0600))
	// Enumerating a configured model does not require the agent to be installed.
	require.Len(t, s.acpCatalog().Models, 1)
	require.NoError(t, os.Remove(path))
	_, _, err := s.resolveRef(t.Context(), acpPrefix+"text")
	require.ErrorIs(t, err, ErrModelNotFound)
}
