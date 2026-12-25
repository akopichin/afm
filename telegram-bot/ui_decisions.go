package main

import (
	"fmt"
	"strings"
)

func questionIntent(c QuestionCard, kind IntentKind) Intent {
	return Intent{Kind: kind, RunKey: c.RunKey, StageID: c.StageID, QuestionID: c.QuestionID, QuestionPhase: c.QuestionPhase, QuestionDigest: c.QuestionDigest, StageUpdatedAt: c.StageUpdatedAt}
}

// maxOptionLabel is the longest option that a phone shows whole on a button.
const maxOptionLabel = 32

func optionsFitButtons(options []QuestionOption) bool {
	for _, opt := range options {
		if opt.Label != opt.Value || textUnits(opt.Label) > maxOptionLabel {
			return false
		}
	}
	return true
}

func RenderQuestion(c QuestionCard) View {
	title := "❓ **Вопрос** · " + runName(c.RunLabel, c.RunKey)
	if c.StageName != "" {
		title += " · " + c.StageName
	}
	lines := []string{title}
	if c.Prompt != "" {
		lines = append(lines, c.Prompt)
	} else if c.State == DataEmpty || c.State == DataReady {
		lines = append(lines, "Текущего вопроса нет")
	}
	if c.Answered {
		lines = append(lines, "Ответ уже принят")
	}
	if s := stateText(c.State, c.Error); s != "" {
		lines = append(lines, s)
	}
	var rows [][]Button
	canAnswer := c.State == DataReady && c.CanAnswer && !c.Answered && c.QuestionID != "" && c.QuestionDigest != ""
	fit := optionsFitButtons(c.Options)
	for i, opt := range c.Options {
		label := opt.Label
		if !fit {
			label = fmt.Sprintf("%d. %s", i+1, shortLabel(opt.Label, maxOptionLabel))
			lines = append(lines, fmt.Sprintf("%d. %s", i+1, opt.Label))
			if opt.Value != opt.Label {
				lines = append(lines, "Значение: "+opt.Value)
			}
		}
		if canAnswer {
			in := questionIntent(c, IntentAnswerQuestion)
			in.OptionValue = opt.Value
			rows = append(rows, []Button{btn(label, in)})
		}
	}
	if canAnswer {
		rows = append(rows, []Button{btn("✏️ Свой ответ", questionIntent(c, IntentCustomAnswer))})
	}
	if c.RunKey != "" && !canAnswer {
		rows = append(rows, []Button{btn("🔄 Обновить вопрос", questionIntent(c, IntentRefresh))})
	}
	view := onePart(strings.Join(lines, "\n"), rows...)
	view.Card = CardQuestion
	if canAnswer {
		view.Reply = questionIntent(c, IntentCustomAnswer)
	}
	return view
}

func planIntent(c PlanCard, kind IntentKind) Intent {
	return Intent{Kind: kind, RunKey: c.RunKey, StageID: c.StageID, PlanDigest: c.PlanDigest, ExpectedStatus: c.ExpectedStatus, StageUpdatedAt: c.StageUpdatedAt}
}

// inlinePlanLimit is the longest plan shown in the message itself; a longer one goes as a file.
const inlinePlanLimit = 3000

// planExcerptLimit fits a caption, which Telegram limits to 1024 characters.
const planExcerptLimit = 600

func planExcerpt(plan string) string {
	part, _ := textPrefix(plan, planExcerptLimit)
	if at := strings.LastIndex(part, "\n"); at > len(part)/2 {
		part = part[:at]
	}
	if endsInCode(part) {
		part += "\n```"
	}
	return part
}

func planStageControls(c PlanCard) [][]Button {
	var rows [][]Button
	if c.CanPause {
		rows = append(rows, []Button{btn("⏸ Приостановить стадию", planIntent(c, IntentPause))})
	}
	if c.CanResetLimit {
		rows = append(rows, []Button{btn("🔄 Лимит сброшен, продолжить", planIntent(c, IntentResetLimit))})
	}
	if c.CanContinue {
		rows = append(rows, []Button{btn("▶️ Продолжить стадию", planIntent(c, IntentContinue))})
	}
	return rows
}

func RenderPlan(c PlanCard) View {
	stage := c.StageName
	if stage == "" {
		stage = c.StageID
	}
	if stage == "" {
		stage = "стадия"
	}
	stage = shortText(stage, 120)
	if c.Plan == "" || c.State == DataLoading || c.State == DataError {
		text := "План · " + stage + " · " + runName(c.RunLabel, c.RunKey)
		if c.Plan == "" {
			text += "\nПлан пока недоступен"
		}
		if s := stateText(c.State, c.Error); s != "" {
			text += "\n" + s
		}
		rows := [][]Button{{btn("Обновить план", planIntent(c, IntentPlan))}}
		if c.State == DataReady {
			rows = append(rows, planStageControls(c)...)
		}
		return onePart(text, rows...)
	}
	title := "📋 **План** · " + stage + " · " + shortText(runName(c.RunLabel, c.RunKey), 80)
	if c.RevisionNeedsConfirmation && c.RevisionDraft != "" {
		return renderRevision(c, title)
	}
	part := ViewPart{Text: title + "\n\n" + c.Plan}
	if textUnits(c.Plan) > inlinePlanLimit {
		part.Text = title + "\n\n" + planExcerpt(c.Plan) + "\n\n📎 Полный план в файле"
		part.Document = &Document{Name: "plan.md", Content: c.Plan}
	}
	view := View{Card: CardPlan}
	if c.State == DataOffline {
		part.Buttons = [][]Button{{btn("Нет связи · только чтение", planIntent(c, IntentPlan))}}
		view.Parts = []ViewPart{part}
		return view
	}
	if c.CanApprove && c.PlanDigest != "" {
		part.Buttons = append(part.Buttons, []Button{btn("✅ Одобрить план", planIntent(c, IntentApprovePlan))})
	}
	if c.CanRevise {
		part.Buttons = append(part.Buttons, []Button{btn("✏️ Попросить правки", planIntent(c, IntentRevisePlan))})
		view.Reply = planIntent(c, IntentRevisePlan)
	}
	part.Buttons = append(part.Buttons, planStageControls(c)...)
	view.Parts = []ViewPart{part}
	return view
}

// renderRevision shows only the draft: the plan it is about is already in the chat.
func renderRevision(c PlanCard, title string) View {
	view := View{Parts: []ViewPart{{}}, Card: CardComposer}
	appendViewText(&view, title+"\n\nЧерновик правки:\n\n"+c.RevisionDraft)
	last := &view.Parts[len(view.Parts)-1]
	if c.State == DataOffline {
		last.Buttons = [][]Button{{btn("Нет связи · только чтение", planIntent(c, IntentPlan))}}
		return view
	}
	if c.CanRevise {
		last.Buttons = append(last.Buttons, []Button{btn("Подтвердить правку", planIntent(c, IntentConfirmRevision)), btn("Отмена", Intent{Kind: IntentCancel, RunKey: c.RunKey})})
	}
	last.Buttons = append(last.Buttons, planStageControls(c)...)
	return view
}

func addAgentIntent(c AddAgentCard, kind IntentKind) Intent {
	mode := c.Mode
	if c.Scope == "run" {
		mode = ""
	}
	return Intent{Kind: kind, RunKey: c.RunKey, StageID: c.StageID, ProfileID: c.ProfileID, Scope: c.Scope, Mode: mode}
}

func RenderAddAgent(c AddAgentCard) View {
	lines := []string{"Добавить агента · " + runName(c.RunLabel, c.RunKey)}
	if c.StageName != "" {
		lines = append(lines, "Стадия: "+c.StageName)
	}
	selectedAvailable := false
	var rows [][]Button
	if len(c.Profiles) == 0 {
		if c.State == DataReady || c.State == DataEmpty {
			lines = append(lines, "Доступных профилей нет")
		}
	}
	for _, profile := range c.Profiles {
		name := profile.Name
		if name == "" {
			name = profile.ID
		}
		if profile.ID == c.ProfileID && profile.Available {
			selectedAvailable = true
		}
		if !profile.Available {
			lines = append(lines, name+" · недоступен: "+profile.Reason)
			continue
		}
		if c.State == DataReady {
			in := addAgentIntent(c, IntentSelectProfile)
			in.ProfileID = profile.ID
			label := "○ " + name
			if profile.ID == c.ProfileID {
				label = "✓ " + name
			}
			rows = append(rows, []Button{btn(shortText(label, 64), in)})
		}
	}
	scope := "не выбран"
	if c.Scope == "run" {
		scope = "весь запуск"
	} else if c.Scope == "stage" {
		scope = "стадия"
	}
	lines = append(lines, "Область: "+scope)
	if c.Scope == "stage" {
		mode := "совещательный"
		if c.Mode == "required" {
			mode = "обязательный"
		}
		lines = append(lines, "Режим помощника: "+mode)
	}
	if c.Instruction != "" {
		lines = append(lines, "Задача: "+c.Instruction)
	}
	if c.FirstMessage != "" {
		lines = append(lines, "Первое сообщение после создания: "+c.FirstMessage)
	}
	if s := stateText(c.State, c.Error); s != "" {
		lines = append(lines, s)
	}
	if c.State == DataReady {
		run := addAgentIntent(c, IntentSelectScope)
		run.Scope = "run"
		run.Mode = ""
		stage := addAgentIntent(c, IntentSelectScope)
		stage.Scope = "stage"
		rows = append(rows, []Button{btn("Агент запуска", run), btn("Помощник стадии", stage)})
		if c.Scope == "stage" {
			advisory := addAgentIntent(c, IntentSelectMode)
			advisory.Mode = "advisory"
			required := addAgentIntent(c, IntentSelectMode)
			required.Mode = "required"
			rows = append(rows, []Button{btn("Совещательный", advisory), btn("Обязательный", required)})
		}
		if c.CanAdd && selectedAvailable && c.Instruction != "" && (c.Scope == "run" || c.Scope == "stage" && c.StageID != "" && (c.Mode == "advisory" || c.Mode == "required")) {
			confirm := addAgentIntent(c, IntentConfirmAddAgent)
			confirm.ComposerDigest = composerDigest(c.Instruction, c.FirstMessage)
			rows = append(rows, []Button{btn("Добавить агента", confirm)})
		}
	}
	if c.CanAdd && c.Instruction == "" {
		lines = append(lines, "", "✍️ Напишите задачу агента. Следующим сообщением можно отправить ему первое сообщение, это необязательно")
	}
	view := onePart(strings.Join(lines, "\n"), rows...)
	view.Card = CardAddAgent
	return view
}
