package sim

import (
	"context"
	"testing"
)

func TestV030_NationalMMPFixed_PrepareStateAndForecast(t *testing.T) {
	RegisterGeoPack("test_de_mini", map[string][]PrecinctUnit{
		"by": {
			{ID: "by-1", DistrictID: "by-1", Name: "Munich", Weight: 0.5, UrbanType: 1},
			{ID: "by-2", DistrictID: "by-2", Name: "Upper Bavaria", Weight: 0.5, UrbanType: 3},
		},
		"be": {
			{ID: "be-1", DistrictID: "be-1", Name: "Berlin Mitte", Weight: 0.5, UrbanType: 1},
			{ID: "be-2", DistrictID: "be-2", Name: "Berlin East", Weight: 0.5, UrbanType: 1},
		},
	})

	parties := []Party{
		{ID: "cdu", Name: "CDU/CSU", ShortName: "CDU", Color: "#111111", Position: PolicyVec{0.5, 0.4, 0.4, 0.5, -0.1, 0.4}, Appeal: 0.4},
		{ID: "spd", Name: "SPD", ShortName: "SPD", Color: "#e3000f", Position: PolicyVec{-0.4, -0.4, 0.6, 0.2, 0.4, -0.2}, Appeal: 0.2},
		{ID: "grn", Name: "Greens", ShortName: "GRN", Color: "#1aa037", Position: PolicyVec{-0.5, -0.7, 0.8, 0.3, 0.9, -0.5}, Appeal: 0.1},
		{ID: "ssw", Name: "SSW", ShortName: "SSW", Color: "#003c8f", Position: PolicyVec{-0.2, -0.4, 0.7, 0.1, 0.5, -0.3}, Appeal: -1.8, ExemptThreshold: true},
	}

	sc := Scenario{
		Name: "Mini DE MMP",
		Rules: NationalRules{
			Mode:              NationalModeMMPFixed,
			TotalSeats:        100,
			Method:            MethodSainteLague,
			Threshold:         0.05,
			MinDirectMandates: 3,
			SplitTicket:       0.45,
		},
		Parties: parties,
		Regions: []Region{
			{
				ID: "by", Name: "Bavaria", Seats: 60, GeoPack: "test_de_mini", DistrictSeats: 1,
				Groups: []VoterGroup{{ID: "all", Name: "All", Population: 100000, Turnout: 0.80, Ideal: PolicyVec{0.3, 0.2, 0.3, 0.3, 0.0, 0.3}, Weights: PolicyVec{1, 1, 1, 1, 1, 1}}},
			},
			{
				ID: "be", Name: "Berlin", Seats: 40, GeoPack: "test_de_mini", DistrictSeats: 1,
				Groups: []VoterGroup{{ID: "all", Name: "All", Population: 60000, Turnout: 0.75, Ideal: PolicyVec{-0.4, -0.5, 0.7, 0.2, 0.6, -0.4}, Weights: PolicyVec{1, 1, 1, 1, 1, 1}}},
			},
		},
	}
	if err := sc.Validate(); err != nil {
		t.Fatalf("scenario should validate: %v", err)
	}

	cfg := ElectionConfig{Temperature: 0.45, Swing: 0.10, Seed: 7, Waves: 2}
	prepared := PrepareScenario(sc, cfg)
	state := NewElectionState(sc)
	state.SeedSeats(prepared.ExitPollSeats())
	state.SeedDistrictWinners(prepared.ExitPollDistrictWinners())
	state.SeedExitVotes(prepared.ExitPollVotes())

	for rep := range prepared.Stream(context.Background()) {
		state.Apply(rep)
	}

	eu := state.EUSeats()
	total := 0
	for _, s := range eu {
		total += s
	}
	if total != 100 {
		t.Fatalf("expected fixed 100 MMP seats, got %d (%v)", total, eu)
	}
	if fv := state.RegionFirstVotes("by"); len(fv) == 0 {
		t.Fatalf("expected non-empty FirstVotes when SplitTicket > 0")
	}

	fc, err := RunForecast(context.Background(), sc, ForecastConfig{Runs: 20, Temperature: 0.45, Swing: 0.15, BaseSeed: 42})
	if err != nil {
		t.Fatalf("RunForecast failed: %v", err)
	}
	if fc.TotalSeats != 100 || fc.Majority != 51 {
		t.Fatalf("expected forecast total=100 majority=51, got %d/%d", fc.TotalSeats, fc.Majority)
	}
}

func TestV030_NationalRunoff_PrepareStateAndForecast(t *testing.T) {
	parties := []Party{
		{ID: "nfp", Name: "Left", ShortName: "NFP", Color: "#cc2443", Position: PolicyVec{-0.7, -0.6, 0.1, -0.4, 0.8, -0.6}, Appeal: 0.2},
		{ID: "ens", Name: "Center", ShortName: "ENS", Color: "#ffeb00", Position: PolicyVec{0.2, -0.2, 0.9, 0.5, 0.2, 0.0}, Appeal: 0.35},
		{ID: "rn", Name: "Right", ShortName: "RN", Color: "#0d378a", Position: PolicyVec{0.2, 0.8, -0.8, 0.4, -0.8, 0.95}, Appeal: 0.35},
	}
	sc := Scenario{
		Name: "Mini FR Presidential",
		Rules: NationalRules{
			Mode:       NationalModeRunoff,
			TotalSeats: 100,
			Runoff:     RunoffConfig{AbstentionScale: 0.35},
		},
		Parties: parties,
		Regions: []Region{
			{
				ID: "idf", Name: "Ile-de-France", Seats: 50, Precincts: 4,
				Groups: []VoterGroup{{ID: "u", Name: "Urban", Population: 100000, Turnout: 0.72, Ideal: PolicyVec{-0.1, -0.4, 0.6, 0.1, 0.5, -0.3}, Weights: PolicyVec{1, 1, 1, 1, 1, 1}}},
			},
			{
				ID: "hdf", Name: "Hauts-de-France", Seats: 50, Precincts: 4,
				Groups: []VoterGroup{{ID: "r", Name: "Regional", Population: 100000, Turnout: 0.68, Ideal: PolicyVec{0.1, 0.5, -0.4, 0.3, -0.4, 0.6}, Weights: PolicyVec{1, 1, 1, 1, 1, 1}}},
			},
		},
	}
	if err := sc.Validate(); err != nil {
		t.Fatalf("scenario validate failed: %v", err)
	}

	cfg := ElectionConfig{Temperature: 0.45, Swing: 0.0, Seed: 11, Waves: 2}
	prepared := PrepareScenario(sc, cfg)
	state := NewElectionState(sc)
	state.SetTemperature(cfg.Temperature)
	state.SeedSeats(prepared.ExitPollSeats())
	state.SeedExitVotes(prepared.ExitPollVotes())
	state.SeedNationalRunoff(prepared.ExitPollNationalRunoff(), prepared.ExitPollRegionRunoffs())

	for rep := range prepared.Stream(context.Background()) {
		state.Apply(rep)
	}

	nr := state.NationalRunoff()
	if nr == nil || nr.Winner == "" {
		t.Fatalf("expected non-nil national runoff with winner, got %+v", nr)
	}
	if !nr.DecidedRound1 && len(nr.Finalists) != 2 {
		t.Fatalf("expected 2 finalists in presidential runoff, got %+v", nr)
	}
	eu := state.EUSeats()
	if eu[nr.Winner] < 51 {
		t.Fatalf("expected national runoff winner %q to hold >=51 bar seats, got %v", nr.Winner, eu)
	}

	fc, err := RunForecast(context.Background(), sc, ForecastConfig{Runs: 20, Temperature: 0.45, Swing: 0.15, BaseSeed: 42})
	if err != nil {
		t.Fatalf("RunForecast failed: %v", err)
	}
	if fc.TotalSeats != 100 || fc.Majority != 51 {
		t.Fatalf("expected forecast total=100 majority=51, got %d/%d", fc.TotalSeats, fc.Majority)
	}
}
