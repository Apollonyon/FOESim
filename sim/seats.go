package sim

import (
	"maps"
	"math"
	"slices"
)

// AllocationMethod identifies the seat-allocation rule used by a region.
type AllocationMethod string

const (
	MethodSainteLague AllocationMethod = "sainte_lague"
	MethodDHondt      AllocationMethod = "dhondt"
	MethodHare        AllocationMethod = "hare"
	MethodFPTP        AllocationMethod = "fptp"
	MethodSTV         AllocationMethod = "stv"
	MethodIRV         AllocationMethod = "irv"
	MethodRunoff      AllocationMethod = "runoff"
)

type SeatAllocator interface {
	Allocate(votes map[string]int, r Region, parties []Party) map[string]int
}
type hareAllocator struct{}

func (hareAllocator) Allocate(votes map[string]int, r Region, parties []Party) map[string]int {
	return allocateHareWithParties(votes, r.Seats, r.Threshold, r.EffectiveParties(parties))
}

type dHondtAllocator struct{}

func (dHondtAllocator) Allocate(votes map[string]int, r Region, parties []Party) map[string]int {
	return allocateHighestAveragesWithParties(votes, r.Seats, r.Threshold, r.EffectiveParties(parties), func(seats int) float64 {
		return float64(seats + 1)
	})
}

type sainteLagueAllocator struct{}

func (sainteLagueAllocator) Allocate(votes map[string]int, r Region, parties []Party) map[string]int {
	return allocateHighestAveragesWithParties(votes, r.Seats, r.Threshold, r.EffectiveParties(parties), func(seats int) float64 {
		return float64(2*seats + 1)
	})
}

type fptpAllocator struct{}

func (fptpAllocator) Allocate(votes map[string]int, r Region, _ []Party) map[string]int {
	return allocateFPTP(votes, r.Seats)
}

type stvAllocator struct{}

func (stvAllocator) Allocate(votes map[string]int, r Region, parties []Party) map[string]int {
	return allocateSTV(votes, r.Seats, r.EffectiveParties(parties))
}

type irvAllocator struct{}

func (irvAllocator) Allocate(votes map[string]int, r Region, parties []Party) map[string]int {
	return allocateIRV(votes, r.Seats, r.EffectiveParties(parties))
}

type runoffAllocator struct{}

func (runoffAllocator) Allocate(votes map[string]int, r Region, parties []Party) map[string]int {
	seats, _ := AllocateRunoff(votes, r.Seats, r.TotalPopulation(), r.EffectiveParties(parties), r.Runoff, 0.45)
	return seats
}

func NewAllocator(method AllocationMethod) SeatAllocator {
	switch method {
	case MethodDHondt:
		return dHondtAllocator{}
	case MethodHare:
		return hareAllocator{}
	case MethodFPTP:
		return fptpAllocator{}
	case MethodSTV:
		return stvAllocator{}
	case MethodIRV:
		return irvAllocator{}
	case MethodRunoff:
		return runoffAllocator{}
	default:
		return sainteLagueAllocator{}
	}
}

func AllocateSeats(votes map[string]int, r Region, parties []Party) map[string]int {
	return NewAllocator(r.Method).Allocate(votes, r, parties)
}

// AllocateRegionSeats computes seat totals for r, supporting both standard single-tier
// regions (r.DistrictSeats == 0) and parallel two-tier regions (r.DistrictSeats > 0),
// where each DistrictID awards r.DistrictSeats by FPTP and any remaining seats
// (r.Seats - len(districts)*r.DistrictSeats) are awarded from regionVotes via r.Method.
// When r.DistrictSeats > 0, it also returns the winning party ID per reported DistrictID.
func AllocateRegionSeats(
	regionVotes map[string]int,
	districtVotes map[string]map[string]int,
	r Region,
	parties []Party,
) (map[string]int, map[string]string) {
	if r.DistrictSeats <= 0 {
		return AllocateSeats(regionVotes, r, parties), nil
	}
	return allocateRegionSeatsWithDistricts(regionVotes, districtVotes, r, parties, r.DistrictIDs())
}

func allocateRegionSeatsWithDistricts(
	regionVotes map[string]int,
	districtVotes map[string]map[string]int,
	r Region,
	parties []Party,
	cachedDistricts []string,
) (map[string]int, map[string]string) {
	return allocateRegionSeatsWithTemp(regionVotes, districtVotes, r, parties, cachedDistricts, 0.45)
}

func allocateRegionSeatsWithTemp(
	regionVotes map[string]int,
	districtVotes map[string]map[string]int,
	r Region,
	parties []Party,
	cachedDistricts []string,
	temperature float64,
) (map[string]int, map[string]string) {
	if r.DistrictSeats <= 0 {
		return AllocateSeats(regionVotes, r, parties), nil
	}

	districts := cachedDistricts
	needsMerge := len(districts) == 0
	if !needsMerge {
		for did := range districtVotes {
			if did != "" && !slices.Contains(districts, did) {
				needsMerge = true
				break
			}
		}
	}
	if needsMerge {
		knownSet := make(map[string]struct{}, len(cachedDistricts)+len(districtVotes))
		for _, did := range cachedDistricts {
			knownSet[did] = struct{}{}
		}
		for did := range districtVotes {
			if did != "" {
				knownSet[did] = struct{}{}
			}
		}
		districts = slices.Sorted(maps.Keys(knownSet))
	}

	totalSeats := make(map[string]int)
	districtWinners := make(map[string]string, len(districts))

	atLarge := r.Seats - len(districts)*r.DistrictSeats
	if atLarge > 0 {
		atLargeReg := r
		atLargeReg.Seats = atLarge
		for pid, count := range AllocateSeats(regionVotes, atLargeReg, parties) {
			if count > 0 {
				totalSeats[pid] += count
			}
		}
	}

	effParties := r.EffectiveParties(parties)
	for _, did := range districts {
		dv := districtVotes[did]
		if len(dv) == 0 {
			continue
		}
		var dSeats map[string]int
		switch r.Method {
		case MethodRunoff:
			dElig := estimateDistrictEligible(r, dv)
			dSeats, _ = AllocateRunoff(dv, r.DistrictSeats, dElig, effParties, r.Runoff, temperature)
		case MethodIRV:
			dSeats = allocateIRV(dv, r.DistrictSeats, effParties)
		case MethodSTV:
			if r.DistrictSeats > 1 {
				dSeats = allocateSTV(dv, r.DistrictSeats, effParties)
			} else {
				dSeats = allocateIRV(dv, r.DistrictSeats, effParties)
			}
		default:
			dSeats = allocateFPTP(dv, r.DistrictSeats)
		}
		bestPid := ""
		bestCount := 0
		for pid, count := range dSeats {
			if count > 0 {
				totalSeats[pid] += count
				if count > bestCount || (count == bestCount && (bestPid == "" || pid < bestPid)) {
					bestCount = count
					bestPid = pid
				}
			}
		}
		if bestPid != "" {
			districtWinners[did] = bestPid
		}
	}
	return totalSeats, districtWinners
}

func estimateDistrictEligible(r Region, dv map[string]int) int {
	totalCast := 0
	for _, v := range dv {
		if v > 0 {
			totalCast += v
		}
	}
	if totalCast == 0 {
		return 0
	}
	// Estimate registered electorate from average group turnout (fallback 0.65).
	totalPop := 0.0
	expected := 0.0
	for _, g := range r.Groups {
		if g.Population > 0 {
			totalPop += float64(g.Population)
			expected += float64(g.Population) * g.Turnout
		}
	}
	avgTurnout := 0.65
	if totalPop > 0 && expected > 0 {
		avgTurnout = math.Max(0.20, math.Min(0.98, expected/totalPop))
	}
	return int(math.Round(float64(totalCast) / avgTurnout))
}

func filterEligibleParties(votes map[string]int, threshold float64, parties []Party) (map[string]int, int) {
	totalVotes := 0
	for _, v := range votes {
		if v > 0 {
			totalVotes += v
		}
	}
	if totalVotes == 0 {
		return map[string]int{}, 0
	}

	exempt := make(map[string]bool)
	for _, p := range parties {
		if p.ExemptThreshold {
			exempt[p.ID] = true
		}
	}

	eligible := make(map[string]int)
	eligibleVotes := 0
	minVotes := threshold * float64(totalVotes)
	for id, v := range votes {
		if v > 0 && (float64(v) >= minVotes || exempt[id]) {
			eligible[id] = v
			eligibleVotes += v
		}
	}
	// If every party with votes fell below the threshold, fall back to all parties
	// so seats do not silently vanish.
	if len(eligible) == 0 {
		for id, v := range votes {
			if v > 0 {
				eligible[id] = v
			}
		}
		return eligible, totalVotes
	}
	return eligible, eligibleVotes
}
func allocateHighestAverages(votes map[string]int, totalSeats int, threshold float64, divisor func(seats int) float64) map[string]int {
	return allocateHighestAveragesWithParties(votes, totalSeats, threshold, nil, divisor)
}

func allocateHighestAveragesWithParties(votes map[string]int, totalSeats int, threshold float64, parties []Party, divisor func(seats int) float64) map[string]int {
	if totalSeats <= 0 || len(votes) == 0 {
		return map[string]int{}
	}
	eligible, _ := filterEligibleParties(votes, threshold, parties)
	if len(eligible) == 0 {
		return map[string]int{}
	}

	seats := make(map[string]int)
	for range totalSeats {
		bestID := ""
		bestQ := -1.0
		for id, v := range eligible {
			q := float64(v) / divisor(seats[id])
			if q > bestQ || (q == bestQ && id < bestID) {
				bestQ = q
				bestID = id
			}
		}
		seats[bestID]++
	}
	return seats
}

func allocateHare(votes map[string]int, totalSeats int, threshold float64) map[string]int {
	return allocateHareWithParties(votes, totalSeats, threshold, nil)
}

func allocateHareWithParties(votes map[string]int, totalSeats int, threshold float64, parties []Party) map[string]int {
	if totalSeats <= 0 || len(votes) == 0 {
		return map[string]int{}
	}
	eligible, eligibleVotes := filterEligibleParties(votes, threshold, parties)
	if len(eligible) == 0 {
		return map[string]int{}
	}

	quota := float64(eligibleVotes) / float64(totalSeats)
	seats := make(map[string]int)
	remainders := make(map[string]float64, len(eligible))
	awarded := 0

	for id, v := range eligible {
		exact := float64(v) / quota
		whole := int(math.Floor(exact))
		if whole > 0 {
			seats[id] = whole
		}
		awarded += whole
		remainders[id] = exact - float64(whole)
	}

	for awarded < totalSeats && len(remainders) > 0 {
		bestID := ""
		bestRem := -1.0
		for id, rem := range remainders {
			if rem > bestRem || (rem == bestRem && id < bestID) {
				bestRem = rem
				bestID = id
			}
		}
		seats[bestID]++
		awarded++
		delete(remainders, bestID)
	}
	return seats
}

func allocateFPTP(votes map[string]int, totalSeats int) map[string]int {
	if totalSeats <= 0 || len(votes) == 0 {
		return map[string]int{}
	}
	bestID := ""
	bestVotes := 0
	for id, v := range votes {
		if v > bestVotes || (v == bestVotes && id < bestID) {
			bestVotes = v
			bestID = id
		}
	}
	if bestID == "" {
		return map[string]int{}
	}
	return map[string]int{bestID: totalSeats}
}

// SumSeats aggregates per-region seat maps into parliament-wide totals keyed by Party.ID.
func SumSeats(regionSeats map[string]map[string]int) map[string]int {
	totals := make(map[string]int)
	for _, seats := range regionSeats {
		for partyID, count := range seats {
			totals[partyID] += count
		}
	}
	return totals
}

// RollupGroupSeats aggregates national party seats into EU political group totals.
// Parties without a GroupID are assigned to NonInscritsID ("ni").
func RollupGroupSeats(seats map[string]int, parties []Party) map[string]int {
	groupOf := make(map[string]string, len(parties))
	for _, p := range parties {
		groupOf[p.ID] = p.GroupID
	}

	grouped := make(map[string]int)
	for partyID, count := range seats {
		if count <= 0 {
			continue
		}
		gid := groupOf[partyID]
		if gid == "" {
			gid = NonInscritsID
		}
		grouped[gid] += count
	}
	return grouped
}
