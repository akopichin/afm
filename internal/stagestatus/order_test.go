package stagestatus_test

import (
	"slices"
	"testing"

	"github.com/akopichin/afm/internal/stagestatus"
)

func TestOrder(t *testing.T) {
	tests := []struct {
		name      string
		ids       []string
		dependsOn map[string][]string
		want      []string
	}{
		{"no dependencies keeps the order", []string{"b", "a", "c"}, nil, []string{"b", "a", "c"}},
		{"dependency comes first", []string{"child", "parent"},
			map[string][]string{"child": {"parent"}}, []string{"parent", "child"}},
		{"siblings keep their relative order", []string{"s1", "s2", "s3", "s4", "s5", "s6"},
			map[string][]string{"s1": {"s2"}, "s6": {"s2", "s3", "s4", "s5"}},
			[]string{"s2", "s3", "s4", "s5", "s1", "s6"}},
		{"unknown dependency is ignored", []string{"a", "b"},
			map[string][]string{"a": {"missing"}}, []string{"a", "b"}},
		{"cycle keeps the order", []string{"a", "b"},
			map[string][]string{"a": {"b"}, "b": {"a"}}, []string{"a", "b"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ids := slices.Clone(tc.ids)
			if got := stagestatus.Order(ids, tc.dependsOn); !slices.Equal(got, tc.want) {
				t.Fatalf("Order = %v, want %v", got, tc.want)
			}
			if !slices.Equal(ids, tc.ids) {
				t.Fatalf("Order changed its input: %v, want %v", ids, tc.ids)
			}
		})
	}
}
