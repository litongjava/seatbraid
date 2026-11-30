// Package seatbraid is a consent-preserving workshop seat exchange realm.
//
// An organizer opens one exchange with a fixed roster. Each attendee may rank
// the other seats they would accept in place of their own. After the deadline,
// anyone can settle the exchange. The realm runs top trading cycles, validates
// the permutation and consent conditions, commits the receipt atomically, and
// emits one event per state change.
package seatbraid

import (
	"chain"
	"chain/runtime"
	"chain/runtime/unsafe"
	"strings"

	"gno.land/p/g12t0hcr7xvwmjvx4v6m2r54zs2rvpnv7m0wd784/seatmatch/v1"
	"gno.land/p/nt/avl/v0"
	"gno.land/p/nt/ufmt/v0"
)

const (
	// FormatVersion prefixes every chain-facing value string.
	FormatVersion = "seatbraid/v1"
	// RealmPath is the deployed realm path used by native links.
	RealmPath = "gno.land/r/g12t0hcr7xvwmjvx4v6m2r54zs2rvpnv7m0wd784/seatbraid/v1"
	// RealmURLPath is the gnoweb path below the /r/ prefix.
	RealmURLPath = "g12t0hcr7xvwmjvx4v6m2r54zs2rvpnv7m0wd784/seatbraid/v1"

	MinSeats     = 2
	MaxSeats     = 12
	MaxSlugLen   = 32
	MaxTitleLen  = 64
	MaxLabelLen  = 32
	MaxRosterLen = 1024
	MaxRankLen   = 32

	MinCloseWindow = int64(20)
	MaxCloseWindow = int64(10000)

	PageSize = 10

	// zeroAddress is the canonical bech32 encoding of 20 zero bytes.
	zeroAddress = "g1qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqluuxe"

	maxUint32 = uint32(4294967295)
)

type cycle struct {
	Count uint8
	Seats [seatmatch.MaxSeats]uint8
}

type round struct {
	CycleCount uint8
	Cycles     [seatmatch.MaxSeats]cycle
}

type seat struct {
	Holder      address
	Label       string
	Choices     [seatmatch.MaxChoices]uint8
	ChoiceCount uint8
	Revision    uint32
	Assigned    uint8
	Round       uint8
}

type exchange struct {
	Host        address
	Slug        string
	Title       string
	CloseHeight int64
	SeatCount   uint8
	Settled     bool
	RoundCount  uint8
	Rounds      [seatmatch.MaxRounds]round
	Seats       [seatmatch.MaxSeats]seat
}

// exchanges is the only persistent directory. Keys are "<host>/<slug>".
var exchanges = avl.NewTree()

func exchangeKey(host address, slug string) string {
	return host.String() + "/" + slug
}

// canonicalAddress requires the exact lowercase bech32 spelling of a valid,
// nonzero 20-byte address. The VM decoder accepts all-uppercase input, so a
// stored spelling could otherwise differ from the account's canonical
// rendering and defeat duplicate detection.
func canonicalAddress(a address, field string) address {
	text := a.String()
	if len(text) != 40 {
		panic(field + " must be a 40-byte bech32 g1 address")
	}
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c >= 'A' && c <= 'Z' {
			panic(field + " must use canonical lowercase bech32")
		}
	}
	if !a.IsValid() {
		panic(field + " is not a valid bech32 address")
	}
	if text == zeroAddress {
		panic(field + " must not be the zero address")
	}
	return a
}

// assertActor checks the caller shape and coin envelope after the public
// entry point has called runtime.AssertOriginCall directly. The direct call is
// required because the VM counts call boundaries to distinguish a direct
// MsgCall from a forwarded call.
func assertActor(cur realm, op string) address {
	prev := cur.Previous()
	if !prev.IsUserCall() {
		panic(op + ": direct user call required")
	}
	if len(unsafe.OriginSend()) != 0 {
		panic(op + ": attached coins are not accepted")
	}
	return prev.Address()
}

func isAlnum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func isLowerAlnum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
}

func slugOK(slug string) bool {
	if len(slug) < 1 || len(slug) > MaxSlugLen {
		return false
	}
	for i := 0; i < len(slug); i++ {
		c := slug[i]
		if !isLowerAlnum(c) && c != '-' {
			return false
		}
	}
	return isLowerAlnum(slug[0]) && isLowerAlnum(slug[len(slug)-1])
}

func validateSlug(slug string) {
	if !slugOK(slug) {
		panic("slug must be 1-32 lowercase letters, digits, and hyphens, starting and ending with a letter or digit")
	}
}

// validateText accepts a conservative plain-text allowlist: ASCII letters,
// digits, space, hyphen, period, and apostrophe. It rejects markdown-active
// punctuation, delimiters, control bytes, and leading/trailing spaces.
func validateText(value string, maxLen int, field string) {
	if len(value) < 1 || len(value) > maxLen {
		panic(field + " length out of range")
	}
	if value[0] == ' ' || value[len(value)-1] == ' ' {
		panic(field + " must not start or end with a space")
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		ok := isAlnum(c) || c == ' ' || c == '-' || c == '.' || c == '\''
		if !ok {
			panic(field + " contains a disallowed character")
		}
	}
}

func validateTitle(title string) {
	validateText(title, MaxTitleLen, "title")
}

func validateLabel(label string) {
	validateText(label, MaxLabelLen, "label")
}

// parseRoster parses one "address,label" pair per line. It validates the whole
// roster before returning a new exchange value; the caller inserts only after
// this function succeeds.
func parseRoster(host address, slug, title string, closeHeight int64, roster string) exchange {
	if len(roster) < 1 || len(roster) > MaxRosterLen {
		panic("roster must be 1-1024 bytes")
	}
	if strings.Contains(roster, "\r") {
		panic("roster must use LF line endings")
	}
	lines := strings.Split(roster, "\n")
	if len(lines) < MinSeats || len(lines) > MaxSeats {
		panic("roster must contain 2-12 lines")
	}

	var ex exchange
	ex.Host = host
	ex.Slug = slug
	ex.Title = title
	ex.CloseHeight = closeHeight
	ex.SeatCount = uint8(len(lines))

	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if line == "" {
			panic("roster contains an empty line")
		}
		if strings.Count(line, ",") != 1 {
			panic("roster line must be exactly address,label")
		}
		parts := strings.Split(line, ",")
		addrText := parts[0]
		label := parts[1]
		holder := canonicalAddress(address(addrText), "holder address")
		validateLabel(label)
		for j := 0; j < i; j++ {
			if ex.Seats[j].Holder == holder {
				panic("duplicate holder address")
			}
			if ex.Seats[j].Label == label {
				panic("duplicate seat label")
			}
		}
		ex.Seats[i].Holder = holder
		ex.Seats[i].Label = label
	}
	return ex
}

func mustExchangeKey(key string) exchange {
	value := exchanges.Get(key)
	if value == nil {
		panic("exchange not found")
	}
	return value.(exchange)
}

// Create opens an exchange. The caller becomes host. The complete roster,
// labels, and deadline become immutable at creation.
func Create(cur realm, slug, title string, closeHeight int64, roster string) {
	runtime.AssertOriginCall()
	host := assertActor(cur, "Create")
	create(host, slug, title, closeHeight, roster)
}

func create(host address, slug, title string, closeHeight int64, roster string) {
	host = canonicalAddress(host, "Create: host address")
	validateSlug(slug)
	validateTitle(title)
	now := runtime.ChainHeight()
	if closeHeight <= now {
		panic("Create: close height must be in the future")
	}
	window := closeHeight - now
	if window < MinCloseWindow || window > MaxCloseWindow {
		panic("Create: close height must be 20-10000 blocks ahead")
	}

	key := exchangeKey(host, slug)
	if exchanges.Has(key) {
		panic("Create: exchange already exists")
	}
	ex := parseRoster(host, slug, title, closeHeight, roster)
	exchanges.Set(key, ex)

	chain.Emit("ExchangeOpened",
		"host", host.String(),
		"slug", slug,
		"close_height", ufmt.Sprintf("%d", closeHeight),
		"count", ufmt.Sprintf("%d", ex.SeatCount),
	)
}

// parseChoices parses canonical comma-separated seat IDs, most preferred
// first. Empty input clears all choices. It rejects spaces, leading zeros,
// repeated IDs, unknown IDs, and the holder's own seat.
func parseChoices(input string, ownSeat uint8, seatCount uint8) ([seatmatch.MaxChoices]uint8, uint8) {
	var out [seatmatch.MaxChoices]uint8
	if input == "" {
		return out, 0
	}
	if len(input) > MaxRankLen {
		panic("Rank: ranking input must be at most 32 bytes")
	}
	parts := strings.Split(input, ",")
	if len(parts) > seatmatch.MaxChoices {
		panic("Rank: too many choices")
	}
	for i := 0; i < len(parts); i++ {
		part := parts[i]
		if len(part) < 1 || len(part) > 2 {
			panic("Rank: choice must be a canonical seat ID")
		}
		if len(part) > 1 && part[0] == '0' {
			panic("Rank: choice must not have a leading zero")
		}
		value := 0
		for j := 0; j < len(part); j++ {
			c := part[j]
			if c < '0' || c > '9' {
				panic("Rank: choice must contain digits only")
			}
			value = value*10 + int(c-'0')
		}
		if value < 1 || value > int(seatCount) {
			panic("Rank: choice ID out of range")
		}
		if value == int(ownSeat) {
			panic("Rank: own seat cannot be a choice")
		}
		for j := 0; j < i; j++ {
			if out[j] == uint8(value) {
				panic("Rank: duplicate choice")
			}
		}
		out[i] = uint8(value)
	}
	return out, uint8(len(parts))
}

// Rank replaces one holder's preference list before close. The expected
// revision makes the write compare-and-swap; a stale caller must reload.
func Rank(cur realm, host address, slug string, expectedRevision uint32, choices string) {
	runtime.AssertOriginCall()
	actor := assertActor(cur, "Rank")
	rank(actor, host, slug, expectedRevision, choices)
}

func rank(actor address, host address, slug string, expectedRevision uint32, choices string) {
	validateSlug(slug)
	key := exchangeKey(host, slug)
	ex := mustExchangeKey(key)
	if ex.Settled {
		panic("Rank: exchange already settled")
	}
	if runtime.ChainHeight() >= ex.CloseHeight {
		panic("Rank: exchange is closed")
	}

	idx := -1
	for i := 0; i < int(ex.SeatCount); i++ {
		if ex.Seats[i].Holder == actor {
			idx = i
			break
		}
	}
	if idx < 0 {
		panic("Rank: caller holds no seat in this exchange")
	}
	if ex.Seats[idx].Revision != expectedRevision {
		panic("Rank: stale revision")
	}
	if ex.Seats[idx].Revision == maxUint32 {
		panic("Rank: revision exhausted")
	}

	parsed, count := parseChoices(choices, uint8(idx+1), ex.SeatCount)
	ex.Seats[idx].Choices = parsed
	ex.Seats[idx].ChoiceCount = count
	ex.Seats[idx].Revision++
	exchanges.Set(key, ex)

	chain.Emit("RankingChanged",
		"host", host.String(),
		"slug", slug,
		"seat", ufmt.Sprintf("%d", idx+1),
		"revision", ufmt.Sprintf("%d", ex.Seats[idx].Revision),
	)
}

// Settle computes and commits the allocation after close. It validates the
// permutation and every move's consent before persisting anything. A repeat
// call on a settled exchange is a no-op and emits no second event.
func Settle(cur realm, host address, slug string) {
	runtime.AssertOriginCall()
	assertActor(cur, "Settle")
	settle(host, slug)
}

func settle(host address, slug string) {
	validateSlug(slug)
	key := exchangeKey(host, slug)
	ex := mustExchangeKey(key)
	if ex.Settled {
		return
	}
	if runtime.ChainHeight() < ex.CloseHeight {
		panic("Settle: exchange is still open")
	}

	var in seatmatch.Input
	in.SeatCount = ex.SeatCount
	for i := 0; i < int(ex.SeatCount); i++ {
		in.Choices[i] = ex.Seats[i].Choices
		in.Counts[i] = ex.Seats[i].ChoiceCount
	}
	res := seatmatch.Match(in)

	var seen [seatmatch.MaxSeats + 1]bool
	moved := 0
	for i := 0; i < int(ex.SeatCount); i++ {
		final := res.Final[i]
		if final < 1 || final > ex.SeatCount {
			panic("Settle: assignment out of range")
		}
		if seen[final] {
			panic("Settle: assignment is not a permutation")
		}
		seen[final] = true
		if final != uint8(i+1) {
			consented := false
			for c := 0; c < int(ex.Seats[i].ChoiceCount); c++ {
				if ex.Seats[i].Choices[c] == final {
					consented = true
					break
				}
			}
			if !consented {
				panic("Settle: move without consent")
			}
			moved++
		}
	}
	for s := 1; s <= int(ex.SeatCount); s++ {
		if !seen[s] {
			panic("Settle: seat missing from assignment")
		}
	}

	for i := 0; i < int(ex.SeatCount); i++ {
		ex.Seats[i].Assigned = res.Final[i]
		ex.Seats[i].Round = res.Round[i]
	}
	ex.RoundCount = res.RoundCount
	for r := 0; r < int(res.RoundCount); r++ {
		ex.Rounds[r].CycleCount = res.Rounds[r].CycleCount
		for c := 0; c < int(res.Rounds[r].CycleCount); c++ {
			src := res.Rounds[r].Cycles[c]
			ex.Rounds[r].Cycles[c].Count = src.Count
			for k := 0; k < int(src.Count); k++ {
				ex.Rounds[r].Cycles[c].Seats[k] = src.Seats[k]
			}
		}
	}
	ex.Settled = true
	exchanges.Set(key, ex)

	chain.Emit("ExchangeSettled",
		"host", host.String(),
		"slug", slug,
		"moved", ufmt.Sprintf("%d", moved),
		"rounds", ufmt.Sprintf("%d", ex.RoundCount),
	)
}

func formatChoices(s seat) string {
	var out string
	for i := 0; i < int(s.ChoiceCount); i++ {
		if i > 0 {
			out += ","
		}
		out += ufmt.Sprintf("%d", s.Choices[i])
	}
	return out
}

// Header returns the versioned, single-line exchange record. It is bounded and
// contains no mutable reference. Fields are pipe-delimited; titles, slugs, and
// labels are validated to exclude the delimiter.
func Header(host address, slug string) string {
	validateSlug(slug)
	ex := mustExchangeKey(exchangeKey(host, slug))
	return ufmt.Sprintf("%s|%s|%s|%s|%d|%d|%t|%d",
		FormatVersion,
		ex.Host.String(),
		ex.Slug,
		ex.Title,
		ex.CloseHeight,
		ex.SeatCount,
		ex.Settled,
		ex.RoundCount,
	)
}

// SeatRow returns one versioned, single-line seat record.
func SeatRow(host address, slug string, id uint8) string {
	validateSlug(slug)
	ex := mustExchangeKey(exchangeKey(host, slug))
	if id < 1 || id > ex.SeatCount {
		panic("SeatRow: seat ID out of range")
	}
	s := ex.Seats[int(id)-1]
	return ufmt.Sprintf("%s|%d|%s|%s|%s|%d|%d|%d",
		FormatVersion,
		id,
		s.Holder.String(),
		s.Label,
		formatChoices(s),
		s.Revision,
		s.Assigned,
		s.Round,
	)
}
