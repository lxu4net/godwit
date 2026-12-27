package acp

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"time"
)

func TestACPTimeoutWithInheritedStdout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires /bin/sh")
	}
	p := Profile{Command: "/bin/sh", Args: []string{"-c", "read init; sleep 2 & exit 0"}}
	ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := p.Discover(ctx)
	duration := time.Since(start)
	t.Logf("elapsed=%v err=%v", duration, err)
	if !errors.Is(err, context.DeadlineExceeded) || duration > time.Second {
		t.Fatal("timeout did not stop waiting for orphaned stdout")
	}
}

func TestACPLateUpdate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires /bin/sh")
	}
	p := Profile{Command: "/bin/sh", Args: []string{"-c", `
read init
echo '{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}'
read new
echo '{"jsonrpc":"2.0","id":2,"result":{"sessionId":"live"}}'
read one
echo '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"live","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"one"}}}}'
echo '{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}'
echo '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"live","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"orphaned"}}}}'
read two
echo '{"jsonrpc":"2.0","id":4,"result":{"stopReason":"end_turn"}}'
`}}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	session, err := p.Open(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	var reply string
	emit := func(chunk string) error { reply += chunk; return nil }
	if err := session.Prompt(ctx, "first", emit, nil); err != nil || reply != "one" {
		t.Fatal(reply, err)
	}
	reply = ""
	until := time.Now().Add(time.Second)
	for session.Alive() && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	err = session.Prompt(ctx, "second", emit, nil)
	if err == nil || reply != "" {
		t.Fatalf("incorrect reply=%q err=%v", reply, err)
	}
}
