package agent

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/shellenv"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// ProviderFamily is a credential-free model-provider identity used for
// independent-review routing. It deliberately names the provider family, not a
// display label, CLI adapter, account, or credential source.
type ProviderFamily string

const (
	ProviderOpenAI    ProviderFamily = "openai"
	ProviderAnthropic ProviderFamily = "anthropic"
)

// ReviewerCatalogEntry is the authoritative supported independent-review
// catalog. Routing, model selection, authentication probes, and observation
// verification all consume this structure so those rules cannot drift into
// display-string guesses or duplicate model lists.
type ReviewerCatalogEntry struct {
	Provider       ProviderFamily
	Agent          types.AgentName
	Model          string
	ModelArgs      []string
	AuthArgs       []string
	ObservedModels []string
	ObservedPrefix []string
}

var reviewerCatalog = []ReviewerCatalogEntry{
	{
		Provider:       ProviderAnthropic,
		Agent:          types.AgentClaude,
		Model:          "opus",
		ModelArgs:      []string{"--model", "opus"},
		AuthArgs:       []string{"auth", "status", "--json"},
		ObservedModels: []string{"claude-opus-5"},
		ObservedPrefix: []string{"claude-opus-5-"},
	},
	{
		Provider:       ProviderOpenAI,
		Agent:          types.AgentCodex,
		Model:          "gpt-5.6-sol",
		ModelArgs:      []string{"--model", "gpt-5.6-sol"},
		AuthArgs:       []string{"login", "status"},
		ObservedModels: []string{"gpt-5.6-sol"},
	},
}

// ParseProviderFamily validates the structured implementation-provider input.
func ParseProviderFamily(value string) (ProviderFamily, error) {
	provider := ProviderFamily(strings.TrimSpace(value))
	switch provider {
	case ProviderOpenAI, ProviderAnthropic:
		return provider, nil
	default:
		return "", fmt.Errorf("unknown implementation provider %q; supported provider families are openai and anthropic", value)
	}
}

// OppositeReviewer returns the preferred supported reviewer for an
// implementation provider. A copy is returned so callers cannot mutate the
// process-wide catalog.
func OppositeReviewer(implementation ProviderFamily) (ReviewerCatalogEntry, error) {
	var wanted ProviderFamily
	switch implementation {
	case ProviderOpenAI:
		wanted = ProviderAnthropic
	case ProviderAnthropic:
		wanted = ProviderOpenAI
	default:
		return ReviewerCatalogEntry{}, fmt.Errorf("unsupported implementation provider family %q", implementation)
	}
	for _, entry := range reviewerCatalog {
		if entry.Provider == wanted {
			return cloneReviewerCatalogEntry(entry), nil
		}
	}
	return ReviewerCatalogEntry{}, fmt.Errorf("no supported independent reviewer for implementation provider %q", implementation)
}

func cloneReviewerCatalogEntry(entry ReviewerCatalogEntry) ReviewerCatalogEntry {
	entry.ModelArgs = append([]string(nil), entry.ModelArgs...)
	entry.AuthArgs = append([]string(nil), entry.AuthArgs...)
	entry.ObservedModels = append([]string(nil), entry.ObservedModels...)
	entry.ObservedPrefix = append([]string(nil), entry.ObservedPrefix...)
	return entry
}

// MatchesObservation verifies the provider/model actually reported by the
// adapter against the selected catalog entry. Empty evidence always fails.
func (entry ReviewerCatalogEntry) MatchesObservation(provider, model string) bool {
	if ProviderFamily(provider) != entry.Provider || model == "" {
		return false
	}
	for _, exact := range entry.ObservedModels {
		if model == exact {
			return true
		}
	}
	for _, prefix := range entry.ObservedPrefix {
		if strings.HasPrefix(model, prefix) {
			return true
		}
	}
	return false
}

// CheckReviewerAuthentication runs the catalog-owned, credential-free auth
// status probe. Probe output is intentionally discarded and never included in
// the returned error because some CLIs print account identifiers there.
func CheckReviewerAuthentication(ctx context.Context, entry ReviewerCatalogEntry, bin string) error {
	probeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, bin, entry.AuthArgs...)
	shellenv.ConfigureShellCommand(cmd)
	if _, err := shellenv.CombinedOutputShellCommand(cmd); err != nil {
		return fmt.Errorf("%s reviewer is not authenticated; authenticate the %s CLI and retry", entry.Provider, entry.Agent)
	}
	return nil
}
