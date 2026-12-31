package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	instagram "github.com/teslashibe/instagram-go"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: instagram-whoami <cookies.json>")
		os.Exit(2)
	}
	raw, err := os.ReadFile(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, "read cookies:", err)
		os.Exit(1)
	}
	var cookies instagram.Cookies
	if err := json.Unmarshal(raw, &cookies); err != nil {
		fmt.Fprintln(os.Stderr, "decode cookies:", err)
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	client, err := instagram.New(cookies)
	if err != nil {
		fmt.Fprintln(os.Stderr, "session check:", err)
		os.Exit(1)
	}
	me, err := client.Me(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "session check:", err)
		os.Exit(1)
	}
	fmt.Printf("signed in as @%s (id %s)\n", me.Username, me.ID)
}
