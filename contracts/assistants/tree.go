package assistants

import (
	"errors"
	"fmt"
)

// Инварианты дерева задач; ValidateTree их оборачивает, проверяй через errors.Is.
var (
	ErrCycle            = errors.New("assistants: parent chain forms a cycle")
	ErrMissingParent    = errors.New("assistants: parent task not found")
	ErrCrossStageParent = errors.New("assistants: parent belongs to a different root stage")
	ErrCrossRunParent   = errors.New("assistants: parent belongs to a different run")
)

// ComputeDepth: без родителя глубина 1.
func ComputeDepth(parent *Task) int {
	if parent == nil {
		return 1
	}
	return parent.Depth + 1
}

// ValidateParent проверяет одно ребро; parent == nil при заданном ParentTaskID это ErrMissingParent.
func ValidateParent(child, parent *Task, runID string) error {
	if child == nil {
		return errors.New("assistants: nil child task")
	}
	if child.ParentTaskID == nil {
		return nil
	}
	if parent == nil {
		return ErrMissingParent
	}
	if parent.ID == child.ID {
		return ErrCycle
	}
	if parent.RunID != runID || child.RunID != runID {
		return ErrCrossRunParent
	}
	if parent.RootStageID != child.RootStageID {
		return ErrCrossStageParent
	}
	return nil
}

// ValidateTree проверяет весь набор при восстановлении из журнала, минуя проверку по одному ребру.
func ValidateTree(tasks []Task, runID string) error {
	byID := make(map[TaskID]Task, len(tasks))
	for _, t := range tasks {
		byID[t.ID] = t
	}

	for _, t := range tasks {
		visited := map[TaskID]bool{t.ID: true}
		cur := t
		for cur.ParentTaskID != nil {
			parent, ok := byID[*cur.ParentTaskID]
			if !ok {
				return fmt.Errorf("task %s: %w", t.ID, ErrMissingParent)
			}
			if err := ValidateParent(&cur, &parent, runID); err != nil {
				return fmt.Errorf("task %s: %w", t.ID, err)
			}
			if visited[parent.ID] {
				return fmt.Errorf("task %s: %w", t.ID, ErrCycle)
			}
			visited[parent.ID] = true
			cur = parent
		}
	}
	return nil
}

// BlocksRootCompletion: true, только если все рёбра до стадии required; одно advisory-звено снимает блокировку.
func BlocksRootCompletion(t Task, lookup func(TaskID) (Task, bool)) bool {
	cur := t
	for {
		if cur.Mode != ModeRequired {
			return false
		}
		if cur.ParentTaskID == nil {
			return true
		}
		parent, ok := lookup(*cur.ParentTaskID)
		if !ok {
			// оборванная ссылка не должна блокировать стадию навечно
			return false
		}
		cur = parent
	}
}

// TaskGateClosed: только completed и VerdictPass; completed без вердикта гейт не закрывает.
func TaskGateClosed(status TaskStatus, verdict Verdict, hasVerdict bool) bool {
	if status != StatusCompleted {
		return false
	}
	return hasVerdict && verdict.ClosesGate()
}

// RequiredGateOpen возвращает первую незакрытую задачу required-цепочки; в advisory не заходит, а под закрытым
// required-узлом смотрит детей. Фильтр по поколению на вызывающем.
func RequiredGateOpen(roots []Task, children func(Task) []Task, closed func(Task) bool) (bool, *Task) {
	for _, t := range roots {
		if t.Mode != ModeRequired {
			continue
		}
		if !closed(t) {
			blocker := t
			return true, &blocker
		}
		if open, blocker := RequiredGateOpen(children(t), children, closed); open {
			return true, blocker
		}
	}
	return false, nil
}
