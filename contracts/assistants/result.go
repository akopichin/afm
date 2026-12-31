package assistants

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/akopichin/afm/contracts/jsonstrict"
	"github.com/akopichin/afm/contracts/schema"
)

// MaxResultBytes проверяется на полном входе до парсинга.
const MaxResultBytes = 256 * 1024

// SupportedSchemaVersion держи в синхроне с "const": 1 в schema/assistant-result.schema.json.
const SupportedSchemaVersion = 1

// MaxDelegateChildren: предел детей в одном delegate; в синхроне с delegateChild maxItems в схеме.
const MaxDelegateChildren = 8

// Kind: обязательный дискриминатор; по наличию полей result и delegate не различаются.
type Kind string

const (
	KindResult   Kind = "result"
	KindDelegate Kind = "delegate"
)

// Delegate: содержимое хода kind:"delegate".
type Delegate struct {
	Summary      string
	Children     []DelegateRequest
	Continuation *Continuation
}

// Envelope: непусто ровно одно из Result/Delegate, по Kind.
type Envelope struct {
	SchemaVersion int
	Kind          Kind
	Result        *Result
	Delegate      *Delegate
}

// ClosesRequiredGate: гейт закрывает только result с verdict:"pass"; зови это, а не повторяй проверку.
func (e Envelope) ClosesRequiredGate() bool {
	return e.Kind == KindResult && e.Result != nil && e.Result.Verdict.ClosesGate()
}

// JSON-форма kind:"result"; свободный текст принимается строкой или списком.
type resultEnvelope struct {
	SchemaVersion   jsonstrict.Integer `json:"schema_version"`
	Kind            Kind               `json:"kind"`
	Verdict         json.RawMessage    `json:"verdict"`
	Summary         textField          `json:"summary"`
	Findings        []findingWire      `json:"findings,omitempty"`
	Evidence        textListField      `json:"evidence,omitempty"`
	ContextVersion  string             `json:"context_version,omitempty"`
	SuggestedChange textField          `json:"suggested_change,omitempty"`
	Limitations     textField          `json:"limitations,omitempty"`
}

type findingWire struct {
	ID        string    `json:"id"`
	Severity  string    `json:"severity"`
	Path      *string   `json:"path,omitempty"`
	LineStart *int      `json:"line_start,omitempty"`
	LineEnd   *int      `json:"line_end,omitempty"`
	Detail    textField `json:"detail"`
}

func decodedFindings(wire []findingWire) []Finding {
	if wire == nil {
		return nil
	}
	findings := make([]Finding, len(wire))
	for i, f := range wire {
		findings[i] = Finding{ID: f.ID, Severity: f.Severity, Path: f.Path, LineStart: f.LineStart, LineEnd: f.LineEnd, Detail: string(f.Detail)}
	}
	return findings
}

type delegateEnvelope struct {
	SchemaVersion jsonstrict.Integer `json:"schema_version"`
	Kind          Kind               `json:"kind"`
	Summary       textField          `json:"summary,omitempty"`
	Children      []DelegateRequest  `json:"children"`
	Continuation  *Continuation      `json:"continuation,omitempty"`
}

type discriminator struct {
	Kind Kind `json:"kind"`
}

// DecodeResult: для advisory, verdict необязателен; required разбирай через DecodeResultFor(raw, true).
func DecodeResult(raw []byte) (Envelope, error) {
	return DecodeResultFor(raw, false)
}

// DecodeResultFor строго разбирает ответ; requireVerdict требует verdict у result, иначе его нет значит без оценки.
// Правила держи в синхроне с schema/assistant-result.schema.json.
func DecodeResultFor(raw []byte, requireVerdict bool) (Envelope, error) {
	if err := jsonstrict.EnforceMaxBytes(raw, MaxResultBytes); err != nil {
		return Envelope{}, fmt.Errorf("assistant %w", err)
	}

	trimmed := bytes.TrimSpace(raw)
	if err := jsonstrict.RejectFence(trimmed); err != nil {
		return Envelope{}, fmt.Errorf("assistant %w", err)
	}

	env, err := decodeEnvelopeStrict(trimmed, requireVerdict)
	if err == nil {
		return env, nil
	}

	// Узкий ремонт сырых управляющих символов внутри строк.
	if repaired, changed := jsonstrict.RepairRawNewlines(trimmed); changed && jsonstrict.EnforceMaxBytes(repaired, MaxResultBytes) == nil {
		if env2, err2 := decodeEnvelopeStrict(repaired, requireVerdict); err2 == nil {
			return env2, nil
		}
	}
	return Envelope{}, err
}

// DecodeEnvelope is the back-compat alias of DecodeResult.
func DecodeEnvelope(raw []byte) (Envelope, error) {
	return DecodeResult(raw)
}

// ждёт документ, уже прошедший проверки размера и fence
func decodeEnvelopeStrict(raw []byte, requireVerdict bool) (Envelope, error) {
	if err := jsonstrict.DecodeNoDuplicates(raw); err != nil {
		return Envelope{}, fmt.Errorf("parse assistant result JSON: %w", err)
	}
	var disc discriminator
	if err := json.Unmarshal(raw, &disc); err != nil {
		return Envelope{}, fmt.Errorf("parse assistant result JSON: %w", err)
	}

	switch disc.Kind {
	case KindResult:
		return decodeResultEnvelope(raw, requireVerdict)
	case KindDelegate:
		return decodeDelegateEnvelope(raw)
	case "":
		return Envelope{}, jsonstrict.NewIssue(jsonstrict.DomainIssue, errors.New(`assistant result is missing required discriminator "kind"`))
	default:
		return Envelope{}, jsonstrict.NewIssue(jsonstrict.DomainIssue, fmt.Errorf("assistant result has unknown kind %q", disc.Kind))
	}
}

func decodeResultEnvelope(raw []byte, requireVerdict bool) (Envelope, error) {
	var e resultEnvelope
	if err := strictDecode(raw, &e); err != nil {
		return Envelope{}, err
	}
	if e.SchemaVersion != SupportedSchemaVersion {
		return Envelope{}, jsonstrict.NewIssue(jsonstrict.DomainIssue, fmt.Errorf("unsupported schema_version %d (expected %d)", e.SchemaVersion, SupportedSchemaVersion))
	}
	verdict, err := decodeVerdict(e.Verdict, requireVerdict)
	if err != nil {
		return Envelope{}, err
	}
	findings := decodedFindings(e.Findings)
	if err := validateVerdictConsistency(verdict, findings); err != nil {
		return Envelope{}, jsonstrict.NewIssue(jsonstrict.DomainIssue, err)
	}
	if err := schema.Validate(resultContract(requireVerdict), raw); err != nil {
		return Envelope{}, jsonstrict.NewIssue(jsonstrict.StructureIssue, err)
	}

	result := &Result{
		Verdict:         verdict,
		Summary:         string(e.Summary),
		Findings:        findings,
		Evidence:        e.Evidence,
		ContextVersion:  ContextVersion(e.ContextVersion),
		SuggestedChange: string(e.SuggestedChange),
		Limitations:     string(e.Limitations),
	}
	return Envelope{SchemaVersion: int(e.SchemaVersion), Kind: KindResult, Result: result}, nil
}

// An explicit null verdict is refused, so no repair can turn it into an assessment.
func decodeVerdict(member json.RawMessage, requireVerdict bool) (Verdict, error) {
	if member == nil {
		if requireVerdict {
			return "", jsonstrict.NewIssue(jsonstrict.DomainIssue, errors.New(`assistant result of a required helper is missing "verdict"`))
		}
		return "", nil
	}
	if bytes.Equal(bytes.TrimSpace(member), []byte("null")) {
		return "", jsonstrict.NewIssue(jsonstrict.DomainIssue, errors.New(`invalid verdict value null: give a verdict or omit the member`))
	}
	var verdict Verdict
	if err := json.Unmarshal(member, &verdict); err != nil {
		return "", fmt.Errorf("parse assistant result JSON: %w", err)
	}
	switch verdict {
	case VerdictPass, VerdictNeedsChanges, VerdictInconclusive:
		return verdict, nil
	default:
		return "", jsonstrict.NewIssue(jsonstrict.DomainIssue, fmt.Errorf("invalid verdict value %q", verdict))
	}
}

func resultContract(requireVerdict bool) schema.Contract {
	if requireVerdict {
		return schema.AssistantResultRequired
	}
	return schema.AssistantResult
}

func decodeDelegateEnvelope(raw []byte) (Envelope, error) {
	var e delegateEnvelope
	if err := strictDecode(raw, &e); err != nil {
		return Envelope{}, err
	}
	if e.SchemaVersion != SupportedSchemaVersion {
		return Envelope{}, jsonstrict.NewIssue(jsonstrict.DomainIssue, fmt.Errorf("unsupported schema_version %d (expected %d)", e.SchemaVersion, SupportedSchemaVersion))
	}
	if len(e.Children) == 0 {
		return Envelope{}, errors.New(`assistant result with kind:"delegate" requires at least one child in "children"`)
	}
	if len(e.Children) > MaxDelegateChildren {
		return Envelope{}, fmt.Errorf("assistant result with kind:\"delegate\" requests %d children, exceeding the cap of %d", len(e.Children), MaxDelegateChildren)
	}

	if err := schema.Validate(schema.AssistantResult, raw); err != nil {
		return Envelope{}, jsonstrict.NewIssue(jsonstrict.StructureIssue, err)
	}
	delegate := &Delegate{Summary: string(e.Summary), Children: e.Children, Continuation: e.Continuation}
	return Envelope{SchemaVersion: int(e.SchemaVersion), Kind: KindDelegate, Delegate: delegate}, nil
}

// без неизвестных полей и хвостового контента
func strictDecode(raw []byte, v any) error {
	if err := jsonstrict.DecodeDisallowUnknown(raw, v); err != nil {
		if errors.Is(err, jsonstrict.ErrTrailingContent) {
			return fmt.Errorf("%w in assistant result", err)
		}
		return fmt.Errorf("parse assistant result JSON: %w", err)
	}
	return nil
}

// blocker несовместим с verdict:"pass".
func validateVerdictConsistency(v Verdict, findings []Finding) error {
	if v != VerdictPass {
		return nil
	}
	for _, f := range findings {
		if f.Severity == "blocker" {
			return errors.New(`verdict:"pass" cannot coexist with a finding of severity:"blocker"`)
		}
	}
	return nil
}
