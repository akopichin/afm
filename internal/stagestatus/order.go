package stagestatus

import "slices"

// Order returns ids reordered so every stage comes after all of its dependencies; both transports show stages
// in this order. Ties keep the original order, an unknown dependency is ignored, and a cycle leaves ids as given.
// Stages go level by level, or with asListed by their place in ids, so that stages listed together stay together.
func Order(ids []string, dependsOn map[string][]string, asListed bool) []string {
	index := make(map[string]int, len(ids))
	for i, id := range ids {
		index[id] = i
	}

	indegree := make(map[string]int, len(ids))
	dependents := make(map[string][]string, len(ids))
	for _, id := range ids {
		for _, dep := range dependsOn[id] {
			if _, ok := index[dep]; !ok {
				continue
			}
			indegree[id]++
			dependents[dep] = append(dependents[dep], id)
		}
	}

	queue := make([]string, 0, len(ids))
	for _, id := range ids {
		if indegree[id] == 0 {
			queue = append(queue, id)
		}
	}

	result := make([]string, 0, len(ids))
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		result = append(result, id)
		for _, dependent := range dependents[id] {
			indegree[dependent]--
			if indegree[dependent] == 0 {
				queue = append(queue, dependent)
			}
		}
		if asListed {
			slices.SortFunc(queue, func(a, b string) int { return index[a] - index[b] })
		}
	}

	if len(result) != len(ids) {
		return ids
	}
	return result
}
