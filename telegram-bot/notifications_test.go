package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// refuseUser makes Telegram answer 403 for one user, as it does after they block the bot.
func refuseUser(t *testing.T, s *Service, blocked int64) *[]string {
	t.Helper()
	var delivered []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := new(strings.Builder)
		buf := make([]byte, 1<<16)
		for {
			n, err := r.Body.Read(buf)
			raw.Write(buf[:n])
			if err != nil {
				break
			}
		}
		if strings.Contains(raw.String(), fmt.Sprintf(`"chat_id":%d`, blocked)) {
			w.WriteHeader(403)
			_, _ = w.Write([]byte(`{"ok":false,"description":"Forbidden: bot was blocked by the user"}`))
			return
		}
		delivered = append(delivered, raw.String())
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":7}}`))
	}))
	t.Cleanup(srv.Close)
	s.Telegram.base = srv.URL
	return &delivered
}

func TestBlockedUserDoesNotKeepOthersFromQuestions(t *testing.T) {
	_, srv, port := newAFMFixture(t)
	defer srv.Close()
	service, _, _ := testService(t, port)
	service.Allowed[18] = true
	delivered := refuseUser(t, service, 18)
	if err := service.SyncRun(context.Background(), service.selected(17)); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(*delivered, "\n"); !strings.Contains(got, "Pick one") || !strings.Contains(got, "complete plan") {
		t.Fatalf("delivered %s", got)
	}
	from, chat := TelegramUser{ID: 18}, TelegramChat{ID: 18, Type: "private"}
	if err := service.HandleUpdate(context.Background(), TelegramUpdate{UpdateID: 9, Message: &TelegramMessage{MessageID: 1, From: from, Chat: chat, Text: "/help"}}); err != nil {
		t.Fatalf("a blocked user holds up the updates: %v", err)
	}
}

func TestReusedQuestionIDKeepsTheNewCardOpen(t *testing.T) {
	f, srv, port := newAFMFixture(t)
	defer srv.Close()
	question := func(answer any) map[string]any {
		q := map[string]any{"id": "q-1", "phase": "execute", "question": "Merge?", "options": []string{"A"}, "allow_custom": true}
		if answer != nil {
			q["answer"] = answer
		}
		return q
	}
	f.dialogEntries = []map[string]any{question("A"), question(nil)}
	service, _, _ := testService(t, port)
	tg := newFakeTelegram(t, service)
	if err := service.SyncRun(context.Background(), service.selected(17)); err != nil {
		t.Fatal(err)
	}
	if marks := only(tg.take(), "editMessageReplyMarkup"); len(marks) != 0 {
		t.Fatalf("an open question was closed with an old answer: %v", marks)
	}
}

func TestReplyToANoticeDoesNotAnswerTheOpenQuestion(t *testing.T) {
	f, srv, port := newAFMFixture(t)
	defer srv.Close()
	service, _, _ := testService(t, port)
	tg := newFakeTelegram(t, service)
	key := service.selected(17)
	if err := service.showQuestion(context.Background(), 17, key, "impl"); err != nil {
		t.Fatal(err)
	}
	press(t, service, 1, 101, only(tg.take(), "sendMessage")[0].button(t, "Свой ответ"))
	tg.take()
	write(t, service, 2, 50, 999, "почему упало?")
	calls := tg.take()
	f.mu.Lock()
	posts := f.answerPosts
	f.mu.Unlock()
	if posts != 0 || reactions(calls) != "👀👎" {
		t.Fatalf("posts=%d calls=%v", posts, calls)
	}
	// The card that asks for the text is the right place to reply to.
	write(t, service, 3, 51, 102, "ответ")
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.answerPosts != 1 {
		t.Fatalf("answers %d", f.answerPosts)
	}
}

func TestDiscussionReplyWithMentionStaysInTheDiscussion(t *testing.T) {
	f, srv, port := newAFMFixture(t)
	defer srv.Close()
	service, _, _ := testService(t, port)
	newFakeTelegram(t, service)
	if err := service.rememberMessage(17, 70, CardMessage, Intent{Kind: IntentCompose, RunKey: service.selected(17), StageID: "impl"}); err != nil {
		t.Fatal(err)
	}
	write(t, service, 1, 50, 70, "@two посмотри")
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.discussionPosts) != 1 || len(f.sendBodies) != 0 || fmt.Sprint(f.discussionPosts[0]["mentions"]) != "[a2]" {
		t.Fatalf("discussion %v, mesh %v", f.discussionPosts, f.sendBodies)
	}
}

func TestAnsweringAQuestionKeepsAnotherDraft(t *testing.T) {
	_, srv, port := newAFMFixture(t)
	defer srv.Close()
	service, _, _ := testService(t, port)
	tg := newFakeTelegram(t, service)
	key := service.selected(17)
	if err := service.setUser(17, func(u *UserSession) {
		u.Composer = &ComposerContext{Mode: "revision_confirm", RunKey: key, StageID: "impl", Draft: "правка"}
	}); err != nil {
		t.Fatal(err)
	}
	if err := service.showQuestion(context.Background(), 17, key, "impl"); err != nil {
		t.Fatal(err)
	}
	press(t, service, 1, 101, only(tg.take(), "sendMessage")[0].button(t, "A"))
	if comp := service.user(17).Composer; comp == nil || comp.Draft != "правка" {
		t.Fatalf("composer %+v", comp)
	}
}

func TestApprovedPlanIsNotReportedAsFailedWhenTheLiveCardFails(t *testing.T) {
	_, srv, port := newAFMFixture(t)
	defer srv.Close()
	service, _, _ := testService(t, port)
	tg := newFakeTelegram(t, service)
	key := service.selected(17)
	if err := service.showPlan(context.Background(), 17, key, "impl", "", false); err != nil {
		t.Fatal(err)
	}
	plan := only(tg.take(), "sendMessage")[0]
	tg.refuse["sendMessage"] = "Too Many Requests"
	press(t, service, 1, 101, plan.button(t, "Одобрить план"))
	if toast := only(tg.take(), "answerCallbackQuery")[0].text(); toast != "План одобрен" {
		t.Fatalf("toast %q", toast)
	}
}

func TestReplyToAnOutdatedPlanSaysThatItChanged(t *testing.T) {
	f, srv, port := newAFMFixture(t)
	defer srv.Close()
	service, _, _ := testService(t, port)
	tg := newFakeTelegram(t, service)
	if err := service.showPlan(context.Background(), 17, service.selected(17), "impl", "", false); err != nil {
		t.Fatal(err)
	}
	tg.take()
	f.mu.Lock()
	f.plan = "new plan"
	f.mu.Unlock()
	write(t, service, 1, 50, 101, "Добавь тесты")
	sent := only(tg.take(), "sendMessage")
	if len(sent) != 2 || !strings.Contains(sent[0].text(), "План изменился") || !strings.Contains(sent[0].text(), "Добавь тесты") || !strings.Contains(sent[1].text(), "new plan") {
		t.Fatalf("sent %v", sent)
	}
	if service.user(17).Composer != nil {
		t.Fatal("an outdated revision stays open")
	}
}

func TestMessagesFromBeforeTheConnectionAreNotSent(t *testing.T) {
	_, srv, port := newAFMFixture(t)
	defer srv.Close()
	service, store, _ := testService(t, port)
	key := service.selected(17)
	connected, _ := store.Run(key)
	if service.isNews(key, connected.ConnectedAt.Add(-time.Minute)) || !service.isNews(key, connected.ConnectedAt.Add(time.Minute)) {
		t.Fatal("history and news are mixed up")
	}
}

func TestRunEndIsAnnouncedForEveryEnd(t *testing.T) {
	status := `"run_status":"running"`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/status" {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprintf(w, `{"flow_name":"demo","started_at":"2026-10-20T06:00:00Z",%s,"stages":[]}`, status)
	}))
	defer srv.Close()
	_, port := srv, 0
	_, _ = fmt.Sscanf(srv.URL, "http://127.0.0.1:%d", &port)
	service, _, _ := testService(t, port)
	tg := newFakeTelegram(t, service)
	var got []string
	for _, next := range []string{
		`"run_status":"running"`,
		`"run_status":"interrupted","ended_at":"2026-10-20T07:00:00Z"`,
		`"run_status":"interrupted","ended_at":"2026-10-20T07:00:00Z"`,
		`"run_status":"running"`,
		`"run_status":"finished","ended_at":"2026-10-20T08:00:00Z"`,
	} {
		status = next
		if err := service.SyncRun(context.Background(), service.selected(17)); err != nil {
			t.Fatal(err)
		}
		for _, c := range only(tg.take(), "sendMessage") {
			got = append(got, c.text())
		}
	}
	if len(got) != 2 || !strings.Contains(got[0], "остановлен") || !strings.Contains(got[1], "завершён") {
		t.Fatalf("notices %q", got)
	}
}

func TestLostRunIsAnnouncedOnce(t *testing.T) {
	_, srv, port := newAFMFixture(t)
	service, store, _ := testService(t, port)
	newFakeTelegram(t, service)
	key := service.selected(17)
	if err := service.SyncRun(context.Background(), key); err != nil {
		t.Fatal(err)
	}
	srv.Close()
	tg := newFakeTelegram(t, service)
	if err := service.SyncRun(context.Background(), key); err != nil || len(tg.take()) != 0 {
		t.Fatalf("a short outage is not a lost run: %v", err)
	}
	if err := store.Update(func(st *State) error {
		b := st.Runs[key]
		b.LastSeenAt = time.Now().Add(-time.Hour)
		st.Runs[key] = b
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := service.SyncRun(context.Background(), key); err != nil {
			t.Fatal(err)
		}
	}
	if sent := only(tg.take(), "sendMessage"); len(sent) != 1 || !strings.Contains(sent[0].text(), "связь потеряна") {
		t.Fatalf("sent %v", sent)
	}
}

func TestPruneForgetsOldRunsButKeepsUnsettledOnes(t *testing.T) {
	_, srv, port := newAFMFixture(t)
	defer srv.Close()
	_, store, _ := testService(t, port)
	now := time.Now()
	old := now.Add(-8 * 24 * time.Hour)
	if err := store.Update(func(st *State) error {
		st.Runs["gone"] = RunBinding{Key: "gone", LastSeenAt: old}
		st.Runs["waiting"] = RunBinding{Key: "waiting", LastSeenAt: old}
		st.Outbox["o"] = Outbound{RunKey: "waiting", Status: ReceiptUnknown}
		st.Seen["mesh:gone:m1"], st.Seen["mesh:waiting:m1"] = true, true
		st.ThreadCache["gone:t"] = []ThreadMessage{{ID: "m1"}}
		st.Callbacks["c1"] = CallbackRecord{Intent: Intent{RunKey: "gone"}, CreatedAt: now}
		st.Callbacks["c2"] = CallbackRecord{CreatedAt: now}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Prune(now); err != nil {
		t.Fatal(err)
	}
	st := store.Snapshot()
	if len(st.Runs) != 2 || len(st.Seen) != 1 || len(st.ThreadCache) != 0 || len(st.Callbacks) != 1 || len(st.Outbox) != 1 {
		t.Fatalf("runs=%d seen=%v threads=%d callbacks=%d outbox=%d", len(st.Runs), st.Seen, len(st.ThreadCache), len(st.Callbacks), len(st.Outbox))
	}
}
