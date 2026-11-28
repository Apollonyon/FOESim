package sim

import (
	"cmp"
	"maps"
	"math"
	"slices"
)

// NationalMode identifies an optional cross-region seat allocation or runoff system.
type NationalMode string

const (
	NationalModeNone        NationalMode = ""
	NationalModePR          NationalMode = "national_pr"
	NationalModeMMPFixed    NationalMode = "mmp_fixed"    // Fixed-size MMP (DE 2025 Zweitstimmendeckung)
	NationalModeMMPLeveling NationalMode = "mmp_leveling" // Classic MMP with overhang + leveling seats
	NationalModeParallel    NationalMode = "parallel"     // Parallel mixed (MMM: direct + separate national PR)
	NationalModeRunoff      NationalMode = "runoff"       // National two-round runoff (e.g. Presidential)
)

// NationalRules configures national-level seat allocation, thresholds, two-vote
// split-ticket behavior, or national two-round runoffs.
type NationalRules struct {
	Mode              NationalMode     `json:"mode,omitempty"`
	TotalSeats        int              `json:"total_seats,omitempty"`         // 0 = sum of Region.Seats
	Method            AllocationMethod `json:"method,omitempty"`              // defaults to sainte_lague
	Threshold         float64          `json:"threshold,omitempty"`           // national hurdle in [0, 1], e.g. 0.05
	MinDirectMandates int              `json:"min_direct_mandates,omitempty"` // e.g. 3 (Grundmandatsklausel)
	SplitTicket       float64          `json:"split_ticket,omitempty"`        // [0, 1] Erststimme tactical squeeze vs list vote
	MaxLevelingSeats  int              `json:"max_leveling_seats,omitempty"`  // cap for mmp_leveling (0 = default cap)
	Runoff            RunoffConfig     `json:"runoff,omitzero"`               // config when Mode == "runoff"
}

// EffectiveMethod returns the national PR divisor method, defaulting to Sainte-Laguë.
func (nr NationalRules) EffectiveMethod() AllocationMethod {
	switch nr.Method {
	case MethodDHondt, MethodHare, MethodSainteLague:
		return nr.Method
	default:
		return MethodSainteLague
	}
}

// EffectiveMaxLeveling returns a bounded cap on leveling seats to prevent runaway
// parliament expansion under extreme overhang edge cases.
func (nr NationalRules) EffectiveMaxLeveling(baseSeats int) int {
	capSeats := nr.MaxLevelingSeats
	if capSeats <= 0 {
		capSeats = min(baseSeats, 250)
	}
	maxAllowed := max(0, MaxScenarioTotalSeats-baseSeats)
	return min(capSeats, maxAllowed)
}

// NationalAllocationResult holds the complete outcome of a cross-region national
// PR, MMP, or parallel mixed seat allocation.
type NationalAllocationResult struct {
	TotalSeats         int                       `json:"total_seats"`
	NationalSeats      map[string]int            `json:"national_seats"`
	RegionSeats        map[string]map[string]int `json:"region_seats"`
	DirectWins         map[string]int            `json:"direct_wins,omitempty"`
	UncoveredDistricts map[string][]string       `json:"uncovered_districts,omitempty"`
	OverhangSeats      map[string]int            `json:"overhang_seats,omitempty"`
}

// QualifyingNationalParties filters nationalVotes to parties eligible for national
// seat allocation under rules. A party with votes > 0 qualifies if it meets:
//  1. the national percentage threshold (v >= rules.Threshold * totalVotes), OR
//  2. the basic mandate clause (MinDirectMandates > 0 && directWins[id] >= MinDirectMandates), OR
//  3. a statutory minority exemption (Party.ExemptThreshold == true).
//
// If totalVotes == 0, an empty map is returned. If no party qualifies, all parties
// with positive votes are returned so seats never silently vanish.
func QualifyingNationalParties(
	nationalVotes map[string]int,
	directWins map[string]int,
	parties []Party,
	rules NationalRules,
) map[string]int {
	totalVotes := 0
	for _, v := range nationalVotes {
		if v > 0 {
			totalVotes += v
		}
	}
	if totalVotes == 0 {
		return map[string]int{}
	}

	exempt := make(map[string]bool)
	for _, p := range parties {
		if p.ExemptThreshold {
			exempt[p.ID] = true
		}
	}

	minVotes := rules.Threshold * float64(totalVotes)
	eligible := make(map[string]int, len(nationalVotes))
	for id, v := range nationalVotes {
		if v <= 0 {
			continue
		}
		meetsShare := float64(v) >= minVotes
		meetsDirect := rules.MinDirectMandates > 0 && directWins[id] >= rules.MinDirectMandates
		if meetsShare || meetsDirect || exempt[id] {
			eligible[id] = v
		}
	}

	if len(eligible) == 0 {
		for id, v := range nationalVotes {
			if v > 0 {
				eligible[id] = v
			}
		}
	}
	return eligible
}

func allocateWithMethod(votes map[string]int, seats int, method AllocationMethod) map[string]int {
	if seats <= 0 || len(votes) == 0 {
		return map[string]int{}
	}
	switch method {
	case MethodDHondt:
		return allocateHighestAverages(votes, seats, 0, func(s int) float64 { return float64(s + 1) })
	case MethodHare:
		return allocateHare(votes, seats, 0)
	default:
		return allocateHighestAverages(votes, seats, 0, func(s int) float64 { return float64(2*s + 1) })
	}
}

type districtWinInfo struct {
	districtID string
	winnerID   string
	share      float64
	votes      int
}

// AllocateNationalSeats computes cross-region seat allocations for national PR,
// fixed-size MMP (Zweitstimmendeckung), leveling MMP, and parallel mixed systems.
//
// regionListVotes maps regionID -> partyID -> list (Zweitstimme) votes.
// districtFirstVotes maps regionID -> districtID -> partyID -> constituency (Erststimme) votes.
// districtWinners maps regionID -> districtID -> winning partyID (optional; derived from
// districtFirstVotes when a district is absent from districtWinners).
func AllocateNationalSeats(
	sc Scenario,
	regionListVotes map[string]map[string]int,
	districtFirstVotes map[string]map[string]map[string]int,
	districtWinners map[string]map[string]string,
) NationalAllocationResult {
	rules := sc.Rules
	method := rules.EffectiveMethod()
	baseSeats := sc.TotalSeats()
	if baseSeats <= 0 {
		return NationalAllocationResult{
			NationalSeats: map[string]int{},
			RegionSeats:   map[string]map[string]int{},
		}
	}

	// Collect all unique parties across scenario and regions for exemption lookups.
	allParties := collectAllParties(sc)

	// Aggregate national list votes and per-region party votes.
	nationalVotes := make(map[string]int)
	regionIDs := make([]string, 0, len(sc.Regions))
	regionByID := make(map[string]Region, len(sc.Regions))
	for _, r := range sc.Regions {
		regionIDs = append(regionIDs, r.ID)
		regionByID[r.ID] = r
		for pid, v := range regionListVotes[r.ID] {
			if v > 0 {
				nationalVotes[pid] += v
			}
		}
	}

	// Resolve direct mandate winners and winning vote shares per region.
	directWins := make(map[string]int)
	regionDirectWins := make(map[string]map[string]int, len(sc.Regions))
	regionDistrictInfo := make(map[string][]districtWinInfo, len(sc.Regions))
	totalDirectMandates := 0

	for _, r := range sc.Regions {
		if r.DistrictSeats <= 0 {
			continue
		}
		rdw := make(map[string]int)
		dFirst := districtFirstVotes[r.ID]
		dWin := districtWinners[r.ID]

		distSet := make(map[string]struct{}, len(dFirst)+len(dWin))
		for did := range dFirst {
			if did != "" {
				distSet[did] = struct{}{}
			}
		}
		for did := range dWin {
			if did != "" {
				distSet[did] = struct{}{}
			}
		}

		for _, did := range slices.Sorted(maps.Keys(distSet)) {
			dv := dFirst[did]
			winner := ""
			winVotes := 0
			totalDV := 0
			if len(dv) > 0 {
				for _, v := range dv {
					if v > 0 {
						totalDV += v
					}
				}
				for pid := range allocateFPTP(dv, 1) {
					winner = pid
					winVotes = dv[pid]
				}
			}
			if winner == "" {
				winner = dWin[did]
			}
			if winner == "" {
				continue
			}
			share := 0.0
			if totalDV > 0 {
				share = float64(winVotes) / float64(totalDV)
			}
			directWins[winner] += r.DistrictSeats
			rdw[winner] += r.DistrictSeats
			totalDirectMandates += r.DistrictSeats
			regionDistrictInfo[r.ID] = append(regionDistrictInfo[r.ID], districtWinInfo{
				districtID: did,
				winnerID:   winner,
				share:      share,
				votes:      winVotes,
			})
		}
		regionDirectWins[r.ID] = rdw
	}

	qualifying := QualifyingNationalParties(nationalVotes, directWins, allParties, rules)

	regionSeats := make(map[string]map[string]int, len(sc.Regions))
	for _, rid := range regionIDs {
		regionSeats[rid] = make(map[string]int)
	}

	switch rules.Mode {
	case NationalModeParallel:
		// Parallel mixed (MMM): keep all direct mandates and allocate remaining seats nationally.
		listPool := max(0, baseSeats-totalDirectMandates)
		natListSeats := allocateWithMethod(qualifying, listPool, method)
		distributePartySeatsToRegions(natListSeats, regionIDs, regionListVotes, regionSeats, method)

		natTotal := make(map[string]int, len(natListSeats)+len(directWins))
		for _, rid := range regionIDs {
			for pid, c := range regionDirectWins[rid] {
				if c > 0 {
					regionSeats[rid][pid] += c
				}
			}
			for pid, c := range regionSeats[rid] {
				if c > 0 {
					natTotal[pid] += c
				}
			}
		}
		totalAllocated := 0
		for _, c := range natTotal {
			totalAllocated += c
		}
		return NationalAllocationResult{
			TotalSeats:    totalAllocated,
			NationalSeats: natTotal,
			RegionSeats:   regionSeats,
			DirectWins:    directWins,
		}

	case NationalModeMMPLeveling:
		// Classic compensatory MMP with overhang and leveling seats.
		natSeats := allocateWithMethod(qualifying, baseSeats, method)
		distributePartySeatsToRegions(natSeats, regionIDs, regionListVotes, regionSeats, method)

		// Compute per-party minimum required seats (direct wins per region cannot be reduced).
		minPartySeats := make(map[string]int, len(directWins))
		overhang := make(map[string]int)
		totalOverhang := 0
		for _, rid := range regionIDs {
			for pid, dw := range regionDirectWins[rid] {
				if dw <= 0 {
					continue
				}
				alloc := regionSeats[rid][pid]
				if dw > alloc {
					diff := dw - alloc
					overhang[pid] += diff
					totalOverhang += diff
				}
			}
		}
		for pid, dw := range directWins {
			if dw > 0 {
				minPartySeats[pid] = dw
			}
		}

		finalSize := baseSeats
		if totalOverhang > 0 && len(qualifying) > 0 {
			maxTotal := baseSeats + rules.EffectiveMaxLeveling(baseSeats)
			// Find smallest parliament size in [baseSeats, maxTotal] where every qualifying
			// party's proportional national entitlement covers its national direct wins + regional overhangs.
			// Use binary search for speed (monotonic in total seats for Sainte-Laguë/D'Hondt).
			lo, hi := baseSeats, maxTotal
			bestSize := maxTotal
			for lo <= hi {
				mid := lo + (hi-lo)/2
				candNat := allocateWithMethod(qualifying, mid, method)
				candReg := make(map[string]map[string]int, len(regionIDs))
				for _, rid := range regionIDs {
					candReg[rid] = make(map[string]int)
				}
				distributePartySeatsToRegions(candNat, regionIDs, regionListVotes, candReg, method)

				covers := true
				for pid := range qualifying {
					if candNat[pid] < minPartySeats[pid] {
						covers = false
						break
					}
					for _, rid := range regionIDs {
						if candReg[rid][pid] < regionDirectWins[rid][pid] {
							covers = false
							break
						}
					}
					if !covers {
						break
					}
				}
				if covers {
					bestSize = mid
					hi = mid - 1
				} else {
					lo = mid + 1
				}
			}
			finalSize = bestSize
			natSeats = allocateWithMethod(qualifying, finalSize, method)
			for _, rid := range regionIDs {
				regionSeats[rid] = make(map[string]int)
			}
			distributePartySeatsToRegions(natSeats, regionIDs, regionListVotes, regionSeats, method)
		}

		// Guarantee every direct mandate winner keeps their seat even if non-qualifying
		// or if the leveling cap was reached.
		finalNat := make(map[string]int, len(natSeats)+len(directWins))
		actualOverhang := make(map[string]int)
		totalAllocated := 0
		for _, rid := range regionIDs {
			for pid, dw := range regionDirectWins[rid] {
				if dw > regionSeats[rid][pid] {
					actualOverhang[pid] += dw - regionSeats[rid][pid]
					regionSeats[rid][pid] = dw
				}
			}
			for pid, c := range regionSeats[rid] {
				if c > 0 {
					finalNat[pid] += c
					totalAllocated += c
				}
			}
		}
		if len(actualOverhang) == 0 {
			actualOverhang = nil
		}
		return NationalAllocationResult{
			TotalSeats:    totalAllocated,
			NationalSeats: finalNat,
			RegionSeats:   regionSeats,
			DirectWins:    directWins,
			OverhangSeats: actualOverhang,
		}

	case NationalModeMMPFixed:
		// Germany 2025 Bundestag reform (Zweitstimmendeckung):
		// Fixed parliament size; each party's regional seat allocation caps its direct
		// constituency winners in that region. Excess winners with the lowest first-vote
		// share are dropped (verwaiste Direktmandate).
		natSeats := allocateWithMethod(qualifying, baseSeats, method)
		distributePartySeatsToRegions(natSeats, regionIDs, regionListVotes, regionSeats, method)

		var uncovered map[string][]string
		for _, rid := range regionIDs {
			infos := regionDistrictInfo[rid]
			if len(infos) == 0 {
				continue
			}
			byParty := make(map[string][]districtWinInfo)
			for _, inf := range infos {
				byParty[inf.winnerID] = append(byParty[inf.winnerID], inf)
			}
			for _, pid := range slices.Sorted(maps.Keys(byParty)) {
				wins := byParty[pid]
				allowed := regionSeats[rid][pid]
				rSeats := regionByID[rid].DistrictSeats
				if rSeats <= 0 {
					rSeats = 1
				}
				maxDirect := allowed / rSeats
				if len(wins) <= maxDirect {
					continue
				}
				// Sort ascending by first-vote share (then votes, then districtID) so the
				// weakest direct winners are marked uncovered first (§ 6 BWahlG 2023).
				slices.SortFunc(wins, func(a, b districtWinInfo) int {
					if c := cmp.Compare(a.share, b.share); c != 0 {
						return c
					}
					if c := cmp.Compare(a.votes, b.votes); c != 0 {
						return c
					}
					return cmp.Compare(a.districtID, b.districtID)
				})
				dropCount := len(wins) - maxDirect
				if uncovered == nil {
					uncovered = make(map[string][]string)
				}
				for i := range dropCount {
					uncovered[rid] = append(uncovered[rid], wins[i].districtID)
				}
				slices.Sort(uncovered[rid])
			}
		}

		totalAllocated := 0
		for _, c := range natSeats {
			totalAllocated += c
		}
		return NationalAllocationResult{
			TotalSeats:         totalAllocated,
			NationalSeats:      natSeats,
			RegionSeats:        regionSeats,
			DirectWins:         directWins,
			UncoveredDistricts: uncovered,
		}

	default:
		// NationalModePR: allocate totalSeats nationally, then distribute per party across regions.
		natSeats := allocateWithMethod(qualifying, baseSeats, method)
		distributePartySeatsToRegions(natSeats, regionIDs, regionListVotes, regionSeats, method)
		totalAllocated := 0
		for _, c := range natSeats {
			totalAllocated += c
		}
		return NationalAllocationResult{
			TotalSeats:    totalAllocated,
			NationalSeats: natSeats,
			RegionSeats:   regionSeats,
		}
	}
}

// distributePartySeatsToRegions performs Unterverteilung: splits each party's
// national seat count across regions proportionally to its regional list votes.
func distributePartySeatsToRegions(
	natSeats map[string]int,
	regionIDs []string,
	regionListVotes map[string]map[string]int,
	regionSeats map[string]map[string]int,
	method AllocationMethod,
) {
	for _, pid := range slices.Sorted(maps.Keys(natSeats)) {
		seats := natSeats[pid]
		if seats <= 0 {
			continue
		}
		regVotesForParty := make(map[string]int, len(regionIDs))
		for _, rid := range regionIDs {
			if v := regionListVotes[rid][pid]; v > 0 {
				regVotesForParty[rid] = v
			}
		}
		if len(regVotesForParty) == 0 {
			// Fallback if votes haven't been reported yet: assign to first region.
			if len(regionIDs) > 0 {
				regionSeats[regionIDs[0]][pid] += seats
			}
			continue
		}
		split := allocateWithMethod(regVotesForParty, seats, method)
		for rid, c := range split {
			if c > 0 {
				regionSeats[rid][pid] += c
			}
		}
	}
}

func collectAllParties(sc Scenario) []Party {
	seen := make(map[string]bool, len(sc.Parties))
	out := make([]Party, 0, len(sc.Parties))
	for _, p := range sc.Parties {
		if p.ID != "" && !seen[p.ID] {
			seen[p.ID] = true
			out = append(out, p)
		}
	}
	for _, r := range sc.Regions {
		for _, p := range r.Parties {
			if p.ID != "" && !seen[p.ID] {
				seen[p.ID] = true
				out = append(out, p)
			}
		}
	}
	return out
}

// ComputeSplitTicketFirstVotes derives constituency-level Erststimme votes from
// sincere district list votes by applying FPTP top-2 tactical squeeze with strength
// splitStrength (in [0, 1]). Preserves total votes cast.
func ComputeSplitTicketFirstVotes(listVotes map[string]int, parties []Party, splitStrength float64) map[string]int {
	if splitStrength <= 0 || isNonFinite(splitStrength) || len(listVotes) < 3 {
		return maps.Clone(listVotes)
	}
	return ApplyTacticalSqueeze(listVotes, parties, MethodFPTP, 0, math.Min(1.0, splitStrength))
}
