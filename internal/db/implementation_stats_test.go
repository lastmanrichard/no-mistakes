package db

import (
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/provenance"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// The report's whole purpose is joining declared implementation identity with
// evidence the pipeline already records. This exercises that join end to end
// for two identities plus the undeclared history that predates the feature.
func TestImplementationStatsReportJoinsExistingEvidencePerIdentity(t *testing.T) {
	d := openTestDB(t)
	repo, err := d.InsertRepo("/tmp/implementation-stats", "https://example.com/repo", "main")
	if err != nil {
		t.Fatal(err)
	}

	openai := "openai"
	anthropic := "anthropic"
	sol := provenance.Implementation{Harness: "pi", Model: "gpt-5.6-sol", Effort: "high"}
	opus := provenance.Implementation{Harness: "claude-code", Model: "opus", Effort: "high"}

	solRun := seedImplementationRun(t, d, repo.ID, "sol-branch", &openai, sol)
	opusRun := seedImplementationRun(t, d, repo.ID, "opus-branch", &anthropic, opus)
	legacyRun, err := d.InsertRun(repo.ID, "legacy-branch", "head-legacy", "base")
	if err != nil {
		t.Fatal(err)
	}

	// One review with two rounds (initial plus a fix) that resolved one of two
	// findings, a failed Test step, CI readiness, and a merged PR.
	review := insertStep(t, d, solRun.ID, types.StepReview)
	insertRound(t, d, review.ID, 1, "initial", findingsJSONForTest(t, "f1", "f2"))
	insertRound(t, d, review.ID, 2, "auto_fix", findingsJSONForTest(t, "f2"))
	test := insertStep(t, d, solRun.ID, types.StepTest)
	if err := d.UpdateStepStatus(test.ID, types.StepStatusFailed); err != nil {
		t.Fatal(err)
	}
	if err := d.SetRunCIReady(solRun.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateRunPRState(solRun.ID, "merged"); err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateRunStatus(solRun.ID, types.RunCompleted); err != nil {
		t.Fatal(err)
	}
	if err := d.AddRunParkedDuration(solRun.ID, 4000); err != nil {
		t.Fatal(err)
	}
	files, lines := 3, 120
	if _, err := d.InsertAgentInvocation(AgentInvocation{
		RunID: solRun.ID, StepName: string(types.StepReview), Round: 1, Purpose: "review",
		Agent: "claude", Model: "opus", SessionMode: InvocationModeCold, ExitStatus: "ok",
		DurationMS: 9000, InputTokens: 500, OutputTokens: 200, CacheReadTokens: 50,
		WorkloadFiles: &files, WorkloadLines: &lines,
	}); err != nil {
		t.Fatal(err)
	}

	if err := d.UpdateRunStatus(opusRun.ID, types.RunFailed); err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateRunStatus(legacyRun.ID, types.RunCancelled); err != nil {
		t.Fatal(err)
	}

	report, err := d.ImplementationStatsReport()
	if err != nil {
		t.Fatal(err)
	}
	byLabel := map[string]ImplementationStats{}
	for _, stats := range report {
		byLabel[stats.Identity.Label()] = stats
	}
	if len(byLabel) != 3 {
		t.Fatalf("report grouped %d identities, want 3: %#v", len(byLabel), byLabel)
	}

	solStats, ok := byLabel["openai/pi/gpt-5.6-sol/high"]
	if !ok {
		t.Fatalf("sol identity missing from report: %#v", byLabel)
	}
	if solStats.Runs != 1 || solStats.CompletedRuns != 1 {
		t.Fatalf("sol run outcome = %#v", solStats)
	}
	if solStats.ReviewRounds != 2 || solStats.ReviewFixRounds != 1 {
		t.Fatalf("sol review rounds = %d/%d, want 2/1", solStats.ReviewRounds, solStats.ReviewFixRounds)
	}
	if solStats.ReportedFindings != 2 || solStats.FixedFindings != 1 {
		t.Fatalf("sol findings = %d reported / %d fixed", solStats.ReportedFindings, solStats.FixedFindings)
	}
	if solStats.TestFailedRuns != 1 || solStats.CIReadyRuns != 1 || solStats.MergedRuns != 1 {
		t.Fatalf("sol delivery outcome = %#v", solStats)
	}
	if solStats.Invocations != 1 || solStats.AgentDurationMS != 9000 || solStats.ParkedMS != 4000 {
		t.Fatalf("sol agent cost = %#v", solStats)
	}
	if solStats.InputTokens != 500 || solStats.OutputTokens != 200 || solStats.CacheReadTokens != 50 {
		t.Fatalf("sol tokens = %#v", solStats)
	}
	if solStats.WorkloadFiles != 3 || solStats.WorkloadLines != 120 {
		t.Fatalf("sol workload = %d/%d", solStats.WorkloadFiles, solStats.WorkloadLines)
	}

	opusStats, ok := byLabel["anthropic/claude-code/opus/high"]
	if !ok {
		t.Fatalf("opus identity missing from report: %#v", byLabel)
	}
	if opusStats.Runs != 1 || opusStats.FailedRuns != 1 || opusStats.Invocations != 0 {
		t.Fatalf("opus stats = %#v", opusStats)
	}

	// History that predates provenance is grouped, never dropped.
	legacyStats, ok := byLabel["-/-/-/-"]
	if !ok {
		t.Fatalf("undeclared history missing from report: %#v", byLabel)
	}
	if legacyStats.Runs != 1 || legacyStats.CancelledRuns != 1 {
		t.Fatalf("undeclared stats = %#v", legacyStats)
	}
}

func TestImplementationStatsReportIsEmptyWithoutRuns(t *testing.T) {
	report, err := openTestDB(t).ImplementationStatsReport()
	if err != nil {
		t.Fatal(err)
	}
	if len(report) != 0 {
		t.Fatalf("report = %#v, want empty", report)
	}
}

func seedImplementationRun(t *testing.T, d *DB, repoID, branch string, provider *string, implementation provenance.Implementation) *Run {
	t.Helper()
	run, err := d.InsertRunWithIntentAndImplementation(repoID, branch, "head-"+branch, "base", nil, provider, implementation)
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func insertStep(t *testing.T, d *DB, runID string, step types.StepName) *StepResult {
	t.Helper()
	result, err := d.InsertStepResult(runID, step)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func insertRound(t *testing.T, d *DB, stepID string, round int, trigger, findingsJSON string) {
	t.Helper()
	if _, err := d.InsertStepRound(stepID, round, trigger, &findingsJSON, nil, 10); err != nil {
		t.Fatal(err)
	}
}

func findingsJSONForTest(t *testing.T, ids ...string) string {
	t.Helper()
	out := `{"summary":"s","findings":[`
	for i, id := range ids {
		if i > 0 {
			out += ","
		}
		out += `{"id":"` + id + `","description":"` + id + `","action":"auto-fix"}`
	}
	return out + `]}`
}

// A resumed session's raw counters are cumulative, so summing them charges
// earlier rounds again. The report must sum per-round deltas instead - for
// input, output, AND cache-read.
func TestImplementationStatsReportSumsPerRoundTokensForResumedSessions(t *testing.T) {
	d := openTestDB(t)
	repo, err := d.InsertRepo("/tmp/resumed-tokens", "https://example.com/repo", "main")
	if err != nil {
		t.Fatal(err)
	}
	run := seedImplementationRun(t, d, repo.ID, "resumed", nil, provenance.Implementation{Harness: "pi"})

	// Round 1 starts the session; round 2 resumes it and reports cumulative raw
	// counters alongside this round's true deltas.
	seedInvocation(t, d, AgentInvocation{
		RunID: run.ID, StepName: "review", Round: 1, Purpose: "review-fix", Agent: "codex",
		SessionMode: InvocationModeStarted, SessionKey: "session-1", ExitStatus: "ok", DurationMS: 100,
		InputTokens: 100, OutputTokens: 20, CacheReadTokens: 10,
		DeltaInputTokens: intPtr(100), DeltaOutputTokens: intPtr(20), DeltaCacheReadTokens: intPtr(10),
	})
	seedInvocation(t, d, AgentInvocation{
		RunID: run.ID, StepName: "review", Round: 2, Purpose: "review-fix", Agent: "codex",
		SessionMode: InvocationModeResumed, SessionKey: "session-1", ExitStatus: "ok", DurationMS: 100,
		InputTokens: 150, OutputTokens: 35, CacheReadTokens: 18,
		DeltaInputTokens: intPtr(50), DeltaOutputTokens: intPtr(15), DeltaCacheReadTokens: intPtr(8),
	})

	stats := implementationStatsFor(t, d, "-/pi/-/-")
	if stats.InputTokens != 150 {
		t.Errorf("input tokens = %d, want 150 (raw cumulative sum would be 250)", stats.InputTokens)
	}
	if stats.OutputTokens != 35 {
		t.Errorf("output tokens = %d, want 35 (raw cumulative sum would be 55)", stats.OutputTokens)
	}
	if stats.CacheReadTokens != 18 {
		t.Errorf("cache-read tokens = %d, want 18 (raw cumulative sum would be 28)", stats.CacheReadTokens)
	}
	if stats.TokenRows != 2 || stats.Invocations != 2 {
		t.Errorf("coverage = %d/%d, want 2/2", stats.TokenRows, stats.Invocations)
	}
}

// A resumed row predating the delta columns cannot state its own cost. It must
// be excluded and reported as a coverage gap, never guessed at from the
// cumulative counters.
func TestImplementationStatsReportExcludesResumedRowsWithoutPerRoundEvidence(t *testing.T) {
	d := openTestDB(t)
	repo, err := d.InsertRepo("/tmp/legacy-resumed-tokens", "https://example.com/repo", "main")
	if err != nil {
		t.Fatal(err)
	}
	run := seedImplementationRun(t, d, repo.ID, "legacy", nil, provenance.Implementation{Harness: "pi"})

	// A cold row without deltas is per-round by construction, so it still counts.
	seedInvocation(t, d, AgentInvocation{
		RunID: run.ID, StepName: "review", Round: 1, Purpose: "review", Agent: "claude",
		SessionMode: InvocationModeCold, ExitStatus: "ok", DurationMS: 100,
		InputTokens: 70, OutputTokens: 7, CacheReadTokens: 3,
	})
	seedInvocation(t, d, AgentInvocation{
		RunID: run.ID, StepName: "review", Round: 2, Purpose: "review-fix", Agent: "codex",
		SessionMode: InvocationModeResumed, SessionKey: "legacy-session", ExitStatus: "ok", DurationMS: 100,
		InputTokens: 900, OutputTokens: 90, CacheReadTokens: 40,
	})

	stats := implementationStatsFor(t, d, "-/pi/-/-")
	if stats.InputTokens != 70 || stats.OutputTokens != 7 || stats.CacheReadTokens != 3 {
		t.Errorf("totals = %d/%d/%d, want the cold row alone (70/7/3)", stats.InputTokens, stats.OutputTokens, stats.CacheReadTokens)
	}
	if stats.TokenRows != 1 || stats.Invocations != 2 {
		t.Errorf("coverage = %d/%d, want 1/2 so the gap is visible", stats.TokenRows, stats.Invocations)
	}
}

func TestPerRoundTokensPrefersDeltasAndRefusesToGuessResumedTotals(t *testing.T) {
	withDeltas := AgentInvocation{
		SessionMode: InvocationModeResumed, InputTokens: 150, OutputTokens: 35, CacheReadTokens: 18,
		DeltaInputTokens: intPtr(50), DeltaOutputTokens: intPtr(15), DeltaCacheReadTokens: intPtr(8),
	}
	if in, out, cache, known := withDeltas.PerRoundTokens(); !known || in != 50 || out != 15 || cache != 8 {
		t.Errorf("resumed row with deltas = %d/%d/%d known=%v, want 50/15/8 known=true", in, out, cache, known)
	}

	cold := AgentInvocation{SessionMode: InvocationModeCold, InputTokens: 70, OutputTokens: 7, CacheReadTokens: 3}
	if in, out, cache, known := cold.PerRoundTokens(); !known || in != 70 || out != 7 || cache != 3 {
		t.Errorf("cold row without deltas = %d/%d/%d known=%v, want 70/7/3 known=true", in, out, cache, known)
	}

	legacyResumed := AgentInvocation{SessionMode: InvocationModeResumed, InputTokens: 900, OutputTokens: 90, CacheReadTokens: 40}
	if in, out, cache, known := legacyResumed.PerRoundTokens(); known || in != 0 || out != 0 || cache != 0 {
		t.Errorf("resumed row without deltas = %d/%d/%d known=%v, want 0/0/0 known=false", in, out, cache, known)
	}

	// A partially reported delta set is not per-round evidence either.
	partial := AgentInvocation{SessionMode: InvocationModeResumed, InputTokens: 900, DeltaInputTokens: intPtr(50)}
	if _, _, _, known := partial.PerRoundTokens(); known {
		t.Error("a partial delta set was treated as complete per-round evidence")
	}
}

func seedInvocation(t *testing.T, d *DB, inv AgentInvocation) {
	t.Helper()
	if _, err := d.InsertAgentInvocation(inv); err != nil {
		t.Fatal(err)
	}
}

func implementationStatsFor(t *testing.T, d *DB, label string) ImplementationStats {
	t.Helper()
	report, err := d.ImplementationStatsReport()
	if err != nil {
		t.Fatal(err)
	}
	for _, stats := range report {
		if stats.Identity.Label() == label {
			return stats
		}
	}
	t.Fatalf("identity %q missing from report: %#v", label, report)
	return ImplementationStats{}
}
