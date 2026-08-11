package daemon

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/agent"
	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/db"
)

type observedReviewerAgent struct {
	name   string
	result *agent.Result
	calls  int
}

func (a *observedReviewerAgent) Name() string { return a.name }
func (a *observedReviewerAgent) Close() error { return nil }
func (a *observedReviewerAgent) Run(context.Context, agent.RunOpts) (*agent.Result, error) {
	a.calls++
	return a.result, nil
}

func independentReviewerHarness(t *testing.T, implementation string, observed *agent.Result) (*independentReviewAgent, *db.DB, *db.Run, *observedReviewerAgent) {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	repo, err := database.InsertRepo("/tmp/independent-review", "https://example.com/repo", "main")
	if err != nil {
		t.Fatal(err)
	}
	run, err := database.InsertRunWithIntentAndImplementationProvider(repo.ID, "feature", "head", "base", nil, &implementation)
	if err != nil {
		t.Fatal(err)
	}
	wrapped, err := newIndependentReviewAgent(database, run, &config.Config{})
	if err != nil {
		t.Fatal(err)
	}
	reviewer := wrapped.(*independentReviewAgent)
	fake := &observedReviewerAgent{name: string(reviewer.entry.Agent), result: observed}
	reviewer.lookPath = func(string) (string, error) { return "/fake/reviewer", nil }
	reviewer.authenticate = func(context.Context, agent.ReviewerCatalogEntry, string) error { return nil }
	reviewer.create = func(agent.ReviewerCatalogEntry, string, []string, agent.Options) (agent.Agent, error) {
		return fake, nil
	}
	return reviewer, database, run, fake
}

func TestIndependentReviewerSelectsOpenAIToAnthropicAndPersistsEvidence(t *testing.T) {
	reviewer, database, run, _ := independentReviewerHarness(t, "openai", &agent.Result{ModelProvider: "anthropic", Model: "claude-opus-5-0"})
	if _, err := reviewer.Run(context.Background(), agent.RunOpts{Purpose: "review"}); err != nil {
		t.Fatal(err)
	}
	got, _ := database.GetRun(run.ID)
	if got.ReviewerProvider == nil || *got.ReviewerProvider != "anthropic" || got.ReviewerModel == nil || *got.ReviewerModel != "opus" {
		t.Fatalf("selected reviewer = %#v/%#v", got.ReviewerProvider, got.ReviewerModel)
	}
	if got.ObservedReviewerProvider == nil || *got.ObservedReviewerProvider != "anthropic" || got.ObservedReviewerModel == nil || *got.ObservedReviewerModel != "claude-opus-5-0" {
		t.Fatalf("observed reviewer = %#v/%#v", got.ObservedReviewerProvider, got.ObservedReviewerModel)
	}
}

func TestIndependentReviewerSelectsAnthropicToOpenAI(t *testing.T) {
	reviewer, database, run, _ := independentReviewerHarness(t, "anthropic", &agent.Result{ModelProvider: "openai", Model: "gpt-5.6-sol"})
	if _, err := reviewer.Run(context.Background(), agent.RunOpts{Purpose: "review"}); err != nil {
		t.Fatal(err)
	}
	got, _ := database.GetRun(run.ID)
	if got.ReviewerProvider == nil || *got.ReviewerProvider != "openai" || got.ReviewerModel == nil || *got.ReviewerModel != "gpt-5.6-sol" {
		t.Fatalf("selected reviewer = %#v/%#v", got.ReviewerProvider, got.ReviewerModel)
	}
}

func TestIndependentReviewerUnavailableOppositeProviderFailsBeforeInvocation(t *testing.T) {
	reviewer, _, _, fake := independentReviewerHarness(t, "openai", &agent.Result{})
	reviewer.lookPath = func(string) (string, error) { return "", errors.New("not found") }
	_, err := reviewer.Run(context.Background(), agent.RunOpts{Purpose: "review"})
	if err == nil || !strings.Contains(err.Error(), "reviewer is unavailable") {
		t.Fatalf("Run error = %v", err)
	}
	if fake.calls != 0 {
		t.Fatalf("review invoked %d times despite unavailable reviewer", fake.calls)
	}
}

func TestIndependentReviewerUnauthenticatedFailsBeforeInvocation(t *testing.T) {
	reviewer, _, _, fake := independentReviewerHarness(t, "openai", &agent.Result{})
	reviewer.authenticate = func(context.Context, agent.ReviewerCatalogEntry, string) error {
		return errors.New("anthropic reviewer is not authenticated; authenticate the claude CLI and retry")
	}
	_, err := reviewer.Run(context.Background(), agent.RunOpts{Purpose: "review"})
	if err == nil || !strings.Contains(err.Error(), "not authenticated") {
		t.Fatalf("Run error = %v", err)
	}
	if fake.calls != 0 {
		t.Fatalf("review invoked %d times despite failed authentication", fake.calls)
	}
}

func TestIndependentReviewerRejectsSelectedVersusObservedMismatch(t *testing.T) {
	reviewer, database, run, _ := independentReviewerHarness(t, "openai", &agent.Result{ModelProvider: "openai", Model: "gpt-5.6-sol"})
	_, err := reviewer.Run(context.Background(), agent.RunOpts{Purpose: "review"})
	if err == nil || !strings.Contains(err.Error(), "identity mismatch") {
		t.Fatalf("Run error = %v", err)
	}
	got, _ := database.GetRun(run.ID)
	if got.ObservedReviewerProvider == nil || *got.ObservedReviewerProvider != "openai" || got.ObservedReviewerModel == nil || *got.ObservedReviewerModel != "gpt-5.6-sol" {
		t.Fatalf("mismatched observation was not preserved: %#v", got)
	}
}

func TestReviewerArgsCannotBeOverriddenByConfiguredModel(t *testing.T) {
	entry, _ := agent.OppositeReviewer(agent.ProviderAnthropic)
	got := reviewerArgs(entry, []string{"--model", "wrong", "-c", `model = "also-wrong"`, "-c", `service_tier="priority"`})
	joined := strings.Join(got, " ")
	if !strings.HasPrefix(joined, "--model gpt-5.6-sol") || strings.Contains(joined, "wrong") || !strings.Contains(joined, "service_tier") {
		t.Fatalf("reviewer args = %q", joined)
	}
}
