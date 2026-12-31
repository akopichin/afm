package skills

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"
)

const (
	tagStr  = "!!str"
	tagNull = "!!null"
)

// Names: обязательные скилы агента: строка или список; повторы удаляются, порядок и регистр сохраняются.
type Names []string

// UnmarshalYAML не вызывается yaml.v3 для null: такие ключи отклоняет RejectNullKeys.
func (n *Names) UnmarshalYAML(value *yaml.Node) error {
	parsed, err := ParseNames(value)
	if err != nil {
		return err
	}
	*n = parsed
	return nil
}

// ParseNames строго разбирает узел skills: только непустые строки.
func ParseNames(value *yaml.Node) (Names, error) {
	value = resolveAlias(value)
	switch value.Kind {
	case yaml.ScalarNode:
		name, err := skillName(value)
		if err != nil {
			return nil, err
		}
		return Names{name}, nil
	case yaml.SequenceNode:
		out := make(Names, 0, len(value.Content))
		seen := make(map[string]bool, len(value.Content))
		for _, item := range value.Content {
			name, err := skillName(resolveAlias(item))
			if err != nil {
				return nil, err
			}
			if !seen[name] {
				seen[name] = true
				out = append(out, name)
			}
		}
		return out, nil
	default:
		return nil, errors.New("skills must be a skill name or a list of skill names")
	}
}

func skillName(node *yaml.Node) (string, error) {
	if node.Kind != yaml.ScalarNode || node.ShortTag() != tagStr {
		return "", errors.New("skills: each skill name must be a string")
	}
	if strings.TrimSpace(node.Value) == "" {
		return "", errors.New("skills: skill name must not be empty")
	}
	if !validName(node.Value) {
		return "", errors.New("skills: skill name must not contain control characters")
	}
	return node.Value, nil
}

// Имя попадает в промпт строкой каталога.
func validName(name string) bool {
	return strings.TrimSpace(name) != "" && !hasControlChars(name)
}

// SingleLine заменяет управляющие символы пробелами, чтобы значение осталось одной строкой промпта.
func SingleLine(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

func hasControlChars(s string) bool {
	return strings.IndexFunc(s, unicode.IsControl) >= 0
}

// Dir: skills_dir; пустое значение значит "не задано", явная пустая строка отклоняется при разборе.
type Dir string

// UnmarshalYAML разбирает путь; null см. в RejectNullKeys.
func (d *Dir) UnmarshalYAML(value *yaml.Node) error {
	parsed, err := ParseDir(value)
	if err != nil {
		return err
	}
	*d = parsed
	return nil
}

// ParseDir: непустая строка без `~` в начале (раскрытие домашнего каталога не поддерживается).
func ParseDir(value *yaml.Node) (Dir, error) {
	value = resolveAlias(value)
	if value.Kind != yaml.ScalarNode || value.ShortTag() != tagStr {
		return "", errors.New("skills_dir must be a string path")
	}
	if strings.TrimSpace(value.Value) == "" {
		return "", errors.New("skills_dir must not be empty; omit the key to inherit the outer setting")
	}
	if hasControlChars(value.Value) {
		return "", errors.New("skills_dir must not contain control characters")
	}
	if strings.HasPrefix(value.Value, "~") {
		return "", fmt.Errorf("skills_dir %q: \"~\" is not expanded; use an absolute or project-relative path", value.Value)
	}
	return Dir(value.Value), nil
}

// Resolve привязывает относительный путь к base; пустой Dir остаётся пустым.
func (d Dir) Resolve(base string) string {
	switch {
	case d == "":
		return ""
	case filepath.IsAbs(string(d)):
		return filepath.Clean(string(d))
	default:
		return filepath.Join(base, string(d))
	}
}

// FirstDir берёт первый заданный из списка от специфичного к общему; библиотеки не объединяются.
func FirstDir(dirs ...Dir) Dir {
	for _, d := range dirs {
		if d != "" {
			return d
		}
	}
	return ""
}

// yaml.v3 не вызывает UnmarshalYAML для null, и "key:" был бы неотличим от отсутствующего ключа.
func RejectNullKeys(mapping *yaml.Node, keys ...string) error {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		key := mapping.Content[i].Value
		for _, want := range keys {
			if key == want && mapping.Content[i+1].ShortTag() == tagNull {
				return fmt.Errorf("%s must not be empty or null; omit the key instead", key)
			}
		}
	}
	return nil
}

func resolveAlias(node *yaml.Node) *yaml.Node {
	for node.Kind == yaml.AliasNode && node.Alias != nil {
		node = node.Alias
	}
	return node
}
