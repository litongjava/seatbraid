package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const defaultRealm = "gno.land/r/g12t0hcr7xvwmjvx4v6m2r54zs2rvpnv7m0wd784/seatbraid/v1"

const (
	maxRosterBytes     = 1024
	maxRosterFileBytes = maxRosterBytes + 2 // allow one trailing CRLF
)

type config struct {
	RPC           string
	Realm         string
	ChainID       string
	Home          string
	Key           string
	Gnokey        string
	GasFee        string
	GasWanted     int64
	MaxDeposit    string
	PasswordStdin bool
	Yes           bool
	SimulateOnly  bool
	Web           string
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func defaultConfig() config {
	return config{
		RPC:        envOr("SEATBRAID_RPC", "https://rpc.onyx.testnets.gno.land:443"),
		Realm:      envOr("SEATBRAID_REALM", defaultRealm),
		ChainID:    envOr("SEATBRAID_CHAIN_ID", "onyx-1"),
		Home:       envOr("SEATBRAID_GNOKEY_HOME", ""),
		Key:        envOr("SEATBRAID_KEY", ""),
		Gnokey:     envOr("SEATBRAID_GNOKEY", "gnokey"),
		GasFee:     envOr("SEATBRAID_GAS_FEE", "1000000ugnot"),
		GasWanted:  100000000,
		MaxDeposit: envOr("SEATBRAID_MAX_DEPOSIT", "1000000000ugnot"),
		Web:        envOr("SEATBRAID_WEB", "https://latest.testnets.gno.land"),
	}
}

func addCommonFlags(fs *flag.FlagSet, cfg *config) {
	fs.StringVar(&cfg.RPC, "rpc", cfg.RPC, "Tendermint RPC endpoint")
	fs.StringVar(&cfg.Realm, "realm", cfg.Realm, "seatbraid realm package path")
	fs.StringVar(&cfg.ChainID, "chain-id", cfg.ChainID, "chain ID for signing")
	fs.StringVar(&cfg.Home, "home", cfg.Home, "gnokey home directory")
	fs.StringVar(&cfg.Key, "key", cfg.Key, "gnokey key name or bech32 address")
	fs.StringVar(&cfg.Gnokey, "gnokey", cfg.Gnokey, "gnokey binary")
	fs.StringVar(&cfg.GasFee, "gas-fee", cfg.GasFee, "gas fee")
	fs.Int64Var(&cfg.GasWanted, "gas-wanted", cfg.GasWanted, "gas wanted")
	fs.StringVar(&cfg.MaxDeposit, "max-deposit", cfg.MaxDeposit, "maximum storage deposit")
	fs.BoolVar(&cfg.PasswordStdin, "password-stdin", false, "pass -insecure-password-stdin to gnokey (testing only)")
	fs.BoolVar(&cfg.Yes, "yes", false, "skip confirmation prompts")
	fs.BoolVar(&cfg.SimulateOnly, "simulate-only", false, "sign and simulate without broadcasting")
	fs.StringVar(&cfg.Web, "web", cfg.Web, "gnoweb base URL for shareable links")
}

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "open":
		err = cmdOpen(os.Args[2:])
	case "rank":
		err = cmdRank(os.Args[2:])
	case "settle":
		err = cmdSettle(os.Args[2:])
	case "verify":
		err = cmdVerify(os.Args[2:])
	case "export":
		err = cmdExport(os.Args[2:])
	case "help", "-h", "--help":
		printUsage()
		return
	case "version":
		fmt.Println("seatbraid 0.1.0")
		return
	default:
		printUsage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "seatbraid:", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Print(`seatbraid - workshop seat exchange companion

Usage:
  seatbraid open <roster.csv> [--slug name] [--title text] [--close-height N]
  seatbraid rank <exchange-link> [--choices 2,3 | --clear]
  seatbraid settle <exchange-link>
  seatbraid verify <exchange-link> [--height H]
  seatbraid export <exchange-link> [--height H] [--out door-list.csv]

Common flags:
  --rpc URL          Tendermint RPC (default onyx-1, or SEATBRAID_RPC)
  --realm PATH       realm package path
  --chain-id ID      signing chain ID
  --key NAME         gnokey key name or bech32 address
  --home DIR         gnokey home directory
  --web URL          gnoweb base URL for links
  --yes              skip confirmation prompts

verify and export need no signing key. Pass --height H to replay the snapshot
at one recorded committed height instead of the node's latest height.
`)
}

func confirm(prompt string, yes bool) bool {
	if yes {
		return true
	}
	fmt.Fprintf(os.Stderr, "%s [y/N] ", prompt)
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil {
		return false
	}
	line = strings.ToLower(strings.TrimSpace(line))
	return line == "y" || line == "yes"
}

func realmURLPath(realm string) string {
	// gnoweb URLs omit the gno.land domain: /r/<address>/seatbraid/v1.
	if i := strings.Index(realm, "/"); i >= 0 && strings.Contains(realm[:i], ".") {
		return realm[i+1:]
	}
	return realm
}

func webLink(cfg config, host, slug string) string {
	base := strings.TrimSuffix(cfg.Web, "/")
	return base + "/" + realmURLPath(cfg.Realm) + ":b/" + host + "/" + slug
}

func validText(s string, max int) bool {
	if len(s) < 1 || len(s) > max {
		return false
	}
	if s[0] == ' ' || s[len(s)-1] == ' ' {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == ' ' || c == '-' || c == '.' || c == '\''
		if !ok {
			return false
		}
	}
	return true
}

func deriveSlug(path string) string {
	base := filepath.Base(path)
	base = strings.TrimSuffix(base, filepath.Ext(base))
	if base == "roster" || base == "choices" {
		parent := filepath.Base(filepath.Dir(path))
		if parent != "." && parent != "/" && parent != "" {
			base = parent
		}
	}
	var b strings.Builder
	lastDash := false
	for i := 0; i < len(base); i++ {
		c := base[i]
		ok := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
		if c >= 'A' && c <= 'Z' {
			c = c - 'A' + 'a'
			ok = true
		}
		if ok {
			b.WriteByte(c)
			lastDash = false
		} else if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
	}
	slug := strings.Trim(b.String(), "-")
	if len(slug) > 32 {
		slug = strings.TrimRight(slug[:32], "-")
	}
	if slug == "" {
		slug = "exchange"
	}
	return slug
}

func titleFromSlug(slug string) string {
	words := strings.Split(slug, "-")
	for i, w := range words {
		if w == "" {
			continue
		}
		words[i] = strings.ToUpper(w[:1]) + w[1:]
	}
	return strings.Join(words, " ")
}

type rosterSeat struct {
	Holder string
	Label  string
}

func readRoster(path string) (string, []rosterSeat, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxRosterFileBytes+1))
	if err != nil {
		return "", nil, err
	}
	if len(data) > maxRosterFileBytes {
		return "", nil, fmt.Errorf("roster is longer than 1024 bytes")
	}
	text := strings.TrimRight(string(data), "\r\n")
	if text == "" {
		return "", nil, fmt.Errorf("roster is empty")
	}
	if len(text) > maxRosterBytes {
		return "", nil, fmt.Errorf("roster is longer than 1024 bytes")
	}
	if strings.Contains(text, "\r") {
		return "", nil, fmt.Errorf("roster must use LF line endings")
	}
	lines := strings.Split(text, "\n")
	if len(lines) < 2 || len(lines) > 12 {
		return "", nil, fmt.Errorf("roster must contain 2-12 lines")
	}
	seats := make([]rosterSeat, 0, len(lines))
	seenHolder := make(map[string]bool)
	seenLabel := make(map[string]bool)
	for i, line := range lines {
		if line == "" {
			return "", nil, fmt.Errorf("roster line %d is empty", i+1)
		}
		if strings.Count(line, ",") != 1 {
			return "", nil, fmt.Errorf("roster line %d must be exactly address,label", i+1)
		}
		parts := strings.SplitN(line, ",", 2)
		holder := parts[0]
		label := parts[1]
		if holder != strings.TrimSpace(holder) {
			return "", nil, fmt.Errorf("roster line %d has whitespace around the holder address", i+1)
		}
		if !isUsableAddress(holder) {
			return "", nil, fmt.Errorf("roster line %d has an invalid canonical g1 address", i+1)
		}
		if !validText(label, 32) {
			return "", nil, fmt.Errorf("roster line %d has an invalid label", i+1)
		}
		if seenHolder[holder] {
			return "", nil, fmt.Errorf("duplicate holder address %s", holder)
		}
		if seenLabel[label] {
			return "", nil, fmt.Errorf("duplicate seat label %s", label)
		}
		seenHolder[holder] = true
		seenLabel[label] = true
		seats = append(seats, rosterSeat{Holder: holder, Label: label})
	}
	return strings.Join(lines, "\n"), seats, nil
}

func parseUint32(s string) (uint32, error) {
	v, err := strconv.ParseUint(s, 10, 32)
	if err != nil {
		return 0, err
	}
	return uint32(v), nil
}

// parseCommand accepts flags before or after one positional argument. The Go
// flag package stops at the first non-flag, so a second Parse handles the
// flags that follow the positional.
func parseCommand(fs *flag.FlagSet, args []string) (string, error) {
	if err := fs.Parse(args); err != nil {
		return "", err
	}
	if fs.NArg() == 0 {
		return "", nil
	}
	positional := fs.Arg(0)
	if fs.NArg() > 1 {
		if err := fs.Parse(fs.Args()[1:]); err != nil {
			return "", err
		}
		if fs.NArg() != 0 {
			return "", fmt.Errorf("unexpected extra arguments: %v", fs.Args())
		}
	}
	return positional, nil
}
