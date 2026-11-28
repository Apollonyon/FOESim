package sim

import (
	"cmp"
	"maps"
	"math"
	"slices"
)

// RunoffConfig controls Round 1 qualification, tactical withdrawals (désistement),
// and Round 2 voter transfer behavior for two-round elections.
type RunoffConfig struct {
	MajorityThreshold     float64 `json:"majority_threshold,omitempty"`       // default 0.50 (>50% wins R1)
	MinRegisteredWinShare float64 `json:"min_registered_win_share,omitempty"` // e.g. 0.25 for France Legislative R1 win
	QualifyShare          float64 `json:"qualify_share,omitempty"`            // e.g. 0.125 of registered voters for 3rd+ (triangulaire)
	MaxFinalists          int     `json:"max_finalists,omitempty"`            // 0 = 2 (or up to 4 when QualifyShare > 0)
	AbstentionScale       float64 `json:"abstention_scale,omitempty"`         // [0, 1], default 0.35
	Desistement           bool    `json:"desistement,omitempty"`              // tactical 3rd-place withdrawal against distant leader
}

// RunoffTransfer records votes moving from an eliminated or withdrawn candidate
// to a Round 2 finalist (or to To == "" for blank/abstained ballots).
type RunoffTransfer struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Votes int    `json:"votes"`
}

// RunoffResult captures both rounds of a two-round contest for inspection and seat allocation.
type RunoffResult struct {
	Round1Votes   map[string]int   `json:"round1_votes"`
	Round2Votes   map[string]int   `json:"round2_votes,omitempty"`
	Finalists     []string         `json:"finalists,omitempty"`
	Withdrawn     []string         `json:"withdrawn,omitempty"`
	Winner        string           `json:"winner"`
	DecidedRound1 bool             `json:"decided_round1"`
	Abstained     int              `json:"abstained,omitempty"`
	Transfers     []RunoffTransfer `json:"transfers,omitempty"`
}

// EffectiveMajorityThreshold returns the Round 1 outright victory share, defaulting to 0.50.
func (c RunoffConfig) EffectiveMajorityThreshold() float64 {
	if c.MajorityThreshold <= 0 || isNonFinite(c.MajorityThreshold) {
		return 0.50
	}
	return math.Min(1.0, c.MajorityThreshold)
}

// EffectiveMaxFinalists returns the capped finalist count (between 2 and 4).
func (c RunoffConfig) EffectiveMaxFinalists() int {
	if c.MaxFinalists > 0 {
		return max(2, min(c.MaxFinalists, 4))
	}
	if c.QualifyShare > 0 {
		return 4
	}
	return 2
}

// EffectiveAbstentionScale returns the Round 2 ideological drop-off intensity in [0, 1].
func (c RunoffConfig) EffectiveAbstentionScale() float64 {
	if c.AbstentionScale < 0 || isNonFinite(c.AbstentionScale) {
		return 0
	}
	if c.AbstentionScale == 0 {
		return 0.35
	}
	return math.Min(1.0, c.AbstentionScale)
}

func rankVotesDeterministic(votes map[string]int) ([]string, int) {
	total := 0
	ranked := make([]string, 0, len(votes))
	for pid, v := range votes {
		if v > 0 {
			total += v
			ranked = append(ranked, pid)
		}
	}
	slices.SortFunc(ranked, func(a, b string) int {
		if c := cmp.Compare(votes[b], votes[a]); c != 0 {
			return c
		}
		return cmp.Compare(a, b)
	})
	return ranked, total
}

// QualifyRunoff evaluates Round 1 results to determine either an outright Round 1 winner
// or the ordered list of Round 2 finalists.
func QualifyRunoff(r1Votes map[string]int, eligibleVoters int, cfg RunoffConfig) (winner string, finalists []string) {
	ranked, total := rankVotesDeterministic(r1Votes)
	if len(ranked) == 0 || total == 0 {
		return "", nil
	}
	if len(ranked) == 1 {
		return ranked[0], nil
	}

	topID := ranked[0]
	topVotes := r1Votes[topID]
	majThr := cfg.EffectiveMajorityThreshold()

	var meetsMaj bool
	if majThr == 0.50 {
		meetsMaj = topVotes*2 > total
	} else {
		meetsMaj = float64(topVotes) >= majThr*float64(total)
	}
	meetsReg := cfg.MinRegisteredWinShare <= 0 || eligibleVoters <= 0 || float64(topVotes) >= cfg.MinRegisteredWinShare*float64(eligibleVoters)
	if meetsMaj && meetsReg {
		return topID, nil
	}

	maxFin := cfg.EffectiveMaxFinalists()
	finalists = append(finalists, ranked[0], ranked[1])
	if cfg.QualifyShare > 0 && eligibleVoters > 0 {
		minQualVotes := cfg.QualifyShare * float64(eligibleVoters)
		for _, pid := range ranked[2:] {
			if len(finalists) >= maxFin {
				break
			}
			if float64(r1Votes[pid]) >= minQualVotes {
				finalists = append(finalists, pid)
			}
		}
	} else if maxFin > 2 {
		for _, pid := range ranked[2:] {
			if len(finalists) >= maxFin {
				break
			}
			finalists = append(finalists, pid)
		}
	}
	return "", finalists
}

// ApplyDesistement models tactical withdrawals in 3+ candidate runoffs (such as the
// French Front Républicain), where a trailing finalist withdraws if it is much closer
// ideologically to a higher-placed rival than to the Round 1 leader.
func ApplyDesistement(r1Votes map[string]int, finalists []string, parties []Party) (remaining []string, withdrawn []string) {
	if len(finalists) < 3 {
		return slices.Clone(finalists), nil
	}
	posByID := make(map[string]PolicyVec, len(parties))
	for _, p := range parties {
		posByID[p.ID] = p.Position
	}
	unitW := PolicyVec{1, 1, 1, 1, 1, 1}

	leader := finalists[0]
	leaderPos, hasLeader := posByID[leader]
	if !hasLeader {
		return slices.Clone(finalists), nil
	}

	remaining = append(remaining, finalists[0], finalists[1])
	runnerPos, hasRunner := posByID[finalists[1]]

	for _, cand := range finalists[2:] {
		candPos, hasCand := posByID[cand]
		if !hasCand || !hasRunner {
			remaining = append(remaining, cand)
			continue
		}
		dLeader := candPos.WeightedDistance(leaderPos, unitW)
		dRunner := candPos.WeightedDistance(runnerPos, unitW)
		// Withdraw if the trailing candidate is strongly closer to the runner-up
		// than to the Round 1 leader, avoiding vote-splitting against a distant leader.
		if dLeader-dRunner >= 0.40 && dLeader >= 1.10 {
			withdrawn = append(withdrawn, cand)
		} else {
			remaining = append(remaining, cand)
		}
	}
	return remaining, withdrawn
}

// SimulateRunoffRound redistributes votes from eliminated and withdrawn candidates
// to the active finalists via PolicyVec proximity softmax, with realistic distance-based
// abstention when all finalists are ideologically distant. Total votes (Round 2 votes +
// abstained) strictly equals total Round 1 votes.
func SimulateRunoffRound(
	r1Votes map[string]int,
	finalists []string,
	parties []Party,
	temperature float64,
	abstentionScale float64,
) (r2Votes map[string]int, transfers []RunoffTransfer, abstained int) {
	r2Votes = make(map[string]int, len(finalists))
	if len(finalists) == 0 {
		return r2Votes, nil, 0
	}

	isFinalist := make(map[string]bool, len(finalists))
	for _, f := range finalists {
		isFinalist[f] = true
		if v := r1Votes[f]; v > 0 {
			r2Votes[f] = v
		}
	}

	posByID := make(map[string]PolicyVec, len(parties))
	for _, p := range parties {
		posByID[p.ID] = p.Position
	}
	unitW := PolicyVec{1, 1, 1, 1, 1, 1}

	effTemp := temperature
	if effTemp <= 0 || isNonFinite(effTemp) {
		effTemp = 0.45
	}
	effTemp = math.Max(0.20, math.Min(2.0, effTemp))

	absScale := abstentionScale
	if absScale < 0 || isNonFinite(absScale) {
		absScale = 0
	}
	absScale = math.Min(1.0, absScale)
	// Reference 6D PolicyVec Euclidean distance at which abstention matches a finalist
	// in softmax weight. In [-1,1]^6 space, adjacent camps sit around d≈1.2..1.8 and
	// opposing poles around d≈3.0..4.2. At default absScale=0.35 -> abstainDist ≈ 2.47.
	abstainDist := 2.85 - 1.10*absScale

	for _, srcID := range slices.Sorted(maps.Keys(r1Votes)) {
		v := r1Votes[srcID]
		if v <= 0 || isFinalist[srcID] {
			continue
		}

		srcPos, hasSrc := posByID[srcID]
		nChoices := len(finalists)
		if absScale > 0 {
			nChoices++
		}
		scores := make([]float64, nChoices)
		maxScore := math.Inf(-1)

		for i, f := range finalists {
			d := 1.2
			if dstPos, hasDst := posByID[f]; hasSrc && hasDst {
				d = srcPos.WeightedDistance(dstPos, unitW)
			}
			s := -d / effTemp
			scores[i] = s
			if s > maxScore {
				maxScore = s
			}
		}
		if absScale > 0 {
			s := -abstainDist / effTemp
			scores[len(finalists)] = s
			if s > maxScore {
				maxScore = s
			}
		}

		sumExp := 0.0
		for i := range scores {
			scores[i] = math.Exp(scores[i] - maxScore)
			sumExp += scores[i]
		}

		// Largest-remainder rounding preserves exact integer vote conservation.
		alloc := make([]int, nChoices)
		rems := make([]float64, nChoices)
		assigned := 0
		for i := range scores {
			exact := float64(v) * (scores[i] / sumExp)
			w := int(math.Floor(exact))
			alloc[i] = w
			rems[i] = exact - float64(w)
			assigned += w
		}
		for assigned < v {
			bestIdx := 0
			bestRem := -1.0
			for i, r := range rems {
				if r > bestRem {
					bestRem = r
					bestIdx = i
				}
			}
			alloc[bestIdx]++
			rems[bestIdx] = -1.0
			assigned++
		}

		for i, f := range finalists {
			if alloc[i] > 0 {
				r2Votes[f] += alloc[i]
				transfers = append(transfers, RunoffTransfer{
					From:  srcID,
					To:    f,
					Votes: alloc[i],
				})
			}
		}
		if absScale > 0 && alloc[len(finalists)] > 0 {
			abstained += alloc[len(finalists)]
			transfers = append(transfers, RunoffTransfer{
				From:  srcID,
				To:    "",
				Votes: alloc[len(finalists)],
			})
		}
	}

	return r2Votes, transfers, abstained
}

// RunRunoff executes a full two-round election (Round 1 qualification, optional
// tactical withdrawal, and Round 2 transfer simulation).
func RunRunoff(
	r1Votes map[string]int,
	eligibleVoters int,
	parties []Party,
	cfg RunoffConfig,
	temperature float64,
) RunoffResult {
	cleanR1 := make(map[string]int, len(r1Votes))
	for pid, v := range r1Votes {
		if v > 0 {
			cleanR1[pid] = v
		}
	}
	winner, finalists := QualifyRunoff(cleanR1, eligibleVoters, cfg)
	if winner != "" {
		return RunoffResult{
			Round1Votes:   cleanR1,
			Winner:        winner,
			DecidedRound1: true,
		}
	}
	if len(finalists) == 0 {
		return RunoffResult{Round1Votes: cleanR1}
	}

	var withdrawn []string
	if cfg.Desistement && len(finalists) >= 3 {
		finalists, withdrawn = ApplyDesistement(cleanR1, finalists, parties)
	}

	r2Votes, transfers, abstained := SimulateRunoffRound(
		cleanR1,
		finalists,
		parties,
		temperature,
		cfg.EffectiveAbstentionScale(),
	)
	rankedR2, _ := rankVotesDeterministic(r2Votes)
	r2Winner := ""
	if len(rankedR2) > 0 {
		r2Winner = rankedR2[0]
	}

	return RunoffResult{
		Round1Votes:   cleanR1,
		Round2Votes:   r2Votes,
		Finalists:     finalists,
		Withdrawn:     withdrawn,
		Winner:        r2Winner,
		DecidedRound1: false,
		Abstained:     abstained,
		Transfers:     transfers,
	}
}

// AllocateRunoff runs a two-round contest on votes and awards totalSeats to the winner.
func AllocateRunoff(votes map[string]int, totalSeats int, eligibleVoters int, parties []Party, cfg RunoffConfig, temperature float64) (map[string]int, RunoffResult) {
	if totalSeats <= 0 || len(votes) == 0 {
		return map[string]int{}, RunoffResult{}
	}
	res := RunRunoff(votes, eligibleVoters, parties, cfg, temperature)
	if res.Winner == "" {
		return map[string]int{}, res
	}
	return map[string]int{res.Winner: totalSeats}, res
}
