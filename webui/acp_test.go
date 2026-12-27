package webui

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The real page bindings submit model and effort with every question. A
// counter in a separate process distinguishes reuse from a replayed history.
func TestACPPageAgent(t *testing.T) {
	if os.Getenv("GODWIT_PAGE_AGENT") != "yes" {
		return
	}
	n := 0
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(nil, 1<<20)
	for in.Scan() {
		var req struct {
			ID     int
			Method string
		}
		if json.Unmarshal(in.Bytes(), &req) != nil {
			os.Exit(1)
		}
		var result string
		switch req.Method {
		case "initialize":
			result = `{"protocolVersion":1}`
		case "session/new":
			result = `{"sessionId":"fixture"}`
			n = 0
		case "session/prompt":
			n++
			fmt.Printf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fixture","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"turn-%d"}}}}`+"\n", n)
			result = `{"stopReason":"end_turn"}`
		default:
			os.Exit(2)
		}
		fmt.Printf(`{"jsonrpc":"2.0","id":%d,"result":%s}`+"\n", req.ID, result)
	}
	os.Exit(0)
}

func TestACPPageReuse(t *testing.T) {
	const model = "plugin/godwit-acp/fixture"
	exe, err := os.Executable()
	require.NoError(t, err)
	cfg := fmt.Sprintf(`{"agents":[{"id":"fixture","command":%q,"args":["-test.run=^TestACPPageAgent$"],"env":{"GODWIT_PAGE_AGENT":"yes"}}]}`, exe)
	t.Run("Wit", func(t *testing.T) {
		f := newWitPageFixture(t)
		require.NoError(t, os.WriteFile(filepath.Join(f.e.DataDir, "acp.json"), []byte(cfg), 0600))
		var conv int64
		for i, effort := range []string{"", "", "high"} {
			rs, err := f.p.Ask(f.ctx(), conv, "hello", nil, model, effort, "", "")
			require.NoError(t, err)
			conv = rs.Conversation
			ev := f.waitEvent(t, "answer", func(ev WitEvent) bool { return ev.Run == rs.Run && ev.Kind == "text" })
			require.Equal(t, []string{"turn-1", "turn-2", "turn-1"}[i], ev.Text)
			f.idle(t, conv)
		}
	})
	t.Run("Compose", func(t *testing.T) {
		f, _, _ := witFixture(t, "Draft body")
		require.NoError(t, os.WriteFile(filepath.Join(f.e.DataDir, "acp.json"), []byte(cfg), 0600))
		for _, want := range []string{"turn-1", "turn-2"} {
			rs, err := f.page.Ask(f.ctx(1), "hello", nil, model, "", "")
			require.NoError(t, err)
			require.Eventually(t, func() bool {
				return slices.ContainsFunc(f.events(1), func(ev WitEvent) bool { return ev.Run == rs.Run && ev.Kind == "done" })
			}, 10*time.Second, 10*time.Millisecond)
			require.True(t, slices.ContainsFunc(f.events(1), func(ev WitEvent) bool { return ev.Run == rs.Run && ev.Text == want }))
		}
	})
}
