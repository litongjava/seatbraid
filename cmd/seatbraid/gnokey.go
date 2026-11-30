package main

import (
	"bytes"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

func remoteAddr(rpc string) string {
	raw := strings.TrimSpace(rpc)
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return strings.TrimPrefix(strings.TrimPrefix(rpc, "http://"), "https://")
	}
	return u.Host
}

func runGnokey(cfg config, extraArgs ...string) (string, error) {
	args := make([]string, 0, len(extraArgs)+8)
	if cfg.Home != "" {
		args = append(args, "-home", cfg.Home)
	}
	args = append(args, "-remote", remoteAddr(cfg.RPC))
	if cfg.PasswordStdin {
		args = append(args, "-insecure-password-stdin")
	}
	args = append(args, extraArgs...)

	cmd := exec.Command(cfg.Gnokey, args...)
	cmd.Stdin = os.Stdin
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = io.MultiWriter(os.Stderr, &stderr)
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if msg != "" {
			return stdout.String(), fmt.Errorf("gnokey: %w: %s", err, msg)
		}
		return stdout.String(), fmt.Errorf("gnokey: %w", err)
	}
	return stdout.String(), nil
}

func keyAddress(cfg config) (string, error) {
	if isBech32Address(cfg.Key) {
		return cfg.Key, nil
	}
	if cfg.Key == "" {
		return "", fmt.Errorf("a signing key is required (--key)")
	}
	out, err := runGnokey(cfg, "list")
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(out, "\n") {
		if !strings.Contains(line, "addr:") {
			continue
		}
		if !strings.Contains(line, " "+cfg.Key+" ") {
			continue
		}
		idx := strings.Index(line, "addr:")
		fields := strings.Fields(line[idx+len("addr:"):])
		if len(fields) > 0 && isBech32Address(fields[0]) {
			return fields[0], nil
		}
	}
	return "", fmt.Errorf("key %q was not found in the gnokey keybase", cfg.Key)
}

func gnokeyCall(cfg config, fn string, args []string) (string, error) {
	cmdArgs := []string{"maketx", "call", "-pkgpath", cfg.Realm, "-func", fn}
	for _, arg := range args {
		cmdArgs = append(cmdArgs, "-args", arg)
	}
	if cfg.GasFee != "" {
		cmdArgs = append(cmdArgs, "-gas-fee", cfg.GasFee)
	}
	if cfg.GasWanted > 0 {
		cmdArgs = append(cmdArgs, "-gas-wanted", strconv.FormatInt(cfg.GasWanted, 10))
	}
	if cfg.MaxDeposit != "" {
		cmdArgs = append(cmdArgs, "-max-deposit", cfg.MaxDeposit)
	}
	cmdArgs = append(cmdArgs, "-chainid", cfg.ChainID)
	if cfg.SimulateOnly {
		cmdArgs = append(cmdArgs, "-simulate", "only")
	}
	cmdArgs = append(cmdArgs, cfg.Key)
	return runGnokey(cfg, cmdArgs...)
}

func parseTxHash(out string) string {
	for _, line := range strings.Split(out, "\n") {
		if i := strings.Index(line, "TX HASH:"); i >= 0 {
			return strings.TrimSpace(line[i+len("TX HASH:"):])
		}
	}
	return ""
}
