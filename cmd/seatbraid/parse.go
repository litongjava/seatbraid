package main

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

const formatVersion = "seatbraid/v1"

type headerRecord struct {
	Version     string
	Host        string
	Slug        string
	Title       string
	CloseHeight int64
	SeatCount   int
	Settled     bool
	RoundCount  int
}

type seatRecord struct {
	Version  string
	ID       int
	Holder   string
	Label    string
	Choices  string
	Revision uint32
	Assigned int
	Round    int
}

const bech32Charset = "qpzry9x8gf2tvdw0s3jn54khce6mua7l"

func bech32Polymod(values []byte) uint32 {
	generator := [5]uint32{0x3b6a57b2, 0x26508e6d, 0x1ea119fa, 0x3d4233dd, 0x2a1462b3}
	chk := uint32(1)
	for _, v := range values {
		top := chk >> 25
		chk = (chk&0x1ffffff)<<5 ^ uint32(v)
		for i := 0; i < 5; i++ {
			if (top>>uint(i))&1 == 1 {
				chk ^= generator[i]
			}
		}
	}
	return chk
}

// decodeBech32Address decodes the exact canonical lowercase bech32 spelling
// of a 20-byte g1 address. It rejects uppercase and mixed-case variants even
// though the VM decoder accepts all-uppercase input.
func decodeBech32Address(s string) ([]byte, bool) {
	if len(s) != 40 {
		return nil, false
	}
	if s != strings.ToLower(s) {
		return nil, false
	}
	sep := strings.LastIndexByte(s, '1')
	if sep != 1 || sep+7 > len(s) || s[:sep] != "g" {
		return nil, false
	}
	data := make([]byte, len(s)-sep-1)
	for i := sep + 1; i < len(s); i++ {
		v := strings.IndexByte(bech32Charset, s[i])
		if v < 0 {
			return nil, false
		}
		data[i-sep-1] = byte(v)
	}
	values := make([]byte, 0, 1+1+len(data))
	values = append(values, 'g'>>5, 0, 'g'&31)
	values = append(values, data...)
	if bech32Polymod(values) != 1 {
		return nil, false
	}
	payload := data[:len(data)-6]
	out := make([]byte, 0, 20)
	acc := uint32(0)
	bits := 0
	for _, v := range payload {
		acc = (acc << 5) | uint32(v)
		bits += 5
		for bits >= 8 {
			bits -= 8
			out = append(out, byte(acc>>uint(bits)))
		}
		acc &= (1 << uint(bits)) - 1
	}
	if bits != 0 || len(out) != 20 {
		return nil, false
	}
	return out, true
}

func isBech32Address(s string) bool {
	_, ok := decodeBech32Address(s)
	return ok
}

func isZeroAddress(buf []byte) bool {
	for _, b := range buf {
		if b != 0 {
			return false
		}
	}
	return true
}

// isUsableAddress requires a canonical lowercase, checksummed, nonzero address.
func isUsableAddress(s string) bool {
	buf, ok := decodeBech32Address(s)
	return ok && !isZeroAddress(buf)
}

func validSlug(s string) bool {
	if len(s) < 1 || len(s) > 32 {
		return false
	}
	alnum := func(c byte) bool {
		return (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !alnum(c) && c != '-' {
			return false
		}
	}
	return alnum(s[0]) && alnum(s[len(s)-1])
}

func parseHeader(s string) (headerRecord, error) {
	fields := strings.Split(s, "|")
	if len(fields) != 8 {
		return headerRecord{}, fmt.Errorf("header has %d fields, want 8", len(fields))
	}
	var h headerRecord
	h.Version = fields[0]
	if h.Version != formatVersion {
		return h, fmt.Errorf("unsupported header version %q", h.Version)
	}
	h.Host = fields[1]
	if !isUsableAddress(h.Host) {
		return h, fmt.Errorf("invalid host address %q", h.Host)
	}
	h.Slug = fields[2]
	if !validSlug(h.Slug) {
		return h, fmt.Errorf("invalid slug %q", h.Slug)
	}
	h.Title = fields[3]
	if !validText(h.Title, 64) {
		return h, fmt.Errorf("invalid title %q", h.Title)
	}
	closeHeight, err := strconv.ParseInt(fields[4], 10, 64)
	if err != nil {
		return h, fmt.Errorf("close height: %w", err)
	}
	if closeHeight <= 0 {
		return h, fmt.Errorf("close height %d is not positive", closeHeight)
	}
	h.CloseHeight = closeHeight
	seatCount, err := strconv.Atoi(fields[5])
	if err != nil {
		return h, fmt.Errorf("seat count: %w", err)
	}
	if seatCount < 2 || seatCount > maxSeats {
		return h, fmt.Errorf("seat count %d out of range", seatCount)
	}
	h.SeatCount = seatCount
	switch fields[6] {
	case "true":
		h.Settled = true
	case "false":
		h.Settled = false
	default:
		return h, fmt.Errorf("settled %q is not a boolean", fields[6])
	}
	roundCount, err := strconv.Atoi(fields[7])
	if err != nil {
		return h, fmt.Errorf("round count: %w", err)
	}
	if roundCount < 0 || roundCount > maxRounds {
		return h, fmt.Errorf("round count %d out of range", roundCount)
	}
	h.RoundCount = roundCount
	return h, nil
}

func parseSeatRow(s string) (seatRecord, error) {
	fields := strings.Split(s, "|")
	if len(fields) != 8 {
		return seatRecord{}, fmt.Errorf("seat row has %d fields, want 8", len(fields))
	}
	var r seatRecord
	r.Version = fields[0]
	if r.Version != formatVersion {
		return r, fmt.Errorf("unsupported seat row version %q", r.Version)
	}
	id, err := strconv.Atoi(fields[1])
	if err != nil {
		return r, fmt.Errorf("seat ID: %w", err)
	}
	if id < 1 || id > maxSeats {
		return r, fmt.Errorf("seat ID %d out of range", id)
	}
	r.ID = id
	r.Holder = fields[2]
	if !isUsableAddress(r.Holder) {
		return r, fmt.Errorf("invalid holder address %q", r.Holder)
	}
	r.Label = fields[3]
	if !validText(r.Label, 32) {
		return r, fmt.Errorf("invalid seat label %q", r.Label)
	}
	r.Choices = fields[4]
	rev, err := strconv.ParseUint(fields[5], 10, 32)
	if err != nil {
		return r, fmt.Errorf("revision: %w", err)
	}
	r.Revision = uint32(rev)
	assigned, err := strconv.Atoi(fields[6])
	if err != nil {
		return r, fmt.Errorf("assigned seat: %w", err)
	}
	if assigned < 0 || assigned > maxSeats {
		return r, fmt.Errorf("assigned seat %d out of range", assigned)
	}
	r.Assigned = assigned
	round, err := strconv.Atoi(fields[7])
	if err != nil {
		return r, fmt.Errorf("round: %w", err)
	}
	if round < 0 || round > maxRounds {
		return r, fmt.Errorf("round %d out of range", round)
	}
	r.Round = round
	return r, nil
}

func parseChoiceIDs(s string, own, seatCount int) ([]int, error) {
	if s == "" {
		return nil, nil
	}
	parts := strings.Split(s, ",")
	if len(parts) > maxChoices {
		return nil, fmt.Errorf("too many choices")
	}
	out := make([]int, 0, len(parts))
	seen := make(map[int]bool, len(parts))
	for _, part := range parts {
		if len(part) < 1 || len(part) > 2 {
			return nil, fmt.Errorf("choice %q is not a canonical seat ID", part)
		}
		if len(part) > 1 && part[0] == '0' {
			return nil, fmt.Errorf("choice %q has a leading zero", part)
		}
		for i := 0; i < len(part); i++ {
			if part[i] < '0' || part[i] > '9' {
				return nil, fmt.Errorf("choice %q must contain digits only", part)
			}
		}
		v, err := strconv.Atoi(part)
		if err != nil {
			return nil, fmt.Errorf("choice %q: %w", part, err)
		}
		if v < 1 || v > seatCount {
			return nil, fmt.Errorf("choice %d out of range", v)
		}
		if v == own {
			return nil, fmt.Errorf("own seat %d cannot be a choice", own)
		}
		if seen[v] {
			return nil, fmt.Errorf("choice %d repeated", v)
		}
		seen[v] = true
		out = append(out, v)
	}
	return out, nil
}

func formatChoiceIDs(ids []int) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.Itoa(id)
	}
	return strings.Join(parts, ",")
}

// realmPathForms lists the exact spellings accepted for a configured realm:
// the package path itself, its absolute-path form, and the corresponding
// gnoweb path with or without the gno.land domain. It never strips a
// repeated prefix, so nested or reordered prefixes cannot compare equal.
func realmPathForms(realm string) []string {
	r := strings.TrimSpace(realm)
	r = strings.TrimPrefix(r, "/")
	if r == "" {
		return nil
	}
	forms := make([]string, 0, 4)
	add := func(form string) {
		for _, existing := range forms {
			if existing == form {
				return
			}
		}
		forms = append(forms, form)
	}
	if strings.HasPrefix(r, "gno.land/") {
		add(r)
		add("/" + r)
		relative := strings.TrimPrefix(r, "gno.land/")
		add(relative)
		add("/" + relative)
	} else {
		add("gno.land/" + r)
		add("/gno.land/" + r)
		add(r)
		add("/" + r)
	}
	return forms
}

func checkLinkRealm(prefix, realm string) error {
	p := strings.TrimSpace(prefix)
	if strings.Contains(p, "://") {
		u, err := url.Parse(p)
		if err != nil {
			return fmt.Errorf("invalid exchange link realm %q: %w", prefix, err)
		}
		p = u.Path
	}
	for _, form := range realmPathForms(realm) {
		if p == form {
			return nil
		}
	}
	return fmt.Errorf("exchange link realm %q does not match configured realm %q", prefix, realm)
}

// parseExchangeLink accepts a gnoweb URL, a package path link, a bare
// ":b/<host>/<slug>" route, or a bare "<host>/<slug>" pair. A full link's
// realm prefix must match the configured realm. A trailing "/receipt" is
// ignored.
func parseExchangeLink(link, realm string) (host, slug string, err error) {
	s := strings.TrimSpace(link)
	if i := strings.Index(s, ":b/"); i >= 0 {
		if prefix := strings.TrimSpace(s[:i]); prefix != "" {
			if err := checkLinkRealm(prefix, realm); err != nil {
				return "", "", err
			}
		}
		s = s[i+3:]
	}
	s = strings.TrimSuffix(s, "/")
	parts := strings.Split(s, "/")
	if len(parts) == 3 && parts[2] == "receipt" {
		parts = parts[:2]
	}
	if len(parts) != 2 {
		return "", "", fmt.Errorf("exchange link must contain :b/<host>/<slug>")
	}
	host, slug = parts[0], parts[1]
	if !isUsableAddress(host) {
		return "", "", fmt.Errorf("invalid host address %q", host)
	}
	if !validSlug(slug) {
		return "", "", fmt.Errorf("invalid slug %q", slug)
	}
	return host, slug, nil
}

func shortAddress(s string) string {
	if len(s) <= 16 {
		return s
	}
	return s[:10] + "..." + s[len(s)-4:]
}
