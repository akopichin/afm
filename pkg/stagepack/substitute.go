package stagepack

import (
	"fmt"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// placeholderPattern finds ${params.<name>} and ${pack.<name>}; a doubled dollar ($${...}) keeps the text as written.
// Any other ${...}, a shell variable for one, is not a placeholder.
var placeholderPattern = regexp.MustCompile(`\$?\$\{(params|pack)\.([^}]*)\}`)

const (
	placeholderPack = "pack"
	packDirName     = "dir"
)

// substitution replaces placeholders in copies of YAML values; mapping keys are copied as written.
type substitution struct {
	params  map[string]*yaml.Node
	packDir string
	// left counts the nodes the whole expansion may still copy.
	left *int
	// verbatim copies without replacing: a parameter's value is inserted as the flow or the pack wrote it.
	verbatim bool
}

// fields copies the pack's stage with every placeholder in its values replaced.
func (s substitution) fields(stage *yaml.Node) ([]pair, error) {
	m := resolveAlias(stage)
	out := make([]pair, 0, len(m.Content)/2)
	for i := 0; i+1 < len(m.Content); i += 2 {
		key := m.Content[i]
		value, err := s.apply(m.Content[i+1], kindStage+"."+key.Value)
		if err != nil {
			return nil, err
		}
		out = append(out, pair{copyKey(key), value})
	}
	return out, nil
}

// overrides replaces placeholders in the flow's own fields. A field without any is kept as written, so its anchors
// still serve the aliases that follow it.
func (s substitution) overrides(fields []pair) ([]pair, error) {
	out := make([]pair, len(fields))
	for i, f := range fields {
		out[i] = f
		if !hasPlaceholder(f.value, map[*yaml.Node]bool{}) {
			continue
		}
		value, err := s.apply(f.value, f.key.Value)
		if err != nil {
			return nil, err
		}
		out[i].value = value
	}
	return out, nil
}

// apply copies n with aliases expanded and anchors dropped; at is the key path for errors.
func (s substitution) apply(n *yaml.Node, at string) (*yaml.Node, error) {
	*s.left--
	if *s.left < 0 {
		return nil, fmt.Errorf("%s: too many YAML nodes after expanding aliases", at)
	}
	n = resolveAlias(n)
	out := *n
	out.Anchor = ""
	switch n.Kind {
	case yaml.ScalarNode:
		if s.verbatim {
			return &out, nil
		}
		return s.scalar(&out, at)
	case yaml.MappingNode, yaml.SequenceNode:
		out.Content = make([]*yaml.Node, len(n.Content))
		for i, c := range n.Content {
			child := fmt.Sprintf("%s[%d]", at, i)
			if n.Kind == yaml.MappingNode {
				if i%2 == 0 {
					out.Content[i] = copyKey(c)
					continue
				}
				child = at + "." + n.Content[i-1].Value
			}
			value, err := s.apply(c, child)
			if err != nil {
				return nil, err
			}
			out.Content[i] = value
		}
	default:
		// A document or alias node never sits inside a value here.
	}
	return &out, nil
}

// scalar replaces the placeholders of a string. A value that is exactly one placeholder becomes the parameter's value
// with its type; inside a text a placeholder becomes the value's text.
func (s substitution) scalar(out *yaml.Node, at string) (*yaml.Node, error) {
	if out.ShortTag() != strTag {
		return out, nil
	}
	text := out.Value
	matches := placeholderPattern.FindAllStringSubmatchIndex(text, -1)
	if len(matches) == 0 {
		return out, nil
	}
	if m := matches[0]; len(matches) == 1 && m[0] == 0 && m[1] == len(text) && !strings.HasPrefix(text, "$$") {
		return s.whole(out, text[m[2]:m[3]], text[m[4]:m[5]], at)
	}
	var b strings.Builder
	last := 0
	for _, m := range matches {
		b.WriteString(text[last:m[0]])
		last = m[1]
		if strings.HasPrefix(text[m[0]:], "$$") {
			b.WriteString(text[m[0]+1 : m[1]])
			continue
		}
		value, err := s.lookup(text[m[2]:m[3]], text[m[4]:m[5]], at)
		if err != nil {
			return nil, err
		}
		if value.Kind != yaml.ScalarNode {
			return nil, fmt.Errorf("%s: %s is a list: it can be a whole value, not part of a text", at, text[m[0]:m[1]])
		}
		b.WriteString(value.Value)
	}
	b.WriteString(text[last:])
	out.Value = b.String()
	out.Tag = strTag
	return out, nil
}

// whole replaces the placeholder node out with the value it names.
func (s substitution) whole(out *yaml.Node, kind, name, at string) (*yaml.Node, error) {
	value, err := s.lookup(kind, name, at)
	if err != nil {
		return nil, err
	}
	if kind == placeholderPack {
		out.Value, out.Tag = value.Value, strTag
		return out, nil
	}
	c, err := substitution{left: s.left, verbatim: true}.apply(value, at)
	if err != nil {
		return nil, err
	}
	c.HeadComment, c.LineComment, c.FootComment = out.HeadComment, out.LineComment, out.FootComment
	return c, nil
}

func (s substitution) lookup(kind, name, at string) (*yaml.Node, error) {
	if kind == placeholderPack {
		if name != packDirName {
			return nil, fmt.Errorf("%s: ${pack.%s}: unknown placeholder; a pack offers ${pack.dir}", at, name)
		}
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: strTag, Value: s.packDir}, nil
	}
	value, ok := s.params[name]
	if !ok {
		return nil, fmt.Errorf("%s: ${params.%s}: the pack declares no parameter %s", at, name, name)
	}
	return value, nil
}

// hasPlaceholder reports whether a value holds a placeholder; seen keeps an aliased node from being walked twice.
func hasPlaceholder(n *yaml.Node, seen map[*yaml.Node]bool) bool {
	n = resolveAlias(n)
	if seen[n] {
		return false
	}
	seen[n] = true
	if n.Kind == yaml.ScalarNode {
		return n.ShortTag() == strTag && placeholderPattern.MatchString(n.Value)
	}
	for i, c := range n.Content {
		if n.Kind == yaml.MappingNode && i%2 == 0 {
			continue
		}
		if hasPlaceholder(c, seen) {
			return true
		}
	}
	return false
}

func copyKey(k *yaml.Node) *yaml.Node {
	c := *resolveAlias(k)
	c.Anchor = ""
	return &c
}
