package assistants_test

import (
	"strings"
	"testing"
	"time"

	"github.com/akopichin/afm/contracts/assistants"
	"github.com/akopichin/afm/contracts/assistants/assistantstest"
)

func TestRepairResult_FencedAnswer(t *testing.T) {
	raw := []byte("```json\n" + assistantstest.FixtureValidResult + "\n```")
	env, repaired, err := assistants.DecodeResultWithRepair(raw)
	if err != nil {
		t.Fatalf("DecodeResultWithRepair: %v", err)
	}
	if !repaired {
		t.Fatal("expected repaired == true")
	}
	if env.Kind != assistants.KindResult {
		t.Fatalf("expected KindResult, got %q", env.Kind)
	}
}

func TestRepairResult_ProseAroundSingleObject(t *testing.T) {
	raw := []byte("Проверил код.\n" + assistantstest.FixtureNeedsChangesResult + "\nНадеюсь помог.")
	env, repaired, err := assistants.DecodeResultWithRepair(raw)
	if err != nil {
		t.Fatalf("DecodeResultWithRepair: %v", err)
	}
	if !repaired {
		t.Fatal("expected repaired == true")
	}
	if env.Result == nil || env.Result.Verdict != assistants.VerdictNeedsChanges {
		t.Fatalf("expected verdict needs_changes, got %+v", env.Result)
	}
}

func TestRepairResult_StrayQuoteInSurroundingProseDoesNotBreakDetection(t *testing.T) {
	// A stray quote before the envelope must not make its braces look quoted.
	raw := []byte(`The model said "ok this is fine. ` + assistantstest.FixtureValidResult)
	env, repaired, err := assistants.DecodeResultWithRepair(raw)
	if err != nil {
		t.Fatalf("DecodeResultWithRepair: %v", err)
	}
	if !repaired {
		t.Fatal("expected repaired == true")
	}
	if env.Result == nil || env.Result.Verdict != assistants.VerdictPass {
		t.Fatalf("expected verdict pass, got %+v", env.Result)
	}
}

// A stray quote inside a string can close the object early and drop a blocker into a false pass: refuse.
func TestRepairResult_StrayQuoteInsideStringTruncatesRefused(t *testing.T) {
	raw := []byte(`{"schema_version":1,"kind":"result","verdict":"pass","summary":"the file uses "latin1" encoding"}` +
		`,"findings":[{"id":"f1","severity":"blocker","detail":"nil pointer on empty input, must not ship"}]}`)
	if _, ok := assistants.RepairResult(raw); ok {
		t.Fatal("expected RepairResult ok == false: a second balanced span left behind by truncation must refuse, not silently drop it")
	}
	_, repaired, err := assistants.DecodeResultWithRepair(raw)
	if err == nil {
		t.Fatal("expected DecodeResultWithRepair to fail rather than silently report a truncated pass")
	}
	if repaired {
		t.Fatal("expected repaired == false")
	}
}

// Same truncation, without a comma after the prefix.
func TestRepairResult_BareQuoteNoCommaTruncationRefused(t *testing.T) {
	raw := []byte(`{"schema_version":1,"kind":"result","verdict":"pass","summary":"the file uses "latin1" encoding"}` +
		`"findings":[{"id":"f1","severity":"blocker","detail":"nil pointer on empty input, must not ship"}]}`)
	if _, ok := assistants.RepairResult(raw); ok {
		t.Fatal("expected RepairResult ok == false: a second balanced span left behind by truncation must refuse, not silently drop it")
	}
	_, repaired, err := assistants.DecodeResultWithRepair(raw)
	if err == nil {
		t.Fatal("expected DecodeResultWithRepair to fail rather than silently report a truncated pass")
	}
	if repaired {
		t.Fatal("expected repaired == false")
	}
}

// Only the first object has "kind", so "exactly one span" must catch this.
func TestRepairResult_ConcatenatedObjectWithoutSeparatorRefused(t *testing.T) {
	raw := []byte(`{"schema_version":1,"kind":"result","verdict":"pass","summary":"ok"}` +
		`{"findings":[{"id":"f1","severity":"blocker","detail":"nil pointer, must not ship"}]}`)
	if _, ok := assistants.RepairResult(raw); ok {
		t.Fatal("expected RepairResult ok == false: a second concatenated object must refuse, not silently drop it")
	}
	_, repaired, err := assistants.DecodeResultWithRepair(raw)
	if err == nil {
		t.Fatal("expected DecodeResultWithRepair to fail")
	}
	if repaired {
		t.Fatal("expected repaired == false")
	}
}

// An array wrapper is recovered: brackets do not add a {...} span.
// A second object that never closes leaves no span, so ending with depth != 0 must refuse.
func TestRepairResult_UnterminatedSecondObjectRefused(t *testing.T) {
	raw := []byte(`{"schema_version":1,"kind":"result","verdict":"pass","summary":"ok"}` +
		`{"kind":"result","verdict":"needs_changes"`)
	if _, ok := assistants.RepairResult(raw); ok {
		t.Fatal("expected RepairResult ok == false: an unterminated second object must refuse, not silently drop it")
	}
	_, repaired, err := assistants.DecodeResultWithRepair(raw)
	if err == nil {
		t.Fatal("expected DecodeResultWithRepair to fail rather than silently report a truncated pass")
	}
	if repaired {
		t.Fatal("expected repaired == false")
	}
}

func TestRepairResult_ArrayWrappedSingleObjectRepaired(t *testing.T) {
	raw := []byte("[" + assistantstest.FixtureValidResult + "]")
	env, repaired, err := assistants.DecodeResultWithRepair(raw)
	if err != nil {
		t.Fatalf("DecodeResultWithRepair: %v", err)
	}
	if !repaired {
		t.Fatal("expected repaired == true")
	}
	if env.Result == nil || env.Result.Verdict != assistants.VerdictPass {
		t.Fatalf("expected verdict pass, got %+v", env.Result)
	}
}

func TestRepairResult_TwoCandidateObjectsRefused(t *testing.T) {
	raw := []byte(assistantstest.FixtureValidResult + "\nи ещё\n" + assistantstest.FixtureNeedsChangesResult)
	if _, ok := assistants.RepairResult(raw); ok {
		t.Fatal("expected RepairResult ok == false for two candidate objects")
	}
	_, repaired, err := assistants.DecodeResultWithRepair(raw)
	if err == nil {
		t.Fatal("expected DecodeResultWithRepair to fail")
	}
	if repaired {
		t.Fatal("expected repaired == false")
	}
}

func TestRepairResult_SyntaxJunk(t *testing.T) {
	raw := []byte(`{
		"schema_version": 1,
		"kind": "result",
		"verdict": "pass",
		"summary": "ok",
	}`)
	_, repaired, err := assistants.DecodeResultWithRepair(raw)
	if err != nil {
		t.Fatalf("DecodeResultWithRepair: %v", err)
	}
	if !repaired {
		t.Fatal("expected repaired == true")
	}
}

func TestRepairResult_SingleQuotedEnvelope(t *testing.T) {
	raw := []byte(`{'schema_version':1,'kind':'result','verdict':'needs_changes','summary':'found a bug'}`)
	env, repaired, err := assistants.DecodeResultWithRepair(raw)
	if err != nil {
		t.Fatalf("DecodeResultWithRepair: %v", err)
	}
	if !repaired {
		t.Fatal("expected repaired == true")
	}
	if env.Result == nil || env.Result.Verdict != assistants.VerdictNeedsChanges {
		t.Fatalf("expected verdict preserved, got %+v", env.Result)
	}
}

func TestRepairResult_PureProseRefused(t *testing.T) {
	raw := []byte("Проверил. Всё плохо, вот пять замечаний...")
	if _, ok := assistants.RepairResult(raw); ok {
		t.Fatal("expected RepairResult ok == false for pure prose")
	}
	_, repaired, err := assistants.DecodeResultWithRepair(raw)
	if err == nil {
		t.Fatal("expected DecodeResultWithRepair to fail")
	}
	if repaired {
		t.Fatal("expected repaired == false")
	}
}

func TestRepairResult_OversizeRefusedBeforeRepair(t *testing.T) {
	padding := strings.Repeat(" ", assistants.MaxResultBytes+1024)
	raw := []byte("```json\n" + assistantstest.FixtureValidResult + padding + "\n```")
	if _, ok := assistants.RepairResult(raw); ok {
		t.Fatal("expected RepairResult ok == false when input exceeds MaxResultBytes")
	}
}

// Refusal must be fast: from the size cap, before the quadratic jsonrepair.
func repairResultRefusedQuickly(t *testing.T, raw []byte) {
	t.Helper()
	start := time.Now()
	_, ok := assistants.RepairResult(raw)
	elapsed := time.Since(start)
	if ok {
		t.Fatal("expected RepairResult ok == false")
	}
	if elapsed > 500*time.Millisecond {
		t.Fatalf("RepairResult took %v — refusal must be cheap (size-checked BEFORE jsonrepair.Repair runs), not a side effect of running it", elapsed)
	}
}

// jsonrepair is quadratic for several malformed shapes; bounding candidate bytes covers them all.
// The trailing comma keeps the candidate malformed, so the refusal comes from the cap.
func TestRepairResult_OversizedCandidateRefused(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"schema_version":1,"kind":"result","verdict":"pass","summary":"`)
	b.WriteString(strings.Repeat("x", 20_000))
	b.WriteString(`",}`)
	repairResultRefusedQuickly(t, []byte(b.String()))
}

// Deep {}-nesting was slow; the byte cap bounds it.
func TestRepairResult_DeeplyNestedCandidateRefused(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"schema_version":1,"kind":"result","verdict":"pass","summary":`)
	const depth = 3500 // ~21 KB of {"a": nesting, comfortably over maxCandidateRepairBytes (16 KiB)
	for range depth {
		b.WriteString(`{"a":`)
	}
	b.WriteString(`"x",`)
	for range depth {
		b.WriteString(`}`)
	}
	b.WriteString(`}`)
	repairResultRefusedQuickly(t, []byte(b.String()))
}

// Same for arrays.
func TestRepairResult_DeeplyArrayNestedCandidateRefused(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"schema_version":1,"kind":"result","verdict":"pass","summary":"x","evidence":`)
	const depth = 10_000 // ~20 KB of [[[...]]] nesting, comfortably over maxCandidateRepairBytes
	b.WriteString(strings.Repeat("[", depth))
	b.WriteString(`1,`)
	b.WriteString(strings.Repeat("]", depth))
	b.WriteString(`}`)
	repairResultRefusedQuickly(t, []byte(b.String()))
}

// Flat bare siblings make jsonrepair rebuild its output each time; the byte cap covers it.
func TestRepairResult_ManyBareSiblingsCandidateRefused(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"schema_version":1,"kind":"result","verdict":"pass","summary":"x","evidence":[`)
	const n = 10_000 // "1 " per sibling, ~20 KB total, comfortably over maxCandidateRepairBytes
	for i := range n {
		if i > 0 {
			b.WriteString(" ")
		}
		b.WriteString("1")
	}
	b.WriteString(`]}`)
	repairResultRefusedQuickly(t, []byte(b.String()))
}

func TestRepairResult_BareKindKey(t *testing.T) {
	raw := []byte("```json\n" + `{schema_version: 1, kind: result, verdict: "needs_changes", summary: "found a bug"}` + "\n```")
	env, repaired, err := assistants.DecodeResultWithRepair(raw)
	if err != nil {
		t.Fatalf("DecodeResultWithRepair: %v", err)
	}
	if !repaired {
		t.Fatal("expected repaired == true")
	}
	if env.Result == nil || env.Result.Verdict != assistants.VerdictNeedsChanges {
		t.Fatalf("expected verdict needs_changes, got %+v", env.Result)
	}
}

func TestRepairResult_BareKindKeyDoesNotMatchLongerIdentifier(t *testing.T) {
	// A quoted "mykind" already fails on the colon check; the bare-key test covers the boundary guard.
	raw := []byte(`{"schema_version":1,"mykind":"result","verdict":"pass","summary":"ok"}`)
	if _, ok := assistants.RepairResult(raw); ok {
		t.Fatal("expected RepairResult ok == false: \"mykind\" must not be mistaken for the \"kind\" key")
	}
}

// With an unquoted key only the identifier-boundary check prevents a false match.
func TestRepairResult_BareKindKeyDoesNotMatchLongerIdentifierBareForm(t *testing.T) {
	raw := []byte(`{schema_version:1,mykind:"result",verdict:"pass",summary:"ok"}`)
	if _, ok := assistants.RepairResult(raw); ok {
		t.Fatal("expected RepairResult ok == false: bare \"mykind\" must not be mistaken for the bare \"kind\" key")
	}
}

func TestRepairResult_BraceInsideStringNotCounted(t *testing.T) {
	raw := []byte("```json\n" + `{
		"schema_version": 1,
		"kind": "result",
		"verdict": "pass",
		"summary": "uses a { brace } inside the string"
	}` + "\n```")
	env, repaired, err := assistants.DecodeResultWithRepair(raw)
	if err != nil {
		t.Fatalf("DecodeResultWithRepair: %v", err)
	}
	if !repaired {
		t.Fatal("expected repaired == true")
	}
	if env.Result == nil || env.Result.Summary != "uses a { brace } inside the string" {
		t.Fatalf("expected summary preserved verbatim, got %+v", env.Result)
	}
}

func TestDecodeResultWithRepair_ValidAnswerNotRepaired(t *testing.T) {
	env, repaired, err := assistants.DecodeResultWithRepair([]byte(assistantstest.FixtureValidResult))
	if err != nil {
		t.Fatalf("DecodeResultWithRepair: %v", err)
	}
	if repaired {
		t.Fatal("expected repaired == false for an already-valid answer")
	}
	if env.Kind != assistants.KindResult {
		t.Fatalf("expected KindResult, got %q", env.Kind)
	}
}

func TestDecodeResult_StillRejectsFence(t *testing.T) {
	raw := []byte("```json\n" + assistantstest.FixtureValidResult + "\n```")
	if _, err := assistants.DecodeResult(raw); err == nil {
		t.Fatal("expected strict DecodeResult to still reject a fenced answer")
	}
}
