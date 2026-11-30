package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

type fakeExchange struct {
	mu           sync.Mutex
	chainID      string
	height       int64
	expectHeight int64
	statusCalls  int
	host         string
	slug         string
	title        string
	closeHeight  int64
	settled      bool
	rows         []seatRecord
	txFound      bool
	txEmpty      bool
	txRaw        json.RawMessage
	txCode       uint32
	txLog        string
}

func newFakeExchange(rows []seatRecord, closeHeight int64, settled bool) *fakeExchange {
	return &fakeExchange{
		chainID:     "dev",
		height:      123,
		host:        testHost,
		slug:        "print-fair",
		title:       "Print Fair",
		closeHeight: closeHeight,
		settled:     settled,
		rows:        append([]seatRecord(nil), rows...),
	}
}

func (f *fakeExchange) setSettled(settled bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.settled = settled
}

func (f *fakeExchange) setRows(rows []seatRecord) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rows = append([]seatRecord(nil), rows...)
}

func (f *fakeExchange) setTx(found bool, code uint32, logText string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.txFound = found
	f.txEmpty = false
	f.txRaw = nil
	f.txCode = code
	f.txLog = logText
}

func (f *fakeExchange) setEmptyTx() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.txFound = true
	f.txEmpty = true
	f.txRaw = nil
}

func (f *fakeExchange) setRawTx(raw string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.txFound = true
	f.txEmpty = false
	f.txRaw = json.RawMessage(raw)
}

func (f *fakeExchange) statusCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.statusCalls
}

func (f *fakeExchange) headerText() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	settled := "false"
	rounds := 0
	if f.settled {
		settled = "true"
		rounds = 1
	}
	return fmt.Sprintf("%s|%s|%s|%s|%d|%d|%s|%d",
		formatVersion, f.host, f.slug, f.title, f.closeHeight, len(f.rows), settled, rounds)
}

func (f *fakeExchange) rowText(id int) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if id < 1 || id > len(f.rows) {
		return "", false
	}
	row := f.rows[id-1]
	return fmt.Sprintf("%s|%d|%s|%s|%s|%d|%d|%d",
		formatVersion, row.ID, row.Holder, row.Label, row.Choices, row.Revision, row.Assigned, row.Round), true
}

func (f *fakeExchange) server(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req rpcRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
			return
		}
		switch req.Method {
		case "status":
			f.mu.Lock()
			f.statusCalls++
			chainID := f.chainID
			height := f.height
			f.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": 1,
				"result": map[string]any{
					"node_info": map[string]any{"network": chainID},
					"sync_info": map[string]any{"latest_block_height": fmt.Sprintf("%d", height)},
				},
			})
		case "abci_query":
			params, _ := req.Params.(map[string]any)
			dataEncoded, _ := params["data"].(string)
			raw, _ := base64.StdEncoding.DecodeString(dataEncoded)
			expr := string(raw)
			value := ""
			code := uint32(0)
			logText := ""
			if strings.Contains(expr, ".Header(") {
				value = f.headerText()
			} else {
				matched := false
				for id := 1; id <= 12; id++ {
					if strings.Contains(expr, fmt.Sprintf("uint8(%d)", id)) {
						if row, ok := f.rowText(id); ok {
							value = row
							matched = true
						}
						break
					}
				}
				if !matched {
					code = 1
					logText = "missing seat row"
				}
			}
			responseHeight, _ := params["height"].(string)
			f.mu.Lock()
			expectHeight := f.expectHeight
			f.mu.Unlock()
			if expectHeight > 0 && responseHeight != strconv.FormatInt(expectHeight, 10) {
				t.Errorf("query height = %q, want %d", responseHeight, expectHeight)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": 1,
				"result": map[string]any{
					"response": map[string]any{
						"code":   code,
						"log":    logText,
						"value":  base64.StdEncoding.EncodeToString([]byte(value)),
						"height": responseHeight,
					},
				},
			})
		case "tx":
			f.mu.Lock()
			found := f.txFound
			empty := f.txEmpty
			rawTx := append(json.RawMessage(nil), f.txRaw...)
			code := f.txCode
			logText := f.txLog
			height := f.height
			f.mu.Unlock()
			if !found {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0", "id": 1,
					"error": map[string]any{"code": -32603, "message": "tx not found"},
				})
				return
			}
			var txResult any = map[string]any{"code": code, "log": logText}
			if empty {
				txResult = map[string]any{}
			}
			if len(rawTx) > 0 {
				txResult = rawTx
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": 1,
				"result": map[string]any{
					"height":    height,
					"tx_result": txResult,
				},
			})
		default:
			t.Errorf("unexpected method %q", req.Method)
		}
	}))
}

func openFakeRows() []seatRecord {
	return []seatRecord{
		{Version: formatVersion, ID: 1, Holder: testAda, Label: "Printmaking", Choices: "2,3", Revision: 3},
		{Version: formatVersion, ID: 2, Holder: testBo, Label: "Ceramics", Choices: "3", Revision: 2},
		{Version: formatVersion, ID: 3, Holder: testCy, Label: "Bookbinding", Choices: "1", Revision: 1},
		{Version: formatVersion, ID: 4, Holder: testDan, Label: "Photography"},
	}
}

func settledFakeRows() []seatRecord {
	return []seatRecord{
		{Version: formatVersion, ID: 1, Holder: testAda, Label: "Printmaking", Choices: "2,3", Revision: 1, Assigned: 2, Round: 1},
		{Version: formatVersion, ID: 2, Holder: testBo, Label: "Ceramics", Choices: "3", Revision: 1, Assigned: 3, Round: 1},
		{Version: formatVersion, ID: 3, Holder: testCy, Label: "Bookbinding", Choices: "1", Revision: 1, Assigned: 1, Round: 1},
		{Version: formatVersion, ID: 4, Holder: testDan, Label: "Photography", Assigned: 4, Round: 1},
	}
}

func fakeGnokeyScript(t *testing.T) (script, marker string) {
	t.Helper()
	dir := t.TempDir()
	marker = filepath.Join(dir, "invoked")
	script = filepath.Join(dir, "gnokey")
	body := "#!/bin/sh\ntouch " + marker + "\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script, marker
}

func withEmptyStdin(t *testing.T) {
	t.Helper()
	old := os.Stdin
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	os.Stdin = r
	t.Cleanup(func() {
		os.Stdin = old
		r.Close()
	})
}

func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	runErr := fn()
	os.Stdout = old
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	return string(out), runErr
}

func captureStderr(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	old := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	runErr := fn()
	os.Stderr = old
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	return string(out), runErr
}

func TestRankAbortsOnInteractiveEOF(t *testing.T) {
	f := newFakeExchange(openFakeRows(), 200, false)
	srv := f.server(t)
	defer srv.Close()
	script, marker := fakeGnokeyScript(t)
	withEmptyStdin(t)
	oldCall := callGnokey
	callGnokey = func(cfg config, fn string, args []string) (string, error) {
		t.Fatalf("gnokey was invoked for an interactive EOF")
		return "", nil
	}
	defer func() { callGnokey = oldCall }()

	err := cmdRank([]string{
		":b/" + testHost + "/print-fair",
		"--rpc", srv.URL, "--chain-id", "dev", "--key", testAda,
		"--yes", "--gnokey", script,
	})
	if err == nil {
		t.Fatal("EOF did not abort rank")
	}
	if !errors.Is(err, io.EOF) || !strings.Contains(err.Error(), "read choices") {
		t.Fatalf("error = %v", err)
	}
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatal("gnokey was invoked after an interactive read error")
	}
}

func TestRankPrintsPublicDataAndTerms(t *testing.T) {
	f := newFakeExchange(openFakeRows(), 200, false)
	srv := f.server(t)
	defer srv.Close()
	oldCall := callGnokey
	callGnokey = func(cfg config, fn string, args []string) (string, error) {
		if fn != "Rank" {
			t.Fatalf("fn = %s", fn)
		}
		return "TX HASH: aGFzaA==\n", nil
	}
	defer func() { callGnokey = oldCall }()

	out, err := captureStdout(t, func() error {
		return cmdRank([]string{
			":b/" + testHost + "/print-fair",
			"--choices", "2,3", "--revision", "3", "--yes",
			"--rpc", srv.URL, "--chain-id", "dev", "--key", testAda,
			"--gas-fee", "2000000ugnot", "--max-deposit", "3000000000ugnot",
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Public data:",
		"replaced or cleared ranking",
		"chain-id dev",
		"gas-fee 2000000ugnot",
		"max-deposit 3000000000ugnot",
		"Try Ceramics first, then Bookbinding. Otherwise keep Printmaking.",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("output missing %q:\n%s", want, out)
		}
	}
}

func TestExportRejectsTamperedSnapshotBeforeTouchingFile(t *testing.T) {
	f := newFakeExchange(settledFakeRows(), 100, true)
	srv := f.server(t)
	defer srv.Close()
	dir := t.TempDir()
	outPath := filepath.Join(dir, "door-list.csv")
	const sentinel = "existing door list\n"
	if err := os.WriteFile(outPath, []byte(sentinel), 0o644); err != nil {
		t.Fatal(err)
	}
	tampered := settledFakeRows()
	tampered[2].Assigned = 2
	f.setRows(tampered)
	err := cmdExport([]string{":b/" + testHost + "/print-fair", "--rpc", srv.URL, "--chain-id", "dev", "--out", outPath})
	if err == nil {
		t.Fatal("tampered snapshot exported")
	}
	data, readErr := os.ReadFile(outPath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(data) != sentinel {
		t.Fatalf("existing file changed to %q", data)
	}
	leftovers, globErr := filepath.Glob(filepath.Join(dir, ".seatbraid-*.csv"))
	if globErr != nil {
		t.Fatal(globErr)
	}
	if len(leftovers) != 0 {
		t.Fatalf("temporary files left behind: %v", leftovers)
	}

	f.setRows(settledFakeRows())
	if err := cmdExport([]string{":b/" + testHost + "/print-fair", "--rpc", srv.URL, "--chain-id", "dev", "--out", outPath}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("..", "..", "fixtures", "print-fair", "expected.csv"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatalf("export mismatch:\n got: %q\nwant: %q", got, want)
	}
}

func settleArgs(srvURL string) []string {
	return []string{":b/" + testHost + "/print-fair", "--rpc", srvURL, "--chain-id", "dev", "--yes"}
}

func TestSettleReconcilesTimeoutThatLanded(t *testing.T) {
	f := newFakeExchange(openFakeRows(), 100, false)
	srv := f.server(t)
	defer srv.Close()
	oldAttempts, oldDelay := settlePollAttempts, settlePollDelay
	settlePollAttempts, settlePollDelay = 2, 0
	defer func() { settlePollAttempts, settlePollDelay = oldAttempts, oldDelay }()
	oldCall := callGnokey
	callGnokey = func(cfg config, fn string, args []string) (string, error) {
		f.setSettled(true)
		return "TX HASH: aGFzaA==\n", errors.New("broadcast tx: timeout")
	}
	defer func() { callGnokey = oldCall }()

	if err := cmdSettle(settleArgs(srv.URL)); err != nil {
		t.Fatalf("landed timeout reported failure: %v", err)
	}
}

func TestSettleReportsUnknownOutcomeWhenNotLanded(t *testing.T) {
	f := newFakeExchange(openFakeRows(), 100, false)
	srv := f.server(t)
	defer srv.Close()
	oldAttempts, oldDelay := settlePollAttempts, settlePollDelay
	settlePollAttempts, settlePollDelay = 2, 0
	defer func() { settlePollAttempts, settlePollDelay = oldAttempts, oldDelay }()
	oldCall := callGnokey
	callGnokey = func(cfg config, fn string, args []string) (string, error) {
		return "", errors.New("broadcast tx: connection reset")
	}
	defer func() { callGnokey = oldCall }()

	err := cmdSettle(settleArgs(srv.URL))
	if err == nil {
		t.Fatal("unknown outcome returned success")
	}
	if !strings.Contains(err.Error(), "outcome unknown") || !strings.Contains(err.Error(), "before resubmitting") {
		t.Fatalf("error = %v", err)
	}
	if strings.Contains(err.Error(), "already settled") {
		t.Fatalf("error misclassified: %v", err)
	}
}

func TestSettleSurfacesTransactionLookupFailure(t *testing.T) {
	f := newFakeExchange(openFakeRows(), 100, false)
	srv := f.server(t)
	defer srv.Close()
	oldAttempts, oldDelay := settlePollAttempts, settlePollDelay
	settlePollAttempts, settlePollDelay = 2, 0
	defer func() { settlePollAttempts, settlePollDelay = oldAttempts, oldDelay }()
	oldCall := callGnokey
	callGnokey = func(cfg config, fn string, args []string) (string, error) {
		return "TX HASH: aGFzaA==\n", errors.New("broadcast tx: timeout")
	}
	defer func() { callGnokey = oldCall }()

	err := cmdSettle(settleArgs(srv.URL))
	if err == nil {
		t.Fatal("unknown outcome returned success")
	}
	if !strings.Contains(err.Error(), "outcome unknown") || !strings.Contains(err.Error(), "transaction lookup failed") {
		t.Fatalf("lookup failure was not surfaced: %v", err)
	}
}

func TestSettleReportsUnknownOutcomeForIncompleteTxResult(t *testing.T) {
	f := newFakeExchange(openFakeRows(), 100, false)
	f.setEmptyTx()
	srv := f.server(t)
	defer srv.Close()
	oldAttempts, oldDelay := settlePollAttempts, settlePollDelay
	settlePollAttempts, settlePollDelay = 2, 0
	defer func() { settlePollAttempts, settlePollDelay = oldAttempts, oldDelay }()
	oldCall := callGnokey
	callGnokey = func(cfg config, fn string, args []string) (string, error) {
		return "TX HASH: aGFzaA==\n", errors.New("broadcast tx: timeout")
	}
	defer func() { callGnokey = oldCall }()

	err := cmdSettle(settleArgs(srv.URL))
	if err == nil {
		t.Fatal("incomplete tx result returned success")
	}
	if !strings.Contains(err.Error(), "outcome unknown") || !strings.Contains(err.Error(), "transaction lookup failed") {
		t.Fatalf("incomplete tx result was not surfaced: %v", err)
	}
	if strings.Contains(err.Error(), "confirmed in block") {
		t.Fatalf("incomplete tx result was reported as confirmed: %v", err)
	}
}

func TestSettleDoesNotConfirmIncompleteTxResult(t *testing.T) {
	f := newFakeExchange(openFakeRows(), 100, false)
	f.setEmptyTx()
	srv := f.server(t)
	defer srv.Close()
	oldAttempts, oldDelay := settlePollAttempts, settlePollDelay
	settlePollAttempts, settlePollDelay = 2, 0
	defer func() { settlePollAttempts, settlePollDelay = oldAttempts, oldDelay }()
	oldCall := callGnokey
	callGnokey = func(cfg config, fn string, args []string) (string, error) {
		return "TX HASH: aGFzaA==\n", nil
	}
	defer func() { callGnokey = oldCall }()

	err := cmdSettle(settleArgs(srv.URL))
	if err == nil {
		t.Fatal("incomplete tx result returned success")
	}
	if !strings.Contains(err.Error(), "transaction lookup failed") {
		t.Fatalf("incomplete tx result was not surfaced: %v", err)
	}
	if strings.Contains(err.Error(), "confirmed in block") {
		t.Fatalf("incomplete tx result was reported as confirmed: %v", err)
	}
}

func TestSettleReportsDefiniteRejection(t *testing.T) {
	f := newFakeExchange(openFakeRows(), 100, false)
	f.setTx(true, 7, "out of gas")
	srv := f.server(t)
	defer srv.Close()
	oldAttempts, oldDelay := settlePollAttempts, settlePollDelay
	settlePollAttempts, settlePollDelay = 2, 0
	defer func() { settlePollAttempts, settlePollDelay = oldAttempts, oldDelay }()
	oldCall := callGnokey
	callGnokey = func(cfg config, fn string, args []string) (string, error) {
		return "TX HASH: aGFzaA==\n", errors.New("deliver transaction failed")
	}
	defer func() { callGnokey = oldCall }()

	err := cmdSettle(settleArgs(srv.URL))
	if err == nil || !strings.Contains(err.Error(), "rejected in block") || !strings.Contains(err.Error(), "out of gas") {
		t.Fatalf("error = %v", err)
	}
}

func TestExportRejectsSettledSnapshotBeforeClose(t *testing.T) {
	f := newFakeExchange(settledFakeRows(), 200, true)
	srv := f.server(t)
	defer srv.Close()
	dir := t.TempDir()
	outPath := filepath.Join(dir, "door-list.csv")
	const sentinel = "existing door list\n"
	if err := os.WriteFile(outPath, []byte(sentinel), 0o600); err != nil {
		t.Fatal(err)
	}
	err := cmdExport([]string{":b/" + testHost + "/print-fair", "--rpc", srv.URL, "--chain-id", "dev", "--out", outPath})
	if err == nil || !strings.Contains(err.Error(), "before close height") {
		t.Fatalf("error = %v", err)
	}
	data, readErr := os.ReadFile(outPath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(data) != sentinel {
		t.Fatalf("existing file changed to %q", data)
	}
	leftovers, globErr := filepath.Glob(filepath.Join(dir, ".seatbraid-*.csv"))
	if globErr != nil {
		t.Fatal(globErr)
	}
	if len(leftovers) != 0 {
		t.Fatalf("temporary files left behind: %v", leftovers)
	}
}

func TestExportPreservesDestinationPermissions(t *testing.T) {
	f := newFakeExchange(settledFakeRows(), 100, true)
	srv := f.server(t)
	defer srv.Close()
	dir := t.TempDir()
	existing := filepath.Join(dir, "existing.csv")
	if err := os.WriteFile(existing, []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := cmdExport([]string{":b/" + testHost + "/print-fair", "--rpc", srv.URL, "--chain-id", "dev", "--out", existing}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(existing)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("replaced file mode = %o, want 600", info.Mode().Perm())
	}

	fresh := filepath.Join(dir, "fresh.csv")
	if err := cmdExport([]string{":b/" + testHost + "/print-fair", "--rpc", srv.URL, "--chain-id", "dev", "--out", fresh}); err != nil {
		t.Fatal(err)
	}
	info, err = os.Stat(fresh)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("fresh file mode = %o, want 600", info.Mode().Perm())
	}
}

func TestVerifyReplaysExplicitHeight(t *testing.T) {
	f := newFakeExchange(settledFakeRows(), 100, true)
	f.height = 151
	f.expectHeight = 150
	srv := f.server(t)
	defer srv.Close()

	out, err := captureStdout(t, func() error {
		return cmdVerify([]string{
			":b/" + testHost + "/print-fair",
			"--rpc", srv.URL, "--chain-id", "dev", "--height", "150",
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "verified 4 seats at height 150") {
		t.Fatalf("output = %q", out)
	}
	if f.statusCount() == 0 {
		t.Fatal("/status chain ID was not checked")
	}
}

func TestVerifyUsesLatestHeightWithoutFlag(t *testing.T) {
	f := newFakeExchange(settledFakeRows(), 100, true)
	f.height = 151
	f.expectHeight = 151
	srv := f.server(t)
	defer srv.Close()

	out, err := captureStdout(t, func() error {
		return cmdVerify([]string{
			":b/" + testHost + "/print-fair",
			"--rpc", srv.URL, "--chain-id", "dev",
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "verified 4 seats at height 151") {
		t.Fatalf("output = %q", out)
	}
}

func TestExportReplaysExplicitHeight(t *testing.T) {
	f := newFakeExchange(settledFakeRows(), 100, true)
	f.height = 151
	f.expectHeight = 150
	srv := f.server(t)
	defer srv.Close()

	outPath := filepath.Join(t.TempDir(), "door-list.csv")
	errOut, err := captureStderr(t, func() error {
		return cmdExport([]string{
			":b/" + testHost + "/print-fair",
			"--rpc", srv.URL, "--chain-id", "dev", "--height", "150",
			"--out", outPath,
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(errOut, "at height 150") {
		t.Fatalf("stderr = %q", errOut)
	}
	if f.statusCount() == 0 {
		t.Fatal("/status chain ID was not checked")
	}
	got, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("..", "..", "fixtures", "print-fair", "expected.csv"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatalf("export mismatch:\n got: %q\nwant: %q", got, want)
	}
}

func TestVerifyRejectsHeightAheadOfTip(t *testing.T) {
	f := newFakeExchange(settledFakeRows(), 100, true)
	f.height = 151
	srv := f.server(t)
	defer srv.Close()

	err := cmdVerify([]string{
		":b/" + testHost + "/print-fair",
		"--rpc", srv.URL, "--chain-id", "dev", "--height", "152",
	})
	if err == nil || !strings.Contains(err.Error(), "ahead of the latest committed height") {
		t.Fatalf("error = %v", err)
	}
}

func TestVerifyAndExportRejectInvalidHeight(t *testing.T) {
	f := newFakeExchange(settledFakeRows(), 100, true)
	srv := f.server(t)
	defer srv.Close()

	commands := []struct {
		name string
		run  func([]string) error
	}{
		{"verify", cmdVerify},
		{"export", cmdExport},
	}
	for _, command := range commands {
		for _, value := range []string{"0", "-1", "abc"} {
			t.Run(command.name+" height "+value, func(t *testing.T) {
				args := []string{
					":b/" + testHost + "/print-fair",
					"--rpc", srv.URL, "--chain-id", "dev", "--height", value,
				}
				_, err := captureStderr(t, func() error { return command.run(args) })
				if err == nil {
					t.Fatalf("--height %s was accepted", value)
				}
			})
		}
	}
	if f.statusCount() != 0 {
		t.Fatalf("/status was called %d times for invalid heights", f.statusCount())
	}
}

func TestSettleDoesNotConfirmNullCode(t *testing.T) {
	f := newFakeExchange(openFakeRows(), 100, false)
	f.setRawTx(`{"code":null}`)
	srv := f.server(t)
	defer srv.Close()
	oldAttempts, oldDelay := settlePollAttempts, settlePollDelay
	settlePollAttempts, settlePollDelay = 2, 0
	defer func() { settlePollAttempts, settlePollDelay = oldAttempts, oldDelay }()
	oldCall := callGnokey
	callGnokey = func(cfg config, fn string, args []string) (string, error) {
		return "TX HASH: aGFzaA==\n", nil
	}
	defer func() { callGnokey = oldCall }()

	err := cmdSettle(settleArgs(srv.URL))
	if err == nil {
		t.Fatal("null code was treated as a confirmed delivery")
	}
	if !strings.Contains(err.Error(), "transaction lookup failed") {
		t.Fatalf("null code outcome was not surfaced: %v", err)
	}
	if strings.Contains(err.Error(), "confirmed in block") {
		t.Fatalf("null code was reported as confirmed: %v", err)
	}
}

func TestSettleReportsUnknownOutcomeForNullCode(t *testing.T) {
	f := newFakeExchange(openFakeRows(), 100, false)
	f.setRawTx(`{"code":null}`)
	srv := f.server(t)
	defer srv.Close()
	oldAttempts, oldDelay := settlePollAttempts, settlePollDelay
	settlePollAttempts, settlePollDelay = 2, 0
	defer func() { settlePollAttempts, settlePollDelay = oldAttempts, oldDelay }()
	oldCall := callGnokey
	callGnokey = func(cfg config, fn string, args []string) (string, error) {
		return "TX HASH: aGFzaA==\n", errors.New("broadcast tx: timeout")
	}
	defer func() { callGnokey = oldCall }()

	err := cmdSettle(settleArgs(srv.URL))
	if err == nil {
		t.Fatal("null code returned success")
	}
	if !strings.Contains(err.Error(), "outcome unknown") || !strings.Contains(err.Error(), "transaction lookup failed") {
		t.Fatalf("null code outcome was not surfaced: %v", err)
	}
	if strings.Contains(err.Error(), "confirmed in block") {
		t.Fatalf("null code was reported as confirmed: %v", err)
	}
}
