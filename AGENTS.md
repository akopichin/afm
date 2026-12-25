# AFM Development Guide

Здесь — общие правила разработки и карта документации. Неочевидные ограничения
подсистем находятся в локальных `AGENTS.md`; читай их и при изменении смежного
кода, который использует эту подсистему. Точные символы и текущие поля ищи в коде.

Внутренности движка (ресурсы рана, журнал, оркестратор, executor, память) описаны
в репозитории `afm-engine`, не здесь: его `AGENTS.md`, вложенные `internal/*/AGENTS.md`
и `specs/`. Исходники читаются (только чтение) в каталоге из
`go list -m -f '{{.Dir}}' github.com/akopichin/afm-engine`; как получить доступ — в
[engine](docs/engine.md). Здесь — только то, что относится к стороне afm.

## Рабочий процесс

- Сборка и требования к PR: [CONTRIBUTING.md](CONTRIBUTING.md).
- Go-версию из `go.mod` не повышай без обсуждения. Полная сборка 3.x получает приватный engine как Go-модуль. Не помещай его
  исходники в публичный `vendor/`; после изменения зависимостей обнови go.sum
  и проверь сборку без локального workspace.
- Коммиты — на русском. `CHANGELOG.md` и пользовательская документация — на
  английском. Changelog: новые даты `## YYYY-MM-DD` сверху, записи под
  `### Improvement:` / `### Fix:`; без ссылок на keepachangelog.com.
- Пользовательское поведение документируй в `docs/`; планы и исторические
  решения — в `docs/superpowers/` (не публикуется на сайте).
- Комментарии в коде — 1–2 строки сути: почему так, а не что делает код. Без
  номеров задач/фаз плана и истории решения — им место в коммите или
  `docs/superpowers/`. Проверка диффа: `scripts/check-comments.sh`.
- Добавляй проверки изменённого поведения. Для документации достаточно проверки
  ссылок и сборки сайта; команды остальных проверок выбирай по затронутому коду.

## Сборка и проверки

Источники команд — [Makefile](Makefile) и
[package.json](pkg/web/dashboard/package.json).

| Область | Проверка |
|---|---|
| Бинарник и встроенный dashboard | `make build` (сначала собирает web-assets) |
| Go | `make test` (`-race`), `make lint` (применяет исправления; линтит и модуль `contracts`) |
| CI-линт | `make lint-ci`: без исправлений, плюс `contracts-lint-ci` и `GOOS=windows go vet` корня и `contracts` |
| Dashboard | `make web-test web-typecheck`; Vite build их не заменяет |
| Список статусов | `make generate-check`; TS-файл генерируется из `state.AllStatuses` |
| YAML-конфигурация и схемы | `make schema-check` |
| SDK, отдельный Go-модуль | `make sdk-test sdk-lint`; интеграция — `make sdk-test-integration` |
| Документация | `mkdocs build --strict` после установки `docs/requirements.txt` |

Linux-only код и тесты (например, `pkg/server/workspace`) требуют Linux/Docker/CI.
Успешная проверка на macOS не означает, что они выполнились; cross-build проверяет
компиляцию, но не поведение.

## Composition and shared policies

- Ресурсами рана (Store, оркестратор, окружение, Assistant, lifecycle-хуки, browser)
  владеет `afm-engine/engine`: `Open` → `Start` → `Wait` → `Shutdown` → `Close`. Композиция
  транспортов — `cmd/afm/run.go` (workspace, dashboard, Start, hold, Shutdown, Close);
  соседние `run_*.go` — адаптеры. Закрывай `Run` через defer у вызывающего кода,
  Store не закрывай сам. Порядок вызовов и владение ресурсами — `AGENTS.md` движка и
  `internal/engine/AGENTS.md` в нём; со стороны afm — `cmd/afm/run.go`.
- Сервер прохода останавливается только после ответа `Shutdown`: `nil` — штатно; `ErrNotDrained` — ровно один
  повтор при живом сервере. Сроки — `internal/runstop`: без сигнала 5 минут и ещё 5 минут; сигнал обрывает
  текущий срок сразу, в том числе первый, так что после него первый срок не ждёт, а повтор длится 30 с.
  Хост `afm serve` ждёт перед SIGKILL сумму всех сроков (`runstop.Interrupted`); новый срок меняй там же.
  Сроки движка (`CloseDrainTimeout`, `AgentDrainTimeout`, `EmergencyDrainTimeout`) берутся из экспортированных
  констант `engine`, копий их значений в afm нет.
  Срок ограничивает ожидание целиком: движок
  отвечает «ещё идёт» раньше срока, и внутри срока `Shutdown` зовётся снова. Конец повтора окончателен: дренаж
  засчитывается, только если ответ пришёл до конца срока (его решают часы по `Deadline`: `Err` контекста
  запаздывает); соединения сервера, WebSocket тоже, рвутся сразу,
  незавершённой называется работа из последнего ответа движка (с ответом начатого вызова), `Close` рана — после
  этого вызова, код ненулевой. Результаты `Shutdown` и `Close` не отбрасываются, срок зависит
  от того, был ли сигнал остановки (`cmd/afm/run_stop.go`). Код выхода решает исход цикла (130 и между циклами), ошибка
  остановки лишь запрещает 0, следующий цикл и очистку `keep_runs` (`cmd/afm/run_repeat.go`). После дренажа сервер
  ждёт свои запросы ограниченный срок и рвёт оставшиеся соединения: застрявший клиент не держит процесс.
- Сигнал остановки — SIGINT или SIGTERM, с начала `RunE`: подготовка (задача, пакет, worktree) получает тот же
  контекст, иначе сигнал убил бы процесс без отложенных очисток. Перед Docker re-exec обработчик не снимается:
  до возврата `docker.ReExec` стоп до старта контейнера — код 130 с очистками, запущенному контейнеру сигнал
  пересылает сам `docker.ReExec`. Сокет `--listen-any-port` и токен владельца живут весь процесс и служат
  каждому циклу repeat.
- `run.go` собирает HTTP API-сервер и необязательный Web UI по режиму запуска
  (`--mode`): `core` отдаёт только API и после результата держит его до
  прерывания, `dashboard` добавляет UI. Режим не выводи из порта или наличия UI;
  `core` без API (порт 0) отвергается при валидации. Границы — [server](pkg/server/AGENTS.md).
- Флоу читается только общим загрузчиком `loadFlow` (`cmd/afm/flow_load.go`): он разворачивает пакеты стадий
  (`pkg/stagepack`) до `flow.ParseFile`. Прямой `flow.ParseFile` молча пропустил бы `use` и `templates_from` и запустил
  флоу без пакетов; где развернуть нельзя — `stagepack.ParseWithoutPacks`, который отказывает. Старт, продолжающий ран, читает
  флоу через `readFlow` с `stagepack.Options.Continue`: ран для продолжения выбирается по имени из тех же байтов,
  до разворота, и флоу разворачивается на записанных пакетах этого рана. Контейнер Docker-рана флоу с пакетами или
  шаблонами не читает: хост передаёт прочитанный флоу в launch record (`stagepack.HandOver` → `Options.Handed`), иначе
  правка файла до старта контейнера разошлась бы с подготовленными командами и секретами хуков (они сопоставляются по месту).
- Всё, что готовится до старта рана (команды, рецепты, секреты, скиллы, хуки, профили помощников, бюджеты), собирай
  обходом `flow.Definitions()`, а не `f.Stages`: стадия из шаблона появляется посреди рана, готовить для неё уже поздно.
  Id шаблона там — `templates/<имя>`, у стадии такого быть не может; стадией рана шаблон не является.
- Продолженный ран живёт на шаблонах своего старта: хуки, verify, команды и секреты для Docker готовь по `chooseRun(saved, f).flow`,
  а не по прочитанному флоу. Исходный флоу нужен только `engine.PrepareSkillMounts` и следующему циклу `repeat`.
- С шаблонами и на пакетах продолжаемого рана движок открывает только тот ран, для которого всё готовилось
  (`runChoice.isFinal`): продолжаемый — через `Options.ResumeRun`, новый — через `ForceNew`. Подготовка помнит один факт:
  какой ран выбран и успел ли он к этому моменту сохранить свои шаблоны (`SavedRun.HasOwnTemplates`). Сверяют его
  движок — под блокировкой рана, до `OnRunCreated` (`Options.MatchTemplates`), и контейнер — до чтения секретов хуков, по
  `--prepared-run` и `--prepared-own-templates`. Содержимое шаблонов не сравнивай: одинаковые не значат, что их сохранил
  этот старт. Расхождение — `ErrRunChanged`: `afm run` один раз повторяет `prepareAndRun`, а контейнер отказывает. Всё, что
  нельзя получить второй раз (флоу из канала, порт, запись в реестре), остаётся снаружи `prepareAndRun`.
- Флоу, его пакеты и пайплайн читаются до выбора рана, под ран, который продолжался бы тогда (`Resolved.ContinuedRun`,
  `plan.resume`); другой выбор — тоже `ErrRunChanged` (`runChoice.checkReadFor`). Занятость рана в одной подготовке
  спрашивается один раз (`heldRuns`). Если `stagepack.Record` отказал уже открытому рану, `Open` завершается на запросе
  браузера, раньше, чем сохранит определения рана.
- Без шаблонов ран по-прежнему выбирает движок при открытии, поэтому Docker готовится и для сохранённого рана, даже
  занятого. Если у открытого рана шаблоны всё же есть, движок отказывает по тому же `Options.MatchTemplates`, а
  контейнер, которому хост не назвал ран, — при выборе.
- Нормализуй конфигурацию стадий до создания оркестратора; например,
  `normalizeInteractiveStages` копирует slice до изменения `Interactive`.
- Runtime-граф читай через registry оркестратора: исходный `flow.Stages` не
  включает добавленные во время рана стадии. Изменение графа должно переживать
  replay и не переписывать пользовательский `flow.yaml`.
- Сервер разделяет конфигурацию стадии (`StageConfig`) и runtime-представление
  (`StageView`). Клиент передаёт имя кнопки, её промпт резолвится на сервере.
- При изменении YAML-контракта обновляй парсер, валидацию, схемы и документацию;
  при изменении API — согласованные серверные и клиентские типы.

## Working directory: `.afm` and `--dir`

- afm-root — родитель `.afm/`, выбирается как `--dir` > `AFM_DIR` > `.`.
  Для конфигурации и runs используй общие path-хелперы CLI, не литералы `.afm`.
- `flow.root_dir` задаёт CWD агентов. Относительный путь считается от afm-root;
  без него агент наследует CWD процесса. Worktree меняет эффективный корень
  проекта — используй существующий резолвер вместо повторного вычисления пути.
- `AFM_STAGE_DIR` всегда абсолютный и указывает внутрь run directory, независимо
  от CWD агента. Пути lifecycle-payload/env тоже должны сохранять смысл после
  пересечения границы процесса или контейнера.

## State persistence & run lifecycle

- `events.jsonl` — источник истины, `state.json` — производный кэш. Read-only
  пути восстанавливают состояние через `state.LoadRunState`, без writer-lock.
- Намерение пользователя сохраняется durable до возврата API; только выигравший
  CAS запускает работу. Storage-fatal завершает ран; CAS-мисс — обычный no-op.
- Работа, запущенная через HTTP, живёт под run-scoped context. `r.Context()`
  отменится при возврате хендлера и не должен быть родителем агента.
- Clean shutdown: отменить run context → дождаться агентов → закрыть Store.
  Это относится и к тестам: используй cleanup с ожиданием `Run`, а не только
  ожидание статуса стадии. Иначе возможен `write events.jsonl: invalid argument`.
- Новые пути запуска/завершения используй через общие хелперы оркестратора:
  сохраняй lease командного семафора, проверки Pause и каскад зависимых стадий.
- Офлайн `approve`/`retry`/`revise` не выбирают запуск сами: по стадии выбирает движок,
  `--run-id` идёт в его `*InRun` без перехода к другому запуску. Неоднозначность и
  нечитаемый журнал CLI только объясняет и печатает команды повтора (`cmd/afm/offline.go`);
  команда повтора адресует тот же корень afm, что исходный вызов: корень из `AFM_DIR` она
  пишет как `--dir`.
- Non-FSM UI-уведомления, которые должны переживать reconnect, публикуй live и в
  `notices.jsonl` через общий путь. Критические операции сохраняют свой durable
  путь; best-effort notice не заменяет запись в журнал операций.

## Окружение и границы доступа

- Секретные значения не должны попадать в argv, логи и notices. Для передачи
  Docker используй существующий bare `-e NAME` транспорт, для browser — дескриптор.
  Сохраняй фильтрацию транспортных секретов во всех дочерних процессах.
- Для `env:`-секретов приоритет: project `secrets.env` > global `secrets.env` >
  окружение процесса. Общий резолвер — `pkg/secrets`.
- `InContainer()` определяет любой контейнер; `ReExecedIntoContainer()` — только
  собственный Docker re-exec с afm-транспортом. Эти проверки не взаимозаменяемы.
  `AFM_IN_DOCKER=1` ставит и ручной `docker run` из `docs/docker.md`: хоста, который подготовил ран, у него нет.
  Контейнер хоста в `afm run` отличает `--instance-id`.
- Read-only промпт не даёт ОС-изоляции. Сохраняй различие гарантий host/container
  и не выдавай verify/helper-агентам managed browser.
- Пины инструментов в `Dockerfile.runtime` меняй после ручной проверки с afm.
  Версия Chrome DevTools MCP должна совпадать с host-пином в `pkg/browser`.

## Где читать подробности

| Задача | Правила разработки | Поведение и формат |
|---|---|---|
| Ресурсы рана, Shutdown/Close, команды стадий | движок: `AGENTS.md`, `internal/engine/AGENTS.md`; сборка и доступ — [engine](docs/engine.md) | [Lifecycle](docs/stage-lifecycle.md) |
| Журнал, replay, таймеры | движок: `internal/state/AGENTS.md`, `specs/persistence` | [Event log](docs/internals/event-log.md), [Collaboration journal](docs/collaboration-journal.md) |
| Тестируемое время (`clock.Clock` seam) | [clock](contracts/clock/AGENTS.md) | — |
| Scheduling, Pause/Continue, диалог, verify, helpers | движок: `internal/orchestrator/AGENTS.md` и `AGENTS.md` доменов (`dialog`, `verify`, `helpers`, `mesh`) | [Lifecycle](docs/stage-lifecycle.md), [Interactive](docs/interactive-stages.md), [Verify](docs/verify.md), [Collaboration](docs/collaboration.md) |
| Процессы и изоляция агентов | движок: `internal/executor/AGENTS.md` | [Prompts](docs/internals/prompts.md) |
| HTTP и файловый браузер | [server](pkg/server/AGENTS.md) | [Dashboard](docs/dashboard.md), [Docker](docs/docker.md) |
| React dashboard | [dashboard](pkg/web/dashboard/AGENTS.md) | [Dashboard](docs/dashboard.md) |
| Docker re-exec и wrappers | [docker](contracts/docker/AGENTS.md) | [Docker](docs/docker.md), [Configuration](docs/config-reference.md) |
| Lifecycle-хуки | [lifecyclehooks](contracts/lifecyclehooks/AGENTS.md) | [Lifecycle hooks](docs/lifecycle-hooks.md) |
| Memory: live и rebuild | движок: `internal/memorypipeline/AGENTS.md` | [Agent memory](docs/agent-memory.md) |
| Managed Chrome | [browser](contracts/browser/AGENTS.md) | [Browser](docs/browser.md) |
| MCP endpoint и мост | [mcpserver](pkg/mcpserver/AGENTS.md) | [MCP](docs/mcp.md) |
| Host `afm serve`, реестр процессов, запуск и attach | [serve](pkg/serve/AGENTS.md) | [Serve](docs/serve.md) |
| Пакеты стадий: `stage.yaml`, источники и снимки | [stagepack](pkg/stagepack/AGENTS.md) | [Stage packs](docs/stage-packs.md) |

Формат флоу — [flow-reference](docs/flow-reference.md), автономный трек —
[autonomous-track](docs/autonomous-track.md), script-стадии —
[script-stages](docs/script-stages.md), артефакты — [artifacts](docs/artifacts.md).

## Как поддерживать этот файл

Добавляй сюда только общие неочевидные правила: что нельзя нарушить и почему.
Локальные ограничения держи в ближайшем `AGENTS.md`, пользовательские примеры —
в `docs/`. Не дублируй каталоги полей, событий, версий и функций: они устаревают
быстрее правил. Из исправленного бага сохраняй инвариант и регрессионную проверку,
а историю расследования оставляй в коммите или design-документе.
