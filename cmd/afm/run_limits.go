package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/flow"
)

// limitFlags are the stage limits given as flags of afm run: they outrank those of the flow.
type limitFlags struct {
	maxParallel int // 0 is a limit not given
	total       int
	isTotalSet  bool // a given 0 lifts the total limit of every level below
}

// apply puts the limits of the environment over the configuration and the flags over both.
func (l limitFlags) apply(executor *config.ExecutorConfig) error {
	if l.total < 0 {
		return errors.New("--max-parallel-total must be 0 or more")
	}
	if err := limitFromEnv("AFM_MAX_PARALLEL", &executor.MaxParallel); err != nil {
		return err
	}
	if err := limitFromEnv("AFM_MAX_PARALLEL_TOTAL", &executor.MaxParallelTotal); err != nil {
		return err
	}
	if l.maxParallel > 0 {
		executor.MaxParallel = l.maxParallel
	}
	if l.isTotalSet {
		executor.MaxParallelTotal = l.total
	}
	return nil
}

// limitFromEnv sets limit to the value of the environment variable name; an empty one leaves it as it is.
func limitFromEnv(name string, limit *int) error {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return nil
	}
	n, err := strconv.Atoi(value)
	if err != nil || n < 0 {
		return fmt.Errorf("%s must be a whole number of 0 or more", name)
	}
	*limit = n
	return nil
}

// cycleConfig накладывает лимиты стадий флоу на копию базовой конфигурации: CLI > flow > env > config. База не
// меняется, поэтому удалённый из flow.yaml лимит возвращает значение нижнего уровня.
func cycleConfig(base config.Config, f *flow.Flow, flags limitFlags) config.Config {
	if flags.maxParallel == 0 && f.MaxParallel > 0 {
		base.Executor.MaxParallel = f.MaxParallel
	}
	if total, isSet := f.TotalLimit(); isSet && !flags.isTotalSet {
		base.Executor.MaxParallelTotal = total
	}
	return base
}
