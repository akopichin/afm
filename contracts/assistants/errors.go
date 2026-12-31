package assistants

// ErrorCode: стабильный код ошибки collaboration-API; строка, потому что уходит в HTTP и журнал.
type ErrorCode string

const (
	// CodeFeatureDisabled: collaboration выключен конфигурацией.
	CodeFeatureDisabled ErrorCode = "feature_disabled"
	// CodeCapabilityUnavailable: возможность недоступна профилю или агенту.
	CodeCapabilityUnavailable ErrorCode = "capability_unavailable"
	// CodeStaleRevision: устаревшая ревизия политики или контекста.
	CodeStaleRevision ErrorCode = "stale_revision"
	// CodeInvalidStatus: переход из этого статуса невозможен.
	CodeInvalidStatus ErrorCode = "invalid_status"
	// CodeFlowPaused: флоу или стадия на паузе.
	CodeFlowPaused ErrorCode = "flow_paused"
	// CodeRunFinalizing: ран заканчивается, новые задачи не принимаются.
	CodeRunFinalizing ErrorCode = "run_finalizing"
	// CodeBudgetExceeded: бюджет исчерпан.
	CodeBudgetExceeded ErrorCode = "budget_exceeded"
	// CodeDelegationDepthExceeded: превышена глубина делегирования.
	CodeDelegationDepthExceeded ErrorCode = "delegation_depth_exceeded"
	// CodeInvalidParent: родитель не проходит инварианты дерева задач.
	CodeInvalidParent ErrorCode = "invalid_parent"
	// CodeAncestorInactive: предок задачи уже не активен.
	CodeAncestorInactive ErrorCode = "ancestor_inactive"
	// CodeActorNotAllowed: операция разрешена не этому actor'у (например, только человеку).
	CodeActorNotAllowed ErrorCode = "actor_not_allowed"
	// CodeExecutorNotPermitted: помощник не может делегировать профилю с более слабой read-only-гарантией.
	// На явные действия человека и бокового агента не распространяется.
	CodeExecutorNotPermitted ErrorCode = "executor_not_permitted"
	// CodeNotFound: неизвестный тред, участник, сообщение.
	CodeNotFound ErrorCode = "not_found"
	// CodeInvalidRequest: неверная форма запроса; Reason объясняет, что исправить.
	CodeInvalidRequest ErrorCode = "invalid_request"
	// CodeSpendLimitReached: достигнут денежный лимит.
	CodeSpendLimitReached ErrorCode = "spend_limit_reached"
	// CodeRatesMissing: денежный лимит есть, а явного тарифа у модели нет.
	CodeRatesMissing ErrorCode = "rates_missing"
)
