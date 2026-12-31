package budget

import "gopkg.in/yaml.v3"

// EffectiveYAMLValue returns the node yaml.v3 decodes for key (aliases, tags, <<); null stays visible.
func EffectiveYAMLValue(mapping *yaml.Node, key string) (yaml.Node, bool, error) {
	var values map[string]yaml.Node
	if err := mapping.Decode(&values); err != nil {
		return yaml.Node{}, false, err
	}
	value, set := values[key]
	return value, set, nil
}
