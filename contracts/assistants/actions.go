package assistants

// ActionType is the kind of an action draft a side-agent turn proposes; other values are rejected.
type ActionType string

// ActionAttachAssistant proposes a new helper task.
const ActionAttachAssistant ActionType = "attach_assistant"

// ActionAddStage proposes a new stage, validated by the same PreviewAddStage/CommitAddStage as the dashboard.
const ActionAddStage ActionType = "add_stage"

var knownActionTypes = map[ActionType]struct{}{
	ActionAttachAssistant: {},
	ActionAddStage:        {},
}

// KnownActionType reports whether typ is a known draft type.
func KnownActionType(typ string) bool {
	_, ok := knownActionTypes[ActionType(typ)]
	return ok
}
