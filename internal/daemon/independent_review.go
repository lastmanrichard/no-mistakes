package daemon

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"sync"

	"github.com/kunchenguid/no-mistakes/internal/agent"
	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/db"
)

type reviewerAuthenticator func(context.Context, agent.ReviewerCatalogEntry, string) error
type reviewerFactory func(agent.ReviewerCatalogEntry, string, []string, agent.Options) (agent.Agent, error)

// independentReviewAgent lazily resolves and authenticates the opposite-family
// reviewer. Laziness is intentional: a skipped review or a review with no
// reviewable paths performs no reviewer probe and otherwise behaves exactly as
// before. The wrapper is installed only as StepContext.ReviewAgent; fix turns
// and every other pipeline duty continue using the run-wide agent.
type independentReviewAgent struct {
	db    *db.DB
	runID string
	cfg   *config.Config
	entry agent.ReviewerCatalogEntry

	lookPath     func(string) (string, error)
	authenticate reviewerAuthenticator
	create       reviewerFactory

	mu    sync.Mutex
	inner agent.Agent
}

func newIndependentReviewAgent(database *db.DB, run *db.Run, cfg *config.Config) (agent.Agent, error) {
	if run == nil || run.ImplementationProvider == nil {
		return nil, nil
	}
	implementation, err := agent.ParseProviderFamily(*run.ImplementationProvider)
	if err != nil {
		return nil, fmt.Errorf("invalid immutable implementation provider for run %s: %w", run.ID, err)
	}
	entry, err := agent.OppositeReviewer(implementation)
	if err != nil {
		return nil, err
	}
	return &independentReviewAgent{
		db:           database,
		runID:        run.ID,
		cfg:          cfg,
		entry:        entry,
		lookPath:     exec.LookPath,
		authenticate: agent.CheckReviewerAuthentication,
		create: func(entry agent.ReviewerCatalogEntry, bin string, args []string, opts agent.Options) (agent.Agent, error) {
			return agent.NewWithOptions(entry.Agent, bin, args, opts)
		},
	}, nil
}

func (a *independentReviewAgent) Name() string { return string(a.entry.Agent) }

func (a *independentReviewAgent) Run(ctx context.Context, opts agent.RunOpts) (*agent.Result, error) {
	inner, err := a.initialize(ctx)
	if err != nil {
		return nil, err
	}
	result, err := inner.Run(ctx, opts)
	if err != nil {
		return nil, err
	}
	observedProvider, observedModel := "", ""
	if result != nil {
		observedProvider = result.ModelProvider
		observedModel = result.Model
	}
	if err := a.db.RecordRunReviewerObservation(a.runID, observedProvider, observedModel); err != nil {
		return nil, fmt.Errorf("persist observed independent reviewer evidence: %w", err)
	}
	if !a.entry.MatchesObservation(observedProvider, observedModel) {
		providerDisplay := observedProvider
		if providerDisplay == "" {
			providerDisplay = "unknown"
		}
		modelDisplay := observedModel
		if modelDisplay == "" {
			modelDisplay = "unknown"
		}
		return nil, fmt.Errorf("independent reviewer identity mismatch: selected %s/%s but the invocation reported %s/%s; refusing to accept this review", a.entry.Provider, a.entry.Model, providerDisplay, modelDisplay)
	}
	return result, nil
}

func (a *independentReviewAgent) initialize(ctx context.Context) (agent.Agent, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.inner != nil {
		return a.inner, nil
	}
	bin, err := a.lookPath(a.cfg.AgentPathFor(a.entry.Agent))
	if err != nil {
		return nil, fmt.Errorf("independent %s reviewer is unavailable: install the supported %s CLI or configure agent_path_override.%s", a.entry.Provider, a.entry.Agent, a.entry.Agent)
	}
	if err := a.authenticate(ctx, a.entry, bin); err != nil {
		return nil, err
	}
	if err := a.db.SelectRunReviewer(a.runID, string(a.entry.Provider), a.entry.Model); err != nil {
		return nil, fmt.Errorf("persist independent reviewer selection: %w", err)
	}
	created, err := a.create(a.entry, bin, reviewerArgs(a.entry, a.cfg.AgentArgsFor(a.entry.Agent)), agent.Options{
		ACPRegistryOverrides:   a.cfg.ACPRegistryOverrides,
		DisableProjectSettings: a.cfg.DisableProjectSettings,
	})
	if err != nil {
		return nil, fmt.Errorf("create independent %s reviewer: %w", a.entry.Provider, err)
	}
	created = agent.WithSteering(created)
	if a.cfg.DisableProjectSettings {
		if err := agent.EnsureGateNeutralized(created); err != nil {
			_ = created.Close()
			return nil, fmt.Errorf("independent reviewer: %w", err)
		}
	}
	a.inner = created
	return a.inner, nil
}

func (a *independentReviewAgent) Close() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.inner == nil {
		return nil
	}
	return a.inner.Close()
}

// reviewerArgs keeps harmless operator tuning while removing every model
// override that could defeat the catalog-owned immutable selection.
func reviewerArgs(entry agent.ReviewerCatalogEntry, configured []string) []string {
	args := append([]string(nil), entry.ModelArgs...)
	for i := 0; i < len(configured); i++ {
		arg := configured[i]
		switch {
		case arg == "-m" || arg == "--model" || arg == "--fallback-model":
			i++
			continue
		case strings.HasPrefix(arg, "-m=") || strings.HasPrefix(arg, "--model=") || strings.HasPrefix(arg, "--fallback-model="):
			continue
		case (arg == "-c" || arg == "--config") && i+1 < len(configured) && isModelConfigValue(configured[i+1]):
			i++
			continue
		default:
			args = append(args, arg)
		}
	}
	return args
}

func isModelConfigValue(value string) bool {
	key, _, ok := strings.Cut(value, "=")
	return ok && strings.TrimSpace(key) == "model"
}
