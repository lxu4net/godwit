// Command godwit-acp-list inspects one trusted agent, without sending a prompt.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/godwit-email/godwit/internal/acp"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: godwit-acp-list acp.json profile-id")
		os.Exit(2)
	}
	profiles, err := acp.Load(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for _, p := range profiles {
		if p.ID != os.Args[2] {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		catalog, err := p.Discover(ctx)
		cancel()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if err := json.NewEncoder(os.Stdout).Encode(catalog); err != nil {
			os.Exit(1)
		}
		return
	}
	fmt.Fprintln(os.Stderr, "unknown profile")
	os.Exit(2)
}
