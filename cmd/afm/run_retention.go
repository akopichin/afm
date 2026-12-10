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

// removeRunStorage — удаление хранилища рана движком; тесты подменяют его, чтобы сорвать удаление после переноса.
var removeRunStorage = engine.RemoveRunStorage

// pruneRuns удаляет из base самые старые успешные раны сверх keep. created — ID ранов, созданных этим
// процессом, в порядке создания: чужие, failed, interrupted и продолжающиеся раны не входят ни в удаление, ни в
// счёт keep. keep <= 0 ничего не удаляет. Ран с нечитаемым журналом не удаляется. unfinished — раны, которые
// прошлая очистка выбрала, а их удаление упало после переноса каталога: их удаление повторяется, и только их, и
// только пока каталога рана нет. Если он появился снова (восстановлен), ран проходит обычный отбор по журналу и keep;
// каталог, которого нет у остальных ранов, — не повод что-либо удалять. Возвращает удалённые раны и те, чьё
// удаление осталось незаконченным. Ошибки называют run ID.
func pruneRuns(base string, created, unfinished []string, keep int) (removed, stillUnfinished []string, err error) {
	if keep <= 0 {
		return nil, unfinished, nil
	}
	paths := engine.Paths{AfmDir: filepath.Dir(base), RunsDir: base}
	var errs []error
	remove := func(id string) {
		// Движок удаляет каталог рана и то, что хранит для него вне каталога.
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

// isRunDirName: ID годится как имя каталога в base, а не путь и не служебное имя.
func isRunDirName(id string) bool {
	return id != "" && id != "." && id != ".." && filepath.Base(id) == id
}

// runDirIsGone: у ID есть вид имени каталога рана, а каталога в base нет.
func runDirIsGone(base, id string) bool {
	if !isRunDirName(id) {
		return false
	}
	_, err := os.Lstat(filepath.Join(base, id))
	return errors.Is(err, fs.ErrNotExist)
}

// isSuccessfulRun читает решение из events.jsonl: ран записал run_finished и все его стадии done.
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

// prune применяет pruneRuns к ранам этого процесса и возвращает created без удалённых: в allowlist остаются
// только существующие раны, иначе следующая очистка предупреждала бы о «нечитаемом журнале» намеренно
// удалённого рана. Раны с незаконченным удалением возвращаются отдельно и в следующий раз удаляются заново. Сбой
// очистки только печатается: он не должен ни останавливать повторяющийся флоу, ни подменять результат рана.
func prune(created, unfinished []string, keep int) ([]string, []string) {
	base, err := filepath.Abs(runsDir())
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: repeat cleanup: %v\n", err)
		return created, unfinished
	}
	removed, unfinished, err := pruneRuns(base, created, unfinished, keep)
	for _, id := range removed {
		fmt.Printf("afm: removed old run %s\n", id)
		// The binding exists only for pipeline runs; deleting a missing one is a no-op.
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
