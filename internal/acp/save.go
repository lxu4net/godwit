package acp

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
)

// Save is called by the desktop UI only. Merge edits by stable id, preserving
// environment and unrelated profiles. A stale form cannot replace a changed entry.
func Save(path string, before, after *Profile) error {
	list, err := Load(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if before == nil {
		if after == nil {
			return errors.New("missing ACP profile")
		}
		list = append(list, *after)
	} else {
		i := slices.IndexFunc(list, func(p Profile) bool { return p.ID == before.ID })
		if i < 0 || !reflect.DeepEqual(*before, list[i]) {
			return errors.New("ACP profile changed, reopen settings")
		}
		if after == nil {
			list = slices.Delete(list, i, i+1)
		} else {
			if before.ID != after.ID {
				return errors.New("cannot change ACP profile ID")
			}
			list[i] = *after
		}
	}
	data, err := json.MarshalIndent(map[string]any{"agents": list}, "", "  ")
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".acp-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(append(data, '\n'))
	if e := file.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if _, err = Load(file.Name()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
