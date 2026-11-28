package sim

import "testing"

func TestRunIRV_EliminationAndTransfer(t *testing.T) {
	// C is eliminated in round 1; C's voters prefer B -> B overtakes A in round 2!
	ballots := []RankedBallot{
		{Ranking: []string{"a", "b"}, Weight: 450},
		{Ranking: []string{"b", "c"}, Weight: 350},
		{Ranking: []string{"c", "b"}, Weight: 200},
	}
	res := RunIRV(ballots)
	if res.Seats["b"] != 1 || res.Seats["a"] != 0 {
		t.Fatalf("expected B to win IRV after C transfers, got seats=%v rounds=%+v", res.Seats, res.Rounds)
	}
	if len(res.Rounds) != 2 {
		t.Fatalf("expected 2 IRV rounds, got %d", len(res.Rounds))
	}
	if res.Rounds[0].Eliminated != "c" {
		t.Fatalf("expected C eliminated in round 1, got %q", res.Rounds[0].Eliminated)
	}
}

func TestRunIRV_Exhaustion(t *testing.T) {
	// C has bullet ballots only; when C is eliminated, C's ballots exhaust and A wins >50% of active!
	ballots := []RankedBallot{
		{Ranking: []string{"a"}, Weight: 450},
		{Ranking: []string{"b"}, Weight: 350},
		{Ranking: []string{"c"}, Weight: 200},
	}
	res := RunIRV(ballots)
	if res.Seats["a"] != 1 {
		t.Fatalf("expected A to win after C ballots exhaust, got %+v", res)
	}
	if res.Exhausted != 200 {
		t.Fatalf("expected 200 exhausted votes, got %g", res.Exhausted)
	}
}

func TestAllocateSTVWithTrace_MultiSeatQuotaAndSurplus(t *testing.T) {
	parties := []Party{
		{ID: "left", Name: "Left", Position: PolicyVec{-0.8, -0.7, 0.2, -0.5, 0.7, -0.6}},
		{ID: "grn", Name: "Greens", Position: PolicyVec{-0.5, -0.6, 0.6, -0.3, 0.9, -0.5}},
		{ID: "ctr", Name: "Center", Position: PolicyVec{0.1, -0.1, 0.8, 0.3, 0.2, 0.0}},
		{ID: "rgt", Name: "Right", Position: PolicyVec{0.7, 0.6, -0.4, 0.6, -0.5, 0.7}},
	}
	votes := map[string]int{
		"left": 3800,
		"grn":  1200,
		"ctr":  2800,
		"rgt":  2200,
	}
	res := AllocateSTVWithTrace(votes, 5, parties)
	total := 0
	for _, s := range res.Seats {
		total += s
	}
	if total != 5 {
		t.Fatalf("expected 5 STV seats awarded, got %d (%v)", total, res.Seats)
	}
	if len(res.Rounds) == 0 {
		t.Fatalf("expected non-empty STV round trace")
	}
	if res.Seats["left"] < 2 {
		t.Fatalf("expected Left (38%%) to win at least 2 of 5 seats, got %v", res.Seats)
	}
}
