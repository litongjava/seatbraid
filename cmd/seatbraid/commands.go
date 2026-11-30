package main

import (
	"bufio"
	"encoding/csv"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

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

	client := newRPCClient(cfg.RPC)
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
	fmt.Printf("  Network:     %s (%s)\n", cfg.ChainID, cfg.RPC)
	fmt.Printf("  Host:        %s\n", host)
	fmt.Printf("  Exchange:    %s/%s\n", host, *slug)
	fmt.Printf("  Title:       %s\n", *title)
	fmt.Printf("  Close height: %d (latest %d, +%d)\n", *closeHeight, latest, window)
	fmt.Printf("  Roster:\n")
	for i, s := range seats {
		fmt.Printf("    %d. %-16s %s\n", i+1, s.Label, s.Holder)
	}
	fmt.Printf("  Transaction: Create, gas-wanted %d, gas-fee %s\n", cfg.GasWanted, cfg.GasFee)
	fmt.Printf("  Public data: holder addresses and ranking choices are public on-chain.\n")
	if *dryRun {
		fmt.Println("Dry run; nothing submitted.")
		return nil
	}
	if !confirm("Submit Create?", cfg.Yes) {
		fmt.Fprintln(os.Stderr, "aborted")
		return nil
	}

	out, err := gnokeyCall(cfg, "Create", []string{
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
	host, slug, err := parseExchangeLink(link)
	if err != nil {
		return err
	}
	signer, err := keyAddress(cfg)
	if err != nil {
		return err
	}
	client := newRPCClient(cfg.RPC)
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
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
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
	if !confirm("Submit Rank?", cfg.Yes) {
		fmt.Fprintln(os.Stderr, "aborted")
		return nil
	}

	out, err := gnokeyCall(cfg, "Rank", []string{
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
	host, slug, err := parseExchangeLink(link)
	if err != nil {
		return err
	}
	client := newRPCClient(cfg.RPC)
	header, rows, height, err := fetchExchange(client, cfg.Realm, host, slug)
	if err != nil {
		return err
	}
	if header.Settled {
		fmt.Printf("Exchange already settled.\n")
		printSummary(header, rows)
		fmt.Printf("Receipt: %s\n", webLink(cfg, host, slug)+"/receipt")
		return nil
	}
	if height < header.CloseHeight {
		return fmt.Errorf("exchange is open until height %d (%d blocks remaining)",
			header.CloseHeight, header.CloseHeight-height)
	}
	fmt.Printf("Ready to settle %d seats; %d holders have ranked.\n", header.SeatCount, rankedCount(rows))
	if !confirm("Submit Settle?", cfg.Yes) {
		fmt.Fprintln(os.Stderr, "aborted")
		return nil
	}
	out, err := gnokeyCall(cfg, "Settle", []string{host, slug})
	if err != nil {
		if strings.Contains(err.Error(), "already settled") {
			fmt.Println("Exchange was settled by another transaction.")
			if h2, r2, _, ferr := fetchExchange(client, cfg.Realm, host, slug); ferr == nil {
				printSummary(h2, r2)
			}
			fmt.Printf("Receipt: %s\n", webLink(cfg, host, slug)+"/receipt")
			return nil
		}
		return err
	}
	printGnokeyResult(cfg, out, host, slug)
	if cfg.SimulateOnly {
		return nil
	}
	for attempt := 0; attempt < 5; attempt++ {
		h2, r2, _, ferr := fetchExchange(client, cfg.Realm, host, slug)
		if ferr == nil && h2.Settled {
			printSummary(h2, r2)
			fmt.Printf("Receipt: %s\n", webLink(cfg, host, slug)+"/receipt")
			return nil
		}
		time.Sleep(300 * time.Millisecond)
	}
	fmt.Println("Transaction submitted; the record is not yet visible at the latest committed height.")
	return nil
}

func cmdVerify(args []string) error {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	cfg := defaultConfig()
	addCommonFlags(fs, &cfg)
	link, err := parseCommand(fs, args)
	if err != nil {
		return err
	}
	if link == "" {
		return fmt.Errorf("usage: seatbraid verify <exchange-link>")
	}
	host, slug, err := parseExchangeLink(link)
	if err != nil {
		return err
	}
	client := newRPCClient(cfg.RPC)
	height, err := client.latestHeight()
	if err != nil {
		return err
	}
	header, rows, err := fetchExchangeAt(client, cfg.Realm, host, slug, height)
	if err != nil {
		return err
	}
	res, moved, err := verifyAllocation(header, rows)
	if err != nil {
		return err
	}

	fmt.Printf("verified %d seats at height %d\n", header.SeatCount, height)
	fmt.Printf("rounds: %d\n", len(res.rounds))
	fmt.Printf("moved: %d, kept: %d\n", moved, header.SeatCount-moved)
	return nil
}

func verifyAllocation(header headerRecord, rows []seatRecord) (ttcResult, int, error) {
	if !header.Settled {
		return ttcResult{}, 0, fmt.Errorf("exchange is not settled")
	}
	if len(rows) != header.SeatCount {
		return ttcResult{}, 0, fmt.Errorf("header has %d seats but %d rows were returned", header.SeatCount, len(rows))
	}
	input := ttcInput{seatCount: header.SeatCount, choices: make([][]int, header.SeatCount)}
	seenHolder := make(map[string]bool)
	for _, row := range rows {
		if row.ID < 1 || row.ID > header.SeatCount {
			return ttcResult{}, 0, fmt.Errorf("seat row ID %d out of range", row.ID)
		}
		if seenHolder[row.Holder] {
			return ttcResult{}, 0, fmt.Errorf("duplicate holder %s", row.Holder)
		}
		seenHolder[row.Holder] = true
		ids, err := parseChoiceIDs(row.Choices, row.ID, header.SeatCount)
		if err != nil {
			return ttcResult{}, 0, fmt.Errorf("seat %d choices: %w", row.ID, err)
		}
		input.choices[row.ID-1] = ids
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
	link, err := parseCommand(fs, args)
	if err != nil {
		return err
	}
	if link == "" {
		return fmt.Errorf("usage: seatbraid export <exchange-link>")
	}
	host, slug, err := parseExchangeLink(link)
	if err != nil {
		return err
	}
	client := newRPCClient(cfg.RPC)
	header, rows, _, err := fetchExchange(client, cfg.Realm, host, slug)
	if err != nil {
		return err
	}
	if !header.Settled {
		return fmt.Errorf("exchange is not settled")
	}
	var out *os.File
	if *outPath == "" {
		out = os.Stdout
	} else {
		out, err = os.Create(*outPath)
		if err != nil {
			return err
		}
		defer out.Close()
	}
	w := csv.NewWriter(out)
	if err := w.Write([]string{"seat", "holder", "label", "assigned_seat", "assigned_label", "round", "moved"}); err != nil {
		return err
	}
	for _, row := range rows {
		assignedLabel := ""
		if row.Assigned >= 1 && row.Assigned <= header.SeatCount {
			assignedLabel = rows[row.Assigned-1].Label
		}
		moved := "false"
		if row.Assigned != row.ID {
			moved = "true"
		}
		if err := w.Write([]string{
			strconv.Itoa(row.ID),
			row.Holder,
			row.Label,
			strconv.Itoa(row.Assigned),
			assignedLabel,
			strconv.Itoa(row.Round),
			moved,
		}); err != nil {
			return err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return err
	}
	if *outPath != "" {
		fmt.Fprintf(os.Stderr, "wrote %d rows to %s\n", len(rows), *outPath)
	}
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
