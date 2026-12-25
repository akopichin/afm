package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type telegramCall struct {
	Method string
	Body   map[string]any
	Raw    string
}

func (c telegramCall) text() string { return fmt.Sprint(c.Body["text"]) }

// fakeTelegram numbers the messages like Telegram does and can refuse a method.
type fakeTelegram struct {
	mu     sync.Mutex
	calls  []telegramCall
	nextID int64
	refuse map[string]string
}

func newFakeTelegram(t *testing.T, s *Service) *fakeTelegram {
	t.Helper()
	f := &fakeTelegram{nextID: 100, refuse: map[string]string{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		call := telegramCall{Method: r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]}
		if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
			r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
			_ = r.ParseMultipartForm(1 << 20)
			call.Body = map[string]any{}
			for name, values := range r.MultipartForm.Value {
				call.Body[name] = values[0]
			}
			call.Raw = fmt.Sprint(r.MultipartForm.File["document"][0].Size)
		} else {
			_ = json.NewDecoder(r.Body).Decode(&call.Body)
		}
		f.calls = append(f.calls, call)
		if reason := f.refuse[call.Method]; reason != "" {
			w.WriteHeader(400)
			_, _ = fmt.Fprintf(w, `{"ok":false,"error_code":400,"description":%q}`, reason)
			return
		}
		if strings.HasPrefix(call.Method, "send") {
			f.nextID++
			_, _ = fmt.Fprintf(w, `{"ok":true,"result":{"message_id":%d}}`, f.nextID)
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
	}))
	t.Cleanup(srv.Close)
	s.Telegram.base = srv.URL
	return f
}

func (f *fakeTelegram) take() []telegramCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	calls := f.calls
	f.calls = nil
	return calls
}

func only(calls []telegramCall, method string) []telegramCall {
	var out []telegramCall
	for _, c := range calls {
		if c.Method == method {
			out = append(out, c)
		}
	}
	return out
}

// button finds callback data by label in the keyboard of a call.
func (c telegramCall) button(t *testing.T, label string) string {
	t.Helper()
	markup := c.Body["reply_markup"]
	if raw, ok := markup.(string); ok {
		_ = json.Unmarshal([]byte(raw), &markup)
	}
	keyboard, _ := markup.(map[string]any)
	rows, _ := keyboard["inline_keyboard"].([]any)
	for _, row := range rows {
		for _, b := range row.([]any) {
			button := b.(map[string]any)
			if strings.Contains(fmt.Sprint(button["text"]), label) {
				return fmt.Sprint(button["callback_data"])
			}
		}
	}
	t.Fatalf("no button %q in %v", label, c.Body["reply_markup"])
	return ""
}

func user17() (TelegramUser, TelegramChat) {
	return TelegramUser{ID: 17}, TelegramChat{ID: 17, Type: "private"}
}

func press(t *testing.T, s *Service, update, card int64, data string) {
	t.Helper()
	from, chat := user17()
	err := s.HandleUpdate(context.Background(), TelegramUpdate{UpdateID: update, Callback: &TelegramCallback{ID: "cb", From: from, Message: &TelegramMessage{MessageID: card, Chat: chat}, Data: data}})
	if err != nil {
		t.Fatal(err)
	}
}

func write(t *testing.T, s *Service, update, id, replyTo int64, text string) {
	t.Helper()
	from, chat := user17()
	m := &TelegramMessage{MessageID: id, From: from, Chat: chat, Text: text}
	if replyTo != 0 {
		m.ReplyTo = &TelegramMessage{MessageID: replyTo}
	}
	if err := s.HandleUpdate(context.Background(), TelegramUpdate{UpdateID: update, Message: m}); err != nil {
		t.Fatal(err)
	}
}

func reactions(calls []telegramCall) string {
	var out []string
	for _, c := range only(calls, "setMessageReaction") {
		list := c.Body["reaction"].([]any)
		out = append(out, fmt.Sprint(list[0].(map[string]any)["emoji"]))
	}
	return strings.Join(out, "")
}

func TestToHTML(t *testing.T) {
	for in, want := range map[string]string{
		"## Итог\n- a < b":            "<b>Итог</b>\n• a &lt; b",
		"**Да** и `x<y`":              "<b>Да</b> и <code>x&lt;y</code>",
		"```go\nif a < b {}\n```\nok": "<pre>if a &lt; b {}</pre>\nok",
		"```\nнет конца **":           "<pre>нет конца **</pre>",
		"[a](https://x.y/?q=1&z=2)":   `<a href="https://x.y/?q=1&amp;z=2">a</a>`,
		"**`foo.go`** готов":          "<b><code>foo.go</code></b> готов",
		"2 ** 3 и __init__":           "2 ** 3 и __init__",
	} {
		if got := toHTML(in); got != want {
			t.Errorf("%q\n got %q\nwant %q", in, got, want)
		}
	}
}

func TestSplitMarkdownReopensCodeAndKeepsLines(t *testing.T) {
	source := "start\n```\n" + strings.Repeat("line 😀\n", 1200) + "```\nend"
	parts := splitMarkdown(source, telegramTextLimit)
	lines := 0
	for _, part := range parts {
		if textUnits(part) > telegramTextLimit || endsInCode(part) {
			t.Fatalf("bad part: %d units, open code %t", textUnits(part), endsInCode(part))
		}
		lines += strings.Count(part, "line 😀")
	}
	if len(parts) < 2 || lines != 1200 {
		t.Fatalf("parts=%d lines=%d", len(parts), lines)
	}
}

func TestMarkupTelegramCannotParseGoesOutAsText(t *testing.T) {
	_, srv, port := newAFMFixture(t)
	defer srv.Close()
	service, _, _ := testService(t, port)
	attempts := []map[string]any{}
	tg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		attempts = append(attempts, body)
		if body["parse_mode"] != nil {
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"ok":false,"description":"Bad Request: can't parse entities: x"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":5}}`))
	}))
	defer tg.Close()
	service.Telegram.base = tg.URL
	id, err := service.Telegram.Send(context.Background(), 17, OutMessage{Text: "**a**", Markdown: true})
	if err != nil || id != 5 || len(attempts) != 2 || attempts[1]["text"] != "**a**" {
		t.Fatalf("id=%d err=%v attempts=%v", id, err, attempts)
	}
}

func TestReplyToQuestionAnswersItAndMarksTheCard(t *testing.T) {
	f, srv, port := newAFMFixture(t)
	defer srv.Close()
	service, _, _ := testService(t, port)
	tg := newFakeTelegram(t, service)
	if err := service.showQuestion(context.Background(), 17, service.selected(17), "impl"); err != nil {
		t.Fatal(err)
	}
	tg.take()
	write(t, service, 1, 50, 101, "мой вариант")
	f.mu.Lock()
	bodies := f.answerBodies
	f.mu.Unlock()
	if len(bodies) != 1 || bodies[0]["answer"] != "мой вариант" || fmt.Sprint(bodies[0]["from_options"]) != "false" {
		t.Fatalf("answers %v", bodies)
	}
	calls := tg.take()
	if got := reactions(calls); got != "👀👍" {
		t.Fatalf("reactions %q", got)
	}
	marks := only(calls, "editMessageReplyMarkup")
	if len(marks) != 1 || marks[0].Body["message_id"] != float64(101) {
		t.Fatalf("marks %v", marks)
	}
	marks[0].button(t, "✅ мой вариант")
	if len(only(calls, "sendMessage")) != 0 {
		t.Fatalf("an accepted answer needs no message: %v", calls)
	}
	write(t, service, 2, 51, 101, "ещё раз")
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.answerBodies) != 1 {
		t.Fatal("a closed question was answered twice")
	}
}

func TestOptionButtonShowsItsTextAndLeavesTheChoice(t *testing.T) {
	f, srv, port := newAFMFixture(t)
	defer srv.Close()
	f.options = []string{"Merge", "PR"}
	service, _, _ := testService(t, port)
	tg := newFakeTelegram(t, service)
	if err := service.showQuestion(context.Background(), 17, service.selected(17), "impl"); err != nil {
		t.Fatal(err)
	}
	card := only(tg.take(), "sendMessage")[0]
	press(t, service, 1, 101, card.button(t, "Merge"))
	calls := tg.take()
	marks := only(calls, "editMessageReplyMarkup")
	if len(marks) != 1 {
		t.Fatalf("marks %v", calls)
	}
	marks[0].button(t, "✅ Merge")
	if toast := only(calls, "answerCallbackQuery")[0].text(); toast != "Ответ принят AFM" {
		t.Fatalf("toast %q", toast)
	}
}

func TestQuestionAnsweredInDashboardIsMarkedInTelegram(t *testing.T) {
	f, srv, port := newAFMFixture(t)
	defer srv.Close()
	service, _, _ := testService(t, port)
	tg := newFakeTelegram(t, service)
	if err := service.showQuestion(context.Background(), 17, service.selected(17), "impl"); err != nil {
		t.Fatal(err)
	}
	tg.take()
	f.mu.Lock()
	f.dialogEntries = []map[string]any{{"id": "q-1", "phase": "execute", "question": "Pick one", "options": []string{"A", "B"}, "allow_custom": true, "answer": "B"}}
	f.mu.Unlock()
	for range 2 {
		if err := service.SyncRun(context.Background(), service.selected(17)); err != nil {
			t.Fatal(err)
		}
	}
	marks := only(tg.take(), "editMessageReplyMarkup")
	if len(marks) != 1 {
		t.Fatalf("marks %v", marks)
	}
	marks[0].button(t, "✅ B")
}

func TestReplyToAgentGoesToItsThread(t *testing.T) {
	f, srv, port := newAFMFixture(t)
	defer srv.Close()
	service, _, _ := testService(t, port)
	tg := newFakeTelegram(t, service)
	if err := service.SyncRun(context.Background(), service.selected(17)); err != nil {
		t.Fatal(err)
	}
	var agentMessage int64
	for key, ref := range service.Store.Snapshot().Messages {
		if ref.Card == CardMessage {
			_, _ = fmt.Sscanf(key, "17:%d", &agentMessage)
		}
	}
	tg.take()
	write(t, service, 1, 50, agentMessage, "спасибо")
	f.mu.Lock()
	bodies := f.sendBodies
	f.mu.Unlock()
	if len(bodies) != 1 || bodies[0]["in_reply_to"] != "m-reply" || bodies[0]["kind"] != "reply" || fmt.Sprint(bodies[0]["recipient_ids"]) != "[a2]" {
		t.Fatalf("sent %v", bodies)
	}
	calls := tg.take()
	if reactions(calls) != "👀👍" || len(only(calls, "sendMessage")) != 0 {
		t.Fatalf("receipt %v", calls)
	}
}

func TestRejectedMessageGetsThumbsDownAndTheReason(t *testing.T) {
	f, srv, port := newAFMFixture(t)
	defer srv.Close()
	f.sendCodes = []int{422}
	service, _, _ := testService(t, port)
	tg := newFakeTelegram(t, service)
	key := service.selected(17)
	if err := service.setUser(17, func(u *UserSession) {
		u.Composer = &ComposerContext{Mode: "message", RunKey: key, RecipientIDs: []string{"a2"}}
	}); err != nil {
		t.Fatal(err)
	}
	write(t, service, 1, 50, 0, "привет")
	calls := tg.take()
	if got := reactions(calls); got != "👀👎" {
		t.Fatalf("reactions %q", got)
	}
	if sent := only(calls, "sendMessage"); len(sent) != 1 || !strings.Contains(sent[0].text(), "Не доставлено") {
		t.Fatalf("receipt %v", sent)
	}
}

func TestNavigationEditsItsOwnCardOnly(t *testing.T) {
	_, srv, port := newAFMFixture(t)
	defer srv.Close()
	service, _, _ := testService(t, port)
	tg := newFakeTelegram(t, service)
	if err := service.showInbox(context.Background(), 17); err != nil {
		t.Fatal(err)
	}
	inbox := only(tg.take(), "sendMessage")[0]
	press(t, service, 1, 101, inbox.button(t, "Все беседы"))
	calls := tg.take()
	if len(only(calls, "editMessageText")) != 1 || len(only(calls, "sendMessage")) != 0 {
		t.Fatalf("a filter must update the card: %v", calls)
	}
	// The question behind an inbox item is another card, so the inbox stays.
	press(t, service, 2, 101, inbox.button(t, "Pick one"))
	calls = tg.take()
	if len(only(calls, "editMessageText")) != 0 || len(only(calls, "sendMessage")) != 1 {
		t.Fatalf("a question must be a new message: %v", calls)
	}
	press(t, service, 3, 101, inbox.button(t, "Закрыть"))
	if len(only(tg.take(), "deleteMessage")) != 1 {
		t.Fatal("close did not delete the card")
	}
}

func TestExpiredButtonPressDoesNotBlockUpdates(t *testing.T) {
	_, srv, port := newAFMFixture(t)
	defer srv.Close()
	service, _, _ := testService(t, port)
	tg := newFakeTelegram(t, service)
	tg.refuse["answerCallbackQuery"] = "Bad Request: query is too old"
	press(t, service, 1, 101, "unknown")
	if sent := only(tg.take(), "sendMessage"); len(sent) != 1 || !strings.Contains(sent[0].text(), "устарела") {
		t.Fatalf("sent %v", sent)
	}
}

func TestLiveCardIsPinnedOnceAndFollowsTheRun(t *testing.T) {
	f, srv, port := newAFMFixture(t)
	defer srv.Close()
	service, _, _ := testService(t, port)
	tg := newFakeTelegram(t, service)
	ctx := context.Background()
	refresh := func() []telegramCall {
		t.Helper()
		if err := service.refreshLiveCard(ctx, 17); err != nil {
			t.Fatal(err)
		}
		return tg.take()
	}
	first := refresh()
	if len(only(first, "sendMessage")) != 1 || len(only(first, "pinChatMessage")) != 1 || only(first, "sendMessage")[0].Body["disable_notification"] == nil {
		t.Fatalf("first card %v", first)
	}
	if text := only(first, "sendMessage")[0].text(); !strings.Contains(text, "🟡 Implementation · ждёт одобрения") {
		t.Fatal(text)
	}
	if calls := refresh(); len(calls) != 0 {
		t.Fatalf("an unchanged run touched the card: %v", calls)
	}
	f.mu.Lock()
	f.stageStatus = "running"
	f.mu.Unlock()
	edits := only(refresh(), "editMessageText")
	if len(edits) != 1 || !strings.Contains(edits[0].text(), "🟢 Implementation · работает") {
		t.Fatalf("edits %v", edits)
	}
	srv.Close()
	edits = only(refresh(), "editMessageText")
	if len(edits) != 1 || !strings.Contains(edits[0].text(), "Implementation") || !strings.Contains(edits[0].text(), "Нет связи") {
		t.Fatalf("offline card lost the stages: %v", edits)
	}
	// The user deleted the card: a new one replaces it.
	tg.refuse["editMessageText"] = "Bad Request: message to edit not found"
	if err := service.Store.Update(func(st *State) error { st.LiveCards[17] = LiveCard{MessageID: 101, Digest: "old"}; return nil }); err != nil {
		t.Fatal(err)
	}
	if calls := refresh(); len(only(calls, "sendMessage")) != 1 || len(only(calls, "pinChatMessage")) != 1 {
		t.Fatalf("deleted card was not replaced: %v", calls)
	}
}

func TestPlanWaitingForApprovalIsSentOnceAndLongPlanIsAFile(t *testing.T) {
	f, srv, port := newAFMFixture(t)
	defer srv.Close()
	f.plan = "# Plan\n" + strings.Repeat("complete plan line\n", 600)
	f.dialogEntries = []map[string]any{}
	service, _, _ := testService(t, port)
	tg := newFakeTelegram(t, service)
	for range 2 {
		if err := service.SyncRun(context.Background(), service.selected(17)); err != nil {
			t.Fatal(err)
		}
	}
	docs := only(tg.take(), "sendDocument")
	if len(docs) != 1 || docs[0].Raw != fmt.Sprint(len(f.plan)) {
		t.Fatalf("documents %v", docs)
	}
	press(t, service, 1, 101, docs[0].button(t, "Одобрить план"))
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.approvalPosts != 1 {
		t.Fatalf("approvals %d", f.approvalPosts)
	}
}

func TestReplyToPlanBecomesARevisionThatNeedsConfirmation(t *testing.T) {
	f, srv, port := newAFMFixture(t)
	defer srv.Close()
	service, _, _ := testService(t, port)
	tg := newFakeTelegram(t, service)
	if err := service.showPlan(context.Background(), 17, service.selected(17), "impl", "", false); err != nil {
		t.Fatal(err)
	}
	tg.take()
	write(t, service, 1, 50, 101, "Добавь тесты")
	f.mu.Lock()
	early := f.revisePosts
	f.mu.Unlock()
	draft := only(tg.take(), "sendMessage")[0]
	if early != 0 || !strings.Contains(draft.text(), "Добавь тесты") {
		t.Fatalf("revisions before confirmation %d, draft %q", early, draft.text())
	}
	press(t, service, 2, 102, draft.button(t, "Подтвердить правку"))
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.revisePosts != 1 {
		t.Fatalf("revisions %d", f.revisePosts)
	}
}

func TestDiscoveryConnectsARunFromTheActiveRunsDirectory(t *testing.T) {
	_, srv, port := newAFMFixture(t)
	defer srv.Close()
	store, err := OpenStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	service := NewService(NewRegistry(store), NewTelegramTransport("t"), map[int64]bool{17: true})
	service.ActiveRunsDir = t.TempDir()
	tg := newFakeTelegram(t, service)
	records := map[string]string{
		"live.json":   fmt.Sprintf(`{"schema_version":1,"ready":true,"api_url":"http://127.0.0.1:%d"}`, port),
		"broken.json": `{`,
		"remote.json": `{"schema_version":1,"ready":true,"api_url":"http://10.0.0.1:80"}`,
		"start.json":  `{"schema_version":1,"api_url":""}`,
	}
	for name, body := range records {
		if err := os.WriteFile(filepath.Join(service.ActiveRunsDir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := service.discoverRuns(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if runs := store.Snapshot().Runs; len(runs) != 1 || service.user(17).Selected == "" {
		t.Fatalf("runs %v", runs)
	}
	if sent := only(tg.take(), "sendMessage"); len(sent) != 1 || !strings.Contains(sent[0].text(), "demo") {
		t.Fatalf("announcements %v", sent)
	}
}

func TestCommandMenuIsPublishedOnce(t *testing.T) {
	_, srv, port := newAFMFixture(t)
	defer srv.Close()
	service, _, _ := testService(t, port)
	tg := newFakeTelegram(t, service)
	for range 2 {
		if err := service.publishCommands(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if calls := only(tg.take(), "setMyCommands"); len(calls) != 1 {
		t.Fatalf("menu %v", calls)
	}
	for _, c := range botCommands {
		if err := service.command(context.Background(), 17, "/"+c.Command); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range tg.take() {
		if strings.Contains(c.text(), "Неизвестная команда") {
			t.Fatal("the menu offers a command the bot does not know")
		}
	}
}
