package main

import (
	"bufio"
	"encoding/csv"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var (
	// callGnokey is a test seam for the signing adapter.
	callGnokey = gnokeyCall
	// settlePollAttempts and settlePollDelay bound the post-broadcast state
	// reconciliation loop.
	settlePollAttempts = 5
	settlePollDelay    = 300 * time.Millisecond
)

func printSigningPreview(w io.Writer, cfg config, action string) {
	fmt.Fprintf(w, "  Network:     %s (%s)\n", cfg.ChainID, cfg.RPC)
	fmt.Fprintf(w, "  Transaction: %s, chain-id %s, gas-wanted %d, gas-fee %s, max-deposit %s\n",
		action, cfg.ChainID, cfg.GasWanted, cfg.GasFee, cfg.MaxDeposit)
}

func printPublicDataNotice(w io.Writer) {
	fmt.Fprintln(w, "  Public data: holder addresses, rankings, and every prior replaced or cleared ranking remain public on-chain.")
}

func cmdOpen(args []string) error {
	fs := flag.NewFlagSet("open", flag.ContinueOnError)
	cfg := defaultConfig()
	addCommonFlags(fs, &cfg)
	slug := fs.String("slug", "", "exchange slug (default: derived from the roster path)")
	title := fs.String("title", "", "exchange title (default: derived from the slug)")
	closeHeight := fs.Int64("close-height", 0, "close height (default: latest + 100)")
	dryRun := fs.Bool("dry-run", false, "preview without submitting")
	rosterPath, err := parseCommand(fs, args)
	if err != nil {
		return err
	}
	if rosterPath == "" {
		return fmt.Errorf("usage: seatbraid open <roster.csv>")
	}
	roster, seats, err := readRoster(rosterPath)
	if err != nil {
		return err
	}
	host, err := keyAddress(cfg)
	if err != nil {
		return err
	}
	if *slug == "" {
		*slug = deriveSlug(rosterPath)
	}
	if !validSlug(*slug) {
		return fmt.Errorf("invalid slug %q", *slug)
	}
	if *title == "" {
		*title = titleFromSlug(*slug)
	}
	if !validText(*title, 64) {
		return fmt.Errorf("invalid title %q", *title)
	}

	client, err := newRPCClient(cfg.RPC, cfg.ChainID)
	if err != nil {
		return err
	}
	latest, err := client.latestHeight()
	if err != nil {
		return err
	}
	if *closeHeight == 0 {
		*closeHeight = latest + 100
	}
	window := *closeHeight - latest
	if window < 20 || window > 10000 {
		return fmt.Errorf("close height must be 20-10000 blocks ahead of height %d", latest)
	}

	fmt.Printf("Seatbraid open\n")
	fmt.Printf("  Host:        %s\n", host)
	fmt.Printf("  Exchange:    %s/%s\n", host, *slug)
	fmt.Printf("  Title:       %s\n", *title)
	fmt.Printf("  Close height: %d (latest %d, +%d)\n", *closeHeight, latest, window)
	printSigningPreview(os.Stdout, cfg, "Create")
	fmt.Printf("  Roster:\n")
	for i, s := range seats {
		fmt.Printf("    %d. %-16s %s\n", i+1, s.Label, s.Holder)
	}
	printPublicDataNotice(os.Stdout)
	if *dryRun {
		fmt.Println("Dry run; nothing submitted.")
		return nil
	}
	if !confirm("Submit Create?", cfg.Yes) {
		fmt.Fprintln(os.Stderr, "aborted")
		return nil
	}

	out, err := callGnokey(cfg, "Create", []string{
		*slug,
		*title,
		strconv.FormatInt(*closeHeight, 10),
		roster,
	})
	if err != nil {
		return err
	}
	printGnokeyResult(cfg, out, host, *slug)
	return nil
}

func cmdRank(args []string) error {
	fs := flag.NewFlagSet("rank", flag.ContinueOnError)
	cfg := defaultConfig()
	addCommonFlags(fs, &cfg)
	choicesFlag := fs.String("choices", "", "comma-separated seat IDs, most preferred first; empty clears")
	clear := fs.Bool("clear", false, "withdraw all choices")
	revisionFlag := fs.Uint("revision", 0, "override the revision read from chain (testing)")
	link, err := parseCommand(fs, args)
	if err != nil {
		return err
	}
	if link == "" {
		return fmt.Errorf("usage: seatbraid rank <exchange-link>")
	}
	host, slug, err := parseExchangeLink(link, cfg.Realm)
	if err != nil {
		return err
	}
	signer, err := keyAddress(cfg)
	if err != nil {
		return err
	}
	client, err := newRPCClient(cfg.RPC, cfg.ChainID)
	if err != nil {
		return err
	}
	header, rows, height, err := fetchExchange(client, cfg.Realm, host, slug)
	if err != nil {
		return err
	}
	if header.Settled {
		return fmt.Errorf("exchange already settled; open the receipt at %s", webLink(cfg, host, slug)+"/receipt")
	}
	if height >= header.CloseHeight {
		return fmt.Errorf("exchange closed at height %d (current %d)", header.CloseHeight, height)
	}
	row, ok := rowByHolder(rows, signer)
	if !ok {
		return fmt.Errorf("signer %s holds no seat in this exchange", signer)
	}

	revision := row.Revision
	revisionSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "revision" {
			revisionSet = true
		}
	})
	if revisionSet {
		if *revisionFlag > 4294967295 {
			return fmt.Errorf("revision out of range")
		}
		revision = uint32(*revisionFlag)
	}

	choices := ""
	choicesSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "choices" {
			choicesSet = true
		}
	})
	if *clear {
		choices = ""
	} else if choicesSet {
		ids, err := parseChoiceIDs(*choicesFlag, row.ID, header.SeatCount)
		if err != nil {
			return err
		}
		choices = formatChoiceIDs(ids)
	} else {
		fmt.Printf("Seat #%d %s — current choices: %s (revision %d)\n",
			row.ID, row.Label, displayChoices(rows, row.Choices), row.Revision)
		for _, r := range rows {
			if r.ID == row.ID {
				continue
			}
			fmt.Printf("  %d. %s\n", r.ID, r.Label)
		}
		fmt.Fprint(os.Stderr, "Choices (comma-separated, blank clears): ")
		line, readErr := bufio.NewReader(os.Stdin).ReadString('\n')
		if readErr != nil {
			return fmt.Errorf("read choices: %w (no transaction was submitted)", readErr)
		}
		ids, err := parseChoiceIDs(strings.TrimSpace(line), row.ID, header.SeatCount)
		if err != nil {
			return err
		}
		choices = formatChoiceIDs(ids)
	}

	fmt.Printf("Signer:  %s\n", signer)
	fmt.Printf("Seat:    #%d %s\n", row.ID, row.Label)
	fmt.Printf("Revision: %d\n", revision)
	fmt.Printf("Choices:  %s\n", displayChoices(rows, choices))
	fmt.Println(choicePreview(rows, row, choices))
	printSigningPreview(os.Stdout, cfg, "Rank")
	printPublicDataNotice(os.Stdout)
	if !confirm("Submit Rank?", cfg.Yes) {
		fmt.Fprintln(os.Stderr, "aborted")
		return nil
	}

	out, err := callGnokey(cfg, "Rank", []string{
		host,
		slug,
		strconv.FormatUint(uint64(revision), 10),
		choices,
	})
	if err != nil {
		if strings.Contains(err.Error(), "stale revision") {
			if h2, rows2, _, ferr := fetchExchange(client, cfg.Realm, host, slug); ferr == nil {
				if r2, ok := rowByHolder(rows2, signer); ok {
					fmt.Fprintf(os.Stderr, "latest revision is %d with choices %s; reload and retry\n",
						r2.Revision, displayChoices(rows2, r2.Choices))
				}
				_ = h2
			}
		}
		return err
	}
	printGnokeyResult(cfg, out, host, slug)
	return nil
}

func cmdSettle(args []string) error {
	fs := flag.NewFlagSet("settle", flag.ContinueOnError)
	cfg := defaultConfig()
	addCommonFlags(fs, &cfg)
	link, err := parseCommand(fs, args)
	if err != nil {
		return err
	}
	if link == "" {
		return fmt.Errorf("usage: seatbraid settle <exchange-link>")
	}
	host, slug, err := parseExchangeLink(link, cfg.Realm)
	if err != nil {
		return err
	}
	client, err := newRPCClient(cfg.RPC, cfg.ChainID)
	if err != nil {
		return err
	}
	header, rows, height, err := fetchExchange(client, cfg.Realm, host, slug)
	if err != nil {
		return err
	}
	if header.Settled {
		fmt.Printf("Exchange already settled.\n")
		printSettlement(cfg, header, rows)
		return nil
	}
	if height < header.CloseHeight {
		return fmt.Errorf("exchange is open until height %d (%d blocks remaining)",
			header.CloseHeight, header.CloseHeight-height)
	}
	fmt.Printf("Ready to settle %d seats; %d holders have ranked.\n", header.SeatCount, rankedCount(rows))
	printSigningPreview(os.Stdout, cfg, "Settle")
	if !confirm("Submit Settle?", cfg.Yes) {
		fmt.Fprintln(os.Stderr, "aborted")
		return nil
	}
	out, err := callGnokey(cfg, "Settle", []string{host, slug})
	if err != nil {
		return reconcileSettlement(cfg, client, host, slug, out, err)
	}
	printGnokeyResult(cfg, out, host, slug)
	if cfg.SimulateOnly {
		return nil
	}
	return settleAfterBroadcast(cfg, client, host, slug, parseTxHash(out))
}

// waitForSettlement polls the committed exchange record without discarding
// fetch errors. It returns the last valid settled record, or the last fetch
// error when no record could be read.
func waitForSettlement(client *rpcClient, realm, host, slug string) (headerRecord, []seatRecord, bool, error) {
	var lastErr error
	for attempt := 0; attempt < settlePollAttempts; attempt++ {
		if attempt > 0 {
			time.Sleep(settlePollDelay)
		}
		header, rows, _, err := fetchExchange(client, realm, host, slug)
		if err != nil {
			lastErr = err
			continue
		}
		lastErr = nil
		if header.Settled {
			return header, rows, true, nil
		}
	}
	return headerRecord{}, nil, false, lastErr
}

func printSettlement(cfg config, header headerRecord, rows []seatRecord) {
	printSummary(header, rows)
	fmt.Printf("Receipt: %s\n", webLink(cfg, header.Host, header.Slug)+"/receipt")
}

// reconcileSettlement distinguishes a definite rejection from an unknown
// delivery outcome. It never advises a second payment when the first
// transaction settled.
func reconcileSettlement(cfg config, client *rpcClient, host, slug, out string, broadcastErr error) error {
	hash := parseTxHash(out)
	txConfirmed := false
	txHeight := int64(0)
	var txLookupErr error
	if hash != "" {
		height, code, logText, txErr := client.queryTx(hash)
		if txErr != nil {
			txLookupErr = txErr
		} else if code != 0 {
			return fmt.Errorf("settlement was rejected in block %d: code %d: %s",
				height, code, strings.TrimSpace(logText))
		} else {
			txConfirmed = true
			txHeight = height
		}
	}
	lookupNote := ""
	if txLookupErr != nil {
		lookupNote = fmt.Sprintf("; transaction lookup failed: %v", txLookupErr)
	}
	fmt.Fprintf(os.Stderr, "Broadcast returned an error; checking the committed exchange record before advising anything.\n")
	header, rows, settled, pollErr := waitForSettlement(client, cfg.Realm, host, slug)
	if settled {
		fmt.Println("Settlement confirmed despite the broadcast error.")
		printSettlement(cfg, header, rows)
		return nil
	}
	if txConfirmed {
		fmt.Printf("Transaction %s confirmed in block %d, but the settled record is not visible at the latest queried height.\n", hash, txHeight)
		fmt.Printf("Receipt: %s\n", webLink(cfg, host, slug)+"/receipt")
		return nil
	}
	if pollErr != nil {
		return fmt.Errorf("settlement outcome unknown: %v; state read also failed: %w%s; check %s before resubmitting",
			broadcastErr, pollErr, lookupNote, webLink(cfg, host, slug)+"/receipt")
	}
	if hash != "" {
		return fmt.Errorf("settlement outcome unknown: %v; transaction %s was not confirmed and the exchange is not settled%s; check %s before resubmitting",
			broadcastErr, hash, lookupNote, webLink(cfg, host, slug)+"/receipt")
	}
	return fmt.Errorf("settlement outcome unknown: %v; no transaction hash was returned and the exchange is not settled; check %s before resubmitting",
		broadcastErr, webLink(cfg, host, slug)+"/receipt")
}

// settleAfterBroadcast confirms a successful submission. If the settled
// record is not yet visible, it queries an available transaction hash before
// reporting an explicit unknown outcome.
func settleAfterBroadcast(cfg config, client *rpcClient, host, slug, hash string) error {
	header, rows, settled, pollErr := waitForSettlement(client, cfg.Realm, host, slug)
	if settled {
		printSettlement(cfg, header, rows)
		return nil
	}
	var txLookupErr error
	if hash != "" {
		txHeight, code, logText, txErr := client.queryTx(hash)
		if txErr != nil {
			txLookupErr = txErr
		} else if code != 0 {
			return fmt.Errorf("settlement was rejected in block %d: code %d: %s",
				txHeight, code, strings.TrimSpace(logText))
		} else {
			fmt.Printf("Transaction %s confirmed in block %d, but the settled record is not visible at the latest queried height.\n", hash, txHeight)
			fmt.Printf("Receipt: %s\n", webLink(cfg, host, slug)+"/receipt")
			return nil
		}
	}
	lookupNote := ""
	if txLookupErr != nil {
		lookupNote = fmt.Sprintf("; transaction lookup failed: %v", txLookupErr)
	}
	if pollErr != nil {
		return fmt.Errorf("transaction submitted but the settled record could not be read: %w%s; check %s before resubmitting",
			pollErr, lookupNote, webLink(cfg, host, slug)+"/receipt")
	}
	return fmt.Errorf("transaction submitted but the settled record is not visible at the latest committed height%s; check %s before resubmitting",
		lookupNote, webLink(cfg, host, slug)+"/receipt")
}

// explicitHeight reports the --height flag and rejects zero or negative
// values before any RPC call. The unset default keeps the latest-height
// behavior.
func explicitHeight(fs *flag.FlagSet, height *int64) (int64, bool, error) {
	set := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "height" {
			set = true
		}
	})
	if set && *height <= 0 {
		return 0, set, fmt.Errorf("--height must be a positive committed height, got %d", *height)
	}
	return *height, set, nil
}

// snapshotHeight resolves the height used by verify and export. Without an
// explicit --height it uses the node's latest committed height. An explicit
// height replays that exact snapshot; /status still binds the node to the
// configured chain ID and rejects a height ahead of the committed tip.
func snapshotHeight(client *rpcClient, explicit int64, explicitSet bool) (int64, error) {
	latest, _, err := client.status()
	if err != nil {
		return 0, err
	}
	if !explicitSet {
		return latest, nil
	}
	if explicit <= 0 {
		return 0, fmt.Errorf("--height must be a positive committed height, got %d", explicit)
	}
	if explicit > latest {
		return 0, fmt.Errorf("requested height %d is ahead of the latest committed height %d", explicit, latest)
	}
	return explicit, nil
}

func cmdVerify(args []string) error {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	cfg := defaultConfig()
	addCommonFlags(fs, &cfg)
	heightFlag := fs.Int64("height", 0, "replay this committed height instead of the latest")
	link, err := parseCommand(fs, args)
	if err != nil {
		return err
	}
	if link == "" {
		return fmt.Errorf("usage: seatbraid verify <exchange-link>")
	}
	explicit, heightSet, err := explicitHeight(fs, heightFlag)
	if err != nil {
		return err
	}
	host, slug, err := parseExchangeLink(link, cfg.Realm)
	if err != nil {
		return err
	}
	client, err := newRPCClient(cfg.RPC, cfg.ChainID)
	if err != nil {
		return err
	}
	height, err := snapshotHeight(client, explicit, heightSet)
	if err != nil {
		return err
	}
	header, rows, err := fetchExchangeAt(client, cfg.Realm, host, slug, height)
	if err != nil {
		return err
	}
	res, moved, err := verifyAllocation(header, rows, height)
	if err != nil {
		return err
	}

	fmt.Printf("verified %d seats at height %d\n", header.SeatCount, height)
	fmt.Printf("rounds: %d\n", len(res.rounds))
	fmt.Printf("moved: %d, kept: %d\n", moved, header.SeatCount-moved)
	return nil
}

func verifyAllocation(header headerRecord, rows []seatRecord, snapshotHeight int64) (ttcResult, int, error) {
	if header.Version != formatVersion {
		return ttcResult{}, 0, fmt.Errorf("unsupported header version %q", header.Version)
	}
	if !isUsableAddress(header.Host) {
		return ttcResult{}, 0, fmt.Errorf("header host %q is not a canonical nonzero address", header.Host)
	}
	if !validSlug(header.Slug) {
		return ttcResult{}, 0, fmt.Errorf("header slug %q is invalid", header.Slug)
	}
	if !validText(header.Title, 64) {
		return ttcResult{}, 0, fmt.Errorf("header title %q violates the text allowlist", header.Title)
	}
	if header.CloseHeight <= 0 {
		return ttcResult{}, 0, fmt.Errorf("header close height %d is not positive", header.CloseHeight)
	}
	if header.SeatCount < 2 || header.SeatCount > maxSeats {
		return ttcResult{}, 0, fmt.Errorf("header seat count %d out of range", header.SeatCount)
	}
	if header.RoundCount < 0 || header.RoundCount > maxRounds {
		return ttcResult{}, 0, fmt.Errorf("header round count %d out of range", header.RoundCount)
	}
	if !header.Settled {
		return ttcResult{}, 0, fmt.Errorf("exchange is not settled")
	}
	if snapshotHeight <= 0 {
		return ttcResult{}, 0, fmt.Errorf("snapshot height %d is not positive", snapshotHeight)
	}
	if snapshotHeight < header.CloseHeight {
		return ttcResult{}, 0, fmt.Errorf("settled exchange snapshot height %d is before close height %d", snapshotHeight, header.CloseHeight)
	}
	if len(rows) != header.SeatCount {
		return ttcResult{}, 0, fmt.Errorf("header has %d seats but %d rows were returned", header.SeatCount, len(rows))
	}
	input := ttcInput{seatCount: header.SeatCount, choices: make([][]int, header.SeatCount)}
	seenID := make(map[int]bool)
	seenHolder := make(map[string]bool)
	seenLabel := make(map[string]bool)
	for _, row := range rows {
		if row.Version != formatVersion {
			return ttcResult{}, 0, fmt.Errorf("seat %d has unsupported version %q", row.ID, row.Version)
		}
		if row.ID < 1 || row.ID > header.SeatCount {
			return ttcResult{}, 0, fmt.Errorf("seat row ID %d out of range", row.ID)
		}
		if seenID[row.ID] {
			return ttcResult{}, 0, fmt.Errorf("seat row ID %d appears twice", row.ID)
		}
		seenID[row.ID] = true
		if !isUsableAddress(row.Holder) {
			return ttcResult{}, 0, fmt.Errorf("seat %d holder %q is not a canonical nonzero address", row.ID, row.Holder)
		}
		if !validText(row.Label, 32) {
			return ttcResult{}, 0, fmt.Errorf("seat %d label %q violates the text allowlist", row.ID, row.Label)
		}
		if seenHolder[row.Holder] {
			return ttcResult{}, 0, fmt.Errorf("duplicate holder %s", row.Holder)
		}
		seenHolder[row.Holder] = true
		if seenLabel[row.Label] {
			return ttcResult{}, 0, fmt.Errorf("duplicate seat label %s", row.Label)
		}
		seenLabel[row.Label] = true
		if row.Round < 0 || row.Round > maxRounds {
			return ttcResult{}, 0, fmt.Errorf("seat %d round %d out of range", row.ID, row.Round)
		}
		ids, err := parseChoiceIDs(row.Choices, row.ID, header.SeatCount)
		if err != nil {
			return ttcResult{}, 0, fmt.Errorf("seat %d choices: %w", row.ID, err)
		}
		if len(ids) > 0 && row.Revision == 0 {
			return ttcResult{}, 0, fmt.Errorf("seat %d has a nonempty ranking at revision 0", row.ID)
		}
		input.choices[row.ID-1] = ids
	}
	if len(seenID) != header.SeatCount {
		return ttcResult{}, 0, fmt.Errorf("seat rows do not cover every seat")
	}

	res, err := matchTTC(input)
	if err != nil {
		return ttcResult{}, 0, err
	}
	if len(res.rounds) != header.RoundCount {
		return ttcResult{}, 0, fmt.Errorf("round count mismatch: realm %d, verifier %d", header.RoundCount, len(res.rounds))
	}
	for _, row := range rows {
		wantSeat := res.final[row.ID-1]
		wantRound := res.round[row.ID-1]
		if row.Assigned != wantSeat || row.Round != wantRound {
			return ttcResult{}, 0, fmt.Errorf("first discrepancy at seat %d %s: realm assigned #%d round %d, verifier assigned #%d round %d",
				row.ID, row.Label, row.Assigned, row.Round, wantSeat, wantRound)
		}
	}
	seenSeat := make(map[int]bool)
	moved := 0
	for _, row := range rows {
		if row.Assigned < 1 || row.Assigned > header.SeatCount {
			return ttcResult{}, 0, fmt.Errorf("seat %d assigned %d out of range", row.ID, row.Assigned)
		}
		if seenSeat[row.Assigned] {
			return ttcResult{}, 0, fmt.Errorf("assigned seat %d appears twice", row.Assigned)
		}
		seenSeat[row.Assigned] = true
		if row.Assigned != row.ID {
			consented := false
			for _, c := range input.choices[row.ID-1] {
				if c == row.Assigned {
					consented = true
				}
			}
			if !consented {
				return ttcResult{}, 0, fmt.Errorf("seat %d moved to #%d without consent", row.ID, row.Assigned)
			}
			moved++
		}
	}
	return res, moved, nil
}

func cmdExport(args []string) error {
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	cfg := defaultConfig()
	addCommonFlags(fs, &cfg)
	outPath := fs.String("out", "", "write CSV to this path instead of stdout")
	heightFlag := fs.Int64("height", 0, "replay this committed height instead of the latest")
	link, err := parseCommand(fs, args)
	if err != nil {
		return err
	}
	if link == "" {
		return fmt.Errorf("usage: seatbraid export <exchange-link>")
	}
	explicit, heightSet, err := explicitHeight(fs, heightFlag)
	if err != nil {
		return err
	}
	host, slug, err := parseExchangeLink(link, cfg.Realm)
	if err != nil {
		return err
	}
	client, err := newRPCClient(cfg.RPC, cfg.ChainID)
	if err != nil {
		return err
	}
	height, err := snapshotHeight(client, explicit, heightSet)
	if err != nil {
		return err
	}
	header, rows, err := fetchExchangeAt(client, cfg.Realm, host, slug, height)
	if err != nil {
		return err
	}
	return writeExportCSV(*outPath, header, rows, height)
}

func exportRecords(header headerRecord, rows []seatRecord, snapshotHeight int64) ([][]string, error) {
	if _, _, err := verifyAllocation(header, rows, snapshotHeight); err != nil {
		return nil, fmt.Errorf("snapshot rejected before export: %w", err)
	}
	records := make([][]string, 0, len(rows)+1)
	records = append(records, []string{"seat", "holder", "label", "assigned_seat", "assigned_label", "round", "moved"})
	for _, row := range rows {
		assignedLabel := rows[row.Assigned-1].Label
		moved := "false"
		if row.Assigned != row.ID {
			moved = "true"
		}
		records = append(records, []string{
			strconv.Itoa(row.ID),
			row.Holder,
			row.Label,
			strconv.Itoa(row.Assigned),
			assignedLabel,
			strconv.Itoa(row.Round),
			moved,
		})
	}
	return records, nil
}

// writeExportCSV validates the complete snapshot before opening or truncating
// any destination. A file destination is written through a temporary file in
// the same directory and renamed only after a successful flush. Replacing an
// existing file preserves its permission bits; a fresh door list is private.
func writeExportCSV(outPath string, header headerRecord, rows []seatRecord, snapshotHeight int64) error {
	records, err := exportRecords(header, rows, snapshotHeight)
	if err != nil {
		return err
	}
	if outPath == "" {
		w := csv.NewWriter(os.Stdout)
		for _, record := range records {
			if err := w.Write(record); err != nil {
				return err
			}
		}
		w.Flush()
		if err := w.Error(); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "exported %d rows at height %d\n", len(rows), snapshotHeight)
		return nil
	}
	mode := os.FileMode(0o600)
	if info, statErr := os.Stat(outPath); statErr == nil {
		mode = info.Mode().Perm()
	} else if !os.IsNotExist(statErr) {
		return statErr
	}
	tmp, err := os.CreateTemp(filepath.Dir(outPath), ".seatbraid-*.csv")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		tmp.Close()
		os.Remove(tmpName)
	}
	w := csv.NewWriter(tmp)
	for _, record := range records {
		if err := w.Write(record); err != nil {
			cleanup()
			return err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, outPath); err != nil {
		os.Remove(tmpName)
		return err
	}
	fmt.Fprintf(os.Stderr, "wrote %d rows at height %d to %s\n", len(rows), snapshotHeight, outPath)
	return nil
}

func printGnokeyResult(cfg config, out, host, slug string) {
	trimmed := strings.TrimSpace(out)
	if trimmed != "" {
		fmt.Println(trimmed)
	}
	if hash := parseTxHash(out); hash != "" {
		fmt.Printf("Tx: %s\n", hash)
	}
	if cfg.SimulateOnly {
		fmt.Println("Simulated only; no transaction was broadcast.")
	}
	fmt.Printf("Exchange: %s\n", webLink(cfg, host, slug))
}

func printSummary(header headerRecord, rows []seatRecord) {
	moved := 0
	for _, row := range rows {
		if row.Assigned != row.ID {
			moved++
		}
	}
	fmt.Printf("Seats: %d; settled: %t; rounds: %d; moved: %d; kept: %d\n",
		header.SeatCount, header.Settled, header.RoundCount, moved, header.SeatCount-moved)
}

func rankedCount(rows []seatRecord) int {
	n := 0
	for _, row := range rows {
		if row.Choices != "" {
			n++
		}
	}
	return n
}

func rowByHolder(rows []seatRecord, holder string) (seatRecord, bool) {
	for _, row := range rows {
		if row.Holder == holder {
			return row, true
		}
	}
	return seatRecord{}, false
}

func displayChoices(rows []seatRecord, choices string) string {
	if choices == "" {
		return "(keep own seat)"
	}
	ids, err := parseChoiceIDs(choices, 0, len(rows))
	if err != nil {
		return choices
	}
	parts := make([]string, len(ids))
	for i, id := range ids {
		if id >= 1 && id <= len(rows) {
			parts[i] = fmt.Sprintf("#%d %s", id, rows[id-1].Label)
		} else {
			parts[i] = fmt.Sprintf("#%d", id)
		}
	}
	return strings.Join(parts, ", ")
}

func choicePreview(rows []seatRecord, own seatRecord, choices string) string {
	if choices == "" {
		return fmt.Sprintf("Keep %s.", own.Label)
	}
	ids, err := parseChoiceIDs(choices, own.ID, len(rows))
	if err != nil {
		return ""
	}
	labels := make([]string, len(ids))
	for i, id := range ids {
		labels[i] = rows[id-1].Label
	}
	if len(labels) == 1 {
		return fmt.Sprintf("Try %s first. Otherwise keep %s.", labels[0], own.Label)
	}
	var b strings.Builder
	b.WriteString("Try ")
	b.WriteString(labels[0])
	b.WriteString(" first")
	for i := 1; i < len(labels); i++ {
		if i == len(labels)-1 {
			b.WriteString(", then ")
		} else {
			b.WriteString(", ")
		}
		b.WriteString(labels[i])
	}
	b.WriteString(". Otherwise keep ")
	b.WriteString(own.Label)
	b.WriteString(".")
	return b.String()
}
