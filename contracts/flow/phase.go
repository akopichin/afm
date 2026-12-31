package flow

// Phase: фаза выполнения стадии в рантайме, общая для всех пакетов.
type Phase string

const (
	PhasePlanning       Phase = "planning"
	PhaseImplementation Phase = "implementation"
	PhaseReview         Phase = "review"
	PhaseAutonomous     Phase = "autonomous_execution"
)

// Phases возвращает все допустимые рантайм-фазы.
func Phases() []Phase {
	return []Phase{PhasePlanning, PhaseImplementation, PhaseReview, PhaseAutonomous}
}

// IsValidPhase проверяет имя фазы.
func IsValidPhase(s string) bool {
	switch Phase(s) {
	case PhasePlanning, PhaseImplementation, PhaseReview, PhaseAutonomous:
		return true
	default:
		return false
	}
}

// PhaseJSONL: основной stream-json лог фазы; для autonomous это autonomous.jsonl, а не autonomous_execution.jsonl.
func PhaseJSONL(p Phase) string {
	if p == PhaseAutonomous {
		return "autonomous.jsonl"
	}
	return string(p) + ".jsonl"
}

// PhaseStreamLogs: все stream-json логи фазы в хронологическом порядке.
func PhaseStreamLogs(p Phase) []string {
	switch p {
	case PhasePlanning:
		return []string{"planning.jsonl", "planning-reprompt.jsonl", "planning-revision.jsonl"}
	case PhaseImplementation:
		return []string{"implementation.jsonl"}
	case PhaseReview:
		return []string{"review.jsonl"}
	case PhaseAutonomous:
		return []string{"autonomous.jsonl"}
	default:
		return nil
	}
}

// PhaseLogFile returns the phase's canonical log file name; autonomous logs to autonomous.log.
func PhaseLogFile(p Phase) string {
	if p == PhaseAutonomous {
		return "autonomous.log"
	}
	return string(p) + ".log"
}

// PhaseLogFiles returns every log file of a phase in reading order: the canonical one, then retry/revise variants.
func PhaseLogFiles(p Phase) []string {
	switch p {
	case PhasePlanning:
		return []string{"planning.log", "planning-reprompt.log", "planning-revision.log"}
	case PhaseImplementation:
		return []string{"implementation.log", "implementation-feedback.log"}
	case PhaseReview:
		return []string{"review.log", "review-feedback.log"}
	case PhaseAutonomous:
		return []string{"autonomous.log", "autonomous-feedback.log"}
	default:
		return nil
	}
}
