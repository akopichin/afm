package assistants

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

// RuntimeContext: isolated (дефолт) даёт помощнику только свой секрет и system prompt, wrapper добавляет
// ambient provider auth процесса afm.
type RuntimeContext string

const (
	RuntimeContextIsolated RuntimeContext = "isolated"
	RuntimeContextWrapper  RuntimeContext = "wrapper"
)

// только строковый YAML-скаляр может нести значение перечисления
const yamlStringTag = "!!str"

// Valid: пустая строка невалидна, дефолт подставляет только ResolveRuntimeContext.
func (r RuntimeContext) Valid() bool {
	return r == RuntimeContextIsolated || r == RuntimeContextWrapper
}

// ParseRuntimeContext проверяет значение; field это путь ключа для ошибки.
func ParseRuntimeContext(field, s string) (RuntimeContext, error) {
	r := RuntimeContext(s)
	if !r.Valid() {
		return "", fmt.Errorf("%s: must be %q or %q, got %q", field, RuntimeContextIsolated, RuntimeContextWrapper, s)
	}
	return r, nil
}

// ParseRuntimeContextNode проверяет сырой узел, чтобы null или не-строка не превратились в «не задано».
func ParseRuntimeContextNode(field string, n *yaml.Node) (RuntimeContext, error) {
	if n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	if n.Kind != yaml.ScalarNode || n.Tag != yamlStringTag {
		return "", fmt.Errorf("%s: must be a string %q or %q", field, RuntimeContextIsolated, RuntimeContextWrapper)
	}
	return ParseRuntimeContext(field, n.Value)
}

// ResolveRuntimeContext: профиль, затем collaboration, затем isolated.
func ResolveRuntimeContext(profile, collaboration *RuntimeContext) RuntimeContext {
	switch {
	case profile != nil:
		return *profile
	case collaboration != nil:
		return *collaboration
	default:
		return RuntimeContextIsolated
	}
}
