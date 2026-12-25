package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"time"
	"unicode/utf8"
)

// Kinds of cards. A button updates its own message only when the new view is the same kind of card.
const (
	CardHome     = "home"
	CardRuns     = "runs"
	CardInbox    = "inbox"
	CardRoster   = "roster"
	CardAddAgent = "add_agent"
	CardQuestion = "question"
	CardPlan     = "plan"
	CardComposer = "composer"
	CardMessage  = "message"
)

const (
	reactionSeen     = "👀"
	reactionAccepted = "👍"
	reactionFailed   = "👎"
)

// kindDiscussion is a message to the discussion of a stage, not to an agent's own thread.
const kindDiscussion = "discussion"

// maxMessageRefs bounds how many sent messages the bot remembers.
const maxMessageRefs = 2000

// maxToast is the longest text Telegram shows as a pop-up after a button press.
const maxToast = 200

// MessageRef remembers what a sent message holds: which card it is and where a reply to it goes.
type MessageRef struct {
	Card   string    `json:"card,omitempty"`
	Reply  Intent    `json:"reply"`
	Closed bool      `json:"closed,omitempty"`
	SentAt time.Time `json:"sent_at"`
}

func messageKey(user, messageID int64) string {
	return strconv.FormatInt(user, 10) + ":" + strconv.FormatInt(messageID, 10)
}

func (s *Service) messageRef(user, messageID int64) (MessageRef, bool) {
	var ref MessageRef
	var ok bool
	s.Store.View(func(st *State) { ref, ok = st.Messages[messageKey(user, messageID)] })
	return ref, ok
}

func (s *Service) rememberMessage(user, messageID int64, card string, reply Intent) error {
	if messageID == 0 || card == "" && reply.Kind == "" {
		return nil
	}
	return s.Store.Update(func(st *State) error {
		st.Messages[messageKey(user, messageID)] = MessageRef{Card: card, Reply: reply, SentAt: time.Now().UTC()}
		for len(st.Messages) > maxMessageRefs {
			oldest := ""
			for key, ref := range st.Messages {
				if oldest == "" || ref.SentAt.Before(st.Messages[oldest].SentAt) {
					oldest = key
				}
			}
			delete(st.Messages, oldest)
		}
		return nil
	})
}

// inbound is the Telegram update being handled: a text message or a press on a card's button.
type inbound struct {
	textMessageID int64
	cardMessageID int64
	isCallback    bool
	toast         string
}

type inboundKey struct{}

func withInbound(ctx context.Context, in *inbound) context.Context {
	return context.WithValue(ctx, inboundKey{}, in)
}

func inboundFrom(ctx context.Context) *inbound {
	if in, ok := ctx.Value(inboundKey{}).(*inbound); ok {
		return in
	}
	return &inbound{}
}

// notice answers a button press with a pop-up and everything else with a message.
func (s *Service) notice(ctx context.Context, user int64, text string) error {
	in := inboundFrom(ctx)
	if in.isCallback && in.toast == "" && utf8.RuneCountInString(text) <= maxToast {
		in.toast = text
		return nil
	}
	return s.sendText(ctx, user, text)
}

// rejected tells that the user's text went nowhere.
func (s *Service) rejected(ctx context.Context, user int64, text string) error {
	if in := inboundFrom(ctx); in.textMessageID != 0 {
		_ = s.Telegram.React(ctx, user, in.textMessageID, reactionFailed)
	}
	return s.sendText(ctx, user, text)
}

// succeeded marks a finished action where the user made it: a reaction on their text or a mark on the pressed card.
func (s *Service) succeeded(ctx context.Context, user int64, mark, text string) error {
	in := inboundFrom(ctx)
	if in.textMessageID != 0 && s.Telegram.React(ctx, user, in.textMessageID, reactionAccepted) == nil {
		return nil
	}
	if in.cardMessageID != 0 && s.closeCard(ctx, user, in.cardMessageID, mark) == nil {
		in.toast = text
		return nil
	}
	return s.sendText(ctx, user, text)
}

// closeCard replaces the buttons of a message with one mark that shows the outcome.
func (s *Service) closeCard(ctx context.Context, user, messageID int64, mark string) error {
	rows, err := s.telegramButtons(user, [][]Button{{btn(shortLabel(mark, 48), Intent{Kind: IntentDone})}})
	if err != nil {
		return err
	}
	if err := s.Telegram.EditButtons(ctx, user, messageID, rows); err != nil {
		return err
	}
	return s.Store.Update(func(st *State) error {
		key := messageKey(user, messageID)
		if ref, ok := st.Messages[key]; ok {
			ref.Closed = true
			st.Messages[key] = ref
		}
		return nil
	})
}

// closeQuestion marks every card of an answered question, also when the answer came from the dashboard.
func (s *Service) closeQuestion(ctx context.Context, key RunKey, stageID, phase, questionID, digest, answer string) error {
	type card struct{ user, messageID int64 }
	var cards []card
	s.Store.View(func(st *State) {
		for refKey, ref := range st.Messages {
			q := ref.Reply
			if ref.Closed || ref.Card != CardQuestion || q.RunKey != key || q.StageID != stageID || q.QuestionPhase != phase || q.QuestionID != questionID || q.QuestionDigest != digest {
				continue
			}
			var c card
			if _, err := fmt.Sscanf(refKey, "%d:%d", &c.user, &c.messageID); err == nil && s.Allowed[c.user] {
				cards = append(cards, c)
			}
		}
	})
	var allErr error
	for _, c := range cards {
		err := s.closeCard(ctx, c.user, c.messageID, "✅ "+answer)
		if refusedForGood(err) {
			// The message is gone or too old to edit: there is nothing left to mark.
			err = s.Store.Update(func(st *State) error { delete(st.Messages, messageKey(c.user, c.messageID)); return nil })
		}
		allErr = errors.Join(allErr, err)
	}
	return allErr
}

// oneShot reports a button that changes AFM or a selection, so a second press must not repeat it.
func oneShot(kind IntentKind) bool {
	switch kind {
	case IntentAnswerQuestion, IntentApprovePlan, IntentConfirmRevision, IntentPause, IntentContinue, IntentResetLimit, IntentConfirmAddAgent, IntentToggleRecipient:
		return true
	}
	return false
}

// callbackID is stable for navigation buttons, so a card drawn again and again adds no records.
func callbackID(user int64, in Intent) (string, error) {
	if oneShot(in.Kind) {
		return randomID()
	}
	raw, err := json.Marshal(struct {
		User   int64
		Intent Intent
	}{user, in})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:16]), nil
}

func (s *Service) telegramButtons(user int64, rows [][]Button) ([][]TelegramButton, error) {
	out := make([][]TelegramButton, 0, len(rows))
	records := map[string]CallbackRecord{}
	for _, row := range rows {
		buttons := make([]TelegramButton, 0, len(row))
		for _, b := range row {
			id, err := callbackID(user, b.Intent)
			if err != nil {
				return nil, err
			}
			records[id] = CallbackRecord{UserID: user, Intent: b.Intent, CreatedAt: time.Now().UTC()}
			buttons = append(buttons, TelegramButton{Text: b.Label, CallbackData: id})
		}
		out = append(out, buttons)
	}
	if len(records) == 0 {
		return out, nil
	}
	return out, s.Store.Update(func(st *State) error {
		for id, record := range records {
			st.Callbacks[id] = record
		}
		return nil
	})
}

func (s *Service) sendText(ctx context.Context, user int64, message string) error {
	if message == "" {
		message = " "
	}
	for message != "" {
		part, rest := textPrefix(message, telegramTextLimit)
		if _, err := s.Telegram.Send(ctx, user, OutMessage{Text: part}); err != nil {
			return err
		}
		message = rest
	}
	return nil
}

func (s *Service) sendView(ctx context.Context, user int64, v View) error {
	if card := inboundFrom(ctx).cardMessageID; card != 0 && len(v.Parts) == 1 && v.Parts[0].Document == nil {
		if ref, ok := s.messageRef(user, card); ok && v.Card != "" && ref.Card == v.Card {
			err := s.editView(ctx, user, card, v)
			if !refusedForGood(err) {
				return err
			}
			log.Printf("Telegram edit: %v; sending a new message", err)
		}
	}
	_, err := s.sendNewView(ctx, user, v)
	return err
}

func (s *Service) editView(ctx context.Context, user, messageID int64, v View) error {
	rows, err := s.telegramButtons(user, v.Parts[0].Buttons)
	if err != nil {
		return err
	}
	if err := s.Telegram.Edit(ctx, user, messageID, OutMessage{Text: v.Parts[0].Text, Markdown: true, Buttons: rows}); err != nil {
		return err
	}
	return s.rememberMessage(user, messageID, v.Card, v.Reply)
}

// sendNewView returns the ID of the last sent part, the one that carries the actions.
func (s *Service) sendNewView(ctx context.Context, user int64, v View) (int64, error) {
	var last int64
	for _, part := range v.Parts {
		rows, err := s.telegramButtons(user, part.Buttons)
		if err != nil {
			return 0, err
		}
		id, err := s.Telegram.Send(ctx, user, OutMessage{Text: part.Text, Markdown: true, Buttons: rows, Document: part.Document, Silent: v.Silent})
		if err != nil {
			return 0, err
		}
		if err := s.rememberMessage(user, id, v.Card, v.Reply); err != nil {
			return 0, err
		}
		last = id
	}
	return last, nil
}

// handleReply sends a Telegram reply to the question, agent or plan behind the message it answers.
// It reports false when the text belongs to the input that is open now.
func (s *Service) handleReply(ctx context.Context, user, repliedTo int64, text string) (bool, error) {
	ref, ok := s.messageRef(user, repliedTo)
	if ref.Closed {
		return true, s.rejected(ctx, user, "На это уже ответили. Текст не отправлен")
	}
	if ref.Card == CardComposer || ref.Card == CardAddAgent {
		return false, nil
	}
	if !ok || ref.Reply.Kind == "" {
		return true, s.rejected(ctx, user, "На это сообщение ответить нельзя, текст не отправлен. Ответьте на вопрос или сообщение агента либо выберите получателей: /agents")
	}
	in := ref.Reply
	comp := ComposerContext{RunKey: in.RunKey, StageID: in.StageID}
	switch in.Kind {
	case IntentCustomAnswer:
		comp.Mode, comp.QuestionPhase, comp.QuestionID, comp.QuestionDigest, comp.StageUpdatedAt = modeQuestion, in.QuestionPhase, in.QuestionID, in.QuestionDigest, in.StageUpdatedAt
	case IntentRevisePlan:
		comp.Mode, comp.QuestionDigest, comp.StageUpdatedAt, comp.MessageKind = "revision", in.PlanDigest, in.StageUpdatedAt, in.ExpectedStatus
	default:
		comp.Mode, comp.ThreadID, comp.InReplyTo, comp.RecipientIDs = "message", in.ThreadID, in.InReplyTo, in.RecipientIDs
		if in.Kind == IntentReply {
			comp.MessageKind = "reply"
		} else {
			comp.MessageKind = kindDiscussion
		}
	}
	if err := s.switchRun(ctx, user, in.RunKey); err != nil {
		if errors.Is(err, ErrStaleRun) {
			return true, s.rejected(ctx, user, "Этот запуск уже заменён другим. Текст не отправлен")
		}
		return true, err
	}
	if err := s.replaceComposer(ctx, user, &comp); err != nil {
		return true, err
	}
	return true, s.handleComposerText(ctx, user, comp, text)
}
