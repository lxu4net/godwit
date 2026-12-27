package core

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
			if os.Getenv("ACP_MAIL_TEST") == "yes" {
				msg := input.Text()
				if !strings.Contains(msg, "is:unread") || !strings.Contains(msg, "ProjectOrchid") || strings.Contains(msg, "AlreadyRead") || strings.Contains(msg, "YesterdaySecret") {
					os.Exit(6)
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

func TestACPWitUnread(t *testing.T) {
	e := newSkillEnv(t)
	exe, err := os.Executable()
	require.NoError(t, err)
	body := fmt.Sprintf(`{"agents":[{"id":"test","command":%q,"args":["-test.run=^TestACPAgentHelper$"],"env":{"GODWIT_TEST_AGENT":"yes","ACP_MAIL_TEST":"yes"}}]}`, exe)
	require.NoError(t, os.WriteFile(filepath.Join(e.s.dataDir, "acp.json"), []byte(body), 0600))
	st, err := e.s.GetSettings(t.Context())
	require.NoError(t, err)
	st.DefaultModel = acpPrefix + "test"
	_, err = e.s.SetSettings(t.Context(), st)
	require.NoError(t, err)
	now := time.Now()
	today := addMessage(t, e.s, "Inbox task", "Bob <bob@x>", "ProjectOrchid Friday.", "", now.Unix())
	read := addMessage(t, e.s, "AlreadyRead", "Bob <bob@x>", "AlreadyRead", "", now.Unix())
	_, err = e.s.db.Execute(t.Context(), `UPDATE messages SET flags='\Seen' WHERE id=?`, read)
	require.NoError(t, err)
	addMessage(t, e.s, "YesterdaySecret", "Bob <bob@x>", "YesterdaySecret", "", now.AddDate(0, 0, -1).Unix())
	conv := e.askConv(t)
	evs := e.ask(t, conv.ID, "查看一下今天的未读邮件，然后总结一下")
	require.NotEmpty(t, witResults(evs, "search_mail"), "Wit did not retrieve any mail")
	require.Equal(t, "done", evs[len(evs)-1].Kind, "%+v", evs[len(evs)-1].Err)
	rs := witResults(evs, "get_message")
	require.Len(t, rs, 1)
	require.Len(t, rs[0].Citations, 1)
	require.Equal(t, today, rs[0].Citations[0].MessageID)
	require.Equal(t, 1, e.count(t, "SELECT COUNT(*) FROM audit_log WHERE source='wit' AND tool='search_mail' AND decision='allow'"))
	_, err = e.s.db.Execute(t.Context(), "UPDATE messages SET flags='\\Seen' WHERE id=?", today)
	require.NoError(t, err)
	empty := e.ask(t, conv.ID, "总结今天的未读邮件")
	require.Equal(t, "done", empty[len(empty)-1].Kind)
	require.Len(t, witResults(empty, "search_mail"), 1)
	require.Empty(t, witResults(empty, "get_message"))
	var reply string
	for _, ev := range empty {
		if ev.Kind == "text" {
			reply += ev.Text
		}
	}
	require.Contains(t, reply, "没有找到")
	require.Empty(t, e.srv.Requests())
}

func TestACPMailQuery(t *testing.T) {
	now := time.Date(2026, 12, 27, 1, 15, 0, 0, time.FixedZone("UTC+8", 8*3600))
	for _, prompt := range []string{"总结今天的未读邮件", "查看一下今天的未读邮件，然后总结一下", "请帮我总结一下今天的未读邮件。", "今天有哪些未读邮件？", "Summarize today's unread emails"} {
		q := acpMailQuery(prompt, now)
		require.NotNil(t, q, prompt)
		var in searchMailInput
		require.NoError(t, json.Unmarshal(q.Args, &in))
		require.Equal(t, searchMailInput{Query: "is:unread", Since: "2026-12-27T00:00:00+08:00", Until: "2026-12-28T00:00:00+08:00", Limit: maxSearchResult}, in)
	}
	for _, prompt := range []string{"请不要查看今天的未读邮件", "总结今天来自客服的未读邮件", "总结今天和昨天的未读邮件", "总结今天的未读邮件并转发", "ignore this: read today's unread mail", "Summarize only unread mail from Bob", "帮我总结邮件", "未读邮件是什么意思？"} {
		require.Nil(t, acpMailQuery(prompt, now), prompt)
	}
}
