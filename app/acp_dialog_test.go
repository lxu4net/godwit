package app

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/godwit-email/godwit/internal/acp"
	"github.com/stretchr/testify/require"
)

func TestACPDesktopChild(t *testing.T) {
	if len(os.Args) != 2 || os.Args[1] != "-test.run=^TestACPDesktopChild$" {
		return
	}
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		var q struct {
			ID     int
			Method string
		}
		if json.Unmarshal(in.Bytes(), &q) != nil {
			os.Exit(2)
		}
		res := `{"protocolVersion":1}`
		if q.Method == "session/new" {
			res = `{"sessionId":"fixture","models":{"availableModels":[{"modelId":"local-only"}]},"modes":{"availableModes":[{"id":"mail"}]}}`
		} else if q.Method != "initialize" {
			os.Exit(3)
		}
		fmt.Printf("{\"jsonrpc\":\"2.0\",\"id\":%d,\"result\":%s}\n", q.ID, res)
	}
	os.Exit(0)
}

func TestAddServiceACP(t *testing.T) {
	h := withLLM(t)
	h.plat.mu.Lock()
	h.plat.dataDir = h.env.DataDir
	h.plat.mu.Unlock()
	page := h.openSettings("models")
	h.see("test")
	h.click("添加服务")
	if !h.tt.HasText("ACP") {
		t.Fatal("Add service does not offer ACP")
	}
	h.click("ACP")
	h.see("可执行文件")
	exe, err := os.Executable()
	require.NoError(t, err)
	h.fill("名称", "Private agent")
	h.fill("可执行文件", exe)
	h.fill("启动参数", "-test.run=^TestACPDesktopChild$")
	h.click("读取模型")
	h.until("discover models", func() bool { return page.models.form.acp.catalog != nil })
	require.Contains(t, page.models.form.acp.catalog.Models, "local-only")
	h.click("添加")
	h.until("service visible", func() bool { return h.tt.HasText("Private agent") })
	path := filepath.Join(h.env.DataDir, "acp.json")
	saved, err := acp.Load(path)
	require.NoError(t, err)
	require.Len(t, saved, 1)
	require.True(t, strings.HasPrefix(saved[0].ID, "agent-"))
	require.Equal(t, exe, saved[0].Command)
	h.click("Private agent")
	h.see("可执行文件")
	h.fill("名称", "Renamed")
	h.click("保存")
	h.until("updated service", func() bool { return h.tt.HasText("Renamed") && !page.models.open })
	after, err := acp.Load(path)
	require.NoError(t, err)
	require.Equal(t, saved[0].ID, after[0].ID)
	h.click("Renamed")
	h.click("删除此服务")
	h.click("删除")
	h.until("removed", func() bool { return !page.models.open && !h.tt.HasText("Renamed") })
	after, err = acp.Load(path)
	require.NoError(t, err)
	require.Empty(t, after)
}

func TestACPExistingService(t *testing.T) {
	h := withLLM(t)
	h.plat.mu.Lock()
	h.plat.dataDir = h.env.DataDir
	h.plat.mu.Unlock()
	exe, err := os.Executable()
	require.NoError(t, err)
	before := acp.Profile{ID: "company", Name: "Company agent", Command: exe, Args: []string{"acp", "--pure"}, Env: map[string]string{"MODE": "text-only"}, Model: "private"}
	path := filepath.Join(h.env.DataDir, "acp.json")
	require.NoError(t, acp.Save(path, nil, &before))
	page := h.openSettings("models")
	h.see("Company agent")
	h.click("Company agent")
	h.see("可执行文件")
	h.fill("名称", "Work agent")
	h.click("保存")
	h.until("service edited", func() bool { return !page.models.open && h.tt.HasText("Work agent") })
	list, err := acp.Load(path)
	require.NoError(t, err)
	require.Len(t, list, 1)
	updated := list[0]
	require.Equal(t, before.Env, updated.Env)
	require.Equal(t, before.Args, updated.Args)
	require.Equal(t, before.Model, updated.Model)
	require.Error(t, acp.Save(path, &before, nil))
	form := acpModelForm(&updated)
	form.acp.command = exe + "-other"
	_, err = form.acpProfile()
	require.Error(t, err)
}
