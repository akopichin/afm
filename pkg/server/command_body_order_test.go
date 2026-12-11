package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/akopichin/afm-engine/testkit/engine"
	implbus "github.com/akopichin/afm-engine/testkit/orchestrator/bus"
	implstate "github.com/akopichin/afm-engine/testkit/state"
	"github.com/akopichin/afm/contracts/state"
	"github.com/akopichin/afm/internal/testenv"
)

// Нечитаемое тело не должно скрывать ошибку стадии: сначала её существование, статус и тип, потом тело.
func TestStageCommandBrokenBodyReportsStageErrorFirst(t *testing.T) {
	const (
		reviseStatuses = "stage is pending, not running, awaiting_approval, awaiting_assistants or awaiting_pre_completion"
		buttonStatuses = "stage is pending, not awaiting_approval or running"
	)
	script := StageConfig{IsScript: true}
	cases := []struct {
		name   string
		id     string
		action string
		status state.StageStatus
		stage  StageConfig
		code   int
		body   string
	}{
		{"unknown_revise", "ghost", "revise", state.StatusRunning, StageConfig{}, http.StatusNotFound, "stage not found"},
		{"unknown_note", "ghost", "note", state.StatusPending, StageConfig{}, http.StatusNotFound, "stage not found"},
		{"unknown_button", "ghost", "button", state.StatusRunning, StageConfig{}, http.StatusNotFound, "stage not found"},
		{"pending_revise", testStageID, "revise", state.StatusPending, StageConfig{}, http.StatusBadRequest, reviseStatuses},
		{"pending_button", testStageID, "button", state.StatusPending, StageConfig{}, http.StatusBadRequest, buttonStatuses},
		{"running_note", testStageID, "note", state.StatusRunning, StageConfig{}, http.StatusBadRequest, "stage is running, not pending"},
		{"script_revise", testStageID, "revise", state.StatusRunning, script, http.StatusBadRequest, "script stage has no agent to note"},
		{"script_button", testStageID, "button", state.StatusRunning, script, http.StatusBadRequest, "script stage has no agent"},
		{"script_note", testStageID, "note", state.StatusPending, script, http.StatusBadRequest, "script stage has no agent to note"},
		{"valid_stage_revise", testStageID, "revise", state.StatusRunning, StageConfig{}, http.StatusBadRequest, "invalid request body"},
		{"valid_stage_note", testStageID, "note", state.StatusPending, StageConfig{}, http.StatusBadRequest, "invalid request body"},
		{"valid_stage_button", testStageID, "button", state.StatusRunning, StageConfig{}, http.StatusBadRequest, "invalid request body"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newContractEnv(t, contractOpts{status: tc.status, stage: tc.stage})
			w := env.post(t, "/api/stages/"+tc.id+"/"+tc.action, "application/json", "{broken")
			wantResponse(t, w, tc.code, contentTypeJSON, errorBody(tc.code, tc.body))
		})
	}
}

// transitionOnRead переводит стадию при первом чтении тела: ответ должен отражать статус на момент
// проверки, а не тот, что стал после чтения.
type transitionOnRead struct {
	move func()
	once sync.Once
}

func (b *transitionOnRead) Read([]byte) (int, error) {
	b.once.Do(b.move)
	return 0, io.EOF
}

func TestStageCommandChecksStageBeforeReadingBody(t *testing.T) {
	cases := []struct {
		name         string
		action       string
		from, to     state.StageStatus
		wantResponse string
	}{
		{"revise", "revise", state.StatusPending, state.StatusRunning, "stage is pending, not running, awaiting_approval, awaiting_assistants or awaiting_pre_completion"},
		{"button", "button", state.StatusPending, state.StatusRunning, "stage is pending, not awaiting_approval or running"},
		{"note", "note", state.StatusRunning, state.StatusDone, "stage is running, not pending"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newContractEnv(t, contractOpts{status: tc.from})
			body := &transitionOnRead{move: func() {
				err := env.store.Apply(&state.Transition{StageID: testStageID, From: tc.from, To: tc.to, Event: "test_move"})
				if err != nil {
					t.Error(err)
				}
			}}
			req := httptest.NewRequest(http.MethodPost, "/api/stages/"+testStageID+"/"+tc.action, body)
			w := httptest.NewRecorder()
			env.srv.Handler().ServeHTTP(w, req)
			wantResponse(t, w, http.StatusBadRequest, contentTypeJSON, errorBody(http.StatusBadRequest, tc.wantResponse))
		})
	}
}

const contentTypeJSON = "application/json"

// contractOpts задаёт стадию; нулевое значение — стадия в pending с успешными фейковыми действиями.
type contractOpts struct {
	status state.StageStatus
	stage  StageConfig
}

type contractEnv struct {
	srv   *Server
	store *implstate.Store
}

// newContractEnv собирает настоящий маршрутизатор и логику команд с реальными Store, runDir и UIBus; фейкам
// оставлены только нижние действия стадии.
func newContractEnv(t *testing.T, o contractOpts) *contractEnv {
	t.Helper()
	runDir := t.TempDir()
	store, err := implstate.Open(runDir, []string{testStageID})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if o.status != "" && o.status != state.StatusPending {
		if err := store.Apply(&state.Transition{StageID: testStageID, From: state.StatusPending, To: o.status, Event: "test_setup"}); err != nil {
			t.Fatal(err)
		}
	}
	uiBus := implbus.NewUIBus()
	stages := StaticStageConfigs{testStageID: o.stage}
	reviewState := func() (string, []string) { return reviewStateNone, nil }
	control := engine.NewStageControl(engine.StageDeps{
		Ops: fakeStageActions{}, State: store, RunDir: runDir, Events: uiBus,
		Settings: func(id string) engine.StageSettings {
			c := stages[id]
			return engine.StageSettings{Interactive: c.Interactive, IsScript: c.IsScript, Buttons: c.Buttons}
		},
		ReviewState: reviewState,
	})
	srv := New(Config{
		RunDir: runDir, Store: store, UIBus: uiBus, RedactSecrets: testenv.RedactSecrets,
		Actions:     control,
		Stages:      stages,
		ReviewState: reviewState,
	})
	return &contractEnv{srv: srv, store: store}
}

// post отправляет POST через настоящий маршрутизатор и возвращает ответ.
func (e *contractEnv) post(t *testing.T, path, contentType, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	w := httptest.NewRecorder()
	e.srv.Handler().ServeHTTP(w, req)
	return w
}

func wantResponse(t *testing.T, w *httptest.ResponseRecorder, code int, contentType, body string) {
	t.Helper()
	if w.Code != code {
		t.Fatalf("status = %d, want %d; body=%q", w.Code, code, w.Body.String())
	}
	if got := w.Header().Get("Content-Type"); got != contentType {
		t.Errorf("Content-Type = %q, want %q", got, contentType)
	}
	if got := w.Body.String(); got != body {
		t.Errorf("body = %q, want %q", got, body)
	}
}

// codeBody is the JSON body of every refusal: {"error": code, "message": msg}.
func codeBody(code, msg string) string {
	raw, _ := json.Marshal(map[string]string{"error": code, "message": msg})
	return string(raw) + "\n"
}

// errorBody is codeBody of a refusal without a dedicated code: the handler's own refusals have one, an engine
// error without a code is named by its kind.
func errorBody(status int, msg string) string {
	switch {
	case msg == "invalid stage id":
		return codeBody("invalid_stage_id", msg)
	case msg == "invalid request body":
		return codeBody(codeInvalidRequestBody, msg)
	case strings.HasSuffix(msg, " not supported"):
		return codeBody("not_supported", msg)
	}
	kinds := map[int]string{
		http.StatusBadRequest: "invalid", http.StatusNotFound: "not_found", http.StatusConflict: "conflict",
		http.StatusInternalServerError: "internal",
	}
	return codeBody(kinds[status], msg)
}
