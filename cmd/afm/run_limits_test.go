package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/contracts/lifecyclehooks"
)

// limitSource is one place afm run takes the two stage limits from; an empty value is a limit it does not set.
type limitSource struct{ perCommand, total string }

func (s limitSource) yaml(indent string) string {
	var b strings.Builder
	if s.perCommand != "" {
		b.WriteString(indent + "max_parallel: " + s.perCommand + "\n")
	}
	if s.total != "" {
		b.WriteString(indent + "max_parallel_total: " + s.total + "\n")
	}
	return b.String()
}

// runWithLimits starts afm run with the limits of every source and returns the configuration its cycle gets.
func runWithLimits(t *testing.T, inConfig, inEnv, inFlow limitSource, flags ...string) (config.ExecutorConfig, error) {
	t.Helper()
	fx := newExitOnFailFixture(t)
	t.Setenv("AFM_MAX_PARALLEL", inEnv.perCommand)
	t.Setenv("AFM_MAX_PARALLEL_TOTAL", inEnv.total)
	fx.write("flow.yaml", fx.flowYAML(flowSpec{})+inFlow.yaml(""))
	if err := os.MkdirAll(filepath.Join(fx.root, ".afm"), 0o755); err != nil {
		t.Fatal(err)
	}
	fx.write(filepath.Join(".afm", "config.yaml"), "executor:\n  idle_timeout: 1m\n"+inConfig.yaml("  "))

	var got config.ExecutorConfig
	prev := executeCycle
	executeCycle = func(_ context.Context, _ *flow.Flow, cfg config.Config, _ []lifecyclehooks.RegisteredHook, _ runOptions) (cycleResult, error) {
		got = cfg.Executor
		return cycleResult{Completed: true}, nil
	}
	t.Cleanup(func() { executeCycle = prev })
	cmd := newRunCmd()
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	cmd.SetArgs(append([]string{fx.flowPath, "--port=0"}, flags...))
	return got, cmd.ExecuteContext(t.Context())
}

// Each source outranks the ones before it: config, environment, flow, flag. A 0 lifts the limits below it, except the
// max_parallel of the flow and of the flag, where 0 has always been a limit not given.
func TestRunLimits_EveryLevel(t *testing.T) {
	const perCommand, total = "--max-parallel=", "--max-parallel-total="
	for name, tc := range map[string]struct {
		config, env, flow   limitSource
		flags               []string
		perCommand, inTotal int
	}{
		"nothing sets a limit":             {},
		"config":                           {config: limitSource{"5", "6"}, perCommand: 5, inTotal: 6},
		"environment over config":          {config: limitSource{"5", "6"}, env: limitSource{"4", "3"}, perCommand: 4, inTotal: 3},
		"environment alone":                {env: limitSource{" 4 ", " 3 "}, perCommand: 4, inTotal: 3},
		"flow over environment":            {config: limitSource{"5", "6"}, env: limitSource{"4", "3"}, flow: limitSource{"2", "7"}, perCommand: 2, inTotal: 7},
		"flag over flow":                   {config: limitSource{"5", "6"}, env: limitSource{"4", "3"}, flow: limitSource{"2", "7"}, flags: []string{perCommand + "8", total + "9"}, perCommand: 8, inTotal: 9},
		"the limits are independent":       {env: limitSource{perCommand: "4"}, flow: limitSource{total: "7"}, perCommand: 4, inTotal: 7},
		"0 in the environment lifts":       {config: limitSource{"5", "6"}, env: limitSource{"0", "0"}},
		"0 in the flow lifts the total":    {config: limitSource{"5", "6"}, env: limitSource{total: "3"}, flow: limitSource{"0", "0"}, perCommand: 5},
		"0 in the flag lifts the total":    {config: limitSource{"5", "6"}, flow: limitSource{"2", "7"}, flags: []string{perCommand + "0", total + "0"}, perCommand: 2},
		"a project config without a limit": {flow: limitSource{"2", "7"}, perCommand: 2, inTotal: 7},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := runWithLimits(t, tc.config, tc.env, tc.flow, tc.flags...)
			if err != nil {
				t.Fatal(err)
			}
			if got.MaxParallel != tc.perCommand || got.MaxParallelTotal != tc.inTotal {
				t.Errorf("max_parallel = %d, max_parallel_total = %d; want %d, %d", got.MaxParallel, got.MaxParallelTotal, tc.perCommand, tc.inTotal)
			}
		})
	}
}

// A wrong limit is refused before a run exists; the message names its source and does not repeat an environment value.
func TestRunLimits_WrongValueIsRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		env   limitSource
		flags []string
		want  string
	}{
		"text in AFM_MAX_PARALLEL":              {env: limitSource{perCommand: "private-value"}, want: "AFM_MAX_PARALLEL must be a whole number of 0 or more"},
		"text in AFM_MAX_PARALLEL_TOTAL":        {env: limitSource{total: "private-value"}, want: "AFM_MAX_PARALLEL_TOTAL must be a whole number of 0 or more"},
		"a fraction in the environment":         {env: limitSource{total: "1.5"}, want: "AFM_MAX_PARALLEL_TOTAL must be"},
		"a negative number in the environment":  {env: limitSource{total: "-1"}, want: "AFM_MAX_PARALLEL_TOTAL must be"},
		"a negative number in the flag":         {flags: []string{"--max-parallel-total=-1"}, want: "--max-parallel-total must be 0 or more"},
		"a wrong variable a flag would outrank": {env: limitSource{total: "x"}, flags: []string{"--max-parallel-total=2"}, want: "AFM_MAX_PARALLEL_TOTAL must be"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := runWithLimits(t, limitSource{}, tc.env, limitSource{}, tc.flags...)
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private-value") {
				t.Fatalf("error = %v, want %q without the value", err, tc.want)
			}
			if entries, _ := os.ReadDir(filepath.Join(rootDir, ".afm", "runs")); len(entries) > 0 {
				t.Errorf("a refused start created %v", entries)
			}
		})
	}
}
