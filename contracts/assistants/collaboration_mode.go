package assistants

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

// CollaborationMode: в assistants скрыты Team, Board и People, Board недоступен на сервере и в промптах
// (feature_disabled); сообщения, помощники и гейты работают в обоих режимах.
type CollaborationMode string

const (
	// CollaborationModeTeam: режим по умолчанию, Team, Board и People видны.
	CollaborationModeTeam CollaborationMode = "team"
	// CollaborationModeAssistants скрывает Team, Board и People.
	CollaborationModeAssistants CollaborationMode = "assistants"
)

// ParseCollaborationMode отвергает пустое и неизвестное: значение по умолчанию подставляет не парсер.
func ParseCollaborationMode(s string) (CollaborationMode, error) {
	switch m := CollaborationMode(s); m {
	case CollaborationModeTeam, CollaborationModeAssistants:
		return m, nil
	default:
		return "", fmt.Errorf("collaboration.mode: must be %q or %q, got %q",
			CollaborationModeTeam, CollaborationModeAssistants, s)
	}
}

// ParseCollaborationModeNode проверяет сырой YAML-узел, чтобы null или не-строка не превратились в «не задано».
func ParseCollaborationModeNode(n *yaml.Node) (CollaborationMode, error) {
	if n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	if n.Kind != yaml.ScalarNode || n.Tag != "!!str" {
		return "", fmt.Errorf("collaboration.mode: must be a string %q or %q",
			CollaborationModeTeam, CollaborationModeAssistants)
	}
	return ParseCollaborationMode(n.Value)
}
