# Server and workspace

Пользовательское поведение: [dashboard](../../docs/dashboard.md),
[Docker file browser](../../docs/docker.md#project-file-browser).

## API и необязательный UI

- API-сервер не импортирует `pkg/web`: UI — необязательный `http.Handler`, который
  передаёт launcher (`cmd/afm`). Без него `/` отвечает 404, а `/api/*` работает.
  Новый код API не должен требовать UI; регресс импорта ломает режим core.
- `/api/runtime` — GET-only, `no-store`, без путей, токенов и PID: протокол, режим,
  `run_id` и `ready`. Нулевой `RuntimeInfo` читается как «dashboard, не готов».
- `ready` берётся из `engine.Run.Ready` (транспорты привязаны, `Start` прошёл), а не
  из факта открытого порта: сервер слушает раньше, чем ран готов принимать работу.

## Stage views and actions

- `StageConfig` хранит настройки, `StageView` — runtime-состояние. Button API
  принимает только label и резолвит prompt на сервере; `Buttons` сохраняет
  YAML-порядок. Pre-note разрешён только pending non-script стадии.
- Не показывай постоянный `PausedFrom` как текущую паузу: поле view заполняется
  только для paused. ShowPlan/attention должны позволять Continue для auto-стадий.
- Dialog layout зависит от реальной истории или awaiting-user-input и должен
  совпадать с клиентским `hasContent`, иначе появляется пустая панель.
- Общие факты стадии (статус, пауза, порядок, verify) вычисляет `internal/stagestatus`;
  адаптеры HTTP и MCP не дублируют это правило.
- Точку вставки (`stages_from`) прячет одно правило — `stagestatus.HidesPoint`: на обычном пути её нет в списках,
  в любом другом статусе она видна, иначе причина остановки рана скрыта. Новый список стадий в API отсеивает
  `hiddenPoints`, список бюджетов — `stagestatus.VisibleBudgets`. Из `/api/status` точка не убирается, а помечается
  `hidden`: пока она не добавила стадии, ран не закончен, и клиент должен это видеть. Предпросмотр графа отдаёт
  настоящие зависимости, а скрытую среди них объясняет `planned_in`.
- Порядок стадий для HTTP и MCP один — `DisplayOrder`.
- Файлы рана, которые пишет агент (план, verify-report, raw-ответ, картинки, логи фаз), читай через
  `internal/runfile`: обход от дескриптора корня без симлинков, без блокировки на FIFO, только обычный
  файл с лимитом размера. Client-supplied ID и путь из notice не должны давать произвольное чтение файлов.
- Ошибки обработчиков пиши через `writeError` (или `writeErrorCode` для своего кода): всегда JSON
  `{"error", "message"}`. Kind и Code берутся только из `*engine.Error`: сравнений с сентинелами движка и
  маппинга по маршруту нет, отказ без типа типизирует движок. Текст неожиданной ошибки идёт только в лог.
- `Config.RedactSecrets` обязателен: `New` с nil паникует. Запасного редактора нет: только редактор рана знает секреты
  `secrets.env` и живые токены mesh. Тесты берут `testenv.RedactSecrets`.

## Stage order in the dashboard

Display-order — стабильный топологический порядок зависимостей с исходным
`StageOrder` как tie-breaker. Не переставляй authoritative `RunState.StageOrder`
ради UI. Передавай зависимости и для динамически добавленных стадий.

## Workspace security boundary

- Разрешённые корни приходят из host-манифеста. Extra-mount без `browse: true`
  приватен; ответы API не раскрывают абсолютные root-пути или raw git stderr.
- Проверяй сырой rel-path до Clean; блокируй traversal, absolute/NUL и служебные
  `.git`/`.afm`. Доступ — через root fd и Linux `openat2` с containment и запретом
  symlinks. Без поддержки capability выключается; слабого fallback нет.
- Read/reference открывают только regular files с nonblocking-флагом. Сохраняй
  лимиты размера, проверку binary/UTF-8, ETag и таймауты git-операций.
- Git metadata и worktree-ссылки проверяются общей политикой workspace; не
  обходи secure resolver ради diff/search. Файловый API остаётся GET-only.
- Linux-tagged workspace-тесты выполняй на Linux/Docker: macOS их не покрывает.
- Сервер не закрывает `Config.Workspace`: его закрывает `executeFlow` после `Close` рана, потому что ран читает
  файлы через него до конца, а сырые дескрипторы корней нельзя закрыть дважды.

## MCP и условное approval

Пользовательское поведение: [MCP](../../docs/mcp.md). Инварианты сервиса —
[mcpserver](../mcpserver/AGENTS.md).

- `/mcp` регистрируется всегда: без маршрута SPA-fallback отдал бы HTML. Выключенный
  MCP отвечает 404 `mcp_disabled`. Типизированный nil `*Service` в `Config.MCP`
  выглядел бы как включённый MCP: присваивай поле только когда он включён.
- Весь mux обёрнут `browserGuard`: мутирующий метод или WebSocket upgrade с чужим `Origin` — 403
  `forbidden_origin`; запрос без `Origin` (агенты, SDK, Desktop) проходит, loopback-`Host` вне `LocalGuard` не
  требуется. Тело ≤ 1 MiB, кроме загрузки вложения (`isAttachmentUpload`): маршрут с большим телом исключай там,
  своя проверка Origin хендлеру не нужна.
- WebSocket `/ws`: кадр клиента больше `maxClientFrameBytes` рвёт соединение, выход писателя закрывает его сразу
  (иначе `ConnectedClients` и удержание dashboard ждут срока pong). Новые данные от клиента по `/ws` не добавляй.
- `/mcp` и `/api/stages/{id}/approval` идут через `LocalGuard` (экспортирован: его же использует host `afm serve`): loopback `Host`,
  отсутствующий или same-origin `Origin`, лимит тела. Bind-адрес ничего не доказывает —
  контейнер слушает все интерфейсы. Группы разрешений — не аутентификация.
- `Shutdown` сначала вызывает `MCPHandler.Close`, затем `http.Server.Shutdown`: иначе
  открытые стримы и wait блокируют остановку. `Close` — остановка без ожидания для рана,
  который не дренировался: рвёт все соединения, в том числе WebSocket и те, чей запрос ещё
  читается или обрабатывается. Ждёт только обработчики WebSocket: http.Server после Upgrade
  их не знает, а с разрывом соединения они кончаются (`webSocketSet` в `websocket.go`).
- `POST /approval` — строгий: без `expected_revision` и `run_id` approve не происходит и
  не откатывается к legacy `/approve`. Публичный API пакета меняй только добавлением:
  им пользуется модуль `integration/afm` закреплённого engine.
