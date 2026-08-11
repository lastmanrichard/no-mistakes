package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/ipc"
	"github.com/kunchenguid/no-mistakes/internal/paths"
	"github.com/kunchenguid/no-mistakes/internal/provenance"
	"github.com/kunchenguid/no-mistakes/internal/types"
	"github.com/spf13/cobra"
)

// Provenance is rendered beside the independent-review evidence so one status
// read answers who implemented the change and who reviewed it. A caller who
// declared nothing sees no new keys at all.
func TestRunObjectRendersImplementationProvenanceBesideReviewEvidence(t *testing.T) {
	rv := runView{
		ID: "run-provenance", Branch: "feature/x", Status: string(types.RunRunning), HeadSHA: "abcdef1234567890",
		ImplementationProvider: "openai", ReviewerProvider: "anthropic", ReviewerModel: "opus",
		ObservedReviewerProvider: "anthropic", ObservedReviewerModel: "claude-opus-5-0", ReviewerObserved: true,
		Implementation: provenance.Implementation{Harness: "pi", Model: "gpt-5.6-sol", Effort: "high"},
	}
	out := axiDoc(runObjectField(rv))
	for _, want := range []string{
		"implementation:", "harness: pi", "model: gpt-5.6-sol", "effort: high",
		"independent_review:", "implementation_provider: openai", "selected_model: opus", "observed_model: claude-opus-5-0",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("status missing %q in:\n%s", want, out)
		}
	}
	if strings.Index(out, "implementation:") > strings.Index(out, "independent_review:") {
		t.Errorf("provenance is not rendered beside the review evidence:\n%s", out)
	}

	ordinary := axiDoc(runObjectField(runView{ID: "ordinary", Status: string(types.RunRunning)}))
	if strings.Contains(ordinary, "implementation") {
		t.Fatalf("ordinary caller output changed:\n%s", ordinary)
	}
}

// A partially declared identity renders only what was declared, so an
// undeclared descriptor is never reported as an empty value.
func TestRunObjectOmitsUndeclaredImplementationDescriptors(t *testing.T) {
	out := axiDoc(runObjectField(runView{
		ID: "run-partial", Status: string(types.RunRunning),
		Implementation: provenance.Implementation{Harness: "claude-code"},
	}))
	if !strings.Contains(out, "harness: claude-code") {
		t.Fatalf("declared harness missing in:\n%s", out)
	}
	if strings.Contains(out, "model:") || strings.Contains(out, "effort:") {
		t.Fatalf("undeclared descriptors were rendered:\n%s", out)
	}
}

func TestRunViewCarriesProvenanceFromBothDaemonAndDatabase(t *testing.T) {
	harness, model, effort := "pi", "gpt-5.6-sol", "high"
	want := provenance.Implementation{Harness: harness, Model: model, Effort: effort}

	fromIPC := runViewFromIPC(&ipc.RunInfo{
		ID: "run-1", ImplementationHarness: &harness, ImplementationModel: &model, ImplementationEffort: &effort,
	})
	if fromIPC.Implementation != want {
		t.Fatalf("IPC run view provenance = %#v, want %#v", fromIPC.Implementation, want)
	}

	fromDB := runViewFromDB(&db.Run{
		ID: "run-1", ImplementationHarness: &harness, ImplementationModel: &model, ImplementationEffort: &effort,
	}, nil)
	if fromDB.Implementation != want {
		t.Fatalf("DB run view provenance = %#v, want %#v", fromDB.Implementation, want)
	}
}

// Reattaching joins a run that already exists, so a declaration must match what
// that run recorded. Adding or changing one is refused rather than rewriting it.
func TestActiveRunImplementationProvenanceIsImmutableAcrossReattach(t *testing.T) {
	harness, model := "pi", "gpt-5.6-sol"
	run := &ipc.RunInfo{ImplementationHarness: &harness, ImplementationModel: &model}
	recorded := runImplementation(run)

	if err := provenance.Verify(recorded, provenance.Implementation{}); err != nil {
		t.Fatalf("reattach without repeating immutable input failed: %v", err)
	}
	if err := provenance.Verify(recorded, provenance.Implementation{Harness: "pi", Model: "gpt-5.6-sol"}); err != nil {
		t.Fatalf("reattach repeating the recorded provenance failed: %v", err)
	}
	if err := provenance.Verify(recorded, provenance.Implementation{Harness: "claude-code", Model: "gpt-5.6-sol"}); err == nil {
		t.Fatal("conflicting active-run provenance succeeded")
	}
	if err := provenance.Verify(runImplementation(&ipc.RunInfo{}), provenance.Implementation{Harness: "pi"}); err == nil {
		t.Fatal("an ordinary active run was retroactively given provenance")
	}
}

func TestAxiRunRejectsUnboundedImplementationProvenanceBeforeOpeningRun(t *testing.T) {
	cmd := &cobra.Command{}
	var out bytes.Buffer
	cmd.SetOut(&out)
	err := runAxiRun(cmd, false, nil, "goal", "", ipc.ImplementationProvenance{Harness: "/etc/passwd"})
	if err == nil {
		t.Fatal("unbounded implementation harness succeeded")
	}
	if !strings.Contains(out.String(), "implementation harness") {
		t.Fatalf("error output = %s", out.String())
	}
}

func TestRerunParamsCarryImplementationProvenance(t *testing.T) {
	declared := ipc.ImplementationProvenance{Harness: "pi", Model: "gpt-5.6-sol", Effort: "high"}
	params := rerunParams("repo-1", "feature/x", nil, "user goal", "openai", declared)
	if params.Implementation != declared {
		t.Fatalf("rerun params provenance = %#v, want %#v", params.Implementation, declared)
	}
}

// The statistics surface must let implementation identity be compared against
// evidence the pipeline already records, without a second analytics system.
func TestStatsImplementationsComparesIdentitiesAgainstExistingEvidence(t *testing.T) {
	nmHome := t.TempDir()
	t.Setenv("NM_HOME", nmHome)
	p := paths.WithRoot(nmHome)

	d, err := db.Open(p.DB())
	if err != nil {
		t.Fatal(err)
	}
	repo, err := d.InsertRepoWithID("repo-1", "/tmp/repo", "https://github.com/test/repo", "main")
	if err != nil {
		t.Fatal(err)
	}
	openai, anthropic := "openai", "anthropic"
	solRun, err := d.InsertRunWithIntentAndImplementation(repo.ID, "feature/sol", "abc", "def", nil, &openai,
		provenance.Implementation{Harness: "pi", Model: "gpt-5.6-sol", Effort: "high"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.InsertRunWithIntentAndImplementation(repo.ID, "feature/opus", "abc2", "def", nil, &anthropic,
		provenance.Implementation{Harness: "claude-code", Model: "opus", Effort: "high"}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.InsertAgentInvocation(db.AgentInvocation{
		RunID: solRun.ID, StepName: "review", Round: 1, Purpose: "review", Agent: "claude", Model: "opus",
		SessionMode: db.InvocationModeCold, StartedAt: 1, CompletedAt: 2, DurationMS: 12_000,
		ExitStatus: "ok", InputTokens: 400, OutputTokens: 40,
	}); err != nil {
		t.Fatal(err)
	}
	if err := d.SelectRunReviewer(solRun.ID, "anthropic", "opus"); err != nil {
		t.Fatal(err)
	}
	if err := d.RecordRunReviewerObservation(solRun.ID, "anthropic", "claude-opus-5-0"); err != nil {
		t.Fatal(err)
	}
	d.Close()

	out, err := executeCmd("stats", "--implementations")
	if err != nil {
		t.Fatalf("stats --implementations: %v\n%s", err, out)
	}
	for _, want := range []string{
		"IMPLEMENTATION", "openai/pi/gpt-5.6-sol/high", "anthropic/claude-code/opus/high",
		"REVIEW RNDS", "REPORTED", "INVOCATIONS", "CI READY", "MERGED", "TOK ROWS", "IN TOK",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("stats --implementations missing %q in:\n%s", want, out)
		}
	}

	// The per-run report names the same identity, which is what makes the run ID
	// a usable join key between the two views.
	out, err = executeCmd("stats", "--run", solRun.ID)
	if err != nil {
		t.Fatalf("stats --run: %v\n%s", err, out)
	}
	for _, want := range []string{"implementation openai/pi/gpt-5.6-sol/high", "reviewer anthropic/opus", "observed anthropic/claude-opus-5-0"} {
		if !strings.Contains(out, want) {
			t.Fatalf("stats --run missing %q in:\n%s", want, out)
		}
	}
}

// History recorded before provenance existed still appears, grouped as
// undeclared rather than silently dropped from the comparison.
func TestStatsImplementationsGroupsUndeclaredHistory(t *testing.T) {
	nmHome := t.TempDir()
	t.Setenv("NM_HOME", nmHome)
	p := paths.WithRoot(nmHome)

	d, err := db.Open(p.DB())
	if err != nil {
		t.Fatal(err)
	}
	repo, err := d.InsertRepoWithID("repo-1", "/tmp/repo", "https://github.com/test/repo", "main")
	if err != nil {
		t.Fatal(err)
	}
	run, err := d.InsertRun(repo.ID, "feature/legacy", "abc", "def")
	if err != nil {
		t.Fatal(err)
	}
	d.Close()

	out, err := executeCmd("stats", "--implementations")
	if err != nil {
		t.Fatalf("stats --implementations: %v\n%s", err, out)
	}
	if !strings.Contains(out, "-/-/-/-") {
		t.Fatalf("undeclared history missing from comparison:\n%s", out)
	}

	out, err = executeCmd("stats", "--run", run.ID)
	if err != nil {
		t.Fatalf("stats --run: %v\n%s", err, out)
	}
	if !strings.Contains(out, "implementation -/-/-/-") {
		t.Fatalf("undeclared run provenance missing:\n%s", out)
	}
	if strings.Contains(out, "reviewer ") {
		t.Fatalf("run without a selected reviewer reported one:\n%s", out)
	}
}

// The CLI boundary refuses a credential-shaped descriptor before opening a run,
// and its structured error must not print the value it refused to store.
func TestAxiRunRefusesCredentialShapedProvenanceWithoutEchoingIt(t *testing.T) {
	const token = "ghp_abcdefghijklmnopqrstuvwx12"
	cmd := &cobra.Command{}
	var out bytes.Buffer
	cmd.SetOut(&out)
	if err := runAxiRun(cmd, false, nil, "goal", "", ipc.ImplementationProvenance{Harness: "pi", Model: token}); err == nil {
		t.Fatal("credential-shaped provenance succeeded")
	}
	if !strings.Contains(out.String(), "looks like an API token") {
		t.Fatalf("error output = %s", out.String())
	}
	if strings.Contains(out.String(), token) {
		t.Fatalf("error output echoed the credential:\n%s", out.String())
	}
}

// Nothing a caller could not store can appear in a rendered surface, because
// only validated provenance ever reaches a run. This pins the rendering side of
// that boundary: the descriptors on a run view are exactly what validation
// admitted, so status and statistics inherit the bound rather than re-checking.
func TestRenderedProvenanceIsOnlyEverValidatedDescriptors(t *testing.T) {
	const token = "ghp_abcdefghijklmnopqrstuvwx12"
	if _, err := provenance.New("pi", token, "high"); err == nil {
		t.Fatal("validation admitted a credential-shaped descriptor, so rendering could show one")
	}
	declared, err := provenance.New("pi", "gpt-5.6-sol", "high")
	if err != nil {
		t.Fatal(err)
	}
	out := axiDoc(runObjectField(runView{ID: "run-1", Status: string(types.RunRunning), Implementation: declared}))
	if strings.Contains(out, token) {
		t.Fatalf("rendered output contained the credential:\n%s", out)
	}
	if !strings.Contains(out, "model: gpt-5.6-sol") {
		t.Fatalf("rendered output lost the declared descriptor:\n%s", out)
	}
}
