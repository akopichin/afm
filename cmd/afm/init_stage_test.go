package main

import (
	"bufio"
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/akopichin/afm/contracts/flow"
)

func TestAskStageDetails_StandardModePlanningAgentDefaults(t *testing.T) {
	lines := []string{
		"",
		"",
		"",
		"build the thing",
		"",
		"",
		"n",
	}
	scanner := bufio.NewScanner(strings.NewReader(strings.Join(lines, "\n") + "\n"))
	var out bytes.Buffer
	d := stageDefaults{SuggestedID: "implementation", SuggestedName: "Implementation"}
	stage := askStageDetails(scanner, &out, d, nil)

	if stage.ID != "implementation" || stage.Name != "Implementation" {
		t.Fatalf("got ID=%q Name=%q", stage.ID, stage.Name)
	}
	if stage.Description != "build the thing" {
		t.Errorf("Description = %q", stage.Description)
	}
	want := []flow.AgentType{flow.AgentPlanning, flow.AgentImplementation}
	if !reflect.DeepEqual(stage.Agents, want) {
		t.Errorf("Agents = %v, want %v", stage.Agents, want)
	}
	if !stage.Verify.IsEmpty() || stage.Interactive || len(stage.Artifacts) != 0 || stage.Plan != "" {
		t.Errorf("unexpected fields set: %+v", stage)
	}
}

func TestAskStageDetails_PlanFileWithReviewOnlyPhase(t *testing.T) {
	lines := []string{
		"",
		"",
		"",
		"check X",
		"2",
		"plans/x.md",
		"2",
		"",
	}
	scanner := bufio.NewScanner(strings.NewReader(strings.Join(lines, "\n") + "\n"))
	var out bytes.Buffer
	d := stageDefaults{SuggestedID: "check", SuggestedName: "Check"}
	stage := askStageDetails(scanner, &out, d, nil)

	if stage.Plan != "plans/x.md" {
		t.Errorf("Plan = %q", stage.Plan)
	}
	want := []flow.AgentType{flow.AgentReview}
	if !reflect.DeepEqual(stage.Agents, want) {
		t.Errorf("Agents = %v, want %v (no planning agent — plan file was supplied)", stage.Agents, want)
	}
}

func TestAskStageDetails_AutoMode(t *testing.T) {
	lines := []string{
		"",
		"",
		"2",
		"n",
	}
	scanner := bufio.NewScanner(strings.NewReader(strings.Join(lines, "\n") + "\n"))
	var out bytes.Buffer
	d := stageDefaults{SuggestedID: "watch", SuggestedName: "Watch"}
	stage := askStageDetails(scanner, &out, d, nil)

	want := []flow.AgentType{flow.AgentAuto}
	if !reflect.DeepEqual(stage.Agents, want) {
		t.Errorf("Agents = %v, want %v", stage.Agents, want)
	}
	if stage.Description != "" || stage.Plan != "" {
		t.Errorf("auto mode should skip description/plan questions: %+v", stage)
	}
}

func TestAskStageDetails_ScriptMode(t *testing.T) {
	lines := []string{
		"",
		"",
		"3",
		"echo hello",
		"n",
	}
	scanner := bufio.NewScanner(strings.NewReader(strings.Join(lines, "\n") + "\n"))
	var out bytes.Buffer
	d := stageDefaults{SuggestedID: "check", SuggestedName: "Check"}
	stage := askStageDetails(scanner, &out, d, nil)

	if stage.Script != "echo hello" {
		t.Errorf("Script = %q", stage.Script)
	}
	if len(stage.Agents) != 0 {
		t.Errorf("Agents = %v, want empty for a script stage", stage.Agents)
	}
}

func TestAskStageDetails_ForceVerifyAsksRegardlessOfAdvanced(t *testing.T) {
	lines := []string{
		"",
		"",
		"",
		"go test suite",
		"",
		"",
		"go test ./...",
		"n",
	}
	scanner := bufio.NewScanner(strings.NewReader(strings.Join(lines, "\n") + "\n"))
	var out bytes.Buffer
	d := stageDefaults{SuggestedID: "build", SuggestedName: "Build", ForceVerify: true}
	stage := askStageDetails(scanner, &out, d, nil)

	if len(stage.Verify.Steps) != 1 || stage.Verify.Steps[0].Run != "go test ./..." {
		t.Errorf("Verify = %+v", stage.Verify.Steps)
	}
}

func TestAskStageDetails_AskDepsForCustomArchetype(t *testing.T) {
	priorStages := []flow.Stage{{ID: "a"}, {ID: "b"}, {ID: "c"}}
	lines := []string{
		"",
		"",
		"do x",
		"",
		"",
		"1,2",
		"n",
	}
	scanner := bufio.NewScanner(strings.NewReader(strings.Join(lines, "\n") + "\n"))
	var out bytes.Buffer
	d := stageDefaults{FixedID: "mystage", SuggestedName: "My Stage", AskDeps: true}
	stage := askStageDetails(scanner, &out, d, priorStages)

	if stage.ID != "mystage" {
		t.Errorf("ID = %q, want mystage (FixedID must be used verbatim)", stage.ID)
	}
	if !reflect.DeepEqual(stage.DependsOn, []string{"a", "b"}) {
		t.Errorf("DependsOn = %v", stage.DependsOn)
	}
}

func TestAskStageDetails_AskDepsSkipsQuestionWhenNoPriorStages(t *testing.T) {
	lines := []string{
		"",
		"",
		"do x",
		"",
		"",
		// no prior stages: askDependsOn must not consume a line
		"n",
	}
	scanner := bufio.NewScanner(strings.NewReader(strings.Join(lines, "\n") + "\n"))
	var out bytes.Buffer
	d := stageDefaults{FixedID: "first", SuggestedName: "First", AskDeps: true}
	stage := askStageDetails(scanner, &out, d, nil)

	if stage.DependsOn != nil {
		t.Errorf("DependsOn = %v, want nil (no prior stages to depend on)", stage.DependsOn)
	}
}

func TestAskStageDetails_AdvancedBlockArtifactsInputsVerifyInteractiveCommand(t *testing.T) {
	priorStages := []flow.Stage{
		{ID: "build", Artifacts: []flow.Artifact{{Name: "binary", Path: "bin/app"}}},
	}
	lines := []string{
		"",
		"",
		"",
		"verify build",
		"",
		"",
		"y",
		"",
		"build.binary",
		"some check",
		"y",
		"",
	}
	scanner := bufio.NewScanner(strings.NewReader(strings.Join(lines, "\n") + "\n"))
	var out bytes.Buffer
	d := stageDefaults{SuggestedID: "check", SuggestedName: "Check", DependsOn: []string{"build"}}
	stage := askStageDetails(scanner, &out, d, priorStages)

	if !reflect.DeepEqual(stage.Inputs, []flow.Input{{Ref: "build.binary"}}) {
		t.Errorf("Inputs = %+v", stage.Inputs)
	}
	if len(stage.Verify.Steps) != 1 || stage.Verify.Steps[0].Run != "some check" {
		t.Errorf("Verify = %+v", stage.Verify.Steps)
	}
	if !stage.Interactive {
		t.Error("Interactive = false, want true")
	}
	if stage.Command != "" {
		t.Errorf("Command = %q, want empty", stage.Command)
	}
	if len(stage.Artifacts) != 0 {
		t.Errorf("Artifacts = %+v, want none", stage.Artifacts)
	}
}
