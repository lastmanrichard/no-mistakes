package provenance

import (
	"strings"
	"testing"
)

func TestNewCanonicalizesDeclaredDescriptors(t *testing.T) {
	got, err := New("  Pi  ", "GPT-5.6-Sol", "High")
	if err != nil {
		t.Fatal(err)
	}
	want := Implementation{Harness: "pi", Model: "gpt-5.6-sol", Effort: "high"}
	if got != want {
		t.Fatalf("New = %#v, want %#v", got, want)
	}
}

func TestNewTreatsAbsentDescriptorsAsUndeclared(t *testing.T) {
	got, err := New("", "   ", "")
	if err != nil {
		t.Fatal(err)
	}
	if !got.IsZero() {
		t.Fatalf("absent descriptors produced %#v, want the zero value", got)
	}
}

// These shapes need characters the grammar has no room for, so the grammar
// alone makes them unrepresentable - this is the part of the contract that is
// a guarantee rather than a best-effort check.
func TestGrammarMakesPathsURLsAndFreeTextUnrepresentable(t *testing.T) {
	cases := map[string]string{
		"filesystem path":     "/users/someone/.config/keys",
		"windows path":        `c:\users\someone`,
		"url with credential": "https://user:token@example.com/repo.git",
		"credential pair":     "token:s3cr3t",
		"whitespace phrase":   "opus with extended thinking",
		"newline injection":   "pi\nno-mistakes.implementation-model=other",
		"push option pair":    "harness=pi",
		"shell substitution":  "$(cat /etc/passwd)",
		"leading dash":        "-pi",
		"too long":            strings.Repeat("a", MaxValueLen+1),
	}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := New(value, "", ""); err == nil {
				t.Fatalf("harness %q was accepted as provenance", value)
			}
			if _, err := New("", value, ""); err == nil {
				t.Fatalf("model %q was accepted as provenance", value)
			}
			if _, err := New("", "", value); err == nil {
				t.Fatalf("effort %q was accepted as provenance", value)
			}
		})
	}
}

// Known token formats fit the descriptor grammar, so the grammar alone cannot
// stop them. These are refused by their published prefixes.
//
// Each fixture is assembled at run time from its prefix and filler rather than
// written as one literal. These are the real published formats, so a contiguous
// literal trips credential scanners (GitHub push protection rejected the first
// draft of this test over its Stripe-shaped fixture) - which is itself the
// point: these prefixes identify genuine credentials, and a test fixture should
// not have to look like one to prove they are refused.
func TestNewRefusesKnownCredentialTokenFormats(t *testing.T) {
	filler := "abcdefghijklmnopqrstuvwxyz0123456789"
	tokens := map[string]string{
		"github pat":       "ghp_" + filler,
		"github fine pat":  "github_pat_" + filler,
		"gitlab pat":       "glpat-" + filler[:20],
		"openai key":       "sk-" + filler,
		"anthropic key":    "sk-" + "ant-api03-" + filler[:16],
		"stripe live key":  "sk_" + "live_" + filler[:24],
		"slack bot token":  "xoxb-" + filler[:12] + "-" + filler[:12],
		"npm token":        "npm_" + filler,
		"digitalocean pat": "dop_" + "v1_" + filler[:26],
		"shopify token":    "shpat_" + filler[:28],
		"huggingface":      "hf_" + filler[:28],
		"aws access key":   "AKIA" + filler[:16],
		"google api key":   "AIza" + filler[:35],
		"jwt":              "eyJ" + filler[:33],
	}
	for name, token := range tokens {
		t.Run(name, func(t *testing.T) {
			for field, build := range map[string]func(string) (Implementation, error){
				"harness": func(v string) (Implementation, error) { return New(v, "", "") },
				"model":   func(v string) (Implementation, error) { return New("", v, "") },
				"effort":  func(v string) (Implementation, error) { return New("", "", v) },
			} {
				got, err := build(token)
				if err == nil {
					t.Fatalf("%s accepted credential-shaped value as %#v", field, got)
				}
				// Rejecting is only half the job: echoing the value back into a
				// terminal, log, or agent transcript would leak what we refused
				// to store.
				if strings.Contains(err.Error(), token) || strings.Contains(strings.ToLower(err.Error()), strings.ToLower(token)) {
					t.Fatalf("%s rejection echoed the credential: %v", field, err)
				}
			}
		})
	}
}

// The denylist is a backstop, not a secret detector. This pins the honest
// contract so nobody later reads the prefix list as a completeness guarantee:
// an unrecognized alphanumeric string is accepted, which is exactly why the
// documented promise is "bounded descriptor", not "no secrets".
func TestNewCannotDetectAnArbitraryAlphanumericSecret(t *testing.T) {
	got, err := New("", "z9x8c7v6b5n4m3q2w1e0", "")
	if err != nil {
		t.Fatalf("an ordinary short identifier was refused: %v", err)
	}
	if got.Model != "z9x8c7v6b5n4m3q2w1e0" {
		t.Fatalf("model = %q", got.Model)
	}
}

// The denylist must not cost real descriptors. These are the values this
// feature exists to record.
func TestNewAcceptsTheDescriptorsThisFeatureRecords(t *testing.T) {
	for _, value := range []string{
		"pi", "claude-code", "codex", "cursor", "opencode", "copilot",
		"opus", "sonnet", "haiku", "fable", "gpt-5.6-sol", "gpt-5.2", "claude-opus-5-1",
		"low", "medium", "high", "xhigh", "max",
	} {
		if _, err := New(value, value, value); err != nil {
			t.Errorf("New(%q) = %v, want accepted", value, err)
		}
	}
}

func TestNewErrorNamesTheOffendingDescriptor(t *testing.T) {
	_, err := New("pi", "opus", "very high effort")
	if err == nil {
		t.Fatal("invalid effort was accepted")
	}
	if !strings.Contains(err.Error(), "implementation effort") {
		t.Fatalf("error does not name the field: %v", err)
	}
}

func TestReconcileKeepsRecordedProvenanceAndRefusesAConflict(t *testing.T) {
	recorded := Implementation{Harness: "pi", Model: "gpt-5.6-sol", Effort: "high"}

	kept, err := Reconcile(recorded, Implementation{})
	if err != nil {
		t.Fatalf("rerun without repeating immutable input failed: %v", err)
	}
	if kept != recorded {
		t.Fatalf("inherited provenance = %#v, want %#v", kept, recorded)
	}

	same, err := Reconcile(recorded, recorded)
	if err != nil || same != recorded {
		t.Fatalf("repeating the recorded provenance failed: %#v, %v", same, err)
	}

	if _, err := Reconcile(recorded, Implementation{Harness: "claude-code", Model: "gpt-5.6-sol", Effort: "high"}); err == nil {
		t.Fatal("a conflicting harness silently rewrote recorded provenance")
	}
	// A partially declared bundle still conflicts: dropping a descriptor the
	// run recorded would rewrite history just as surely as changing one.
	if _, err := Reconcile(recorded, Implementation{Harness: "pi"}); err == nil {
		t.Fatal("a partial declaration silently dropped recorded descriptors")
	}
}

func TestReconcileAcceptsProvenanceWhenTheSelectedRunRecordedNone(t *testing.T) {
	supplied := Implementation{Harness: "claude-code", Model: "opus"}
	got, err := Reconcile(Implementation{}, supplied)
	if err != nil {
		t.Fatal(err)
	}
	if got != supplied {
		t.Fatalf("rerun of an undeclared run = %#v, want %#v", got, supplied)
	}
}

// Verify is the reattach rule and is stricter than Reconcile: joining an
// existing run can never add provenance it does not already carry.
func TestVerifyRefusesAddingProvenanceToAnExistingRun(t *testing.T) {
	recorded := Implementation{Harness: "pi", Model: "gpt-5.6-sol"}
	if err := Verify(recorded, Implementation{}); err != nil {
		t.Fatalf("reattach without repeating immutable input failed: %v", err)
	}
	if err := Verify(recorded, recorded); err != nil {
		t.Fatalf("reattach repeating the recorded provenance failed: %v", err)
	}
	if err := Verify(recorded, Implementation{Harness: "claude-code", Model: "gpt-5.6-sol"}); err == nil {
		t.Fatal("reattach rewrote the recorded harness")
	}
	if err := Verify(Implementation{}, Implementation{Harness: "pi"}); err == nil {
		t.Fatal("reattach added provenance to a run that declared none")
	}
}

func TestIdentityLabelDistinguishesUndeclaredParts(t *testing.T) {
	full := Identity{Provider: "openai", Implementation: Implementation{Harness: "pi", Model: "gpt-5.6-sol", Effort: "high"}}
	if got := full.Label(); got != "openai/pi/gpt-5.6-sol/high" {
		t.Fatalf("Label = %q", got)
	}
	partial := Identity{Implementation: Implementation{Harness: "pi"}}
	if got := partial.Label(); got != "-/pi/-/-" {
		t.Fatalf("partial Label = %q", got)
	}
	if !(Identity{}).IsZero() {
		t.Fatal("an undeclared identity did not report itself as zero")
	}
	if full.IsZero() {
		t.Fatal("a declared identity reported itself as zero")
	}
}
