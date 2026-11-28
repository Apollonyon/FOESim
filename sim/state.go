package sim

import (
	"maps"
	"math"
	"slices"
)

type ElectionState struct {
	scenario             Scenario
	usesNational         bool
	temperature          float64
	regionByID           map[string]Region
	partyGroup           map[string]map[string]string
	euGroups             []EUGroup
	tallies              map[string]map[string]int
	firstTallies         map[string]map[string]int
	exitVotes            map[string]map[string]int
	regionEligible       map[string]int
	districtTallies      map[string]map[string]map[string]int
	districtFirstTallies map[string]map[string]map[string]int
	districtEligible     map[string]map[string]int
	regionDistricts      map[string][]string
	districtWinners      map[string]map[string]string
	uncoveredDistricts   map[string][]string
	nationalRunoff       *RunoffResult
	regionRunoffs        map[string]RunoffResult
	districtRunoffs      map[string]map[string]RunoffResult
	regionSTVTraces      map[string][]STVRound
	regionSeats          map[string]map[string]int
	regionGroupSeats     map[string]map[string]int
	euSeats              map[string]int
	coalitions           []Coalition
	precinctPct          map[string]float64
	regionPctSum         map[string]float64
	regionTotalPrecincts map[string]int
	sumPct               float64
	completed            int
	totalPrecincts       int
}

func NewElectionState(s Scenario) *ElectionState {
	usesNational := s.UsesNationalParties()
	e := &ElectionState{
		scenario:             s,
		usesNational:         usesNational,
		temperature:          0.45,
		euGroups:             s.EffectiveGroups(),
		regionByID:           make(map[string]Region, len(s.Regions)),
		tallies:              make(map[string]map[string]int, len(s.Regions)),
		firstTallies:         make(map[string]map[string]int, len(s.Regions)),
		regionEligible:       make(map[string]int, len(s.Regions)),
		districtTallies:      make(map[string]map[string]map[string]int),
		districtFirstTallies: make(map[string]map[string]map[string]int),
		districtEligible:     make(map[string]map[string]int),
		regionDistricts:      make(map[string][]string),
		districtWinners:      make(map[string]map[string]string),
		regionRunoffs:        make(map[string]RunoffResult),
		districtRunoffs:      make(map[string]map[string]RunoffResult),
		regionSTVTraces:      make(map[string][]STVRound),
		regionSeats:          make(map[string]map[string]int, len(s.Regions)),
		regionGroupSeats:     make(map[string]map[string]int, len(s.Regions)),
		euSeats:              make(map[string]int),
		regionPctSum:         make(map[string]float64, len(s.Regions)),
		regionTotalPrecincts: make(map[string]int, len(s.Regions)),
	}
	if usesNational {
		e.partyGroup = make(map[string]map[string]string, len(s.Regions))
	}

	for _, r := range s.Regions {
		e.regionByID[r.ID] = r
		e.tallies[r.ID] = make(map[string]int)
		e.firstTallies[r.ID] = make(map[string]int)
		pc := r.EffectivePrecinctCount()
		e.regionTotalPrecincts[r.ID] = pc
		e.totalPrecincts += pc
		if r.DistrictSeats > 0 {
			e.districtTallies[r.ID] = make(map[string]map[string]int)
			e.districtFirstTallies[r.ID] = make(map[string]map[string]int)
			e.districtEligible[r.ID] = make(map[string]int)
			e.regionDistricts[r.ID] = r.DistrictIDs()
			e.districtWinners[r.ID] = make(map[string]string)
			if r.Method == MethodRunoff {
				e.districtRunoffs[r.ID] = make(map[string]RunoffResult)
			}
		}
		if usesNational {
			parties := r.EffectiveParties(s.Parties)
			pg := make(map[string]string, len(parties))
			for _, p := range parties {
				gid := p.GroupID
				if gid == "" {
					gid = NonInscritsID
				}
				pg[p.ID] = gid
			}
			e.partyGroup[r.ID] = pg
		}
	}

	e.precinctPct = make(map[string]float64, e.totalPrecincts)

	return e
}

// SetTemperature configures the voter temperature used for live Round 2 runoff transfers.
func (e *ElectionState) SetTemperature(t float64) {
	if t > 0 && !isNonFinite(t) {
		e.temperature = t
	}
}

// SeedExitVotes stores correlated exit-poll regional votes for smooth Hochrechnung
// blending in national-rules elections (national PR, MMP, national runoff) before
// all regions have finished counting. At 100% counted, live tallies completely replace exit votes.
func (e *ElectionState) SeedExitVotes(regionVotes map[string]map[string]int) {
	if len(regionVotes) == 0 {
		return
	}
	e.exitVotes = make(map[string]map[string]int, len(regionVotes))
	for rid, v := range regionVotes {
		if _, ok := e.regionByID[rid]; ok {
			e.exitVotes[rid] = maps.Clone(v)
		}
	}
}

// SeedUncoveredDistricts seeds initial uncovered direct mandates (DE 2025 Zweitstimmendeckung).
func (e *ElectionState) SeedUncoveredDistricts(uncovered map[string][]string) {
	if len(uncovered) == 0 {
		e.uncoveredDistricts = nil
		return
	}
	e.uncoveredDistricts = make(map[string][]string, len(uncovered))
	for rid, list := range uncovered {
		if _, ok := e.regionByID[rid]; ok && len(list) > 0 {
			e.uncoveredDistricts[rid] = slices.Clone(list)
		}
	}
}

// SeedNationalRunoff seeds initial national and regional runoff projections from exit polls.
func (e *ElectionState) SeedNationalRunoff(nat *RunoffResult, regRunoffs map[string]RunoffResult) {
	if nat != nil {
		cp := cloneRunoffResult(*nat)
		e.nationalRunoff = &cp
	}
	for rid, rr := range regRunoffs {
		if _, ok := e.regionByID[rid]; ok {
			e.regionRunoffs[rid] = cloneRunoffResult(rr)
		}
	}
}

func (e *ElectionState) Apply(rep PrecinctReport) bool {
	reg, ok := e.regionByID[rep.RegionID]
	if !ok {
		return false
	}

	prev := e.precinctPct[rep.PrecinctID]
	cur := rep.ReportedPct
	if cur <= 0 || cur > 1.0 {
		cur = 1.0
	}
	deltaPct := 0.0
	if cur > prev {
		deltaPct = cur - prev
		e.sumPct += deltaPct
		e.regionPctSum[rep.RegionID] += deltaPct
		e.precinctPct[rep.PrecinctID] = cur
		if prev < 1.0 && cur >= 1.0 {
			e.completed++
		}
	}

	deltaElig := int(math.Round(float64(rep.EligibleVoters) * deltaPct))
	if deltaElig > 0 {
		e.regionEligible[rep.RegionID] += deltaElig
	}

	for partyID, v := range rep.Votes {
		e.tallies[rep.RegionID][partyID] += v
	}
	firstSrc := rep.FirstVotes
	if len(firstSrc) > 0 {
		for partyID, v := range firstSrc {
			e.firstTallies[rep.RegionID][partyID] += v
		}
	}
	if reg.DistrictSeats > 0 && rep.DistrictID != "" {
		dt := e.districtTallies[rep.RegionID]
		if dt[rep.DistrictID] == nil {
			dt[rep.DistrictID] = make(map[string]int, len(rep.Votes))
		}
		for partyID, v := range rep.Votes {
			dt[rep.DistrictID][partyID] += v
		}
		if len(firstSrc) > 0 {
			dft := e.districtFirstTallies[rep.RegionID]
			if dft[rep.DistrictID] == nil {
				dft[rep.DistrictID] = make(map[string]int, len(firstSrc))
			}
			for partyID, v := range firstSrc {
				dft[rep.DistrictID][partyID] += v
			}
		}
		if deltaElig > 0 {
			e.districtEligible[rep.RegionID][rep.DistrictID] += deltaElig
		}
	}

	// National-rules modes (National PR, MMP Fixed, MMP Leveling, Parallel, National Runoff)
	if e.scenario.Rules.Mode != NationalModeNone {
		return e.applyNationalRules(rep, reg)
	}

	// Standard regional / district modes
	effParties := reg.EffectiveParties(e.scenario.Parties)
	var newSeats map[string]int
	if reg.DistrictSeats > 0 {
		var liveWinners map[string]string
		if reg.Method == MethodRunoff {
			newSeats, liveWinners = e.allocateRunoffDistricts(rep.RegionID, reg, effParties)
		} else {
			newSeats, liveWinners = allocateRegionSeatsWithDistricts(
				e.tallies[rep.RegionID],
				e.districtTallies[rep.RegionID],
				reg,
				effParties,
				e.regionDistricts[rep.RegionID],
			)
		}
		// Preserve exit-poll winners for districts with 0 votes reported so far so
		// total seat counts stay constant while partial counts stream in.
		mergedWinners := e.districtWinners[rep.RegionID]
		if mergedWinners == nil {
			mergedWinners = make(map[string]string, len(liveWinners))
			e.districtWinners[rep.RegionID] = mergedWinners
		}
		for did, winner := range liveWinners {
			mergedWinners[did] = winner
		}
		for _, did := range e.regionDistricts[rep.RegionID] {
			if _, reported := liveWinners[did]; reported {
				continue
			}
			if prevWinner := mergedWinners[did]; prevWinner != "" {
				newSeats[prevWinner] += reg.DistrictSeats
			}
		}
	} else {
		switch reg.Method {
		case MethodRunoff:
			elig := e.regionEligible[rep.RegionID]
			if elig <= 0 {
				elig = reg.TotalPopulation()
			}
			var rres RunoffResult
			newSeats, rres = AllocateRunoff(e.tallies[rep.RegionID], reg.Seats, elig, effParties, reg.Runoff, e.temperature)
			e.regionRunoffs[rep.RegionID] = rres
		case MethodSTV:
			res := AllocateSTVWithTrace(e.tallies[rep.RegionID], reg.Seats, effParties)
			newSeats = res.Seats
			e.regionSTVTraces[rep.RegionID] = res.Rounds
		case MethodIRV:
			res := AllocateIRVWithTrace(e.tallies[rep.RegionID], reg.Seats, effParties)
			newSeats = res.Seats
			e.regionSTVTraces[rep.RegionID] = res.Rounds
		default:
			newSeats = AllocateSeats(e.tallies[rep.RegionID], reg, effParties)
		}
	}

	if e.updateRegionSeats(rep.RegionID, newSeats) {
		if !e.scenario.Meta.HideCoalitions {
			e.coalitions = FindCoalitions(e.euSeats, e.euGroups, 5)
		}
		return true
	}
	return false
}

func (e *ElectionState) allocateRunoffDistricts(regionID string, reg Region, parties []Party) (map[string]int, map[string]string) {
	districts := e.regionDistricts[regionID]
	dVotesMap := e.districtTallies[regionID]
	dEligMap := e.districtEligible[regionID]
	if e.districtRunoffs[regionID] == nil {
		e.districtRunoffs[regionID] = make(map[string]RunoffResult)
	}

	totalSeats := make(map[string]int)
	liveWinners := make(map[string]string, len(districts))

	atLarge := reg.Seats - len(districts)*reg.DistrictSeats
	if atLarge > 0 {
		atLargeReg := reg
		atLargeReg.Seats = atLarge
		for pid, c := range AllocateSeats(e.tallies[regionID], atLargeReg, parties) {
			if c > 0 {
				totalSeats[pid] += c
			}
		}
	}

	for _, did := range districts {
		dv := dVotesMap[did]
		if len(dv) == 0 {
			continue
		}
		elig := dEligMap[did]
		if elig <= 0 {
			elig = estimateDistrictEligible(reg, dv)
		}
		seats, rres := AllocateRunoff(dv, reg.DistrictSeats, elig, parties, reg.Runoff, e.temperature)
		e.districtRunoffs[regionID][did] = rres
		for pid, c := range seats {
			if c > 0 {
				totalSeats[pid] += c
				liveWinners[did] = pid
			}
		}
	}
	return totalSeats, liveWinners
}

func (e *ElectionState) projectedRegionVotes() map[string]map[string]int {
	if len(e.exitVotes) == 0 {
		return e.tallies
	}
	out := make(map[string]map[string]int, len(e.scenario.Regions))
	for _, r := range e.scenario.Regions {
		live := e.tallies[r.ID]
		exitV := e.exitVotes[r.ID]
		totP := max(1, e.regionTotalPrecincts[r.ID])
		frac := math.Min(1.0, math.Max(0.0, e.regionPctSum[r.ID]/float64(totP)))
		if frac >= 0.999 || len(exitV) == 0 {
			out[r.ID] = live
			continue
		}
		if frac <= 0.0001 {
			out[r.ID] = exitV
			continue
		}
		rem := 1.0 - frac
		blended := make(map[string]int, max(len(live), len(exitV)))
		for pid, v := range live {
			blended[pid] += v
		}
		for pid, v := range exitV {
			blended[pid] += int(math.Round(float64(v) * rem))
		}
		out[r.ID] = blended
	}
	return out
}

func (e *ElectionState) applyNationalRules(rep PrecinctReport, reg Region) bool {
	// Update live winner for the reporting district when district-tier seats exist.
	if reg.DistrictSeats > 0 && rep.DistrictID != "" {
		dv := e.districtFirstTallies[rep.RegionID][rep.DistrictID]
		if len(dv) == 0 {
			dv = e.districtTallies[rep.RegionID][rep.DistrictID]
		}
		if len(dv) > 0 {
			if e.districtWinners[rep.RegionID] == nil {
				e.districtWinners[rep.RegionID] = make(map[string]string)
			}
			for pid := range allocateFPTP(dv, 1) {
				e.districtWinners[rep.RegionID][rep.DistrictID] = pid
			}
		}
	}

	projVotes := e.projectedRegionVotes()

	if e.scenario.Rules.Mode == NationalModeRunoff {
		eligSlice := make([]int, len(e.scenario.Regions))
		for i, r := range e.scenario.Regions {
			totP := max(1, e.regionTotalPrecincts[r.ID])
			frac := e.regionPctSum[r.ID] / float64(totP)
			el := e.regionEligible[r.ID]
			if (len(e.exitVotes) > 0 && frac < 0.999) || el <= 0 {
				el = r.TotalPopulation()
			}
			eligSlice[i] = el
		}
		natRes, regRunoffs, newRegSeats := computeNationalRunoffOutcome(e.scenario, projVotes, eligSlice, e.temperature)
		e.nationalRunoff = &natRes
		e.regionRunoffs = regRunoffs
		return e.updateAllRegionSeats(newRegSeats)
	}

	// Build effective district first-vote map (prefer FirstVotes when present, else Votes).
	effDistVotes := make(map[string]map[string]map[string]int, len(e.scenario.Regions))
	for _, r := range e.scenario.Regions {
		if r.DistrictSeats <= 0 {
			continue
		}
		if dft := e.districtFirstTallies[r.ID]; len(dft) > 0 {
			effDistVotes[r.ID] = dft
		} else {
			effDistVotes[r.ID] = e.districtTallies[r.ID]
		}
	}

	res := AllocateNationalSeats(e.scenario, projVotes, effDistVotes, e.districtWinners)
	e.uncoveredDistricts = res.UncoveredDistricts
	return e.updateAllRegionSeats(res.RegionSeats)
}

func (e *ElectionState) updateAllRegionSeats(newAll map[string]map[string]int) bool {
	euChanged := false
	for _, r := range e.scenario.Regions {
		ns := newAll[r.ID]
		if ns == nil {
			ns = map[string]int{}
		}
		if e.updateRegionSeats(r.ID, ns) {
			euChanged = true
		}
	}
	if euChanged && !e.scenario.Meta.HideCoalitions {
		e.coalitions = FindCoalitions(e.euSeats, e.euGroups, 5)
	}
	return euChanged
}

func (e *ElectionState) SeedSeats(regionSeats map[string]map[string]int) {
	for rid, seats := range regionSeats {
		if _, ok := e.regionByID[rid]; !ok {
			continue
		}
		e.updateRegionSeats(rid, maps.Clone(seats))
	}
	if !e.scenario.Meta.HideCoalitions {
		e.coalitions = FindCoalitions(e.euSeats, e.euGroups, 5)
	}
}

// SeedDistrictWinners seeds initial per-district winners (e.g. from exit polls)
// for two-tier regions before all districts have reported votes.
func (e *ElectionState) SeedDistrictWinners(winners map[string]map[string]string) {
	for rid, dw := range winners {
		if _, ok := e.regionByID[rid]; !ok {
			continue
		}
		e.districtWinners[rid] = maps.Clone(dw)
	}
}

// DistrictWinners returns a defensive copy of the current winning party ID per DistrictID
// for regionID, or nil if regionID does not use district-tier seats.
func (e *ElectionState) DistrictWinners(regionID string) map[string]string {
	if len(e.districtWinners[regionID]) == 0 {
		return nil
	}
	return maps.Clone(e.districtWinners[regionID])
}

// UncoveredDistricts returns a copy of uncovered direct mandates for regionID (DE 2025).
func (e *ElectionState) UncoveredDistricts(regionID string) []string {
	if len(e.uncoveredDistricts[regionID]) == 0 {
		return nil
	}
	return slices.Clone(e.uncoveredDistricts[regionID])
}

// AllUncoveredDistricts returns a copy of all uncovered direct mandates by region.
func (e *ElectionState) AllUncoveredDistricts() map[string][]string {
	if len(e.uncoveredDistricts) == 0 {
		return nil
	}
	out := make(map[string][]string, len(e.uncoveredDistricts))
	for rid, list := range e.uncoveredDistricts {
		if len(list) > 0 {
			out[rid] = slices.Clone(list)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// NationalRunoff returns a defensive copy of the current national runoff state, or nil.
func (e *ElectionState) NationalRunoff() *RunoffResult {
	if e.nationalRunoff == nil {
		return nil
	}
	cp := cloneRunoffResult(*e.nationalRunoff)
	return &cp
}

// RegionRunoff returns a defensive copy of the runoff result for regionID, or nil.
func (e *ElectionState) RegionRunoff(regionID string) *RunoffResult {
	rr, ok := e.regionRunoffs[regionID]
	if !ok {
		return nil
	}
	cp := cloneRunoffResult(rr)
	return &cp
}

// AllRegionRunoffs returns a defensive copy of all per-region runoff results.
func (e *ElectionState) AllRegionRunoffs() map[string]RunoffResult {
	if len(e.regionRunoffs) == 0 {
		return nil
	}
	out := make(map[string]RunoffResult, len(e.regionRunoffs))
	for rid, rr := range e.regionRunoffs {
		out[rid] = cloneRunoffResult(rr)
	}
	return out
}

// DistrictRunoff returns a defensive copy of the runoff result for one district, or nil.
func (e *ElectionState) DistrictRunoff(regionID, districtID string) *RunoffResult {
	dm := e.districtRunoffs[regionID]
	if dm == nil {
		return nil
	}
	rr, ok := dm[districtID]
	if !ok {
		return nil
	}
	cp := cloneRunoffResult(rr)
	return &cp
}

// AllDistrictRunoffs returns a defensive copy of all district-level runoff results.
func (e *ElectionState) AllDistrictRunoffs() map[string]map[string]RunoffResult {
	if len(e.districtRunoffs) == 0 {
		return nil
	}
	out := make(map[string]map[string]RunoffResult)
	for rid, dm := range e.districtRunoffs {
		if len(dm) == 0 {
			continue
		}
		cp := make(map[string]RunoffResult, len(dm))
		for did, rr := range dm {
			cp[did] = cloneRunoffResult(rr)
		}
		out[rid] = cp
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// RegionSTVTrace returns a defensive copy of the IRV/STV round trace for regionID.
func (e *ElectionState) RegionSTVTrace(regionID string) []STVRound {
	tr := e.regionSTVTraces[regionID]
	if len(tr) == 0 {
		return nil
	}
	out := make([]STVRound, len(tr))
	for i, r := range tr {
		r.Tallies = maps.Clone(r.Tallies)
		r.Elected = slices.Clone(r.Elected)
		out[i] = r
	}
	return out
}

// AllSTVTraces returns defensive copies of all region IRV/STV round traces.
func (e *ElectionState) AllSTVTraces() map[string][]STVRound {
	if len(e.regionSTVTraces) == 0 {
		return nil
	}
	out := make(map[string][]STVRound, len(e.regionSTVTraces))
	for rid := range e.regionSTVTraces {
		if tr := e.RegionSTVTrace(rid); len(tr) > 0 {
			out[rid] = tr
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// AllRegionSeats returns a defensive copy of all regions' current seat maps.
func (e *ElectionState) AllRegionSeats() map[string]map[string]int {
	out := make(map[string]map[string]int, len(e.regionSeats))
	for rid, s := range e.regionSeats {
		out[rid] = maps.Clone(s)
	}
	return out
}

func (e *ElectionState) rollupRegion(regionID string, seats map[string]int) map[string]int {
	grouped := make(map[string]int, len(seats))
	pg := e.partyGroup[regionID]
	for pid, count := range seats {
		if count <= 0 {
			continue
		}
		if !e.usesNational {
			grouped[pid] += count
			continue
		}
		gid := pg[pid]
		if gid == "" {
			gid = NonInscritsID
		}
		grouped[gid] += count
	}
	return grouped
}

func (e *ElectionState) updateRegionSeats(regionID string, newSeats map[string]int) bool {
	if maps.Equal(e.regionSeats[regionID], newSeats) {
		return false
	}
	e.regionSeats[regionID] = newSeats

	oldGrp := e.regionGroupSeats[regionID]
	newGrp := e.rollupRegion(regionID, newSeats)
	if maps.Equal(oldGrp, newGrp) {
		return false
	}

	for gid, c := range oldGrp {
		if c == 0 {
			continue
		}
		e.euSeats[gid] -= c
		if e.euSeats[gid] <= 0 {
			delete(e.euSeats, gid)
		}
	}
	for gid, c := range newGrp {
		if c > 0 {
			e.euSeats[gid] += c
		}
	}
	e.regionGroupSeats[regionID] = newGrp
	return true
}

func (e *ElectionState) RegionVotes(regionID string) map[string]int {
	return maps.Clone(e.tallies[regionID])
}

// RegionFirstVotes returns a copy of accumulated Erststimme (constituency) votes for regionID,
// or nil when the scenario does not produce separate first-vote tallies.
func (e *ElectionState) RegionFirstVotes(regionID string) map[string]int {
	if len(e.firstTallies[regionID]) == 0 {
		return nil
	}
	return maps.Clone(e.firstTallies[regionID])
}

func (e *ElectionState) RegionSeats(regionID string) map[string]int {
	return maps.Clone(e.regionSeats[regionID])
}

func (e *ElectionState) EUSeats() map[string]int {
	return maps.Clone(e.euSeats)
}

func (e *ElectionState) Coalitions() []Coalition {
	if len(e.coalitions) == 0 {
		return nil
	}
	out := make([]Coalition, len(e.coalitions))
	for i, c := range e.coalitions {
		c.GroupIDs = slices.Clone(c.GroupIDs)
		c.Names = slices.Clone(c.Names)
		out[i] = c
	}
	return out
}

func (e *ElectionState) Progress() (completed, total int, countedPct float64) {
	if e.totalPrecincts > 0 {
		countedPct = (e.sumPct / float64(e.totalPrecincts)) * 100
	}
	return e.completed, e.totalPrecincts, countedPct
}
