package sim

import (
	"slices"
	"testing"
)

func TestQualifyingNationalParties(t *testing.T) {
	parties := []Party{
		{ID: "cdu", Name: "CDU"},
		{ID: "afd", Name: "AfD"},
		{ID: "spd", Name: "SPD"},
		{ID: "grn", Name: "Greens"},
		{ID: "linke", Name: "Die Linke"},
		{ID: "bsw", Name: "BSW"},
		{ID: "fdp", Name: "FDP"},
		{ID: "ssw", Name: "SSW", ExemptThreshold: true},
	}
	// Total = 100,000 votes so percentages are exact.
	votes := map[string]int{
		"cdu":   30000, // 30.0%
		"afd":   20000, // 20.0%
		"spd":   20000, // 20.0%
		"grn":   16080, // 16.08%
		"linke": 4500,  // 4.50% (< 5% but 3 direct wins -> Grundmandatsklausel!)
		"bsw":   4970,  // 4.97% (< 5%, 0 direct wins -> excluded!)
		"fdp":   4300,  // 4.30%
		"ssw":   150,   // 0.15% (exempt minority party -> included!)
	}
	directWins := map[string]int{
		"cdu":   180,
		"afd":   42,
		"linke": 3,
		"bsw":   0,
	}
	rules := NationalRules{
		Mode:              NationalModeMMPFixed,
		Method:            MethodSainteLague,
		Threshold:         0.05,
		MinDirectMandates: 3,
	}

	got := QualifyingNationalParties(votes, directWins, parties, rules)
	if _, ok := got["cdu"]; !ok {
		t.Fatalf("expected cdu to qualify")
	}
	if _, ok := got["afd"]; !ok {
		t.Fatalf("expected afd to qualify")
	}
	if _, ok := got["linke"]; !ok {
		t.Fatalf("expected linke to qualify via Grundmandatsklausel (3 direct wins)")
	}
	if _, ok := got["ssw"]; !ok {
		t.Fatalf("expected ssw to qualify via ExemptThreshold")
	}
	if _, ok := got["bsw"]; ok {
		t.Fatalf("expected bsw (4.97%%, 0 direct wins) to be excluded")
	}
	if _, ok := got["fdp"]; ok {
		t.Fatalf("expected fdp (4.3%%, 0 direct wins) to be excluded")
	}

	// Fallback when nobody meets threshold: keep all positive-vote parties.
	fallback := QualifyingNationalParties(map[string]int{"a": 100, "b": 100}, nil, nil, NationalRules{Threshold: 0.90})
	if len(fallback) != 2 {
		t.Fatalf("expected fallback to keep both parties, got %v", fallback)
	}
	if empty := QualifyingNationalParties(map[string]int{}, nil, nil, rules); len(empty) != 0 {
		t.Fatalf("expected empty map for zero votes, got %v", empty)
	}
}

func TestAllocateNationalSeats_MMPFixed_Zweitstimmendeckung(t *testing.T) {
	sc := Scenario{
		Name: "DE Test",
		Rules: NationalRules{
			Mode:              NationalModeMMPFixed,
			TotalSeats:        20,
			Method:            MethodSainteLague,
			Threshold:         0.05,
			MinDirectMandates: 3,
		},
		Parties: []Party{
			{ID: "cdu", Name: "CDU"},
			{ID: "spd", Name: "SPD"},
			{ID: "grn", Name: "Greens"},
			{ID: "bsw", Name: "BSW"},
		},
		Regions: []Region{
			{ID: "by", Name: "Bavaria", Seats: 10, DistrictSeats: 1},
			{ID: "nw", Name: "NRW", Seats: 10, DistrictSeats: 1},
		},
	}

	// CDU wins 40% list votes -> ~8 national seats (4 in BY, 4 in NW),
	// but wins 6 direct districts in BY -> 2 weakest BY districts must be uncovered!
	regionListVotes := map[string]map[string]int{
		"by": {"cdu": 4000, "spd": 3000, "grn": 2700, "bsw": 300},
		"nw": {"cdu": 4000, "spd": 3000, "grn": 2700, "bsw": 300},
	}
	districtFirstVotes := map[string]map[string]map[string]int{
		"by": {
			"by-1": {"cdu": 600, "spd": 400},             // 60%
			"by-2": {"cdu": 550, "spd": 450},             // 55%
			"by-3": {"cdu": 520, "spd": 480},             // 52%
			"by-4": {"cdu": 500, "spd": 500 - 10},        // ~50.5%
			"by-5": {"cdu": 420, "spd": 380, "grn": 200}, // 42% -> weak
			"by-6": {"cdu": 360, "spd": 340, "grn": 300}, // 36% -> weakest
		},
		"nw": {
			"nw-1": {"spd": 500, "cdu": 400},
			"nw-2": {"grn": 500, "cdu": 400},
		},
	}

	res := AllocateNationalSeats(sc, regionListVotes, districtFirstVotes, nil)
	if res.TotalSeats != 20 {
		t.Fatalf("expected fixed 20 seats, got %d", res.TotalSeats)
	}
	if res.NationalSeats["bsw"] != 0 {
		t.Fatalf("expected BSW (<5%%) to get 0 seats, got %d", res.NationalSeats["bsw"])
	}
	byUncovered := res.UncoveredDistricts["by"]
	if len(byUncovered) != 2 {
		t.Fatalf("expected 2 uncovered direct mandates in BY (6 wins vs 4 list seats), got %v (by seats=%v)", byUncovered, res.RegionSeats["by"])
	}
	if !slices.Contains(byUncovered, "by-5") || !slices.Contains(byUncovered, "by-6") {
		t.Fatalf("expected weakest districts by-5 and by-6 to be uncovered, got %v", byUncovered)
	}
}

func TestAllocateNationalSeats_MMPLeveling(t *testing.T) {
	sc := Scenario{
		Name: "Classic MMP Test",
		Rules: NationalRules{
			Mode:             NationalModeMMPLeveling,
			TotalSeats:       20,
			Method:           MethodSainteLague,
			Threshold:        0.05,
			MaxLevelingSeats: 40,
		},
		Parties: []Party{
			{ID: "a", Name: "A"},
			{ID: "b", Name: "B"},
		},
		Regions: []Region{
			{ID: "r1", Name: "R1", Seats: 10, DistrictSeats: 1},
			{ID: "r2", Name: "R2", Seats: 10, DistrictSeats: 1},
		},
	}
	// Party A gets 40% list votes (4 seats in R1) but wins 6 direct seats in R1 -> overhang!
	regionListVotes := map[string]map[string]int{
		"r1": {"a": 4000, "b": 6000},
		"r2": {"a": 4000, "b": 6000},
	}
	districtFirstVotes := map[string]map[string]map[string]int{
		"r1": {
			"d1": {"a": 510, "b": 490},
			"d2": {"a": 510, "b": 490},
			"d3": {"a": 510, "b": 490},
			"d4": {"a": 510, "b": 490},
			"d5": {"a": 510, "b": 490},
			"d6": {"a": 510, "b": 490},
		},
		"r2": {
			"d7": {"b": 600, "a": 400},
		},
	}

	res := AllocateNationalSeats(sc, regionListVotes, districtFirstVotes, nil)
	if res.TotalSeats <= 20 {
		t.Fatalf("expected leveling to expand parliament beyond 20 seats, got %d", res.TotalSeats)
	}
	if res.RegionSeats["r1"]["a"] < 6 {
		t.Fatalf("expected party A to keep all 6 direct mandates in r1, got %d", res.RegionSeats["r1"]["a"])
	}
	// Proportionality check: A should have ~40% of leveled total seats.
	shareA := float64(res.NationalSeats["a"]) / float64(res.TotalSeats)
	if shareA < 0.35 || shareA > 0.45 {
		t.Fatalf("expected leveled seat share for A near 40%%, got %.2f (%v / %d)", shareA, res.NationalSeats, res.TotalSeats)
	}
}

func TestAllocateNationalSeats_Parallel(t *testing.T) {
	sc := Scenario{
		Name: "Parallel MMM Test",
		Rules: NationalRules{
			Mode:       NationalModeParallel,
			TotalSeats: 14,
			Method:     MethodSainteLague,
			Threshold:  0.05,
		},
		Parties: []Party{
			{ID: "a", Name: "A"},
			{ID: "b", Name: "B"},
		},
		Regions: []Region{
			{ID: "r1", Name: "R1", Seats: 14, DistrictSeats: 1},
		},
	}
	regionListVotes := map[string]map[string]int{
		"r1": {"a": 5000, "b": 5000},
	}
	// A sweeps all 4 direct districts, then remaining 10 PR seats split 5-5 -> A=9, B=5.
	districtFirstVotes := map[string]map[string]map[string]int{
		"r1": {
			"d1": {"a": 60, "b": 40},
			"d2": {"a": 60, "b": 40},
			"d3": {"a": 60, "b": 40},
			"d4": {"a": 60, "b": 40},
		},
	}
	res := AllocateNationalSeats(sc, regionListVotes, districtFirstVotes, nil)
	if res.TotalSeats != 14 || res.NationalSeats["a"] != 9 || res.NationalSeats["b"] != 5 {
		t.Fatalf("expected parallel A=9 B=5 total=14, got %+v", res)
	}
}
