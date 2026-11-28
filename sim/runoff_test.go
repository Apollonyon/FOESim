package sim

import "testing"

func TestQualifyRunoff_OutrightAndTriangulaire(t *testing.T) {
	// Outright R1 victory (>50% and >=25% of registered)
	r1 := map[string]int{"a": 520, "b": 300, "c": 180}
	winner, fin := QualifyRunoff(r1, 1500, RunoffConfig{MinRegisteredWinShare: 0.25})
	if winner != "a" || len(fin) != 0 {
		t.Fatalf("expected outright R1 win for a, got winner=%q finalists=%v", winner, fin)
	}

	// Majority of votes cast (55%) but <25% of registered voters (low turnout) -> must go to R2!
	winner, fin = QualifyRunoff(map[string]int{"a": 220, "b": 120, "c": 60}, 1000, RunoffConfig{MinRegisteredWinShare: 0.25})
	if winner != "" || len(fin) != 2 || fin[0] != "a" || fin[1] != "b" {
		t.Fatalf("expected runoff when <25%% of registered, got winner=%q finalists=%v", winner, fin)
	}

	// French triangulaire: 3rd candidate gets >=12.5% of registered voters
	winner, fin = QualifyRunoff(
		map[string]int{"rn": 330, "nfp": 280, "ens": 200, "lr": 80},
		1200, // 12.5% = 150 votes -> ens (200) qualifies, lr (80) does not
		RunoffConfig{MinRegisteredWinShare: 0.25, QualifyShare: 0.125},
	)
	if winner != "" || len(fin) != 3 || fin[0] != "rn" || fin[1] != "nfp" || fin[2] != "ens" {
		t.Fatalf("expected triangulaire [rn nfp ens], got winner=%q finalists=%v", winner, fin)
	}
}

func TestRunRunoff_TransfersAndDesistement(t *testing.T) {
	parties := []Party{
		{ID: "nfp", Name: "NFP", Position: PolicyVec{-0.7, -0.6, 0.2, -0.4, 0.8, -0.6}},
		{ID: "ens", Name: "Ensemble", Position: PolicyVec{0.1, -0.2, 0.9, 0.5, 0.3, 0.0}},
		{ID: "lr", Name: "LR", Position: PolicyVec{0.5, 0.4, 0.3, 0.6, -0.2, 0.5}},
		{ID: "rn", Name: "RN", Position: PolicyVec{0.3, 0.8, -0.8, 0.4, -0.8, 0.95}},
	}

	// RN leads R1 with 36%, NFP 29%, ENS 25%, LR 10% -> triangulaire with désistement!
	// ENS is much closer to NFP or RN? Let's check distances:
	// ENS [0.1,-0.2,0.9,0.5,0.3,0.0] vs NFP [-0.7,-0.6,0.2,-0.4,0.8,-0.6]: d ≈ sqrt(0.64+0.16+0.49+0.81+0.25+0.36) = 1.65
	// ENS vs RN [0.3,0.8,-0.8,0.4,-0.8,0.95]: d ≈ sqrt(0.04+1.0+2.89+0.01+1.21+0.90) = 2.46 -> diff = 0.81 >= 0.40!
	// So ENS withdraws (désistement) against RN, boosting NFP in Round 2!
	r1 := map[string]int{"rn": 3600, "nfp": 2900, "ens": 2500, "lr": 1000}
	res := RunRunoff(r1, 13000, parties, RunoffConfig{
		MinRegisteredWinShare: 0.25,
		QualifyShare:          0.125,
		Desistement:           true,
		AbstentionScale:       0.35,
	}, 0.55)

	if res.DecidedRound1 {
		t.Fatalf("expected runoff to go to Round 2")
	}
	if len(res.Withdrawn) != 1 || res.Withdrawn[0] != "ens" {
		t.Fatalf("expected ens to withdraw via desistement, got withdrawn=%v finalists=%v", res.Withdrawn, res.Finalists)
	}
	// Check exact vote conservation: sum(R2) + abstained == sum(R1)
	sumR1 := 3600 + 2900 + 2500 + 1000
	sumR2 := 0
	for _, v := range res.Round2Votes {
		sumR2 += v
	}
	if sumR2+res.Abstained != sumR1 {
		t.Fatalf("vote conservation violated: R2(%d) + abstained(%d) != R1(%d)", sumR2, res.Abstained, sumR1)
	}
	if res.Winner != "nfp" {
		t.Fatalf("expected NFP to win Round 2 after Ensemble desistement, got %q (R2=%v, abstained=%d)", res.Winner, res.Round2Votes, res.Abstained)
	}
}
