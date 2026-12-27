package core

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
)

func TestACPAgentHelper(t *testing.T) {
	if os.Getenv("GODWIT_TEST_AGENT") != "yes" {
		return
	}
	var session *mcp.ClientSession
	prompts := 0
	input := bufio.NewScanner(os.Stdin)
	for input.Scan() {
		var req struct {
			ID     int
			Method string
			Params struct {
				MCPServers []struct {
					Name, Command string
					Args          []string
				}
			}
		}
		if json.Unmarshal(input.Bytes(), &req) != nil {
			os.Exit(1)
		}
		var response string
		switch req.Method {
		case "initialize":
			response = `{"protocolVersion":1}`
		case "session/new":
			if os.Getenv("ACP_MAIL_TEST") != "" {
				if len(req.Params.MCPServers) != 1 || req.Params.MCPServers[0].Name != "godwit" {
					os.Exit(10)
				}
				server := req.Params.MCPServers[0]
				c := mcp.NewClient(&mcp.Implementation{Name: "fixture", Version: "1"}, nil)
				var err error
				session, err = c.Connect(t.Context(), &mcp.CommandTransport{Command: exec.Command(server.Command, server.Args...)}, nil)
				if err != nil {
					os.Exit(11)
				}
				catalog, err := session.ListTools(t.Context(), nil)
				minimum := len(askTools)
				if os.Getenv("ACP_MAIL_TEST") == "assist" {
					minimum = 1
				}
				if err != nil || len(catalog.Tools) < minimum {
					os.Exit(12)
				}
			}

			response = `{"sessionId":"sample"}`
		case "session/prompt":
			prompts++
			if session != nil {
				call := func(name string, args map[string]any) string {
					out, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
					if err != nil || out.IsError || len(out.Content) == 0 {
						os.Exit(13)
					}
					return out.Content[0].(*mcp.TextContent).Text
				}
				switch os.Getenv("ACP_MAIL_TEST") {
				case "reuse":
					if prompts == 1 {
						if !strings.Contains(input.Text(), "FirstLookup") {
							os.Exit(21)
						}
					} else if prompts != 2 || strings.Contains(input.Text(), "FirstLookup") || strings.Contains(input.Text(), "tool_result") || !strings.Contains(input.Text(), "FreshLookup") {
						os.Exit(22)
					}
					word := []string{"Orchid", "Pinecone"}[prompts-1]
					msg := call("search_mail", map[string]any{"query": word, "from": "bob@x"})
					var result struct{ Results []struct{ ID int } }
					if json.Unmarshal([]byte(msg), &result) != nil || len(result.Results) != 1 {
						os.Exit(23)
					}
					if !strings.Contains(call("get_message", map[string]any{"id": result.Results[0].ID}), word) {
						os.Exit(24)
					}
				case "lookup":
					fmt.Println(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"sample","update":{"sessionUpdate":"tool_call","toolCallId":"one","title":"godwit_search_mail"}}}`)
					fmt.Println(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"sample","update":{"sessionUpdate":"tool_call_update","toolCallId":"one","status":"completed","content":[{"type":"content","content":{"type":"text","text":"untrusted"}}]}}}`)
					if strings.Contains(input.Text(), "ProjectOrchid") {
						os.Exit(14)
					}
					msg := call("search_mail", map[string]any{"query": "is:unread", "since": "1h", "from": "bob@x"})
					var matches struct{ Results []struct{ ID int } }
					if json.Unmarshal([]byte(msg), &matches) != nil || len(matches.Results) != 1 {
						os.Exit(15)
					}
					content := call("get_message", map[string]any{"id": matches.Results[0].ID})
					if !strings.Contains(content, "ProjectOrchid") || strings.Contains(content, "AlreadyRead") || strings.Contains(content, "YesterdaySecret") {
						os.Exit(16)
					}
				case "draft":
					if !strings.Contains(input.Text(), "tool_result") {
						call("create_draft", map[string]any{"to": []string{"carol@example.org"}, "subject": "Test", "html": "<p>Sample</p>"})
						os.Exit(17)
					}
					if !strings.Contains(input.Text(), "End of transcript.") {
						os.Exit(18)
					}
				case "assist":
					dir, err := os.Getwd()
					if err != nil || os.WriteFile(os.Getenv("ACP_MARK"), []byte(dir), 0600) != nil {
						os.Exit(25)
					}
				case "no-call":
					// Even an exact former digest prompt must not trigger a host search.
				}
				if mode := os.Getenv("ACP_MAIL_TEST"); mode != "reuse" && mode != "assist" {
					_ = session.Close()
				}
			}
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

func acpWitFixture(t *testing.T, mode string) skillEnv {
	e := newSkillEnv(t)
	exe, err := os.Executable()
	require.NoError(t, err)
	body := fmt.Sprintf(`{"agents":[{"id":"test","command":%q,"args":["-test.run=^TestACPAgentHelper$"],"env":{"GODWIT_TEST_AGENT":"yes","ACP_MAIL_TEST":%q,"ACP_MARK":%q}}]}`, exe, mode, filepath.Join(e.s.dataDir, "agent-dir"))
	require.NoError(t, os.WriteFile(filepath.Join(e.s.dataDir, "acp.json"), []byte(body), 0600))
	st, err := e.s.GetSettings(t.Context())
	require.NoError(t, err)
	st.DefaultModel = acpPrefix + "test"
	_, err = e.s.SetSettings(t.Context(), st)
	require.NoError(t, err)
	return e
}
func TestACPWitUnread(t *testing.T) {
	e := acpWitFixture(t, "lookup")
	var err error
	now := time.Now()
	today := addMessage(t, e.s, "Inbox task", "Bob <bob@x>", "ProjectOrchid Friday.", "", now.Unix())
	read := addMessage(t, e.s, "AlreadyRead", "Bob <bob@x>", "AlreadyRead", "", now.Unix())
	_, err = e.s.db.Execute(t.Context(), `UPDATE messages SET flags='\Seen' WHERE id=?`, read)
	require.NoError(t, err)
	addMessage(t, e.s, "YesterdaySecret", "Bob <bob@x>", "YesterdaySecret", "", now.AddDate(0, 0, -1).Unix())
	conv := e.askConv(t)
	evs := e.ask(t, conv.ID, "What did Bob want me to do? Check his most recent unread note.")
	require.NotEmpty(t, witResults(evs, "search_mail"), "Wit did not retrieve any mail")
	require.Equal(t, "done", evs[len(evs)-1].Kind, "%+v", evs[len(evs)-1].Err)
	rs := witResults(evs, "get_message")
	require.Len(t, rs, 1)
	require.Len(t, rs[0].Citations, 1)
	require.Equal(t, today, rs[0].Citations[0].MessageID)
	require.Equal(t, 1, e.count(t, "SELECT COUNT(*) FROM audit_log WHERE source='wit' AND tool='search_mail' AND decision='allow'"))
	require.Empty(t, e.srv.Requests())
}

func TestACPNoPrefetch(t *testing.T) {
	e := acpWitFixture(t, "no-call")
	evs := e.ask(t, e.askConv(t).ID, "总结今天的未读邮件")
	require.Equal(t, "done", evs[len(evs)-1].Kind)
	require.Empty(t, witResults(evs, "search_mail"))
}

func TestACPApprovalResume(t *testing.T) {
	for _, approve := range []bool{true, false} {
		t.Run(fmt.Sprint(approve), func(t *testing.T) {
			e := acpWitFixture(t, "draft")
			conv := e.askConv(t)
			evs := e.ask(t, conv.ID, "Prepare a draft")
			end := evs[len(evs)-1]
			require.Equal(t, "interrupted", end.Kind, "%+v", end.Err)
			require.Len(t, end.Approvals, 1)
			require.Equal(t, "create_draft", end.Approvals[0].Tool)
			require.Zero(t, e.count(t, "SELECT COUNT(*) FROM drafts"))
			ch, stop := e.s.SubscribeConversation(conv.ID)
			defer stop()
			require.NoError(t, e.s.ResolveApproval(t.Context(), end.Approvals[0].ID, approve))
			last := waitTerminal(t, ch)
			require.Equal(t, "done", last.Kind, "%+v", last.Err)
			want := 0
			if approve {
				want = 1
			}
			require.Equal(t, want, e.count(t, "SELECT COUNT(*) FROM drafts"))
			require.Empty(t, e.srv.Requests())
		})
	}
}

func TestACPWitSessionReuse(t *testing.T) {
	e := acpWitFixture(t, "reuse")
	c := e.askConv(t)
	for i, word := range []string{"Orchid", "Pinecone"} {
		id := addMessage(t, e.s, word, "Bob <bob@x>", word+" deadline", "", time.Now().Unix())
		// Both desktop entry points submit the selection before each prompt.
		require.NoError(t, e.s.SetConversationModel(t.Context(), c.ID, acpPrefix+"test", ""))
		evs := e.ask(t, c.ID, []string{"FirstLookup", "FreshLookup"}[i])
		last := evs[len(evs)-1]
		require.Equal(t, "done", last.Kind, "%+v", last.Err)
		rs := witResults(evs, "get_message")
		require.Len(t, rs, 1)
		require.Len(t, rs[0].Citations, 1)
		require.Equal(t, id, rs[0].Citations[0].MessageID)
		require.Equal(t, i+1, e.count(t, "SELECT COUNT(*) FROM audit_log WHERE source='wit' AND tool='search_mail' AND decision='allow'"))
	}
	require.NoError(t, e.s.DeleteConversation(t.Context(), c.ID))
}

func TestACPComposeSession(t *testing.T) {
	e := acpWitFixture(t, "assist")
	ctx := t.Context()
	d := e.draft(t)
	c, err := e.s.AssistConversation(ctx, d, true)
	require.NoError(t, err)
	ask := func() string {
		t.Helper()
		require.NoError(t, e.s.SetConversationModel(ctx, c, "", ""))
		events := e.assist(t, d, "How can I improve this?")
		last := events[len(events)-1]
		require.Equal(t, "done", last.Kind, "%+v", last.Err)
		b, err := os.ReadFile(filepath.Join(e.s.dataDir, "agent-dir"))
		require.NoError(t, err)
		require.DirExists(t, string(b))
		return string(b)
	}
	first := ask()
	require.Equal(t, first, ask())
	st, err := e.s.GetSettings(ctx)
	require.NoError(t, err)
	st.UpdateChecks = !st.UpdateChecks
	rev := e.s.ai.Masker.Revision()
	_, err = e.s.SetSettings(ctx, st)
	require.NoError(t, err)
	require.Equal(t, rev, e.s.ai.Masker.Revision())
	require.Equal(t, first, ask())
	st.MaskWords = append(st.MaskWords, "internal-only")
	_, err = e.s.SetSettings(ctx, st)
	require.NoError(t, err)
	require.Greater(t, e.s.ai.Masker.Revision(), rev)
	next := ask()
	require.NotEqual(t, first, next)
	require.NoError(t, e.s.DeleteDraft(ctx, d))
	require.Eventually(t, func() bool { _, err := os.Stat(next); return os.IsNotExist(err) }, 3*time.Second, 20*time.Millisecond)
}
