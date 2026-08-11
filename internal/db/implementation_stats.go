package db

import (
	"fmt"
	"sort"

	"github.com/kunchenguid/no-mistakes/internal/provenance"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// ImplementationStats is one implementation identity's local evidence, rolled
// up across every run that declared it.
//
// It is a read-only view over data the pipeline already stores, joined on the
// run ID that already links runs, step results, step rounds, and agent
// invocations. Nothing here is a new measurement: adding a dimension means
// aggregating an existing column, never recording a new one.
type ImplementationStats struct {
	Identity provenance.Identity

	// Pipeline outcome.
	Runs          int
	CompletedRuns int
	FailedRuns    int
	CancelledRuns int
	ActiveRuns    int

	// Review workload and its result.
	ReviewRounds     int
	ReviewFixRounds  int
	ReportedFindings int
	FixedFindings    int

	// Local test and delivery outcome. TestFailedRuns counts runs whose Test
	// step ended failed; CIReadyRuns and MergedRuns count the delivery
	// milestones the CI and PR steps record on the run.
	TestFailedRuns int
	CIReadyRuns    int
	MergedRuns     int

	// Agent cost. ParkedMS is the run's gate wait, which is excluded from step
	// durations, so a slow reviewer and a slow responder stay distinguishable.
	Invocations     int
	AgentDurationMS int64
	ParkedMS        int64

	// Token totals are summed from per-round amounts (AgentInvocation.
	// PerRoundTokens), never the raw counters, which are cumulative for a
	// resumed session and would charge earlier rounds again.
	//
	// TokenRows is how many of Invocations contributed: a resumed row written
	// before the delta columns existed cannot state its own cost, so it is
	// excluded here and reported as the gap instead of being guessed at. A
	// total is comparable between identities only to the extent their coverage
	// is comparable, which is why the count travels with the totals.
	TokenRows       int
	InputTokens     int64
	OutputTokens    int64
	CacheReadTokens int64

	// Change size the agents worked over, summed across invocations that
	// reported it.
	WorkloadFiles int
	WorkloadLines int
}

// ImplementationStatsReport aggregates local evidence per implementation
// identity, largest run count first. Runs that declared no identity at all are
// grouped under the fully undeclared identity rather than dropped, so a report
// never silently omits history.
func (d *DB) ImplementationStatsReport() ([]ImplementationStats, error) {
	runs, err := d.getAllRuns()
	if err != nil {
		return nil, err
	}

	byIdentity := map[provenance.Identity]*ImplementationStats{}
	for _, run := range runs {
		identity := run.ImplementationIdentity()
		stats := byIdentity[identity]
		if stats == nil {
			stats = &ImplementationStats{Identity: identity}
			byIdentity[identity] = stats
		}
		if err := d.accumulateRunImplementationStats(run, stats); err != nil {
			return nil, err
		}
	}

	report := make([]ImplementationStats, 0, len(byIdentity))
	for _, stats := range byIdentity {
		report = append(report, *stats)
	}
	sort.Slice(report, func(i, j int) bool {
		if report[i].Runs != report[j].Runs {
			return report[i].Runs > report[j].Runs
		}
		return report[i].Identity.Label() < report[j].Identity.Label()
	})
	return report, nil
}

func (d *DB) accumulateRunImplementationStats(run *Run, stats *ImplementationStats) error {
	stats.Runs++
	switch run.Status {
	case types.RunCompleted:
		stats.CompletedRuns++
	case types.RunFailed:
		stats.FailedRuns++
	case types.RunCancelled:
		stats.CancelledRuns++
	default:
		stats.ActiveRuns++
	}
	if run.CIReadyAt != nil {
		stats.CIReadyRuns++
	}
	if run.PRState != nil && *run.PRState == "merged" {
		stats.MergedRuns++
	}
	stats.ParkedMS += run.ParkedMS

	steps, err := d.GetStepsByRun(run.ID)
	if err != nil {
		return err
	}
	for _, step := range steps {
		if step.StepName == types.StepTest && step.Status == types.StepStatusFailed {
			stats.TestFailedRuns++
		}
		rounds, err := d.GetRoundsByStep(step.ID)
		if err != nil {
			return err
		}
		findings := stepFindingStats(step, rounds)
		stats.ReportedFindings += findings.ReportedFindings
		stats.FixedFindings += findings.FixedFindings
		if step.StepName != types.StepReview {
			continue
		}
		stats.ReviewRounds += len(rounds)
		for _, round := range rounds {
			if round.IsFixRound() {
				stats.ReviewFixRounds++
			}
		}
	}

	invocations, err := d.GetAgentInvocationsByRun(run.ID)
	if err != nil {
		return err
	}
	for _, inv := range invocations {
		stats.Invocations++
		stats.AgentDurationMS += inv.DurationMS
		if input, output, cacheRead, known := inv.PerRoundTokens(); known {
			stats.TokenRows++
			stats.InputTokens += int64(input)
			stats.OutputTokens += int64(output)
			stats.CacheReadTokens += int64(cacheRead)
		}
		if inv.WorkloadFiles != nil {
			stats.WorkloadFiles += *inv.WorkloadFiles
		}
		if inv.WorkloadLines != nil {
			stats.WorkloadLines += *inv.WorkloadLines
		}
	}
	return nil
}

// getAllRuns returns every recorded run, oldest first.
func (d *DB) getAllRuns() ([]*Run, error) {
	rows, err := d.sql.Query(`SELECT ` + runColumns + ` FROM runs ORDER BY created_at, id`)
	if err != nil {
		return nil, fmt.Errorf("get all runs: %w", err)
	}
	defer rows.Close()
	var runs []*Run
	for rows.Next() {
		r := &Run{}
		if err := scanRun(rows, r); err != nil {
			return nil, fmt.Errorf("scan run: %w", err)
		}
		runs = append(runs, r)
	}
	return runs, rows.Err()
}
