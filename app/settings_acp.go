package app

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/godwit-email/godwit/core"
	"github.com/godwit-email/godwit/core/plugins"
	"github.com/godwit-email/godwit/internal/acp"
	"github.com/godwit-email/godwit/internal/i18n"
	"github.com/godwit-email/godwit/internal/kit"
	"github.com/godwit-email/godwit/internal/live"
	"github.com/godwit-email/godwit/internal/theme"
)

const acpKind = "acp"

func acpLabel(zh, en string) string {
	if strings.HasPrefix(i18n.Language(), "zh") {
		return zh
	}
	return en
}

type acpForm struct {
	before                                  *acp.Profile
	id, command, args, mode, model, timeout string
	catalog                                 *acp.Catalog
	catalogCommand, catalogArgs             string
	cancel                                  context.CancelFunc
}

func acpModelForm(p *acp.Profile) *modelForm {
	a := &acpForm{before: p, id: "agent-" + strings.ToLower(rand.Text()[:10]), args: "acp", timeout: "180"}
	f := &modelForm{provider: acpKind, acp: a}
	if p != nil {
		f.id = -1
		f.name = cmp.Or(p.Name, p.ID)
		a.id, a.command, a.mode, a.model = p.ID, p.Command, p.Mode, p.Model
		a.args = ""
		if len(p.Args) > 0 {
			b, _ := json.Marshal(p.Args)
			a.args = string(b)
		}
		if p.TimeoutSeconds > 0 {
			a.timeout = strconv.Itoa(p.TimeoutSeconds)
		}
	}
	return f
}

func (f *modelForm) acpProfile() (acp.Profile, error) {
	a := f.acp
	p := acp.Profile{ID: a.id, Name: strings.TrimSpace(f.name), Command: strings.TrimSpace(a.command), Model: strings.TrimSpace(a.model), Mode: strings.TrimSpace(a.mode)}
	if a.before != nil {
		if len(a.before.Env) > 0 && p.Command != a.before.Command {
			return p, errors.New(acpLabel("此配置含自定义环境变量，请添加新服务以更换程序", "Add a new service to change the executable of a profile with environment variables"))
		}
		p.Env = a.before.Env
	}
	if !filepath.IsAbs(p.Command) {
		return p, errors.New(acpLabel("请输入程序绝对路径", "Enter an absolute path"))
	}
	str := strings.TrimSpace(a.args)
	if strings.HasPrefix(str, "[") {
		if json.Unmarshal([]byte(str), &p.Args) != nil {
			return p, errors.New(acpLabel("参数应为 JSON 字符串数组", "Expected a JSON array of strings"))
		}
	} else {
		p.Args = strings.Fields(str)
	}
	n, err := strconv.Atoi(a.timeout)
	if err != nil || n < 1 || n > 3600 {
		return p, errors.New(acpLabel("超时范围为 1 到 3600 秒", "Use 1 to 3600 seconds"))
	}
	p.TimeoutSeconds = n
	return p, nil
}

func (m *modelsView) acpPath() (string, error) {
	dir, _ := m.a.plat.DataDir()
	if !filepath.IsAbs(dir) {
		return "", errors.New("Godwit data directory unavailable")
	}
	return filepath.Join(dir, "acp.json"), nil
}

func (m *modelsView) acpRows() []func() {
	var rows []func()
	for _, g := range m.plugins {
		if g.Plugin != "godwit-acp" {
			continue
		}
		if g.Err != "" {
			rows = append(rows, func() { ui.Text(g.Err).Style(style.TextColor(theme.Of().DangerText)) })
		}
		for _, mod := range g.Models {
			rows = append(rows, func() {
				th := ui.Untrack(ui.Current().Theme)
				listRow(0, false, func() { m.editACP(mod.ID) }, func() {
					kit.BadgeWith("ACP", kit.BadgeOpts{Tone: kit.BadgeSurface})
					ui.Text(strings.TrimPrefix(mod.Name, "ACP · ")).Style(style.Grow(1), style.Shrink(1), style.SingleLine(true))
					statusLine(pluginLook(core.PluginModels{Plugin: g.Plugin, Models: []plugins.ProviderModel{mod}}, m.pluginStatus))
				}).Style(style.Align(style.Center), style.Padding(th.Space(2), th.Space(4))).ContextMenu(func(menu *ui.Menu) {
					menu.Item(i18n.T("settings.models.test")).OnClick(live.H(func() { m.testPluginRow(core.PluginModels{Plugin: g.Plugin, Models: []plugins.ProviderModel{mod}}) }))
				})
			})
		}
	}
	return rows
}

func (m *modelsView) editACP(id string) {
	path, err := m.acpPath()
	if err != nil {
		m.a.toastErr(err)
		return
	}
	list, err := acp.Load(path)
	if err != nil {
		m.a.toastErr(err)
		return
	}
	for _, p := range list {
		if p.ID == id {
			m.form = acpModelForm(&p)
			m.group = providerGroup(acpKind)
			m.open = true
			return
		}
	}
	m.load()
}

func (m *modelsView) acpFields(f *modelForm) {
	a := f.acp
	th := ui.Untrack(ui.Current().Theme)
	field := func(label string, val *string, ph string) {
		formRow(label, func() ui.Element { return kit.Input(live.Sig(val), kit.InputOpts{Placeholder: ph, Flat: true}).Element }, nil)
	}
	choice := func(label string, val *string, values []string) {
		if len(values) == 0 {
			field(label, val, acpLabel("使用程序默认值", "Agent default"))
			return
		}
		opts := []kit.Option[string]{{Label: acpLabel("使用程序默认值", "Agent default")}}
		if *val != "" && !slices.Contains(values, *val) {
			values = append(slices.Clone(values), *val)
		}
		for _, v := range values {
			opts = append(opts, kit.Option[string]{Value: v, Label: v})
		}
		formRow(label, func() ui.Element {
			return kit.SelectWith(kit.SelectOpts{Flat: true}, live.SigChoice(val), opts).OnChange(func() { live.Sync(); live.Bump() })
		}, nil)
	}
	ui.Column().Style(style.Gap(th.Space(2))).Children(func() {
		field(i18n.T("settings.models.name"), &f.name, "OpenCode")
		if a.before != nil && len(a.before.Env) > 0 {
			formRow(acpLabel("可执行文件", "Executable"), func() ui.Element { return ui.Text(a.command).Style(style.Shrink(1)) }, func() {
				kit.Text(acpLabel("已保留自定义环境变量。如要更换程序，请添加新服务。", "Custom environment retained. Add a new service to change the executable."), theme.Of().Text.Xs)
			})
		} else {
			field(acpLabel("可执行文件", "Executable"), &a.command, "/absolute/path/to/agent")
		}
		field(acpLabel("启动参数", "Arguments"), &a.args, `acp  /  ["acp","--stdio"]`)
		live.On(func() *acp.Catalog {
			if a.command != a.catalogCommand || a.args != a.catalogArgs {
				return nil
			}
			return a.catalog
		}, func(catalog *acp.Catalog) {
			var cat acp.Catalog
			if catalog != nil {
				cat = *catalog
			}
			choice(acpLabel("模型", "Model"), &a.model, cat.Models)
			choice(acpLabel("模式", "Mode"), &a.mode, cat.Modes)

			if catalog != nil {
				kit.Text(fmt.Sprintf(acpLabel("已发现 %d 个模型 · %d 种模式", "Found %d models · %d modes"), len(cat.Models), len(cat.Modes)), theme.Of().Text.Xs)
			}
		})
		field(acpLabel("超时（秒）", "Timeout (s)"), &a.timeout, "180")
	})
}

func (m *modelsView) acpFooter(f *modelForm) {
	live.On(func() string {
		return fmt.Sprint(f.confirmDel, f.busy, f.name, f.acp.command, f.acp.args, f.acp.timeout)
	}, func(string) {
		edit := f.acp.before != nil
		if f.confirmDel {
			ui.Text(i18n.Tf("settings.models.del_confirm", f.name)).Style(style.Grow(1), style.Shrink(1))
			footButton(i18n.T("common.cancel"), kit.Outline, false).OnClick(live.H(func() { f.confirmDel = false }))
			footButton(i18n.T("common.delete"), kit.Default, false).OnClick(live.H(func() { m.saveACP(f, true) }))
			return
		}
		if edit {
			footButton(i18n.T("settings.models.remove"), kit.Ghost, f.busy).OnClick(live.H(func() { f.confirmDel = true }))
		}
		_, err := f.acpProfile()
		if err != nil && f.acp.command != "" {
			kit.Text(err.Error(), theme.Of().Text.Xs).Style(style.TextColor(theme.Of().DangerText), style.Shrink(1))
		}
		ui.Box().Style(style.Grow(1))
		footButton(acpLabel("读取模型", "List models"), kit.Outline, f.busy || err != nil).OnClick(live.H(func() { m.probeACP(f) }))
		footButton(i18n.T("common.cancel"), kit.Outline, false).OnClick(live.H(m.close))
		label := i18n.T("settings.models.confirm_add")
		if edit {
			label = i18n.T("common.save")
		}
		footButton(label, kit.Default, f.busy || f.noName() || err != nil).OnClick(live.H(func() { m.saveACP(f, false) }))
	})
}

func (m *modelsView) probeACP(f *modelForm) {
	p, err := f.acpProfile()
	if err != nil {
		m.a.toastErr(err)
		return
	}
	f.busy = true
	var cat acp.Catalog
	command, args := f.acp.command, f.acp.args
	ctx, cancel := context.WithTimeout(m.a.ctx, 30*time.Second)
	f.acp.cancel = cancel
	m.a.do(func(context.Context) error {
		defer cancel()
		var e error
		cat, e = p.Discover(ctx)
		return e
	}, func(err error) {
		f.busy = false
		f.acp.cancel = nil
		if m.form != f || command != f.acp.command || args != f.acp.args {
			return
		}
		if err != nil {
			m.a.toastErr(err)
			return
		}
		f.acp.catalogCommand, f.acp.catalogArgs = command, args
		f.acp.catalog = &cat
		live.Bump()
	})
}

func (m *modelsView) saveACP(f *modelForm, remove bool) {
	path, err := m.acpPath()
	if err != nil {
		m.a.toastErr(err)
		return
	}
	a := f.acp
	var next *acp.Profile
	if !remove {
		p, err := f.acpProfile()
		if err != nil {
			m.a.toastErr(err)
			return
		}
		if info, e := os.Stat(p.Command); e != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
			m.a.toastErr(errors.New(acpLabel("请选择可执行程序", "Select an executable file")))
			return
		}
		next = &p
	}
	if err := acp.Save(path, a.before, next); err != nil {
		m.a.toastErr(err)
		return
	}
	ref := pluginRef("godwit-acp", a.id)
	delete(m.pluginStatus, ref)
	if remove && (m.a.settings.DefaultModel == ref || m.a.settings.SmallModel == ref) {
		m.setModel(func(st *core.Settings) {
			if st.DefaultModel == ref {
				st.DefaultModel = ""
			}
			if st.SmallModel == ref {
				st.SmallModel = ""
			}
		})
	}
	m.close()
	m.load()
	m.a.refreshTasks()
	m.a.toastAs(kit.ToastSuccess, i18n.T("settings.saved"))
}
