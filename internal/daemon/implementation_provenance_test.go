package daemon

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/ipc"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

const provenanceZeroSHA = "0000000000000000000000000000000000000000"

// A push option is untrusted, so the daemon is the boundary that bounds it.
// A malformed declaration must be refused without creating a run.
func TestPushReceivedRejectsUnboundedImplementationProvenanceWithoutCreatingARun(t *testing.T) {
	p, d := startTestDaemonWithSteps(t, func() []pipeline.Step { return nil })
	_, headSHA := setupTestGitRepo(t, p, d, "unbounded-provenance")
	client, err := ipc.Dial(p.Socket())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	var result ipc.PushReceivedResult
	err = client.Call(ipc.MethodPushReceived, &ipc.PushReceivedParams{
		Gate: p.RepoDir("unbounded-provenance"), Ref: "refs/heads/main",
		Old: provenanceZeroSHA, New: headSHA,
		Implementation: ipc.ImplementationProvenance{Model: "/home/someone/.config/token"},
	}, &result)
	if err == nil || !strings.Contains(err.Error(), "implementation model") {
		t.Fatalf("push error = %v", err)
	}
	runs, getErr := d.GetRunsByRepo("unbounded-provenance")
	if getErr != nil {
		t.Fatal(getErr)
	}
	if len(runs) != 0 {
		t.Fatalf("invalid provenance created %d runs", len(runs))
	}
}

func TestPushReceivedRecordsAndCanonicalizesImplementationProvenance(t *testing.T) {
	p, d := startTestDaemonWithSteps(t, func() []pipeline.Step { return nil })
	_, headSHA := setupTestGitRepo(t, p, d, "recorded-provenance")
	client, err := ipc.Dial(p.Socket())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	var result ipc.PushReceivedResult
	if err := client.Call(ipc.MethodPushReceived, &ipc.PushReceivedParams{
		Gate: p.RepoDir("recorded-provenance"), Ref: "refs/heads/main",
		Old: provenanceZeroSHA, New: headSHA,
		Implementation: ipc.ImplementationProvenance{Harness: "Pi", Model: " GPT-5.6-Sol ", Effort: "HIGH"},
	}, &result); err != nil {
		t.Fatal(err)
	}
	run := waitForRunTerminalState(t, d, result.RunID)
	if got := run.ImplementationIdentity().Label(); got != "-/pi/gpt-5.6-sol/high" {
		t.Fatalf("recorded identity = %q", got)
	}

	var snapshot ipc.GetRunResult
	if err := client.Call(ipc.MethodGetRun, &ipc.GetRunParams{RunID: run.ID}, &snapshot); err != nil {
		t.Fatal(err)
	}
	if snapshot.Run == nil || snapshot.Run.ImplementationHarness == nil || *snapshot.Run.ImplementationHarness != "pi" {
		t.Fatalf("IPC run response lost implementation provenance: %#v", snapshot.Run)
	}
	if snapshot.Run.ImplementationModel == nil || *snapshot.Run.ImplementationModel != "gpt-5.6-sol" ||
		snapshot.Run.ImplementationEffort == nil || *snapshot.Run.ImplementationEffort != "high" {
		t.Fatalf("IPC run response provenance = %#v", snapshot.Run)
	}
}

// Declaring provenance must not change what the pipeline does, only what is
// recorded about it: no reviewer is selected and no agent duty is rerouted.
func TestImplementationProvenanceDoesNotSelectAReviewer(t *testing.T) {
	review := &mockPassStep{name: types.StepReview}
	p, d := startTestDaemonWithSteps(t, func() []pipeline.Step { return []pipeline.Step{review} })
	_, headSHA := setupTestGitRepo(t, p, d, "passive-provenance")
	client, err := ipc.Dial(p.Socket())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	var result ipc.PushReceivedResult
	if err := client.Call(ipc.MethodPushReceived, &ipc.PushReceivedParams{
		Gate: p.RepoDir("passive-provenance"), Ref: "refs/heads/main",
		Old: provenanceZeroSHA, New: headSHA,
		Implementation: ipc.ImplementationProvenance{Harness: "pi", Model: "gpt-5.6-sol", Effort: "high"},
	}, &result); err != nil {
		t.Fatal(err)
	}
	run := waitForRunTerminalState(t, d, result.RunID)
	if run.Status != types.RunCompleted {
		t.Fatalf("run status = %s", run.Status)
	}
	if run.ImplementationProvider != nil {
		t.Fatalf("passive provenance invented a reviewer-routing provider: %#v", run.ImplementationProvider)
	}
	if run.ReviewerProvider != nil || run.ReviewerModel != nil || run.ObservedReviewerProvider != nil || run.ObservedReviewerModel != nil {
		t.Fatalf("passive provenance selected an independent reviewer: %#v", run)
	}
	if review.execCnt.Load() != 1 {
		t.Fatalf("review executed %d times", review.execCnt.Load())
	}
}

func TestRerunInheritsImmutableImplementationProvenanceAndRejectsConflict(t *testing.T) {
	p, d := startTestDaemonWithSteps(t, func() []pipeline.Step { return nil })
	_, headSHA := setupTestGitRepo(t, p, d, "immutable-provenance-rerun")
	client, err := ipc.Dial(p.Socket())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	declared := ipc.ImplementationProvenance{Harness: "pi", Model: "gpt-5.6-sol", Effort: "high"}
	var first ipc.PushReceivedResult
	if err := client.Call(ipc.MethodPushReceived, &ipc.PushReceivedParams{
		Gate: p.RepoDir("immutable-provenance-rerun"), Ref: "refs/heads/main",
		Old: provenanceZeroSHA, New: headSHA, Implementation: declared,
	}, &first); err != nil {
		t.Fatal(err)
	}
	waitForRunTerminalState(t, d, first.RunID)

	// Not repeating immutable input still inherits it.
	var inherited ipc.RerunResult
	if err := client.Call(ipc.MethodRerun, &ipc.RerunParams{RepoID: "immutable-provenance-rerun", Branch: "main"}, &inherited); err != nil {
		t.Fatal(err)
	}
	inheritedRun := waitForRunTerminalState(t, d, inherited.RunID)
	if got := inheritedRun.ImplementationIdentity().Label(); got != "-/pi/gpt-5.6-sol/high" {
		t.Fatalf("inherited identity = %q", got)
	}

	// Repeating it exactly is accepted; changing it is refused.
	var repeated ipc.RerunResult
	if err := client.Call(ipc.MethodRerun, &ipc.RerunParams{RepoID: "immutable-provenance-rerun", Branch: "main", Implementation: declared}, &repeated); err != nil {
		t.Fatalf("repeating recorded provenance failed: %v", err)
	}
	waitForRunTerminalState(t, d, repeated.RunID)

	var conflict ipc.RerunResult
	err = client.Call(ipc.MethodRerun, &ipc.RerunParams{
		RepoID: "immutable-provenance-rerun", Branch: "main",
		Implementation: ipc.ImplementationProvenance{Harness: "claude-code", Model: "gpt-5.6-sol", Effort: "high"},
	}, &conflict)
	if err == nil || !strings.Contains(err.Error(), "conflicts with the immutable recorded value") {
		t.Fatalf("conflicting rerun error = %v", err)
	}
}

// A credential pasted into a push option must never reach storage. This asserts
// the whole boundary: the push is refused, no run is created, and the value is
// absent from every column of the runs table.
func TestPushReceivedRefusesCredentialShapedProvenanceAndPersistsNothing(t *testing.T) {
	p, d := startTestDaemonWithSteps(t, func() []pipeline.Step { return nil })
	_, headSHA := setupTestGitRepo(t, p, d, "credential-provenance")
	client, err := ipc.Dial(p.Socket())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	const token = "ghp_abcdefghijklmnopqrstuvwx12"
	var result ipc.PushReceivedResult
	err = client.Call(ipc.MethodPushReceived, &ipc.PushReceivedParams{
		Gate: p.RepoDir("credential-provenance"), Ref: "refs/heads/main",
		Old: provenanceZeroSHA, New: headSHA,
		Implementation: ipc.ImplementationProvenance{Harness: "pi", Model: token},
	}, &result)
	if err == nil {
		t.Fatal("credential-shaped provenance was accepted")
	}
	if strings.Contains(err.Error(), token) {
		t.Fatalf("refusal echoed the credential back to the caller: %v", err)
	}
	runs, getErr := d.GetRunsByRepo("credential-provenance")
	if getErr != nil {
		t.Fatal(getErr)
	}
	if len(runs) != 0 {
		t.Fatalf("credential-shaped provenance created %d runs", len(runs))
	}
	if found := runsTableContains(t, p.DB(), token); found {
		t.Fatal("the credential reached the runs table")
	}
}

// runsTableContains reports whether any text column of any run row contains
// value, so a persistence assertion cannot miss a column added later.
func runsTableContains(t *testing.T, dbPath, value string) bool {
	t.Helper()
	sqlDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	rows, err := sqlDB.Query(`SELECT * FROM runs`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		cells := make([]any, len(columns))
		for i := range cells {
			cells[i] = new(sql.RawBytes)
		}
		if err := rows.Scan(cells...); err != nil {
			t.Fatal(err)
		}
		for _, cell := range cells {
			if strings.Contains(string(*cell.(*sql.RawBytes)), value) {
				return true
			}
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return false
}
