package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	afmsdk "github.com/akopichin/afm/sdk"
)

// LiveCard is the pinned message that always shows the selected run.
type LiveCard struct {
	MessageID int64  `json:"message_id"`
	Digest    string `json:"digest"`
}

func viewDigest(v View) string {
	raw, _ := json.Marshal(v)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// refreshLiveCard edits the pinned card when the run changed, and sends a new one when there is none.
func (s *Service) refreshLiveCard(ctx context.Context, user int64) error {
	key := s.selected(user)
	if key == "" {
		return nil
	}
	view := s.homeView(ctx, key)
	digest := viewDigest(view)
	card := s.Store.Snapshot().LiveCards[user]
	if card.Digest == digest {
		return nil
	}
	if card.MessageID != 0 {
		err := s.editView(ctx, user, card.MessageID, view)
		if err == nil {
			return s.setLiveCard(user, LiveCard{MessageID: card.MessageID, Digest: digest})
		}
		if !refusedForGood(err) {
			return err
		}
	}
	err := s.sendLiveCard(ctx, user, view)
	if refusedForGood(err) {
		// Try again when the run changes, not on every sync.
		return s.setLiveCard(user, LiveCard{Digest: digest})
	}
	return err
}

func (s *Service) sendLiveCard(ctx context.Context, user int64, view View) error {
	view.Silent = true
	id, err := s.sendNewView(ctx, user, view)
	if err != nil || id == 0 {
		return err
	}
	old := s.Store.Snapshot().LiveCards[user]
	view.Silent = false
	if err := s.setLiveCard(user, LiveCard{MessageID: id, Digest: viewDigest(view)}); err != nil {
		return err
	}
	// The card works without the pin and next to its old copy, so neither failure matters.
	if old.MessageID != 0 {
		_ = s.Telegram.Delete(ctx, user, old.MessageID)
	}
	_ = s.Telegram.Pin(ctx, user, id)
	return nil
}

func (s *Service) setLiveCard(user int64, card LiveCard) error {
	return s.Store.Update(func(st *State) error { st.LiveCards[user] = card; return nil })
}

// forEachUser calls send for every user. A user Telegram refuses for good, such as one who
// blocked the bot, must not keep the others from their messages.
func (s *Service) forEachUser(send func(user int64) error) error {
	var allErr error
	for user := range s.Allowed {
		err := send(user)
		if refusedForGood(err) {
			log.Printf("Telegram message to a user: %v", err)
			continue
		}
		allErr = errors.Join(allErr, err)
	}
	return allErr
}

// notifyOnce delivers an event to every user once, also after a restart.
func (s *Service) notifyOnce(event string, send func(user int64) error) error {
	return s.forEachUser(func(user int64) error {
		seenKey := event + ":" + userIDString(user)
		if s.Store.Seen(seenKey) {
			return nil
		}
		err := send(user)
		if err != nil && !refusedForGood(err) {
			return err
		}
		return errors.Join(err, s.Store.Update(func(st *State) error { st.Seen[seenKey] = true; return nil }))
	})
}

// lostAfter is how long a run may be silent before the user hears about it.
const lostAfter = 30 * time.Second

// notifyLostRun covers a run whose process ended before the bot saw the result.
func (s *Service) notifyLostRun(ctx context.Context, key RunKey) error {
	b, ok := s.Store.Run(key)
	if !ok || !b.Offline || b.Completed || time.Since(b.LastSeenAt) < lostAfter || !s.Store.Seen("followed:"+string(key)) {
		return nil
	}
	text := "⚫ **" + runName(b.Label, key) + "**: связь потеряна. Запуск завершился или остановлен, итога бот не увидел"
	event := fmt.Sprintf("lost:%s:%s", key, b.LastSeenAt.UTC().Format(time.RFC3339Nano))
	return s.notifyOnce(event, func(user int64) error { return s.sendView(ctx, user, onePart(text)) })
}

// notifyRunEvents tells about failed stages and the end of a run. A run first seen after its end stays silent.
func (s *Service) notifyRunEvents(ctx context.Context, key RunKey, status afmsdk.RunStatus) error {
	followed := "followed:" + string(key)
	if !terminal(status) {
		if !s.Store.Seen(followed) {
			if err := s.Store.Update(func(st *State) error { st.Seen[followed] = true; return nil }); err != nil {
				return err
			}
		}
	} else if !s.Store.Seen(followed) {
		return nil
	}
	binding, _ := s.Store.Run(key)
	name := runName(binding.Label, key)
	for _, stage := range status.StageViews {
		if stage.Status != afmsdk.StageFailed && stage.Status != afmsdk.StageHookFailed {
			continue
		}
		text := fmt.Sprintf("🔴 **%s**: ошибка в стадии «%s»", name, stageName(stage))
		if stage.FailureReason != "" {
			text += "\n" + shortText(stage.FailureReason, 1000)
		}
		event := fmt.Sprintf("failed:%s:%s:%s", key, stage.ID, stage.UpdatedAt.UTC().Format(time.RFC3339Nano))
		if err := s.notifyOnce(event, func(user int64) error { return s.sendView(ctx, user, onePart(text)) }); err != nil {
			return err
		}
	}
	if !terminal(status) {
		return nil
	}
	var text string
	switch status.RunState {
	case afmsdk.RunStateFailed:
		text = "🔴 **" + name + "**: запуск завершился с ошибкой"
	case afmsdk.RunStateInterrupted:
		text = "⏹ **" + name + "**: запуск остановлен"
	default:
		text = "✅ **" + name + "**: запуск завершён"
	}
	event := "ended:" + string(key)
	if status.EndedAt != nil {
		event += ":" + status.EndedAt.UTC().Format(time.RFC3339Nano) // a resumed run ends again
	}
	return s.notifyOnce(event, func(user int64) error { return s.sendView(ctx, user, onePart(text)) })
}

// activeRun is the part of AFM's active-runs record that the bot needs.
type activeRun struct {
	SchemaVersion int    `json:"schema_version"`
	APIURL        string `json:"api_url"`
	RunID         string `json:"run_id"`
	Ready         bool   `json:"ready"`
}

// discoverRuns connects the dashboards that AFM lists in its active-runs directory.
func (s *Service) discoverRuns(ctx context.Context) error {
	if s.ActiveRunsDir == "" {
		return nil
	}
	files, err := filepath.Glob(filepath.Join(s.ActiveRunsDir, "*.json"))
	if err != nil {
		return err
	}
	slices.Sort(files)
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		var record activeRun
		if json.Unmarshal(raw, &record) != nil || record.SchemaVersion != 1 || !record.Ready {
			continue
		}
		port, ok := loopbackPort(record.APIURL)
		if !ok || s.connected(port, record.RunID) {
			continue
		}
		known := s.Store.Snapshot().Runs
		binding, err := s.Registry.Register(ctx, port)
		if err != nil {
			continue // a record left by a process that is gone
		}
		if _, exists := known[binding.Key]; exists || binding.Completed {
			continue
		}
		if err := s.announceRun(ctx, binding); err != nil {
			return err
		}
	}
	return nil
}

func loopbackPort(address string) (int, bool) {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "http" || !loopbackRemote(net.JoinHostPort(u.Hostname(), "0")) && u.Hostname() != "localhost" {
		return 0, false
	}
	port, err := strconv.Atoi(u.Port())
	return port, err == nil && port > 0 && port < 65536
}

func (s *Service) connected(port int, runID string) bool {
	for _, b := range s.Store.Snapshot().Runs {
		if b.DashboardPort == port && !b.Invalidated && !b.Offline && (runID == "" || b.OptionalAFMRunID == "" || b.OptionalAFMRunID == runID) {
			return true
		}
	}
	return false
}

// announceRun selects a new run for a user who follows nothing alive and offers it to the others.
func (s *Service) announceRun(ctx context.Context, b RunBinding) error {
	return s.forEachUser(func(user int64) error {
		// The stored state may predate a restart of the bot, so ask the run itself.
		_, status, err := s.Registry.Resolve(ctx, s.user(user).Selected, false)
		free := err != nil || terminal(status)
		text := "🔌 Подключён запуск **" + runName(b.Label, b.Key) + "**"
		view := onePart(text)
		if free && s.user(user).Composer == nil {
			if err := s.setUser(user, func(u *UserSession) { u.Selected, u.Recipients = b.Key, nil }); err != nil {
				return err
			}
		} else {
			view = onePart(text, []Button{btn("Выбрать", Intent{Kind: IntentSelectRun, RunKey: b.Key})})
		}
		view.Silent = true
		return s.sendView(ctx, user, view)
	})
}

var botCommands = []BotCommand{
	{"status", "Что сейчас происходит в запуске"},
	{"inbox", "Что ждёт вашего решения"},
	{"runs", "Список запусков, выбрать другой"},
	{"agents", "Агенты запуска, написать им"},
	{"connect", "Подключить dashboard по порту: /connect 9876"},
	{"cancel", "Отменить ввод текста"},
	{"help", "Как пользоваться ботом"},
}

func helpText() string {
	lines := []string{"**Команды**"}
	for _, c := range botCommands {
		lines = append(lines, "/"+c.Command+" — "+c.Description)
	}
	return strings.Join(append(lines, "",
		"**Ответить** можно реплаем на вопрос или сообщение агента: текст уйдёт туда. Реплай на план станет правкой, её нужно подтвердить.",
		"",
		"**Реакции на ваши сообщения:** 👀 получил, 👍 принято AFM, 👎 не доставлено."), "\n")
}

func (s *Service) publishCommands(ctx context.Context) error {
	if s.commandsPublished {
		return nil
	}
	if err := s.Telegram.SetCommands(ctx, botCommands); err != nil {
		return err
	}
	s.commandsPublished = true
	return nil
}
