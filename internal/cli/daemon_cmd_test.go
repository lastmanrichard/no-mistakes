package cli

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/ipc"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

func TestParseSkipPushOptions(t *testing.T) {
	got, err := parseSkipPushOptions([]string{
		"ci.skip",
		"no-mistakes.skip=test,lint",
	})
	if err != nil {
		t.Fatalf("parseSkipPushOptions() error = %v", err)
	}
	want := []types.StepName{types.StepTest, types.StepLint}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseSkipPushOptions() = %v, want %v", got, want)
	}
}

func TestParseSkipPushOptionsRejectsUnknownStep(t *testing.T) {
	_, err := parseSkipPushOptions([]string{"no-mistakes.skip=test,deploy"})
	if err == nil {
		t.Fatal("expected unknown step to fail")
	}
}

func TestNormalizeNotifyGatePathResolvesLegacyDotGate(t *testing.T) {
	bare := filepath.Join(t.TempDir(), "repo123.git")
	if err := os.MkdirAll(bare, 0o755); err != nil {
		t.Fatal(err)
	}
	oldDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(bare); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.Chdir(oldDir); err != nil {
			t.Fatalf("restore cwd: %v", err)
		}
	}()
	t.Setenv("PWD", ".")

	got, err := normalizeNotifyGatePath(".")
	if err != nil {
		t.Fatalf("normalizeNotifyGatePath: %v", err)
	}
	if got == "." || !filepath.IsAbs(got) {
		t.Fatalf("normalizeNotifyGatePath(.) = %q, want absolute path", got)
	}
	want, err := filepath.EvalSymlinks(bare)
	if err != nil {
		want = bare
	}
	gotResolved, err := filepath.EvalSymlinks(got)
	if err != nil {
		gotResolved = got
	}
	if gotResolved != want {
		t.Fatalf("normalizeNotifyGatePath(.) = %q (resolved %q), want %q", got, gotResolved, want)
	}
}

func TestFormatSkipPushOptions(t *testing.T) {
	got := formatSkipPushOptions([]types.StepName{types.StepTest, types.StepLint})
	want := []string{"no-mistakes.skip=test,lint"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("formatSkipPushOptions() = %v, want %v", got, want)
	}
}

func TestIntentPushOptionRoundTrip(t *testing.T) {
	// Multi-line, comma- and colon-bearing intent must survive the
	// line-oriented push-option transport intact.
	intent := "add retry to the uploader\n\nwhy: flaky network, commas, colons: ok"
	opt := formatIntentPushOption(intent)
	if opt == "" {
		t.Fatal("formatIntentPushOption returned empty for a non-empty intent")
	}
	got, err := parseIntentPushOptions([]string{"no-mistakes.skip=test", opt})
	if err != nil {
		t.Fatalf("parseIntentPushOptions() error = %v", err)
	}
	if got != intent {
		t.Fatalf("round-trip mismatch:\n got %q\nwant %q", got, intent)
	}
}

func TestImplementationProviderPushOptionRoundTrip(t *testing.T) {
	option := formatImplementationProviderPushOption("openai")
	got, err := parseImplementationProviderPushOptions([]string{"no-mistakes.skip=test", option})
	if err != nil {
		t.Fatal(err)
	}
	if got != "openai" {
		t.Fatalf("implementation provider = %q, want openai", got)
	}
	if _, err := parseImplementationProviderPushOptions([]string{formatImplementationProviderPushOption("openai"), formatImplementationProviderPushOption("anthropic")}); err == nil {
		t.Fatal("conflicting implementation providers succeeded")
	}
}

func TestFormatIntentPushOptionEmpty(t *testing.T) {
	if got := formatIntentPushOption("   "); got != "" {
		t.Fatalf("formatIntentPushOption(blank) = %q, want empty", got)
	}
}

func TestParseIntentPushOptionsNone(t *testing.T) {
	got, err := parseIntentPushOptions([]string{"no-mistakes.skip=test", "ci.skip"})
	if err != nil {
		t.Fatalf("parseIntentPushOptions() error = %v", err)
	}
	if got != "" {
		t.Fatalf("parseIntentPushOptions(no intent) = %q, want empty", got)
	}
}

func TestImplementationProvenancePushOptionRoundTrip(t *testing.T) {
	declared := ipc.ImplementationProvenance{Harness: "pi", Model: "gpt-5.6-sol", Effort: "high"}
	options := append([]string{"no-mistakes.skip=test"}, formatImplementationPushOptions(declared)...)
	got, err := parseImplementationPushOptions(options)
	if err != nil {
		t.Fatal(err)
	}
	if got != declared {
		t.Fatalf("round-trip mismatch:\n got %#v\nwant %#v", got, declared)
	}
}

// Undeclared descriptors must not ride the push at all, so a caller who names
// only a harness does not silently create an empty-string model identity.
func TestImplementationProvenancePushOptionsOmitUndeclaredDescriptors(t *testing.T) {
	options := formatImplementationPushOptions(ipc.ImplementationProvenance{Harness: "pi"})
	if len(options) != 1 || options[0] != "no-mistakes.implementation-harness=pi" {
		t.Fatalf("push options = %#v", options)
	}
	if got := formatImplementationPushOptions(ipc.ImplementationProvenance{}); len(got) != 0 {
		t.Fatalf("undeclared provenance produced push options: %#v", got)
	}
	parsed, err := parseImplementationPushOptions([]string{"no-mistakes.skip=test"})
	if err != nil {
		t.Fatal(err)
	}
	if parsed != (ipc.ImplementationProvenance{}) {
		t.Fatalf("parsed provenance from unrelated options: %#v", parsed)
	}
}

// Push options are untrusted input, so a repeated declaration must be refused
// whichever order it arrives in - including when one of the two is explicitly
// empty, which is a declaration rather than an absence.
func TestConflictingImplementationProvenancePushOptionsAreRefusedInEitherOrder(t *testing.T) {
	orders := map[string][]string{
		"two values":       {"no-mistakes.implementation-model=gpt-5.6-sol", "no-mistakes.implementation-model=opus"},
		"value then empty": {"no-mistakes.implementation-model=opus", "no-mistakes.implementation-model="},
		"empty then value": {"no-mistakes.implementation-model=", "no-mistakes.implementation-model=opus"},
	}
	for name, options := range orders {
		t.Run(name, func(t *testing.T) {
			got, err := parseImplementationPushOptions(options)
			if err == nil {
				t.Fatalf("accepted two different declarations as %#v", got)
			}
			if !strings.Contains(err.Error(), "conflicting implementation-model push options") {
				t.Fatalf("conflicting provenance error = %v", err)
			}
		})
	}

	// The provider option shares the same parser, so it gains the same rule.
	if _, err := parseImplementationProviderPushOptions([]string{
		"no-mistakes.implementation-provider=",
		"no-mistakes.implementation-provider=openai",
	}); err == nil {
		t.Fatal("accepted an empty-then-value implementation-provider declaration")
	}

	// A repeated identical declaration is not a conflict.
	got, err := parseImplementationPushOptions([]string{
		"no-mistakes.implementation-model=opus",
		"no-mistakes.implementation-model=opus",
	})
	if err != nil || got.Model != "opus" {
		t.Fatalf("identical repeated declaration = %#v, %v", got, err)
	}
}
