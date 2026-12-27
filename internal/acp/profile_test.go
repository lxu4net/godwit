package acp

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestProfileLoading(t *testing.T) {
	path := filepath.Join(t.TempDir(), "acp.json")
	exe, err := os.Executable()
	require.NoError(t, err)
	valid := fmt.Sprintf(`{"id":"any-agent","command":%q,"args":["serve","--stdio"]}`, exe)
	for _, body := range []string{valid + "," + valid, `{"id":"bad","command":"echo"}`, `{"id":"unknown","command":"/bin/echo","unsupported":true}`} {
		require.NoError(t, os.WriteFile(path, []byte(`{"agents":[`+body+`]}`), 0600))
		_, err = Load(path)
		require.Error(t, err)
	}
	require.NoError(t, os.WriteFile(path, []byte(`{"agents":[`+valid+`]}`), 0600))
	profiles, err := Load(path)
	require.NoError(t, err)
	require.Len(t, profiles, 1)
	require.Equal(t, "any-agent", profiles[0].ID)
}
