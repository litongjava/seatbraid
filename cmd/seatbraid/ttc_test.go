package main

import "testing"

func mustMatch(t *testing.T, in ttcInput) ttcResult {
	t.Helper()
	res, err := matchTTC(in)
	if err != nil {
		t.Fatalf("matchTTC: %v", err)
	}
	return res
}

func assertPermutation(t *testing.T, n int, res ttcResult) {
	t.Helper()
	seen := make([]bool, n+1)
	for i := 0; i < n; i++ {
		f := res.final[i]
		if f < 1 || f > n {
			t.Fatalf("seat %d final %d out of range", i+1, f)
		}
		if seen[f] {
			t.Fatalf("seat %d assigned twice", f)
		}
		seen[f] = true
		if res.round[i] < 1 || res.round[i] > maxRounds {
			t.Fatalf("seat %d round %d out of range", i+1, res.round[i])
		}
	}
	for s := 1; s <= n; s++ {
		if !seen[s] {
			t.Fatalf("seat %d unassigned", s)
		}
	}
}

func TestTTCPrintFair(t *testing.T) {
	res := mustMatch(t, ttcInput{
		seatCount: 4,
		choices:   [][]int{{2, 3}, {3}, {1}, {}},
	})
	assertPermutation(t, 4, res)
	wantFinal := []int{2, 3, 1, 4}
	wantRound := []int{1, 1, 1, 1}
	for i := 0; i < 4; i++ {
		if res.final[i] != wantFinal[i] || res.round[i] != wantRound[i] {
			t.Fatalf("final = %v round = %v", res.final, res.round)
		}
	}
	if len(res.rounds) != 1 || len(res.rounds[0].cycles) != 2 {
		t.Fatalf("rounds = %d cycles = %d", len(res.rounds), len(res.rounds[0].cycles))
	}
	if got := res.rounds[0].cycles[0].seats; len(got) != 3 || got[0] != 1 || got[1] != 2 || got[2] != 3 {
		t.Fatalf("first cycle = %v", got)
	}
	if got := res.rounds[0].cycles[1].seats; len(got) != 1 || got[0] != 4 {
		t.Fatalf("second cycle = %v", got)
	}
}

func TestTTCAbstention(t *testing.T) {
	res := mustMatch(t, ttcInput{seatCount: 2, choices: [][]int{{}, {}}})
	assertPermutation(t, 2, res)
	if res.final[0] != 1 || res.final[1] != 2 || len(res.rounds) != 1 {
		t.Fatalf("result = %+v", res)
	}
}

func TestTTCTwoWay(t *testing.T) {
	res := mustMatch(t, ttcInput{seatCount: 2, choices: [][]int{{2}, {1}}})
	assertPermutation(t, 2, res)
	if res.final[0] != 2 || res.final[1] != 1 {
		t.Fatalf("final = %v", res.final)
	}
}

func TestTTCDisjointCycles(t *testing.T) {
	res := mustMatch(t, ttcInput{
		seatCount: 4,
		choices:   [][]int{{2}, {1}, {4}, {3}},
	})
	assertPermutation(t, 4, res)
	if res.final[0] != 2 || res.final[1] != 1 || res.final[2] != 4 || res.final[3] != 3 {
		t.Fatalf("final = %v", res.final)
	}
	if len(res.rounds[0].cycles) != 2 {
		t.Fatalf("cycles = %d", len(res.rounds[0].cycles))
	}
}

func TestTTCCompetition(t *testing.T) {
	res := mustMatch(t, ttcInput{
		seatCount: 3,
		choices:   [][]int{{2}, {1}, {1}},
	})
	assertPermutation(t, 3, res)
	if res.final[0] != 2 || res.final[1] != 1 || res.final[2] != 3 {
		t.Fatalf("final = %v", res.final)
	}
	if res.round[2] != 2 {
		t.Fatalf("round = %v", res.round)
	}
}

func TestTTCFallbackChain(t *testing.T) {
	res := mustMatch(t, ttcInput{
		seatCount: 4,
		choices:   [][]int{{}, {1}, {2}, {3}},
	})
	assertPermutation(t, 4, res)
	if res.final[0] != 1 || res.final[1] != 2 || res.final[2] != 3 || res.final[3] != 4 {
		t.Fatalf("final = %v", res.final)
	}
	if res.round[0] != 1 || res.round[1] != 2 || res.round[2] != 3 || res.round[3] != 4 {
		t.Fatalf("round = %v", res.round)
	}
}

func TestTTCTwelveSeatCycle(t *testing.T) {
	choices := make([][]int, 12)
	for i := 0; i < 12; i++ {
		choices[i] = []int{(i+1)%12 + 1}
	}
	res := mustMatch(t, ttcInput{seatCount: 12, choices: choices})
	assertPermutation(t, 12, res)
	if len(res.rounds) != 1 || len(res.rounds[0].cycles) != 1 || len(res.rounds[0].cycles[0].seats) != 12 {
		t.Fatalf("rounds = %+v", res.rounds)
	}
	for i := 0; i < 12; i++ {
		if res.final[i] != (i+1)%12+1 {
			t.Fatalf("final = %v", res.final)
		}
	}
}

func TestTTCTwelveRoundElimination(t *testing.T) {
	choices := make([][]int, 12)
	for i := 1; i < 12; i++ {
		choices[i] = []int{i}
	}
	res := mustMatch(t, ttcInput{seatCount: 12, choices: choices})
	assertPermutation(t, 12, res)
	if len(res.rounds) != 12 {
		t.Fatalf("rounds = %d", len(res.rounds))
	}
	for i := 0; i < 12; i++ {
		if res.final[i] != i+1 || res.round[i] != i+1 {
			t.Fatalf("final = %v round = %v", res.final, res.round)
		}
	}
}

func TestTTCRejectsInvalidInput(t *testing.T) {
	cases := []ttcInput{
		{seatCount: 1, choices: [][]int{{}}},
		{seatCount: 2, choices: [][]int{{1}, {1}}},
		{seatCount: 2, choices: [][]int{{3}, {1}}},
		{seatCount: 2, choices: [][]int{{2, 2}, {1}}},
		{seatCount: 2, choices: [][]int{{}, {}}},
	}
	// Last case is valid; remove it from the invalid list.
	cases = cases[:4]
	for i, in := range cases {
		if _, err := matchTTC(in); err == nil {
			t.Fatalf("case %d did not error", i)
		}
	}
}

var fourSeatPatterns = [16][3]int{
	{0, 0, 0},
	{1, 0, 0},
	{2, 0, 0},
	{3, 0, 0},
	{1, 2, 0},
	{1, 3, 0},
	{2, 1, 0},
	{2, 3, 0},
	{3, 1, 0},
	{3, 2, 0},
	{1, 2, 3},
	{1, 3, 2},
	{2, 1, 3},
	{2, 3, 1},
	{3, 1, 2},
	{3, 2, 1},
}

var fourSeatPatternCounts = [16]int{0, 1, 1, 1, 2, 2, 2, 2, 2, 2, 3, 3, 3, 3, 3, 3}

func fillFourSeatChoices(seat, code int) []int {
	var others []int
	for s := 1; s <= 4; s++ {
		if s != seat {
			others = append(others, s)
		}
	}
	count := fourSeatPatternCounts[code]
	out := make([]int, count)
	for i := 0; i < count; i++ {
		out[i] = others[fourSeatPatterns[code][i]-1]
	}
	return out
}

// TestTTCFourSeatExhaustive walks all 16^4 = 65,536 four-seat preference
// profiles. The final digest is the one printed by the Gno package's
// TestFourSeatExhaustiveDigest, so this proves the two implementations agree
// on every profile.
func TestTTCFourSeatExhaustive(t *testing.T) {
	h := uint64(7)
	profiles := 0
	maxRound := 0
	for c0 := 0; c0 < 16; c0++ {
		for c1 := 0; c1 < 16; c1++ {
			for c2 := 0; c2 < 16; c2++ {
				for c3 := 0; c3 < 16; c3++ {
					in := ttcInput{
						seatCount: 4,
						choices: [][]int{
							fillFourSeatChoices(1, c0),
							fillFourSeatChoices(2, c1),
							fillFourSeatChoices(3, c2),
							fillFourSeatChoices(4, c3),
						},
					}
					res := mustMatch(t, in)
					assertPermutation(t, 4, res)
					if len(res.rounds) > maxRound {
						maxRound = len(res.rounds)
					}
					if len(res.rounds) > 4 {
						t.Fatalf("profile %d,%d,%d,%d needed %d rounds", c0, c1, c2, c3, len(res.rounds))
					}
					for i := 0; i < 4; i++ {
						if res.final[i] != i+1 {
							consented := false
							for _, c := range in.choices[i] {
								if c == res.final[i] {
									consented = true
								}
							}
							if !consented {
								t.Fatalf("moved without consent: profile %d,%d,%d,%d seat %d final %d",
									c0, c1, c2, c3, i+1, res.final[i])
							}
						}
					}
					h = digestFourSeat(h, res)
					profiles++
				}
			}
		}
	}
	if profiles != 65536 {
		t.Fatalf("profiles = %d", profiles)
	}
	if maxRound != 4 {
		t.Fatalf("max round = %d", maxRound)
	}
	const wantDigest = uint64(403603339)
	if h != wantDigest {
		t.Fatalf("digest = %d, want %d", h, wantDigest)
	}
}
