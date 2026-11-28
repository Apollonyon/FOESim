package sim

import (
	"context"
	"testing"
)

func TestV030_FlagshipScenarios_LoadSimulateAndAudit(t *testing.T) {
	t.Run("Germany2025_MMP", func(t *testing.T) {
		sc, err := LoadScenario("../scenarios/de2025.json")
		if err != nil {
			t.Fatalf("LoadScenario de2025.json failed: %v", err)
		}
		if sc.TotalSeats() != 630 {
			t.Fatalf("expected 630 seats, got %d", sc.TotalSeats())
		}
		if sc.Rules.Mode != NationalModeMMPFixed {
			t.Fatalf("expected mmp_fixed, got %q", sc.Rules.Mode)
		}

		cfg := ElectionConfig{Temperature: 0.45, Swing: 0.0, Seed: 42, Waves: 1}
		prep := PrepareScenario(sc, cfg)
		st := NewElectionState(sc)
		st.SetTemperature(cfg.Temperature)
		st.SeedSeats(prep.ExitPollSeats())
		st.SeedDistrictWinners(prep.ExitPollDistrictWinners())
		st.SeedExitVotes(prep.ExitPollVotes())
		st.SeedUncoveredDistricts(prep.ExitPollUncoveredDistricts())

		for rep := range prep.Stream(context.Background()) {
			st.Apply(rep)
		}

		seats := st.EUSeats()
		total := 0
		for _, s := range seats {
			total += s
		}
		t.Logf("DE 2025 baseline seats (total=%d): %v", total, seats)
		t.Logf("DE 2025 uncovered direct mandates: %v", st.AllUncoveredDistricts())
		if total != 630 {
			t.Fatalf("expected 630 total Bundestag seats, got %d", total)
		}
		if seats["cdu"] < 195 || seats["cdu"] > 220 {
			t.Fatalf("CDU/CSU baseline seats out of realistic range (real=208): %d", seats["cdu"])
		}
		if seats["afd"] < 140 || seats["afd"] > 165 {
			t.Fatalf("AfD baseline seats out of realistic range (real=152): %d", seats["afd"])
		}
		if seats["ssw"] != 1 {
			t.Fatalf("expected SSW minority exemption to win 1 seat, got %d", seats["ssw"])
		}
		if seats["bsw"] != 0 {
			t.Fatalf("expected BSW (4.98%%) to fall just below 5%% threshold at swing=0, got %d seats", seats["bsw"])
		}
		if seats["fdp"] != 0 {
			t.Fatalf("expected FDP (4.33%%) below 5%% threshold at swing=0, got %d seats", seats["fdp"])
		}

		// Quick forecast check
		fc, err := RunForecast(context.Background(), sc, ForecastConfig{Runs: 20, Temperature: 0.45, Swing: 0.15, BaseSeed: 42})
		if err != nil {
			t.Fatalf("DE forecast failed: %v", err)
		}
		if fc.TotalSeats != 630 || fc.Majority != 316 {
			t.Fatalf("DE forecast total/maj mismatch: %d/%d", fc.TotalSeats, fc.Majority)
		}
	})

	t.Run("France2024_TwoRound", func(t *testing.T) {
		sc, err := LoadScenario("../scenarios/fr2024.json")
		if err != nil {
			t.Fatalf("LoadScenario fr2024.json failed: %v", err)
		}
		if sc.TotalSeats() != 539 {
			t.Fatalf("expected 539 metropolitan seats, got %d", sc.TotalSeats())
		}

		cfg := ElectionConfig{Temperature: 0.45, Swing: 0.0, Seed: 42, Waves: 1}
		prep := PrepareScenario(sc, cfg)
		st := NewElectionState(sc)
		st.SetTemperature(cfg.Temperature)
		st.SeedSeats(prep.ExitPollSeats())
		st.SeedDistrictWinners(prep.ExitPollDistrictWinners())

		for rep := range prep.Stream(context.Background()) {
			st.Apply(rep)
		}

		seats := st.EUSeats()
		total := 0
		for _, s := range seats {
			total += s
		}
		r1Wins := 0
		withDesist := 0
		for _, dm := range st.AllDistrictRunoffs() {
			for _, rr := range dm {
				if rr.DecidedRound1 {
					r1Wins++
				}
				if len(rr.Withdrawn) > 0 {
					withDesist++
				}
			}
		}
		t.Logf("FR 2024 baseline seats (total=%d): %v (R1 outright=%d, desistements=%d)", total, seats, r1Wins, withDesist)
		if total != 539 {
			t.Fatalf("expected 539 total seats, got %d", total)
		}
		if seats["nfp"] < 120 || seats["ens"] < 100 || seats["rn"] < 80 {
			t.Fatalf("FR 2024 seat distribution looks unbalanced: %v", seats)
		}

		fc, err := RunForecast(context.Background(), sc, ForecastConfig{Runs: 15, Temperature: 0.45, Swing: 0.15, BaseSeed: 42})
		if err != nil {
			t.Fatalf("FR forecast failed: %v", err)
		}
		if fc.TotalSeats != 539 || fc.Majority != 270 {
			t.Fatalf("FR forecast total/maj mismatch: %d/%d", fc.TotalSeats, fc.Majority)
		}
	})
}
