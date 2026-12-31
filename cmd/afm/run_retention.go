package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/akopichin/afm-engine/engine"
	implstate "github.com/akopichin/afm-engine/engine/inspection/state"
	"github.com/akopichin/afm/contracts/state"
	"github.com/akopichin/afm/pkg/pipeline"
)

// Тесты подменяют, чтобы сорвать удаление после переноса.
var removeRunStorage = engine.RemoveRunStorage

// Удаляет старые успешные раны из created сверх keep; keep <= 0 ничего. Нечитаемый журнал не удаляется.
// unfinished, удаления, упавшие после переноса: повторяются, только пока каталога рана нет.
func pruneRuns(base string, created, unfinished []string, keep int) (removed, stillUnfinished []string, err error) {
	if keep <= 0 {
		return nil, unfinished, nil
	}
	paths := engine.Paths{AfmDir: filepath.Dir(base), RunsDir: base}
	var errs []error
	remove := func(id string) {
		// Вместе с тем, что движок хранит для рана вне его каталога.
		if rmErr := removeRunStorage(paths, id); rmErr != nil {
			errs = append(errs, fmt.Errorf("run %s: remove: %w", id, rmErr))
			if runDirIsGone(base, id) {
				stillUnfinished = append(stillUnfinished, id)
			}
			return
		}
		removed = append(removed, id)
	}
	var successful []string
	for _, id := range created {
		if slices.Contains(unfinished, id) && runDirIsGone(base, id) {
			remove(id)
			continue
		}
		ok, checkErr := isSuccessfulRun(base, id)
		if checkErr != nil {
			errs = append(errs, fmt.Errorf("run %s: %w", id, checkErr))
		} else if ok {
			successful = append(successful, id)
		}
	}
	for _, id := range successful[:max(len(successful)-keep, 0)] {
		remove(id)
	}
	return removed, stillUnfinished, errors.Join(errs...)
}

// Имя каталога в base, а не путь и не служебное имя.
func isRunDirName(id string) bool {
	return id != "" && id != "." && id != ".." && filepath.Base(id) == id
}

func runDirIsGone(base, id string) bool {
	if !isRunDirName(id) {
		return false
	}
	_, err := os.Lstat(filepath.Join(base, id))
	return errors.Is(err, fs.ErrNotExist)
}

// Решает events.jsonl: run_finished и все стадии done.
func isSuccessfulRun(base, id string) (bool, error) {
	if !isRunDirName(id) {
		return false, errors.New("not a run directory name")
	}
	rs, err := implstate.LoadRunState(filepath.Join(base, id))
	if err != nil {
		return false, fmt.Errorf("read journal: %w", err)
	}
	return rs.RunStatus == state.RunStatusFinished && len(rs.Stages) > 0 && rs.AllDone(), nil
}

// Удалённые выходят из allowlist, иначе следующая очистка предупреждала бы о них. Сбой только печатается.
func prune(created, unfinished []string, keep int) ([]string, []string) {
	base, err := filepath.Abs(runsDir())
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: repeat cleanup: %v\n", err)
		return created, unfinished
	}
	removed, unfinished, err := pruneRuns(base, created, unfinished, keep)
	for _, id := range removed {
		fmt.Printf("afm: removed old run %s\n", id)
		if err := pipeline.DeleteBinding(pipeline.BindingsDir(absRootDir()), id); err != nil {
			fmt.Fprintf(os.Stderr, "warning: repeat cleanup: %v\n", err)
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: repeat cleanup: %v\n", err)
	}
	remaining := slices.DeleteFunc(slices.Clone(created), func(id string) bool { return slices.Contains(removed, id) })
	return remaining, unfinished
}
