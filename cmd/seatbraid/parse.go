package main

import (
	"fmt"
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

func isBech32Address(s string) bool {
	if len(s) != 40 || !strings.HasPrefix(s, "g1") {
		return false
	}
	const charset = "qpzry9x8gf2tvdw0s3jn54khce6mua7l"
	for i := 2; i < len(s); i++ {
		if !strings.ContainsRune(charset, rune(s[i])) {
			return false
		}
	}
	return true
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
	if !isBech32Address(h.Host) {
		return h, fmt.Errorf("invalid host address %q", h.Host)
	}
	h.Slug = fields[2]
	if !validSlug(h.Slug) {
		return h, fmt.Errorf("invalid slug %q", h.Slug)
	}
	h.Title = fields[3]
	if h.Title == "" {
		return h, fmt.Errorf("empty title")
	}
	closeHeight, err := strconv.ParseInt(fields[4], 10, 64)
	if err != nil {
		return h, fmt.Errorf("close height: %w", err)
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
	if !isBech32Address(r.Holder) {
		return r, fmt.Errorf("invalid holder address %q", r.Holder)
	}
	r.Label = fields[3]
	if r.Label == "" {
		return r, fmt.Errorf("empty seat label")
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

// parseExchangeLink accepts a gnoweb URL, a package path link, a bare
// ":b/<host>/<slug>" route, or a bare "<host>/<slug>" pair. A trailing
// "/receipt" is ignored.
func parseExchangeLink(link string) (host, slug string, err error) {
	s := strings.TrimSpace(link)
	if i := strings.Index(s, ":b/"); i >= 0 {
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
	if !isBech32Address(host) {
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
