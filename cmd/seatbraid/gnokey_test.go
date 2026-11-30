package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func remoteArg(t *testing.T, args []string) string {
	t.Helper()
	for i := 0; i < len(args)-1; i++ {
		if args[i] == "-remote" {
			return args[i+1]
		}
	}
	t.Fatalf("no -remote in %v", args)
	return ""
}

func TestGnokeyArgsPreserveRemoteURL(t *testing.T) {
	cases := []string{
		"https://rpc.onyx.testnets.gno.land:443",
		"https://rpc.example.com:8443/custom/rpc",
	}
	for _, rpc := range cases {
		args, err := gnokeyArgs(config{RPC: rpc}, "maketx", "call")
		if err != nil {
			t.Fatalf("%s: %v", rpc, err)
		}
		if got := remoteArg(t, args); got != rpc {
			t.Fatalf("-remote = %q, want %q", got, rpc)
		}
	}
	args, err := gnokeyArgs(config{RPC: "127.0.0.1:26657"}, "list")
	if err != nil {
		t.Fatal(err)
	}
	if got := remoteArg(t, args); got != "http://127.0.0.1:26657" {
		t.Fatalf("scheme-less -remote = %q", got)
	}
	if _, err := gnokeyArgs(config{RPC: "ftp://example.com"}, "list"); err == nil {
		t.Fatal("invalid scheme accepted")
	}
}

func TestRunGnokeyPassesExactRemote(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "fake-gnokey")
	body := "#!/bin/sh\nfor arg in \"$@\"; do printf '%s\\n' \"$arg\"; done\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	const rpc = "https://rpc.example.com:8443/custom/rpc"
	out, err := runGnokey(config{Gnokey: script, RPC: rpc}, "list")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if remoteArg(t, lines) != rpc {
		t.Fatalf("child args = %v", lines)
	}
}
