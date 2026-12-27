package acp

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
)

// Catalog contains only model and mode IDs, never command environment or credentials.
type Catalog struct {
	Models, Modes             []string
	CurrentModel, CurrentMode string
}

type option struct {
	Value   string
	Options []option
}

type choice struct {
	ID, Category string
	CurrentValue json.RawMessage
	Options      []option
}

type session struct {
	SessionID     string
	ConfigOptions []choice
	Models        struct {
		CurrentModelID  string
		AvailableModels []struct{ ModelID string }
	}
	Modes struct {
		CurrentModeID  string
		AvailableModes []struct{ ID string }
	}
}

type selector struct {
	id, current string
	values      []string
}

func (s session) lookup(kind string) selector {
	for _, opt := range s.ConfigOptions {
		if opt.Category != kind && !(opt.Category == "" && opt.ID == kind) {
			continue
		}
		sel := selector{id: opt.ID}
		_ = json.Unmarshal(opt.CurrentValue, &sel.current)
		for _, v := range opt.Options {
			if v.Value != "" {
				sel.values = append(sel.values, v.Value)
			}
			for _, child := range v.Options {
				sel.values = append(sel.values, child.Value)
			}
		}
		return sel
	}
	// Agents predating configOptions use session/set_mode or session/set_model.
	var sel selector
	if kind == "model" {
		sel.current = s.Models.CurrentModelID
		for _, v := range s.Models.AvailableModels {
			sel.values = append(sel.values, v.ModelID)
		}
	} else {
		sel.current = s.Modes.CurrentModeID
		for _, v := range s.Modes.AvailableModes {
			sel.values = append(sel.values, v.ID)
		}
	}
	return sel
}

func (c *client) selectValue(s *session, kind, value string) error {
	sel := s.lookup(kind)
	if value == "" || value == sel.current {
		return nil
	}
	if !slices.Contains(sel.values, value) {
		return fmt.Errorf("%w (%s)", unsupported, kind)
	}
	if sel.id != "" {
		var change session
		if err := c.call("session/set_config_option", obj{"sessionId": c.sid, "configId": sel.id, "value": value}, &change); err != nil {
			return err
		}
		s.ConfigOptions = change.ConfigOptions
	} else {
		if err := c.call("session/set_"+kind, obj{"sessionId": c.sid, kind + "Id": value}, nil); err != nil {
			return err
		}
		if kind == "model" {
			s.Models.CurrentModelID = value
		} else {
			s.Modes.CurrentModeID = value
		}
	}
	if s.lookup(kind).current != value {
		return unsupported
	}
	return nil
}

func (c *client) talk(p Profile, dir, prompt string, discover *Catalog) error {
	var hello struct {
		ProtocolVersion   int
		AgentCapabilities struct{ SessionCapabilities map[string]json.RawMessage }
	}
	if err := c.call("initialize", obj{"protocolVersion": 1, "clientCapabilities": obj{}, "clientInfo": obj{"name": "godwit", "version": "1"}}, &hello); err != nil {
		return err
	}
	if hello.ProtocolVersion != 1 {
		return errors.New("ACP v1 required")
	}
	var s session
	servers := []any{}
	if c.bridge != nil {
		servers = append(servers, c.bridge.config)
	}
	if err := c.call("session/new", obj{"cwd": dir, "mcpServers": servers}, &s); err != nil {
		return err
	}
	if s.SessionID == "" {
		return failed
	}
	c.sid = s.SessionID
	c.sessionID.Store(c.sid)
	if _, ok := hello.AgentCapabilities.SessionCapabilities["close"]; ok {
		defer func() {
			_ = c.write(obj{"jsonrpc": "2.0", "id": c.seq + 1, "method": "session/close", "params": obj{"sessionId": c.sid}})
		}()
	}
	if discover != nil {
		m, a := s.lookup("model"), s.lookup("mode")
		*discover = Catalog{Models: m.values, Modes: a.values, CurrentModel: m.current, CurrentMode: a.current}
		return nil
	}
	if err := c.selectValue(&s, "mode", p.Mode); err != nil {
		return err
	}
	if err := c.selectValue(&s, "model", p.Model); err != nil {
		return err
	}
	if p.Mode != "" && s.lookup("mode").current != p.Mode {
		return unsupported
	}
	var res struct{ StopReason string }
	if c.bridge != nil {
		c.bridge.active.Store(true)
		defer c.bridge.active.Store(false)
	}
	if err := c.call("session/prompt", obj{"sessionId": c.sid, "prompt": []obj{{"type": "text", "text": prompt}}}, &res); err != nil {
		return err
	}
	if res.StopReason != "end_turn" || c.size == 0 {
		return errors.New("ACP agent did not complete a text reply")
	}
	return nil
}
