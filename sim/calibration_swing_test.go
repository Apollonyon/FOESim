package sim

import (
	"math"
	"slices"
	"testing"
)

type swingSnapshot struct {
	nationalVotes map[string]int
	totalVotes    int
	seats         map[string]int
	unitShares    map[string]map[string]float64 // unitID -> partyID -> share
	unitWinners   map[string]string             // unitID -> winning partyID
}

func evalDeterministicScenario(s Scenario, temp float64, shift map[string]float64) swingSnapshot {
	prep := PrepareElection(s.Regions, s.Parties, ElectionConfig{
		Temperature:   temp,
		Swing:         0,
		Tactical:      0,
		NationalShift: shift,
		Seed:          1,
	})

	natVotes := make(map[string]int)
	totalVotes := 0
	unitShares := make(map[string]map[string]float64)
	unitWinners := make(map[string]string)

	for _, reports := range prep.perRegion {
		for _, rep := range reports {
			uTot := 0
			bestPid := ""
			bestV := -1
			for pid, v := range rep.Votes {
				natVotes[pid] += v
				totalVotes += v
				uTot += v
				if v > bestV || (v == bestV && pid < bestPid) {
					bestV = v
					bestPid = pid
				}
			}
			sh := make(map[string]float64, len(rep.Votes))
			if uTot > 0 {
				for pid, v := range rep.Votes {
					sh[pid] = float64(v) / float64(uTot)
				}
			}
			unitShares[rep.PrecinctID] = sh
			unitWinners[rep.PrecinctID] = bestPid
		}
	}

	seats := s.AggregateEUSeats(prep.ExitPollSeats())
	return swingSnapshot{
		nationalVotes: natVotes,
		totalVotes:    totalVotes,
		seats:         seats,
		unitShares:    unitShares,
		unitWinners:   unitWinners,
	}
}

func nationalShare(snap swingSnapshot, pid string) float64 {
	if snap.totalVotes == 0 {
		return 0
	}
	return float64(snap.nationalVotes[pid]) / float64(snap.totalVotes)
}

// solveNationalShift finds the appeal shift for pid that moves its national vote share by targetDelta.
func solveNationalShift(s Scenario, temp float64, baseShare float64, pid string, targetDelta float64) (float64, swingSnapshot) {
	target := math.Max(0.005, math.Min(0.95, baseShare+targetDelta))
	lo, hi := -2.0, 2.0
	var mid float64
	var snap swingSnapshot
	for range 22 {
		mid = 0.5 * (lo + hi)
		snap = evalDeterministicScenario(s, temp, map[string]float64{pid: mid})
		cur := nationalShare(snap, pid)
		if cur < target {
			lo = mid
		} else {
			hi = mid
		}
	}
	return mid, snap
}

// uniformSwingSeats computes FPTP district seats under uniform swing delta for pid on baseline shares,
// redistributing -delta proportionally across the remaining parties in each unit.
func uniformSwingSeats(base swingSnapshot, pid string, delta float64) (seats int, winners map[string]string) {
	winners = make(map[string]string, len(base.unitShares))
	for uid, shares := range base.unitShares {
		cur, ok := shares[pid]
		if !ok {
			winners[uid] = base.unitWinners[uid]
			continue
		}
		nextP := math.Max(0, math.Min(1, cur+delta))
		remOld := 1.0 - cur
		remNew := 1.0 - nextP

		bestPid := pid
		bestSh := nextP
		for other, sh := range shares {
			if other == pid {
				continue
			}
			adj := sh
			if remOld > 1e-9 {
				adj = sh * (remNew / remOld)
			} else {
				adj = 0
			}
			if adj > bestSh || (adj == bestSh && other < bestPid) {
				bestSh = adj
				bestPid = other
			}
		}
		winners[uid] = bestPid
		if bestPid == pid {
			seats++
		}
	}
	return seats, winners
}

func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(math.Round(p * float64(len(sorted)-1)))
	idx = max(0, min(len(sorted)-1, idx))
	return sorted[idx]
}

func TestUK2024SwingSanity(t *testing.T) {
	s, err := LoadScenario("../scenarios/uk2024.json")
	if err != nil {
		t.Fatalf("LoadScenario(uk2024.json) failed: %v", err)
	}

	// 1. Audit actual DistrictTilts distribution across all 650 constituencies.
	var allTilts []float64
	floorHits := make(map[string]int)
	maxTilt := 0.0
	for _, r := range s.Regions {
		maxPossible := float64(len(r.Groups))
		for _, uMap := range r.DistrictTilts {
			for gid, v := range uMap {
				allTilts = append(allTilts, v)
				if v > maxTilt {
					maxTilt = v
				}
				if v > maxPossible+1e-6 {
					t.Errorf("region %s tilt %.4f exceeds group count %.0f", r.ID, v, maxPossible)
				}
				if v <= 0.0021 {
					floorHits[gid]++
				}
			}
		}
	}
	slices.Sort(allTilts)
	t.Logf("UK DistrictTilts (n=%d): min=%.4f p10=%.4f median=%.4f p90=%.4f p99=%.4f max=%.4f",
		len(allTilts), allTilts[0], percentile(allTilts, 0.10), percentile(allTilts, 0.50),
		percentile(allTilts, 0.90), percentile(allTilts, 0.99), maxTilt)
	t.Logf("UK tilts at 0.002 floor by group: %v", floorHits)

	// 2. Sweep -5, -2, 0, +2, +5 percentage points for each major GB party.
	const temp = 0.45
	base := evalDeterministicScenario(s, temp, nil)
	t.Logf("UK baseline (swing=0): seats=%v", base.seats)

	deltas := []float64{-0.05, -0.02, 0.0, 0.02, 0.05}
	for _, pid := range []string{"lab", "con", "ref", "ld", "grn"} {
		baseSh := nationalShare(base, pid)
		snaps := make([]swingSnapshot, len(deltas))
		shifts := make([]float64, len(deltas))
		for i, d := range deltas {
			if d == 0 {
				snaps[i] = base
				continue
			}
			shifts[i], snaps[i] = solveNationalShift(s, temp, baseSh, pid, d)
		}

		// Monotonicity check: party seats and per-seat vote shares must be non-decreasing across deltas.
		for i := 1; i < len(deltas); i++ {
			prevSeats := snaps[i-1].seats[pid]
			curSeats := snaps[i].seats[pid]
			if curSeats < prevSeats {
				t.Errorf("UK %s non-monotonic seat count: delta %.0f%% -> %d seats, delta %.0f%% -> %d seats",
					pid, deltas[i-1]*100, prevSeats, deltas[i]*100, curSeats)
			}
			for uid, shPrev := range snaps[i-1].unitShares {
				prevV, ok := shPrev[pid]
				if !ok {
					continue
				}
				curV := snaps[i].unitShares[uid][pid]
				// Allow tiny integer rounding tolerance (~0.0005 of ~45k votes).
				if curV+0.001 < prevV {
					t.Errorf("UK %s non-monotonic unit %s: %.4f -> %.4f (delta %.0f%% -> %.0f%%)",
						pid, uid, prevV, curV, deltas[i-1]*100, deltas[i]*100)
				}
			}
		}

		// Compare +5pt spatial swing vs uniform swing on baseline shares.
		plus5 := snaps[4]
		actualDelta := nationalShare(plus5, pid) - baseSh
		unsSeats, unsWinners := uniformSwingSeats(base, pid, actualDelta)

		var unitDeltas []float64
		bothFlip, onlySpatial, onlyUNS := 0, 0, 0
		stuckSeats := 0
		extremeSeats := 0
		for uid, baseMap := range base.unitShares {
			if _, ok := baseMap[pid]; !ok {
				continue
			}
			du := plus5.unitShares[uid][pid] - baseMap[pid]
			unitDeltas = append(unitDeltas, du)
			if du < 0.005 {
				stuckSeats++
			}
			if du > 0.12 {
				extremeSeats++
			}
			spFlipped := base.unitWinners[uid] != pid && plus5.unitWinners[uid] == pid
			unFlipped := base.unitWinners[uid] != pid && unsWinners[uid] == pid
			switch {
			case spFlipped && unFlipped:
				bothFlip++
			case spFlipped:
				onlySpatial++
			case unFlipped:
				onlyUNS++
			}
		}
		slices.Sort(unitDeltas)
		t.Logf("UK %-3s (base=%.1f%%, %d seats): -5pt=%d -2pt=%d 0=%d +2pt=%d +5pt=%d (UNS +5pt=%d; flips both=%d spatialOnly=%d unsOnly=%d) | unit Δ@+5pt: p10=%+.1fpt med=%+.1fpt p90=%+.1fpt max=%+.1fpt (stuck<0.5pt=%d, >12pt=%d)",
			pid, baseSh*100, base.seats[pid],
			snaps[0].seats[pid], snaps[1].seats[pid], snaps[2].seats[pid], snaps[3].seats[pid], snaps[4].seats[pid],
			unsSeats, bothFlip, onlySpatial, onlyUNS,
			percentile(unitDeltas, 0.10)*100, percentile(unitDeltas, 0.50)*100,
			percentile(unitDeltas, 0.90)*100, percentile(unitDeltas, 1.0)*100,
			stuckSeats, extremeSeats)
	}
}

func TestUSA2024SwingSanity(t *testing.T) {
	s, err := LoadScenario("../scenarios/usa2024.json")
	if err != nil {
		t.Fatalf("LoadScenario(usa2024.json) failed: %v", err)
	}

	var allTilts []float64
	for _, r := range s.Regions {
		for _, uMap := range r.DistrictTilts {
			for _, v := range uMap {
				allTilts = append(allTilts, v)
			}
		}
	}
	slices.Sort(allTilts)
	t.Logf("US DistrictTilts (n=%d): min=%.2f p10=%.2f median=%.2f p90=%.2f max=%.2f",
		len(allTilts), allTilts[0], percentile(allTilts, 0.10), percentile(allTilts, 0.50),
		percentile(allTilts, 0.90), allTilts[len(allTilts)-1])

	const temp = 0.45
	base := evalDeterministicScenario(s, temp, nil)
	t.Logf("US baseline (swing=0): EVs=%v (dem=%.2f%% rep=%.2f%%)",
		base.seats, nationalShare(base, "dem")*100, nationalShare(base, "rep")*100)

	deltas := []float64{-0.05, -0.02, 0.0, 0.02, 0.05}
	for _, pid := range []string{"dem", "rep"} {
		baseSh := nationalShare(base, pid)
		snaps := make([]swingSnapshot, len(deltas))
		for i, d := range deltas {
			if d == 0 {
				snaps[i] = base
				continue
			}
			_, snaps[i] = solveNationalShift(s, temp, baseSh, pid, d)
		}
		for i := 1; i < len(deltas); i++ {
			if snaps[i].seats[pid] < snaps[i-1].seats[pid] {
				t.Errorf("US %s non-monotonic EVs: delta %.0f%% -> %d, delta %.0f%% -> %d",
					pid, deltas[i-1]*100, snaps[i-1].seats[pid], deltas[i]*100, snaps[i].seats[pid])
			}
		}
		t.Logf("US %-3s EVs: -5pt=%d -2pt=%d 0=%d +2pt=%d +5pt=%d",
			pid, snaps[0].seats[pid], snaps[1].seats[pid], snaps[2].seats[pid], snaps[3].seats[pid], snaps[4].seats[pid])
	}
}
