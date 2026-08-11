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
