package acp

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
)

func TestACPBridgeRebind(t *testing.T) {
	var b bridge
	h := b.handler("lookup")
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Arguments: json.RawMessage("{}")}}
	_, err := h(t.Context(), req)
	require.Error(t, err)
	type key struct{}
	for i := range 2 {
		ctx, cancel := context.WithCancel(context.WithValue(t.Context(), key{}, i))
		count := 0
		b.bind(ctx, []Tool{{Name: "lookup", Call: func(c context.Context, _ json.RawMessage) (string, bool) {
			require.Equal(t, i, c.Value(key{}))
			count++
			return "ok", false
		}}})
		_, err = h(t.Context(), req)
		require.NoError(t, err)
		cancel()
		_, err = h(t.Context(), req)
		require.Error(t, err)
		b.unbind()
		_, err = h(t.Context(), req)
		require.Error(t, err)
		require.Equal(t, 1, count)
	}
}
