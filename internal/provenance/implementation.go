// Package provenance owns the bounded, immutable description of how a
// submitted change was implemented.
//
// It exists so implementation identity can be joined against evidence the
// pipeline already records (findings and fixes, review rounds, agent
// invocations, duration and token cost, test and CI outcome) using the run ID
// that already links those tables - not so a second analytics channel can grow
// here. Every value is therefore deliberately low-cardinality metadata: short,
// canonicalized, and drawn from a restricted character set.
//
// The model-provider family stays with internal/agent: it is the authoritative
// reviewer-routing input, and this package must never become a second place
// where that vocabulary is decided.
package provenance

import (
	"fmt"
	"strings"
)

// MaxValueLen bounds each descriptor. It is short on purpose: these fields
// name a harness, a model, and an effort setting, so anything longer is a
// caller trying to log free text through provenance.
const MaxValueLen = 64

// Implementation is caller-supplied provenance for the harness that produced a
// change. It is optional in whole and in part: a zero value means the caller
// declared nothing, which is exactly how every run recorded before this
// existed reads back.
//
// What the validation below actually guarantees, and what it does not:
//
//   - Guaranteed by the grammar: a value cannot be free text, a filesystem
//     path, a URL, a `user:password` pair, a whitespace phrase, a multi-line
//     value, or anything longer than MaxValueLen. Those shapes need characters
//     the grammar has no room for, so they are unrepresentable.
//   - Best effort only: known credential token formats are refused by their
//     published prefixes (see knownCredentialPrefixes). This catches a pasted
//     API token, but it cannot prove that an arbitrary short alphanumeric
//     string is not a secret - nothing short of a closed vocabulary could.
//
// So the contract is a bounded descriptor, not a secret filter: declare only
// identifiers you would be willing to put in a commit message. Values stay
// local (never sent to remote telemetry) and are rendered in local status and
// statistics, which is the exposure a caller is accepting.
type Implementation struct {
	// Harness is the tool the implementer drove (for example "pi" or
	// "claude-code").
	Harness string
	// Model is the implementing model's identifier (for example "opus" or
	// "gpt-5.6-sol"). It is descriptive metadata and never selects an agent.
	Model string
	// Effort is the reasoning-effort setting the implementer ran at (for
	// example "high").
	Effort string
}

// IsZero reports whether the caller declared no implementation provenance.
func (i Implementation) IsZero() bool {
	return i.Harness == "" && i.Model == "" && i.Effort == ""
}

// Fields returns the descriptors in a stable order with their field names, for
// rendering and for per-field comparison.
func (i Implementation) Fields() []Field {
	return []Field{
		{Name: "harness", Value: i.Harness},
		{Name: "model", Value: i.Model},
		{Name: "effort", Value: i.Effort},
	}
}

// Field is one named descriptor of an Implementation.
type Field struct {
	Name  string
	Value string
}

// New validates and canonicalizes caller-supplied descriptors. An empty value
// stays empty (the descriptor was not declared); a present value is trimmed and
// lowercased so the same harness reported two ways groups as one identity.
func New(harness, model, effort string) (Implementation, error) {
	var out Implementation
	var err error
	if out.Harness, err = parseValue("implementation harness", harness); err != nil {
		return Implementation{}, err
	}
	if out.Model, err = parseValue("implementation model", model); err != nil {
		return Implementation{}, err
	}
	if out.Effort, err = parseValue("implementation effort", effort); err != nil {
		return Implementation{}, err
	}
	return out, nil
}

// parseValue enforces the bound: length, a character set with no path
// separator, no scheme or credential punctuation and no whitespace, and a
// refusal of known credential token formats.
//
// The grammar is what makes a path, URL, credential pair, or multi-value push
// option unrepresentable. The prefix check is a narrower, best-effort backstop
// for a pasted token that happens to fit the grammar; see the Implementation
// doc comment for the honest limit of that check.
//
// No rejection error ever echoes the offending value: the one thing worse than
// storing a pasted secret is printing it back into a terminal, a log, or an
// agent transcript.
func parseValue(label, value string) (string, error) {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return "", nil
	}
	runes := []rune(value)
	if len(runes) > MaxValueLen {
		return "", fmt.Errorf("%s is longer than %d characters; pass a short identifier, not free text", label, MaxValueLen)
	}
	for _, r := range runes {
		if isAlphanumeric(r) || r == '.' || r == '_' || r == '-' || r == '+' {
			continue
		}
		return "", fmt.Errorf("%s may contain only letters, digits, and . _ - +", label)
	}
	if !isAlphanumeric(runes[0]) {
		return "", fmt.Errorf("%s must start with a letter or digit", label)
	}
	if hasKnownCredentialPrefix(value) {
		return "", fmt.Errorf("%s looks like an API token; pass the descriptive identifier instead, and rotate that credential if it was real", label)
	}
	return value, nil
}

func isAlphanumeric(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
}

// knownCredentialPrefixes are published token prefixes that fit the descriptor
// grammar and would otherwise be storable. The list is deliberately a denylist
// of formats their issuers document, not an attempt at secret detection: an
// unrecognized token still passes, which is why the Implementation contract
// promises a bounded descriptor rather than a secret filter.
//
// Over-rejecting is the safe direction here. Each entry would be an implausible
// start for a harness, model, or effort name, so a false positive costs a
// caller one rename while a false negative persists a live credential.
var knownCredentialPrefixes = []string{
	"ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_", // GitHub
	"glpat-", "gldt-", "glrt-", "glsoat-", // GitLab
	"sk-", "sk_live_", "sk_test_", "rk_live_", "rk_test_", "pk_live_", // OpenAI/Anthropic, Stripe
	"xoxb-", "xoxp-", "xoxa-", "xoxs-", "xoxr-", "xoxe-", // Slack
	"npm_",                          // npm
	"dop_v1_", "dor_v1_", "doo_v1_", // DigitalOcean
	"shpat_", "shpss_", "shpca_", // Shopify
	"sq0atp-", "sq0csp-", // Square
	"hf_",                                                                  // Hugging Face
	"sg.",                                                                  // SendGrid
	"atatt3",                                                               // Atlassian
	"akia", "asia", "aroa", "aida", "aipa", "anpa", "anva", "apka", "agpa", // AWS key ids
	"aiza", // Google API key
	"eyj",  // a JWT's base64url header ({"alg" -> eyJhbGci)
}

func hasKnownCredentialPrefix(value string) bool {
	for _, prefix := range knownCredentialPrefixes {
		if strings.HasPrefix(value, prefix) {
			return true
		}
	}
	return false
}

// Reconcile returns the provenance a reattached or rerun run must carry.
//
// Provenance is history, so the recorded bundle always wins: a run that already
// declared one keeps it, and a caller who supplies a different one is refused
// rather than silently rewriting what was recorded. Supplying nothing is always
// allowed - a caller reattaching to their own run should not have to repeat
// immutable input - and a run that recorded nothing accepts the supplied bundle,
// because a rerun creates a new run rather than editing the old one.
func Reconcile(recorded, supplied Implementation) (Implementation, error) {
	if recorded.IsZero() {
		return supplied, nil
	}
	if supplied.IsZero() {
		return recorded, nil
	}
	if err := conflict(recorded, supplied); err != nil {
		return Implementation{}, err
	}
	return recorded, nil
}

// Verify refuses a declaration that does not match what a run already recorded.
//
// It is the reattach rule, and it is deliberately stricter than Reconcile:
// reattaching joins an existing run rather than creating one, so declaring a
// descriptor that run does not carry would be adding provenance after the fact,
// not describing it. Declaring nothing always verifies, so a caller reattaching
// to their own run never has to repeat immutable input.
func Verify(recorded, supplied Implementation) error {
	if supplied.IsZero() {
		return nil
	}
	return conflict(recorded, supplied)
}

// conflict returns an error naming the first descriptor where two bundles
// disagree, or nil when they are identical.
func conflict(recorded, supplied Implementation) error {
	recordedFields, suppliedFields := recorded.Fields(), supplied.Fields()
	for i := range recordedFields {
		if recordedFields[i].Value == suppliedFields[i].Value {
			continue
		}
		return fmt.Errorf("implementation %s %q conflicts with the immutable recorded value %q; retry with the original provenance",
			recordedFields[i].Name, displayValue(suppliedFields[i].Value), displayValue(recordedFields[i].Value))
	}
	return nil
}

func displayValue(value string) string {
	if value == "" {
		return "none"
	}
	return value
}

// Identity is the joined implementation identity used to group local evidence:
// the reviewer-routing provider family plus the declared descriptors. It is the
// group key for reports, never an input to any pipeline decision.
type Identity struct {
	Provider string
	Implementation
}

// Label renders the identity as a stable, sortable key. Undeclared parts render
// as "-" so a partially declared identity is visibly distinct from a fully
// declared one rather than silently collapsing into it.
func (i Identity) Label() string {
	parts := []string{displayIdentityPart(i.Provider)}
	for _, field := range i.Fields() {
		parts = append(parts, displayIdentityPart(field.Value))
	}
	return strings.Join(parts, "/")
}

// IsZero reports whether nothing at all was declared for this identity.
func (i Identity) IsZero() bool {
	return i.Provider == "" && i.Implementation.IsZero()
}

func displayIdentityPart(value string) string {
	if value == "" {
		return "-"
	}
	return value
}
