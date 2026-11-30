package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	testHost = "g1wymu47drhr0kuq2098m792lytgtj2nyx77yrsm"
	testAda  = "g1sp8v98h2gadm5jggtzz9w5ksexqn68ympsd68h"
	testBo   = "g1juz2yxmdsa6audkp6ep9vfv80c8p5u76e03vvh"
	testCy   = "g1dmt3sa5ucvecxuhf3j6ne5r0e3z4x7h6c03xc0"
	testDan  = "g1akeqsvhucjt8gf5yupyzjxsjd29wv8fayng37c"

	testZeroAddress = "g1qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqluuxe"
)

func TestAddressCanonicality(t *testing.T) {
	for _, addr := range []string{testHost, testAda, testBo, testCy, testDan} {
		if !isBech32Address(addr) || !isUsableAddress(addr) {
			t.Fatalf("valid address %q rejected", addr)
		}
	}
	if !isBech32Address(testZeroAddress) {
		t.Fatal("canonical zero address does not decode")
	}
	if isUsableAddress(testZeroAddress) {
		t.Fatal("zero address accepted as usable")
	}
	bad := []string{
		"",
		strings.ToUpper(testAda),
		"G1" + testAda[2:],
		"g1qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqq96332f",
		testAda[:39] + "x",
	}
	for _, addr := range bad {
		if isBech32Address(addr) {
			t.Fatalf("non-canonical address %q accepted", addr)
		}
	}
}

func TestParseHeader(t *testing.T) {
	h, err := parseHeader("seatbraid/v1|" + testHost + "|print-fair|Print Fair|130|4|true|1")
	if err != nil {
		t.Fatal(err)
	}
	if h.Version != formatVersion || h.Host != testHost || h.Slug != "print-fair" || h.Title != "Print Fair" ||
		h.CloseHeight != 130 || h.SeatCount != 4 || !h.Settled || h.RoundCount != 1 {
		t.Fatalf("header = %+v", h)
	}
	bad := []string{
		"",
		"seatbraid/v1|x|print-fair|Print Fair|130|4|true|1",
		"seatbraid/v2|" + testHost + "|print-fair|Print Fair|130|4|true|1",
		"seatbraid/v1|" + testHost + "|BadSlug|Print Fair|130|4|true|1",
		"seatbraid/v1|" + testHost + "|print-fair||130|4|true|1",
		"seatbraid/v1|" + testHost + "|print-fair|Print Fair|x|4|true|1",
		"seatbraid/v1|" + testHost + "|print-fair|Print Fair|130|13|true|1",
		"seatbraid/v1|" + testHost + "|print-fair|Print Fair|130|4|yes|1",
		"seatbraid/v1|" + testHost + "|print-fair|Print Fair|130|4|true|13",
		"seatbraid/v1|" + testHost + "|print-fair|Print @ Fair|130|4|true|1",
		"seatbraid/v1|" + testHost + "|print-fair|Print Fair|0|4|true|1",
		"seatbraid/v1|" + strings.ToUpper(testHost) + "|print-fair|Print Fair|130|4|true|1",
		"seatbraid/v1|" + testZeroAddress + "|print-fair|Print Fair|130|4|true|1",
	}
	for _, s := range bad {
		if _, err := parseHeader(s); err == nil {
			t.Fatalf("parsed invalid header %q", s)
		}
	}
}

func TestParseSeatRow(t *testing.T) {
	r, err := parseSeatRow("seatbraid/v1|1|" + testAda + "|Printmaking|2,3|1|2|1")
	if err != nil {
		t.Fatal(err)
	}
	if r.ID != 1 || r.Holder != testAda || r.Label != "Printmaking" || r.Choices != "2,3" ||
		r.Revision != 1 || r.Assigned != 2 || r.Round != 1 {
		t.Fatalf("row = %+v", r)
	}
	bad := []string{
		"",
		"seatbraid/v1|0|" + testAda + "|Printmaking|2,3|1|2|1",
		"seatbraid/v1|1|x|Printmaking|2,3|1|2|1",
		"seatbraid/v1|1|" + testAda + "||2,3|1|2|1",
		"seatbraid/v1|1|" + testAda + "|Print@making|2,3|1|2|1",
		"seatbraid/v1|1|" + strings.ToUpper(testAda) + "|Printmaking|2,3|1|2|1",
		"seatbraid/v1|1|" + testZeroAddress + "|Printmaking|2,3|1|2|1",
		"seatbraid/v1|1|" + testAda + "|Printmaking|2,3|-1|2|1",
		"seatbraid/v1|1|" + testAda + "|Printmaking|2,3|1|13|1",
		"seatbraid/v1|1|" + testAda + "|Printmaking|2,3|1|2|13",
	}
	for _, s := range bad {
		if _, err := parseSeatRow(s); err == nil {
			t.Fatalf("parsed invalid row %q", s)
		}
	}
}

func TestParseChoiceIDs(t *testing.T) {
	ids, err := parseChoiceIDs("2,3", 1, 4)
	if err != nil || len(ids) != 2 || ids[0] != 2 || ids[1] != 3 {
		t.Fatalf("ids = %v err = %v", ids, err)
	}
	ids, err = parseChoiceIDs("", 1, 4)
	if err != nil || len(ids) != 0 {
		t.Fatalf("empty ids = %v err = %v", ids, err)
	}
	bad := []string{"1", "0", "5", "2,2", "02", " 2", "2,", "2,3,4,5,6,7,8,9,10,11,12,2", "+1", "-1", "2,+3", "1.0"}
	for _, s := range bad {
		if _, err := parseChoiceIDs(s, 1, 4); err == nil {
			t.Fatalf("parsed invalid choices %q", s)
		}
	}
}

func TestParseExchangeLink(t *testing.T) {
	realm := defaultRealm
	forms := []string{
		":b/" + testHost + "/print-fair",
		realm + ":b/" + testHost + "/print-fair",
		"/" + realm + ":b/" + testHost + "/print-fair",
		"http://localhost:8888/" + realmURLPath(realm) + ":b/" + testHost + "/print-fair",
		"http://localhost:8888/" + realm + ":b/" + testHost + "/print-fair",
		"http://localhost:8888/" + realmURLPath(realm) + ":b/" + testHost + "/print-fair/receipt",
		realmURLPath(realm) + ":b/" + testHost + "/print-fair",
		"/" + realmURLPath(realm) + ":b/" + testHost + "/print-fair",
		testHost + "/print-fair",
	}
	for _, form := range forms {
		host, slug, err := parseExchangeLink(form, realm)
		if err != nil {
			t.Fatalf("%q: %v", form, err)
		}
		if host != testHost || slug != "print-fair" {
			t.Fatalf("%q -> %s %s", form, host, slug)
		}
	}
	bad := []string{
		"",
		"print-fair",
		":b/bad/print-fair",
		":b/" + testHost + "/BadSlug",
		":b/" + testHost + "/print-fair/extra",
		"gno.land/r/other/seatbraid/v1:b/" + testHost + "/print-fair",
		strings.ToUpper(realm) + ":b/" + testHost + "/print-fair",
		":b/" + testZeroAddress + "/print-fair",
		// Nested or repeated prefixes must not normalize to the configured
		// realm. These spellings all collapsed to the same path under the old
		// repeated-stripping comparison.
		"http://localhost:8888/r/" + realm + ":b/" + testHost + "/print-fair",
		"r/" + realm + ":b/" + testHost + "/print-fair",
		"gno.land/" + realm + ":b/" + testHost + "/print-fair",
		"r/" + realmURLPath(realm) + ":b/" + testHost + "/print-fair",
		"gno.land/r/r/" + realmURLPath(realm) + ":b/" + testHost + "/print-fair",
	}
	for _, form := range bad {
		if _, _, err := parseExchangeLink(form, realm); err == nil {
			t.Fatalf("parsed invalid link %q", form)
		}
	}
}

func TestReadRoster(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "roster.csv")
	text := testAda + ",Printmaking\n" + testBo + ",Ceramics\n"
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	roster, seats, err := readRoster(path)
	if err != nil {
		t.Fatal(err)
	}
	if roster != strings.TrimRight(text, "\r\n") || len(seats) != 2 || seats[0].Label != "Printmaking" {
		t.Fatalf("roster = %q seats = %+v", roster, seats)
	}

	bad := []string{
		testAda + ",Printmaking\n" + testAda + ",Ceramics\n",
		testAda + ",Printmaking\n" + testBo + ",Printmaking\n",
		"bad,Printmaking\n" + testBo + ",Ceramics\n",
		testAda + ",Print|making\n" + testBo + ",Ceramics\n",
		testAda + ",Printmaking\n",
		" " + testAda + ",Printmaking\n" + testBo + ",Ceramics\n",
		strings.ToUpper(testAda) + ",Printmaking\n" + testBo + ",Ceramics\n",
		testZeroAddress + ",Printmaking\n" + testBo + ",Ceramics\n",
	}
	for i, body := range bad {
		p := filepath.Join(dir, "bad"+string(rune('0'+i))+".csv")
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, _, err := readRoster(p); err == nil {
			t.Fatalf("case %d parsed invalid roster", i)
		}
	}
	huge := filepath.Join(dir, "huge.csv")
	if err := os.WriteFile(huge, []byte(strings.Repeat("a", 200000)), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readRoster(huge); err == nil {
		t.Fatal("oversized roster was accepted")
	}
}

func TestSlugAndTitleHelpers(t *testing.T) {
	if got := deriveSlug("fixtures/print-fair/roster.csv"); got != "print-fair" {
		t.Fatalf("slug = %q", got)
	}
	if got := titleFromSlug("print-fair"); got != "Print Fair" {
		t.Fatalf("title = %q", got)
	}
	if !validText("Print Fair", 64) || validText("Print | Fair", 64) || validText(" Print", 64) {
		t.Fatal("validText mismatch")
	}
}

func TestWebLink(t *testing.T) {
	cfg := config{Realm: defaultRealm, Web: "http://127.0.0.1:8888"}
	got := webLink(cfg, testHost, "print-fair")
	want := "http://127.0.0.1:8888/r/g12t0hcr7xvwmjvx4v6m2r54zs2rvpnv7m0wd784/seatbraid/v1:b/" + testHost + "/print-fair"
	if got != want {
		t.Fatalf("webLink = %q, want %q", got, want)
	}
	if got := realmURLPath("r/demo/counter"); got != "r/demo/counter" {
		t.Fatalf("realmURLPath = %q", got)
	}
}

func TestVerifyAllocation(t *testing.T) {
	header := headerRecord{
		Version: formatVersion, Host: testHost, Slug: "print-fair", Title: "Print Fair",
		CloseHeight: 130, SeatCount: 4, Settled: true, RoundCount: 1,
	}
	rows := []seatRecord{
		{Version: formatVersion, ID: 1, Holder: testAda, Label: "Printmaking", Choices: "2,3", Revision: 1, Assigned: 2, Round: 1},
		{Version: formatVersion, ID: 2, Holder: testBo, Label: "Ceramics", Choices: "3", Revision: 1, Assigned: 3, Round: 1},
		{Version: formatVersion, ID: 3, Holder: testCy, Label: "Bookbinding", Choices: "1", Revision: 1, Assigned: 1, Round: 1},
		{Version: formatVersion, ID: 4, Holder: testDan, Label: "Photography", Choices: "", Revision: 0, Assigned: 4, Round: 1},
	}
	res, moved, err := verifyAllocation(header, rows, 130)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.rounds) != 1 || moved != 3 {
		t.Fatalf("rounds = %d moved = %d", len(res.rounds), moved)
	}

	modified := append([]seatRecord(nil), rows...)
	modified[2].Assigned = 4
	if _, _, err := verifyAllocation(header, modified, 130); err == nil {
		t.Fatal("modified receipt passed verification")
	}

	differentLabels := append([]seatRecord(nil), rows...)
	differentLabels[3].Label = "Printmaking"
	if _, _, err := verifyAllocation(header, differentLabels, 130); err == nil {
		t.Fatal("duplicate label passed verification")
	}

	missingRow := append([]seatRecord(nil), rows[:3]...)
	missingRow[2].ID = 4
	if _, _, err := verifyAllocation(header, missingRow, 130); err == nil {
		t.Fatal("missing seat row passed verification")
	}
}

func TestVerifyAllocationRejectsImpossiblePhaseAndRevision(t *testing.T) {
	header := headerRecord{
		Version: formatVersion, Host: testHost, Slug: "print-fair", Title: "Print Fair",
		CloseHeight: 130, SeatCount: 4, Settled: true, RoundCount: 1,
	}
	rows := []seatRecord{
		{Version: formatVersion, ID: 1, Holder: testAda, Label: "Printmaking", Choices: "2,3", Revision: 1, Assigned: 2, Round: 1},
		{Version: formatVersion, ID: 2, Holder: testBo, Label: "Ceramics", Choices: "3", Revision: 1, Assigned: 3, Round: 1},
		{Version: formatVersion, ID: 3, Holder: testCy, Label: "Bookbinding", Choices: "1", Revision: 1, Assigned: 1, Round: 1},
		{Version: formatVersion, ID: 4, Holder: testDan, Label: "Photography", Choices: "", Revision: 0, Assigned: 4, Round: 1},
	}
	if _, _, err := verifyAllocation(header, rows, 129); err == nil || !strings.Contains(err.Error(), "before close height") {
		t.Fatalf("early settled snapshot error = %v", err)
	}
	if _, _, err := verifyAllocation(header, rows, 130); err != nil {
		t.Fatalf("boundary snapshot rejected: %v", err)
	}

	revisionZero := append([]seatRecord(nil), rows...)
	revisionZero[0].Revision = 0
	if _, _, err := verifyAllocation(header, revisionZero, 130); err == nil || !strings.Contains(err.Error(), "revision 0") {
		t.Fatalf("nonempty ranking at revision 0 error = %v", err)
	}

	abstainHeader := headerRecord{
		Version: formatVersion, Host: testHost, Slug: "print-fair", Title: "Print Fair",
		CloseHeight: 10, SeatCount: 2, Settled: true, RoundCount: 1,
	}
	abstainRows := []seatRecord{
		{Version: formatVersion, ID: 1, Holder: testAda, Label: "Printmaking", Choices: "", Revision: 0, Assigned: 1, Round: 1},
		{Version: formatVersion, ID: 2, Holder: testBo, Label: "Ceramics", Choices: "", Revision: 0, Assigned: 2, Round: 1},
	}
	if _, _, err := verifyAllocation(abstainHeader, abstainRows, 10); err != nil {
		t.Fatalf("cleared ranking at revision 0 rejected: %v", err)
	}
}
