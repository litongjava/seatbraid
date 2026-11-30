package main

import (
	"errors"
	"fmt"
	"sort"
)

const (
	maxSeats   = 12
	maxChoices = 11
	maxRounds  = 12
)

type ttcInput struct {
	seatCount int
	choices   [][]int // choices[seat-1] is the ordered list of other seat IDs
}

type ttcCycle struct {
	seats []int // pointing order; seats[k] points at seats[(k+1)%len]
}

type ttcRound struct {
	cycles []ttcCycle
}

type ttcResult struct {
	final  []int // final[seat-1]
	round  []int // round[seat-1]
	rounds []ttcRound
}

func validateTTCInput(in ttcInput) error {
	if in.seatCount < 2 || in.seatCount > maxSeats {
		return fmt.Errorf("seat count %d out of range", in.seatCount)
	}
	if len(in.choices) != in.seatCount {
		return fmt.Errorf("choices length %d does not match seat count %d", len(in.choices), in.seatCount)
	}
	for i, list := range in.choices {
		if len(list) > maxChoices {
			return fmt.Errorf("seat %d has %d choices, maximum %d", i+1, len(list), maxChoices)
		}
		seen := make(map[int]bool, len(list))
		for _, c := range list {
			if c < 1 || c > in.seatCount {
				return fmt.Errorf("seat %d choice %d out of range", i+1, c)
			}
			if c == i+1 {
				return fmt.Errorf("seat %d ranks its own seat", i+1)
			}
			if seen[c] {
				return fmt.Errorf("seat %d repeats choice %d", i+1, c)
			}
			seen[c] = true
		}
	}
	return nil
}

// matchTTC is an independent implementation of the realm's top trading cycles
// rule. It uses slices and maps instead of the Gno package's fixed arrays.
func matchTTC(in ttcInput) (ttcResult, error) {
	if err := validateTTCInput(in); err != nil {
		return ttcResult{}, err
	}
	n := in.seatCount
	res := ttcResult{
		final: make([]int, n),
		round: make([]int, n),
	}
	remaining := make([]bool, n)
	for i := range remaining {
		remaining[i] = true
	}
	left := n

	for round := 1; round <= maxRounds && left > 0; round++ {
		next := make([]int, n)
		for i := 0; i < n; i++ {
			if !remaining[i] {
				continue
			}
			picked := 0
			for _, cand := range in.choices[i] {
				if remaining[cand-1] {
					picked = cand
					break
				}
			}
			if picked == 0 {
				picked = i + 1
			}
			if !remaining[picked-1] {
				return ttcResult{}, errors.New("pointer left the remaining set")
			}
			next[i] = picked
		}

		state := make([]int, n) // 0 unvisited, 1 on walk, 2 done
		var cycles []ttcCycle
		for start := 0; start < n; start++ {
			if !remaining[start] || state[start] != 0 {
				continue
			}
			var path []int
			cur := start
			for state[cur] == 0 {
				state[cur] = 1
				path = append(path, cur)
				cur = next[cur] - 1
			}
			if state[cur] == 1 {
				cycleStart := 0
				for path[cycleStart] != cur {
					cycleStart++
				}
				count := len(path) - cycleStart
				minPos := 0
				for k := 1; k < count; k++ {
					if path[cycleStart+k] < path[cycleStart+minPos] {
						minPos = k
					}
				}
				seats := make([]int, count)
				for k := 0; k < count; k++ {
					seats[k] = path[cycleStart+(minPos+k)%count] + 1
				}
				cycles = append(cycles, ttcCycle{seats: seats})
			}
			for _, p := range path {
				state[p] = 2
			}
		}
		if len(cycles) == 0 {
			return ttcResult{}, errors.New("no cycle found")
		}
		sort.Slice(cycles, func(i, j int) bool {
			return cycles[i].seats[0] < cycles[j].seats[0]
		})

		rr := ttcRound{cycles: cycles}
		for _, cyc := range cycles {
			for _, seat := range cyc.seats {
				idx := seat - 1
				res.final[idx] = next[idx]
				res.round[idx] = round
				remaining[idx] = false
				left--
			}
		}
		res.rounds = append(res.rounds, rr)
	}
	if left != 0 {
		return ttcResult{}, errors.New("settlement incomplete")
	}
	return res, nil
}

// digestFourSeat updates the same polynomial digest the Gno exhaustive test
// computes. The modulus keeps every multiplication inside uint64.
func digestFourSeat(h uint64, res ttcResult) uint64 {
	const mod = uint64(1000000007)
	for i := 0; i < 4; i++ {
		h = (h*131 + uint64(res.final[i])) % mod
		h = (h*131 + uint64(res.round[i])) % mod
	}
	h = (h*131 + uint64(len(res.rounds))) % mod
	h = (h*131 + 17) % mod
	return h
}
