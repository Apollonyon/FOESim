package sim

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
)

// RankedBallot represents a weighted bloc of voters sharing an ordered preference list.
type RankedBallot struct {
	Ranking []string
	Weight  float64
}

// STVRound captures the state of one counting round during an IRV or STV tally.
type STVRound struct {
	Round      int                `json:"round"`
	Tallies    map[string]float64 `json:"tallies"`
	Quota      float64            `json:"quota"`
	Elected    []string           `json:"elected,omitempty"`
	Eliminated string             `json:"eliminated,omitempty"`
	Exhausted  float64            `json:"exhausted"`
}

// RankedResult holds the final seat allocation and round-by-round counting history
// for an IRV or STV election.
type RankedResult struct {
	Seats     map[string]int `json:"seats"`
	Rounds    []STVRound     `json:"rounds"`
	Quota     float64        `json:"quota"`
	Exhausted float64        `json:"exhausted"`
}

// SynthesizeRankedBallots generates weighted ranked preference ballots from party
// first-preference vote totals using PolicyVec proximity. Preferences truncate past
// a realistic ideological distance cutoff so distant rivals produce genuine ballot
// exhaustion rather than forced transfers across opposite ends of the spectrum.
func SynthesizeRankedBallots(votes map[string]int, parties []Party) []RankedBallot {
	activeIDs := make([]string, 0, len(votes))
	for pid, v := range votes {
		if v > 0 {
			activeIDs = append(activeIDs, pid)
		}
	}
	if len(activeIDs) == 0 {
		return nil
	}
	slices.Sort(activeIDs)

	posByID := make(map[string]PolicyVec, len(parties))
	for _, p := range parties {
		posByID[p.ID] = p.Position
	}
	unitW := PolicyVec{1, 1, 1, 1, 1, 1}

	type neighbor struct {
		id   string
		dist float64
	}

	const maxRankDist = 2.85
	ballots := make([]RankedBallot, 0, len(activeIDs)*2)

	for _, pid := range activeIDs {
		v := float64(votes[pid])
		srcPos, hasSrc := posByID[pid]

		neighbors := make([]neighbor, 0, len(activeIDs)-1)
		for _, other := range activeIDs {
			if other == pid {
				continue
			}
			d := 1.25
			if dstPos, hasDst := posByID[other]; hasSrc && hasDst {
				d = srcPos.WeightedDistance(dstPos, unitW)
			}
			if d <= maxRankDist {
				neighbors = append(neighbors, neighbor{id: other, dist: d})
			}
		}
		slices.SortFunc(neighbors, func(a, b neighbor) int {
			if c := cmp.Compare(a.dist, b.dist); c != 0 {
				return c
			}
			return cmp.Compare(a.id, b.id)
		})

		primary := make([]string, 0, 1+len(neighbors))
		primary = append(primary, pid)
		for _, nb := range neighbors {
			primary = append(primary, nb.id)
		}

		// Model realistic partial-ranking / bullet-voting when even the nearest
		// alternative is ideologically distant, and split second-preference transfers
		// when two neighboring parties are close in policy space.
		if len(neighbors) == 0 {
			ballots = append(ballots, RankedBallot{Ranking: primary, Weight: v})
			continue
		}

		bulletFrac := 0.0
		if neighbors[0].dist > 1.75 {
			bulletFrac = math.Min(0.35, (neighbors[0].dist-1.75)*0.25)
		}
		if bulletFrac > 0 {
			bulletW := v * bulletFrac
			ballots = append(ballots, RankedBallot{Ranking: []string{pid}, Weight: bulletW})
			v -= bulletW
		}

		if len(neighbors) >= 2 && neighbors[1].dist-neighbors[0].dist < 0.45 {
			alt := slices.Clone(primary)
			alt[1], alt[2] = alt[2], alt[1]
			// Closer second/third neighbors split more evenly (up to 40/60).
			closeness := 1.0 - (neighbors[1].dist-neighbors[0].dist)/0.45
			altFrac := 0.15 + 0.25*closeness
			ballots = append(ballots,
				RankedBallot{Ranking: primary, Weight: v * (1 - altFrac)},
				RankedBallot{Ranking: alt, Weight: v * altFrac},
			)
		} else {
			ballots = append(ballots, RankedBallot{Ranking: primary, Weight: v})
		}
	}

	return ballots
}

// RunIRV executes single-winner Instant-Runoff Voting (Ranked-Choice Voting) on
// weighted ranked ballots, eliminating the lowest-vote candidate each round until
// a candidate wins >50% of active (non-exhausted) ballots.
func RunIRV(ballots []RankedBallot) RankedResult {
	active := make(map[string]bool)
	for _, b := range ballots {
		if b.Weight <= 0 {
			continue
		}
		for _, id := range b.Ranking {
			if id != "" {
				active[id] = true
			}
		}
	}
	if len(active) == 0 {
		return RankedResult{Seats: map[string]int{}}
	}

	var rounds []STVRound
	maxRounds := len(active) + 2

	for roundNum := 1; roundNum <= maxRounds && len(active) > 0; roundNum++ {
		tallies := make(map[string]float64, len(active))
		for id := range active {
			tallies[id] = 0
		}
		activeTotal := 0.0
		exhausted := 0.0
		for _, b := range ballots {
			if b.Weight <= 0 {
				continue
			}
			placed := false
			for _, id := range b.Ranking {
				if active[id] {
					tallies[id] += b.Weight
					activeTotal += b.Weight
					placed = true
					break
				}
			}
			if !placed {
				exhausted += b.Weight
			}
		}

		quota := math.Floor(activeTotal/2.0) + 1.0
		bestID, worstID := "", ""
		bestV, worstV := -1.0, math.Inf(1)
		for id, v := range tallies {
			if bestID == "" || v > bestV || (v == bestV && id < bestID) {
				bestV = v
				bestID = id
			}
			if worstID == "" || v < worstV || (v == worstV && id > worstID) {
				worstV = v
				worstID = id
			}
		}

		// Round tallies to 2 decimals for clean JSON payloads.
		cleanTallies := roundFloatMap(tallies)
		rec := STVRound{
			Round:     roundNum,
			Tallies:   cleanTallies,
			Quota:     math.Round(quota*100) / 100,
			Exhausted: math.Round(exhausted*100) / 100,
		}

		if activeTotal <= 0 {
			rounds = append(rounds, rec)
			return RankedResult{Seats: map[string]int{}, Rounds: rounds, Quota: rec.Quota, Exhausted: rec.Exhausted}
		}

		if bestV > activeTotal/2.0 || len(active) == 1 {
			rec.Elected = []string{bestID}
			rounds = append(rounds, rec)
			return RankedResult{
				Seats:     map[string]int{bestID: 1},
				Rounds:    rounds,
				Quota:     rec.Quota,
				Exhausted: rec.Exhausted,
			}
		}

		rec.Eliminated = worstID
		rounds = append(rounds, rec)
		delete(active, worstID)
	}

	return RankedResult{Seats: map[string]int{}, Rounds: rounds}
}

// RunSTV executes Droop-quota Single Transferable Vote with Gregory fractional
// surplus transfers on candidate-level ranked ballots.
func RunSTV(ballots []RankedBallot, seats int) RankedResult {
	if seats <= 0 || len(ballots) == 0 {
		return RankedResult{Seats: map[string]int{}}
	}
	if seats == 1 {
		return RunIRV(ballots)
	}

	type weightedBallot struct {
		ranking []string
		weight  float64
		pos     int
	}

	continuing := make(map[string]bool)
	totalVotes := 0.0
	wb := make([]weightedBallot, 0, len(ballots))
	for _, b := range ballots {
		if b.Weight <= 0 || len(b.Ranking) == 0 {
			continue
		}
		totalVotes += b.Weight
		for _, id := range b.Ranking {
			if id != "" {
				continuing[id] = true
			}
		}
		wb = append(wb, weightedBallot{ranking: b.Ranking, weight: b.Weight})
	}
	if totalVotes <= 0 || len(continuing) == 0 {
		return RankedResult{Seats: map[string]int{}}
	}

	quota := math.Floor(totalVotes/float64(seats+1)) + 1.0
	elected := make(map[string]int)
	awarded := 0
	var rounds []STVRound
	maxRounds := len(continuing)*2 + seats + 4

	advanceBallot := func(b *weightedBallot) string {
		for b.pos < len(b.ranking) {
			cid := b.ranking[b.pos]
			if continuing[cid] {
				return cid
			}
			b.pos++
		}
		return ""
	}

	for roundNum := 1; roundNum <= maxRounds && awarded < seats && len(continuing) > 0; roundNum++ {
		tallies := make(map[string]float64, len(continuing))
		for cid := range continuing {
			tallies[cid] = 0
		}
		exhausted := 0.0
		for i := range wb {
			if wb[i].weight <= 1e-9 {
				continue
			}
			cid := advanceBallot(&wb[i])
			if cid == "" {
				exhausted += wb[i].weight
			} else {
				tallies[cid] += wb[i].weight
			}
		}

		rec := STVRound{
			Round:     roundNum,
			Tallies:   roundFloatMap(tallies),
			Quota:     quota,
			Exhausted: math.Round(exhausted*100) / 100,
		}

		// If continuing candidates <= remaining seats, elect them all in descending order.
		if len(continuing) <= seats-awarded {
			rem := slices.SortedFunc(maps.Keys(tallies), func(a, b string) int {
				if c := cmp.Compare(tallies[b], tallies[a]); c != 0 {
					return c
				}
				return cmp.Compare(a, b)
			})
			for _, cid := range rem {
				if awarded >= seats {
					break
				}
				elected[cid]++
				awarded++
				rec.Elected = append(rec.Elected, cid)
				delete(continuing, cid)
			}
			rounds = append(rounds, rec)
			break
		}

		bestID, worstID := "", ""
		bestV, worstV := -1.0, math.Inf(1)
		for cid, v := range tallies {
			if bestID == "" || v > bestV || (v == bestV && cid < bestID) {
				bestV = v
				bestID = cid
			}
			if worstID == "" || v < worstV || (v == worstV && cid > worstID) {
				worstV = v
				worstID = cid
			}
		}

		if bestV >= quota-1e-9 {
			elected[bestID]++
			awarded++
			rec.Elected = []string{bestID}
			rounds = append(rounds, rec)
			delete(continuing, bestID)

			surplus := bestV - quota
			factor := 0.0
			if surplus > 1e-9 && bestV > 0 {
				factor = surplus / bestV
			}
			for i := range wb {
				if wb[i].pos < len(wb[i].ranking) && wb[i].ranking[wb[i].pos] == bestID {
					wb[i].weight *= factor
					wb[i].pos++
				}
			}
		} else {
			rec.Eliminated = worstID
			rounds = append(rounds, rec)
			delete(continuing, worstID)
		}
	}

	finalExhausted := 0.0
	if len(rounds) > 0 {
		finalExhausted = rounds[len(rounds)-1].Exhausted
	}
	return RankedResult{
		Seats:     elected,
		Rounds:    rounds,
		Quota:     quota,
		Exhausted: finalExhausted,
	}
}

// AllocateIRVWithTrace synthesizes ranked preference ballots from party votes and
// runs Instant-Runoff Voting, awarding totalSeats to the IRV winner.
func AllocateIRVWithTrace(votes map[string]int, totalSeats int, parties []Party) RankedResult {
	if totalSeats <= 0 || len(votes) == 0 {
		return RankedResult{Seats: map[string]int{}}
	}
	ballots := SynthesizeRankedBallots(votes, parties)
	res := RunIRV(ballots)
	if totalSeats > 1 {
		for pid, s := range res.Seats {
			if s > 0 {
				res.Seats[pid] = totalSeats
			}
		}
	}
	return res
}

// AllocateSTVWithTrace runs true Droop-quota Gregory STV with ballot exhaustion
// and returns party-aggregated seats alongside a compact party-level round trace.
// For multi-seat districts, each party fields enough running-mate candidates to
// win multiple seats while transferring intra-party surpluses before spilling to
// ideologically adjacent parties.
func AllocateSTVWithTrace(votes map[string]int, totalSeats int, parties []Party) RankedResult {
	if totalSeats <= 0 || len(votes) == 0 {
		return RankedResult{Seats: map[string]int{}}
	}
	totalVotes := 0
	for _, v := range votes {
		if v > 0 {
			totalVotes += v
		}
	}
	if totalVotes == 0 {
		return RankedResult{Seats: map[string]int{}}
	}
	if totalVotes < totalSeats {
		return RankedResult{Seats: allocateHare(votes, totalSeats, 0)}
	}
	if totalSeats == 1 {
		return AllocateIRVWithTrace(votes, 1, parties)
	}

	partyBallots := SynthesizeRankedBallots(votes, parties)
	quota := math.Floor(float64(totalVotes)/float64(totalSeats+1)) + 1.0

	// Guard against CPU blowup on very large chambers (e.g. What-If ?method=stv on a
	// 500+ seat region) by using fast party-level quota-transfer STV with exhaustion
	// above 30 seats (real-world STV districts are 3–14 seats).
	if totalSeats > 30 {
		return runLargeChamberSTV(partyBallots, totalSeats, quota)
	}

	// Determine running-mate slate size per party (bounded so large chambers stay fast).
	slateSize := make(map[string]int, len(votes))
	totalSlots := 0
	for pid, v := range votes {
		if v <= 0 {
			continue
		}
		k := min(totalSeats, max(1, int(math.Ceil(float64(v)/quota))+1))
		// Cap running mates per party for very large regions while guaranteeing enough slots.
		if k > 12 {
			k = min(totalSeats, max(12, int(math.Ceil(float64(v)/quota))+1))
		}
		slateSize[pid] = k
		totalSlots += k
	}
	// Ensure total candidate slots >= totalSeats even if one party has all votes.
	if totalSlots < totalSeats {
		for pid := range slateSize {
			slateSize[pid] = totalSeats
		}
	}

	// Build candidate-level ranked ballots: first-choice party splits across its
	// running mates (favoring lead candidates), ranking all running mates first
	// before transferring down the party preference list.
	candBallots := make([]RankedBallot, 0, len(partyBallots)*2)
	for _, pb := range partyBallots {
		if pb.Weight <= 0 || len(pb.Ranking) == 0 {
			continue
		}
		firstParty := pb.Ranking[0]
		k := slateSize[firstParty]
		if k <= 0 {
			continue
		}

		// Build tail ranking for subsequent parties (each party's candidates in order).
		tail := make([]string, 0, len(pb.Ranking)*2)
		for _, nextP := range pb.Ranking[1:] {
			nk := slateSize[nextP]
			for j := range nk {
				tail = append(tail, fmt.Sprintf("%s#%d", nextP, j))
			}
		}

		// Decay weights across running mates (0.6^j) so lead candidate is elected first.
		wSum := 0.0
		mateW := make([]float64, k)
		for j := range k {
			mateW[j] = math.Pow(0.62, float64(j))
			wSum += mateW[j]
		}
		for j := range k {
			ranking := make([]string, 0, k+len(tail))
			ranking = append(ranking, fmt.Sprintf("%s#%d", firstParty, j))
			for m := range k {
				if m != j {
					ranking = append(ranking, fmt.Sprintf("%s#%d", firstParty, m))
				}
			}
			ranking = append(ranking, tail...)
			candBallots = append(candBallots, RankedBallot{
				Ranking: ranking,
				Weight:  pb.Weight * (mateW[j] / wSum),
			})
		}
	}

	raw := RunSTV(candBallots, totalSeats)

	// Collapse candidate IDs ("party#idx") back to party IDs for seats and trace.
	partySeats := make(map[string]int)
	for cid, s := range raw.Seats {
		if s > 0 {
			partySeats[candidatePartyID(cid)] += s
		}
	}

	// Collapse candidate rounds into compact party-level trace snapshots (cap at 24 rounds for UI).
	partyRounds := make([]STVRound, 0, len(raw.Rounds))
	for _, rr := range raw.Rounds {
		pt := make(map[string]float64)
		for cid, v := range rr.Tallies {
			pt[candidatePartyID(cid)] += v
		}
		var electedP []string
		for _, cid := range rr.Elected {
			electedP = append(electedP, candidatePartyID(cid))
		}
		elimP := ""
		if rr.Eliminated != "" {
			elimP = candidatePartyID(rr.Eliminated)
		}
		partyRounds = append(partyRounds, STVRound{
			Round:      rr.Round,
			Tallies:    roundFloatMap(pt),
			Quota:      rr.Quota,
			Elected:    electedP,
			Eliminated: elimP,
			Exhausted:  rr.Exhausted,
		})
	}

	return RankedResult{
		Seats:     partySeats,
		Rounds:    partyRounds,
		Quota:     raw.Quota,
		Exhausted: raw.Exhausted,
	}
}

func candidatePartyID(cid string) string {
	if pid, _, ok := strings.Cut(cid, "#"); ok {
		return pid
	}
	return cid
}

func roundFloatMap(m map[string]float64) map[string]float64 {
	out := make(map[string]float64, len(m))
	for k, v := range m {
		if v > 0.005 {
			out[k] = math.Round(v*100) / 100
		}
	}
	return out
}

func runLargeChamberSTV(ballots []RankedBallot, totalSeats int, quota float64) RankedResult {
	type wb struct {
		ranking []string
		weight  float64
		pos     int
	}
	continuing := make(map[string]bool)
	items := make([]wb, 0, len(ballots))
	for _, b := range ballots {
		if b.Weight <= 0 || len(b.Ranking) == 0 {
			continue
		}
		for _, pid := range b.Ranking {
			if pid != "" {
				continuing[pid] = true
			}
		}
		items = append(items, wb{ranking: b.Ranking, weight: b.Weight})
	}
	seats := make(map[string]int)
	awarded := 0
	var rounds []STVRound
	maxRounds := len(continuing)*2 + 4

	for roundNum := 1; roundNum <= maxRounds && awarded < totalSeats && len(continuing) > 0; roundNum++ {
		tallies := make(map[string]float64, len(continuing))
		for pid := range continuing {
			tallies[pid] = 0
		}
		exhausted := 0.0
		for i := range items {
			if items[i].weight <= 1e-9 {
				continue
			}
			for items[i].pos < len(items[i].ranking) && !continuing[items[i].ranking[items[i].pos]] {
				items[i].pos++
			}
			if items[i].pos >= len(items[i].ranking) {
				exhausted += items[i].weight
			} else {
				tallies[items[i].ranking[items[i].pos]] += items[i].weight
			}
		}

		rec := STVRound{
			Round:     roundNum,
			Tallies:   roundFloatMap(tallies),
			Quota:     quota,
			Exhausted: math.Round(exhausted*100) / 100,
		}

		// Award all whole quotas in one batch per round.
		anyElected := false
		for _, pid := range slices.Sorted(maps.Keys(tallies)) {
			v := tallies[pid]
			if v >= quota-1e-9 && awarded < totalSeats {
				whole := min(totalSeats-awarded, max(1, int(math.Floor((v+1e-9)/quota))))
				seats[pid] += whole
				awarded += whole
				for range whole {
					rec.Elected = append(rec.Elected, pid)
				}
				rem := math.Max(0, v-float64(whole)*quota)
				factor := 0.0
				if v > 0 {
					factor = rem / v
				}
				for i := range items {
					if items[i].pos < len(items[i].ranking) && items[i].ranking[items[i].pos] == pid {
						items[i].weight *= factor
					}
				}
				anyElected = true
			}
		}
		if anyElected {
			rounds = append(rounds, rec)
			continue
		}

		if len(continuing) == 1 {
			for pid := range continuing {
				seats[pid] += totalSeats - awarded
				rec.Elected = append(rec.Elected, pid)
			}
			rounds = append(rounds, rec)
			break
		}

		worstID := ""
		worstV := math.Inf(1)
		for pid, v := range tallies {
			if worstID == "" || v < worstV || (v == worstV && pid > worstID) {
				worstV = v
				worstID = pid
			}
		}
		rec.Eliminated = worstID
		rounds = append(rounds, rec)
		delete(continuing, worstID)
	}

	finalExhausted := 0.0
	if len(rounds) > 0 {
		finalExhausted = rounds[len(rounds)-1].Exhausted
	}
	return RankedResult{Seats: seats, Rounds: rounds, Quota: quota, Exhausted: finalExhausted}
}

// allocateSTV allocates seats using Droop-quota Gregory STV with synthesized ranked ballots.
func allocateSTV(votes map[string]int, totalSeats int, parties []Party) map[string]int {
	return AllocateSTVWithTrace(votes, totalSeats, parties).Seats
}

// allocateIRV allocates seats using Instant-Runoff Voting with synthesized ranked ballots.
func allocateIRV(votes map[string]int, totalSeats int, parties []Party) map[string]int {
	return AllocateIRVWithTrace(votes, totalSeats, parties).Seats
}
