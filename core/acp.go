package core

import (
	"cmp"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"strings"

	"github.com/godwit-email/godwit/core/ai"
	"github.com/godwit-email/godwit/core/plugins"
	"github.com/godwit-email/godwit/internal/acp"
)

// Reuse the built-in model picker and reference scheme. There is no
// loadable plugin, SDK request, HTTP endpoint or command supplied by RPC.
const acpProvider = "godwit-acp"
const acpPrefix = translatorPrefix + acpProvider + "/"

func (s *Service) acpProfiles() ([]acp.Profile, error) {
	p, err := acp.Load(filepath.Join(s.dataDir, "acp.json"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	return p, err
}

func (s *Service) acpCatalog() PluginModels {
	group := PluginModels{Plugin: acpProvider}
	profiles, err := s.acpProfiles()
	if err != nil {
		group.Err = err.Error()
		return group
	}
	for _, p := range profiles {
		group.Models = append(group.Models, plugins.ProviderModel{ID: p.ID, Name: "ACP · " + cmp.Or(p.Name, p.ID), Transport: "acp", Protocol: "acp"})
	}
	return group
}

func (s *Service) resolveACP(ref string) (ai.ResolvedModel, error) {
	profiles, err := s.acpProfiles()
	if err != nil {
		return ai.ResolvedModel{}, err
	}
	for _, p := range profiles {
		if p.ID != strings.TrimPrefix(ref, acpPrefix) {
			continue
		}
		h := fnv.New64a()
		_ = json.NewEncoder(h).Encode(p)
		return ai.ResolvedModel{ServiceID: pluginServiceID(ref), Version: int64(h.Sum64() >> 1), Kind: ai.KindACP, Model: cmp.Or(p.Model, p.ID), ACP: &p}, nil
	}
	return ai.ResolvedModel{}, fmt.Errorf("%w: %s", ErrModelNotFound, ref)
}
