# ВышBuild

Учебный CI-лайт для приёма и эвристической проверки домашних работ «на сборку» с синхронным межсервисным взаимодействием.

Студент отправляет архив с исходным кодом через единый `API Gateway`, система сохраняет артефакт и метаданные сдачи, синхронно запускает анализ проекта и возвращает отчёт (`SUCCESS` / `FAILED`) с детализацией проверок. Преподаватель получает JSON-сводку и HTML-дашборд по заданию.

## Стек

- **Go 1.24** (стандартный `net/http`, `html/template`, `archive/zip`, `log/slog`)
- **PostgreSQL 17** — отдельная база данных для каждого бизнес-микросервиса (`storing-db`, `analysis-db`)
- **Docker + Docker Compose** — multi-stage `Dockerfile` для каждого сервиса, healthchecks и named volumes
- **OpenAPI 3.0 + Swagger UI** и **Postman-коллекция** (`postman/vyshbuild.postman_collection.json`)

---

## Запуск

Запуск всех сервисов из корня репозитория:

```bash
docker compose up --build
```

Или в фоне с ожиданием готовности всех healthchecks:

```bash
docker compose up -d --build --wait
```

Наружу открыт **только** `API Gateway` на порту `8080`:

- Стартовая страница: `http://localhost:8080/`
- Swagger UI: `http://localhost:8080/swagger`
- OpenAPI YAML: `http://localhost:8080/openapi.yaml`
- Healthcheck: `http://localhost:8080/health`
- HTML-дашборд задания: `http://localhost:8080/assignments/hw-03/dashboard`

Остановка контейнеров (с удалением данных БД и файлов):

```bash
docker compose down -v
```

### Быстрая проверка через `curl`

```bash
# 1. Отправка корректного проекта (зелёный билд)
curl -s -F studentId=ivanov -F assignmentId=hw-03 -F file=@samples/good-project.zip \
  http://localhost:8080/submissions | python3 -m json.tool

# 2. Отправка архива только с README (красный билд)
curl -s -F studentId=smirnov -F assignmentId=hw-03 -F file=@samples/readme-only.zip \
  http://localhost:8080/submissions | python3 -m json.tool

# 3. Сводка преподавателя по заданию
curl -s http://localhost:8080/assignments/hw-03/reports | python3 -m json.tool
```

### Postman и тестовые архивы

Импортируйте `postman/vyshbuild.postman_collection.json` в Postman. В папке `samples/` подготовлены готовые архивы под все ключевые сценарии:

| Архив | Ожидаемый итог | Пояснение |
|-------|----------------|-----------|
| `samples/good-project.zip` | `SUCCESS` | Все 6 проверок `PASSED` (Go-проект с `go.mod` и `func main`) |
| `samples/with-build-output.zip` | `SUCCESS` | Проходит с `WARNING` из-за попавших в архив `target/` и `.idea/` |
| `samples/no-main.zip` | `FAILED` | Нет точки входа (`Entry point: FAILED`) |
| `samples/readme-only.zip` | `FAILED` | Нет файла сборки, исходников и точки входа |
| `samples/empty.zip` | `FAILED` | Пустой файл 0 байт (`File size: FAILED`, проверки архива `SKIPPED`) |
| `samples/corrupted.zip` | `FAILED` | Битый ZIP (`ZIP archive: FAILED`, зависимые проверки `SKIPPED`) |

### Запуск тестов

```bash
go test -v -race ./...
```

---

## Архитектура

```text
                    Client (curl / Postman / Browser)
                                   │
                             HTTP :8080
                                   ▼
                         ┌───────────────────┐
                         │    API Gateway    │  (stateless)
                         └───────┬───┬───────┘
                   POST /sub...  │   │  POST /reports
                    GET /sub...  │   │   GET /assignments/...
                                 ▼   ▼
                 ┌────────────────┐ ┌──────────────────┐
                 │  file-storing  │◄┤  file-analysis   │
                 │    (:8081)     │ │     (:8082)      │
                 └───────┬────────┘ └────────┬─────────┘
                         │   GET .../file    │
                ┌────────┴────────┐          │
                ▼                 ▼          ▼
         ┌────────────┐    ┌──────────┐ ┌────────────┐
         │ storing-db │    │  Volume  │ │ analysis-db│
         │ (Postgres) │    │ /data/.. │ │ (Postgres) │
         └────────────┘    └──────────┘ └────────────┘
```

### Как разрезаны ответственности Store / Analyze / Gateway

| Компонент | Ответственность | Хранилище | Чего НЕ делает |
|-----------|-----------------|-----------|----------------|
| **API Gateway** (`cmd/gateway`, `internal/gateway`) | Единая точка входа, валидация запросов, синхронная оркестрация сдачи, проксирование скачивания, единый формат ошибок (`400/404/413/503`), Swagger UI и HTML-визуализация | Нет (полностью stateless) | Не хранит файлы, сдачи и отчёты, не разбирает архивы |
| **File Storing Service** (`cmd/file-storing`, `internal/storing`) | Атомарное сохранение и выдача файлов-артефактов, расчёт SHA-256, учёт метаданных сдачи (`studentId`, `assignmentId`, имя и размер файла, время) | Собственная БД `storing-db` + том `storing-files` | Не знает о проверках, статусах билда и отчётах |
| **File Analysis Service** (`cmd/file-analysis`, `internal/analysis`) | Скачивание артефакта из `file-storing`, эвристический анализ на собираемость, сохранение и выдача отчётов и последних результатов по заданию | Собственная БД `analysis-db` | Не хранит исходные файлы на диске |

Пакеты `internal/storing`, `internal/analysis` и `internal/gateway` не импортируют друг друга: каждый сервис владеет своими DTO, доменными моделями и схемой БД. Общим является только минимальный инфраструктурный пакет `internal/httpx` (JSON-ответы, логирование, graceful shutdown, healthcheck).

---

## Предметная область и User Flow

Язык предметной области:

- **assignment** — идентификатор задания (`hw-03`, `hw-01`, ...);
- **submission** — факт сдачи (UUID, `studentId`, `assignmentId`, `fileName`, `fileSize`, `sha256`, `createdAt`);
- **artifact** — сохранённый исходный файл на диске (`<submissionId>.bin`), привязанный к сдаче;
- **build report** — результат проверки (`id`, `submissionId`, `status`: `SUCCESS`/`FAILED`, `success`, `summary`, список `checks`).

### Пользовательские сценарии

1. **Студент сдаёт работу:** отправляет `studentId`, `assignmentId` и ZIP-файл через `POST /submissions` (или форму на `http://localhost:8080/`). Сразу получает `201 Created` с идентификатором сдачи и полным отчётом проверки. При необходимости может посмотреть HTML-карточку билда (`GET /submissions/{id}/card`) или скачать свой файл (`GET /submissions/{id}/file`).
2. **Преподаватель проверяет задание:** запрашивает сводку `GET /assignments/{assignmentId}/reports` (JSON с `total`, `passed`, `failed` и последним отчётом по каждой сдаче) либо открывает дашборд в браузере `GET /assignments/{assignmentId}/dashboard`.

---

## Технические сценарии обмена (End-to-End)

### 1. Сдача работы (`POST /submissions`)

1. **Client → Gateway:** `POST /submissions` (`multipart/form-data`: `studentId`, `assignmentId`, `file`).
2. **Gateway:** проверяет лимит размера (20 МБ → `413`), наличие обязательных полей (`400`) и синхронно стримит файл в `file-storing`.
3. **Gateway → File Storing:** `POST /submissions`.
4. **File Storing:** атомарно пишет файл на том (`/data/files/<uuid>.bin`), считает SHA-256 и размер, сохраняет запись в `storing-db` (при ошибке БД удаляет временный/записанный файл), возвращает `201 Created` с метаданными сдачи.
5. **Gateway → File Analysis:** `POST /reports` с JSON `{submissionId, studentId, assignmentId, fileName}`.
6. **File Analysis → File Storing:** `GET /submissions/{id}/file` — скачивает байты артефакта в память.
7. **File Analysis:** разбирает ZIP в памяти без распаковки на диск, прогоняет все проверки, сохраняет `build_report` в `analysis-db` (таблица `build_reports`, детали проверок в `JSONB`), возвращает `201 Created`.
8. **Gateway → Client:** возвращает `201 Created` (заголовок `Location: /submissions/{id}`) с объектом `{submission, report}`.

### 2. Повторная проверка сохранённой сдачи (`POST /submissions/{id}/analysis`)

1. **Client → Gateway:** `POST /submissions/{id}/analysis`.
2. **Gateway → File Storing:** `GET /submissions/{id}` (получает метаданные сдачи; при отсутствии возвращает `404`).
3. **Gateway → File Analysis:** `POST /reports` (дальше `File Analysis` заново скачивает файл из `File Storing`, создаёт новый отчёт и сохраняет его в `analysis-db`).
4. **Gateway → Client:** возвращает `201 Created` с новым `BuildReport`.

### 3. Сводка преподавателя (`GET /assignments/{assignmentId}/reports`)

1. **Client → Gateway:** `GET /assignments/{assignmentId}/reports`.
2. **Gateway → File Analysis:** `GET /assignments/{assignmentId}/reports`.
3. **File Analysis:** выбирает из `analysis-db` последний отчёт для каждого `submission_id` данного задания (`SELECT DISTINCT ON (submission_id) ... ORDER BY submission_id, created_at DESC`), чтобы повторные проверки не дублировали сдачу.
4. **Gateway:** агрегирует счётчики `total`, `passed`, `failed` и возвращает JSON-сводку (или рендерит HTML на `/assignments/{assignmentId}/dashboard`).

---

## Что происходит, если Store или Analyze недоступен

Все межсервисные HTTP-клиенты работают с явными таймаутами (`HTTP_TIMEOUT_SECONDS=10`), поэтому Gateway не зависает при недоступности или деградации downstream-сервисов. Клиент всегда получает структурированный JSON-ответ (для HTML-страниц — HTML-страницу с соответствующим HTTP-кодом):

1. **Недоступен `file-storing`:**
   - При `POST /submissions` анализ не запускается.
   - Gateway возвращает `503 Service Unavailable`:
     ```json
     {
       "error": "service_unavailable",
       "message": "File storing service is unavailable",
       "service": "file-storing"
     }
     ```
2. **Недоступен `file-analysis` (после того как `file-storing` уже сохранил работу):**
   - Файл и метаданные сдачи не теряются и остаются в `file-storing`.
   - Gateway возвращает `503 Service Unavailable` с идентификатором сохранённой сдачи и эндпоинтом для повторного запуска проверки:
     ```json
     {
       "error": "service_unavailable",
       "message": "Submission <id> was stored, but build analysis could not be completed: File analysis service is unavailable. Retry via POST /submissions/<id>/analysis",
       "service": "file-analysis",
       "submissionId": "<id>",
       "retryEndpoint": "POST /submissions/<id>/analysis"
     }
     ```
   - После восстановления `file-analysis` достаточно вызвать `POST /submissions/<id>/analysis` без повторной загрузки файла.
3. **Ошибки `4xx` от сервисов** (например, `400`, `404`, `413`): Gateway пробрасывает с тем же HTTP-статусом и читаемым сообщением.
4. **`GET /health` на Gateway** проверяет доступность обоих downstream-сервисов и честно возвращает `"status": "degraded"`, если один из них остановлен.

Проверить отказоустойчивость вручную:

```bash
docker compose stop file-analysis
curl -i -F studentId=ivanov -F assignmentId=hw-03 -F file=@samples/good-project.zip http://localhost:8080/submissions
docker compose start file-analysis
# Повторить анализ для полученного submissionId:
curl -i -X POST http://localhost:8080/submissions/<submissionId>/analysis
```

---

## Алгоритм эвристической проверки «на сборку»

Произвольный код студентов не компилируется и не исполняется — вместо этого `file-analysis` инспектирует ZIP-архив в памяти (без распаковки на диск, с защитой от zip-бомб: ограничение числа записей до 2000 и лимит на объём читаемого текста).

| № | Проверка | Когда `FAILED` / `WARNING` | Зависит от валидного ZIP |
|---|----------|----------------------------|--------------------------|
| 1 | **File size** | `FAILED`, если файл пустой (`0` байт) или превышает 20 МБ | Нет |
| 2 | **ZIP archive** | `FAILED`, если расширение не `.zip`, архив повреждён или не содержит файлов (`SKIPPED`, если файл пустой) | Нет |
| 3 | **Build configuration** | `FAILED`, если нет файла сборки/зависимостей (`go.mod`, `pom.xml`, `build.gradle*`, `*.csproj`/`*.sln`, `CMakeLists.txt`, `Makefile`, `package.json`, `requirements.txt`, `pyproject.toml`, `Cargo.toml` и др.) | Да |
| 4 | **Source files** | `FAILED`, если в архиве нет файлов исходного кода (отсеивает архивы «из одного README») | Да |
| 5 | **Entry point** | `FAILED`, если не найдена точка входа (`func main(`, `static void main(`, `fun main(`, `Program.cs`/`Main(`, `int main(`, `fn main(`, `__name__ == "__main__"`, `index.js`/`index.ts` и др.) | Да |
| 6 | **Generated/IDE artifacts** | `WARNING` (не валит билд), если в архив попали `build/`, `target/`, `bin/`, `obj/`, `node_modules/`, `.idea/`, `.vscode/`, `__pycache__/`, `.DS_Store`, `*.class`, `*.exe`, `*.dll` | Да |

**Почему выбран такой алгоритм:**
- Простая проверка размера (`> 0`) пропускает архивы с одним `README.md`, битые ZIP-файлы и библиотеки без `main`.
- Набор правил универсален для популярных языков (Go, Java, Kotlin, C#, C/C++, Python, JS/TS, Rust) и выполняется за миллисекунды без риска запуска недоверенного кода.
- Если файл пустой или архив повреждён, все проверки, зависящие от структуры архива, помечаются как `SKIPPED`, а не генерируют каскад ложных `FAILED`.
- Каждая проверка реализует интерфейс `analysis.Check` (`internal/analysis/analyzer.go`, `internal/analysis/checks.go`), поэтому новое правило добавляется одной структурой и одной строкой в `DefaultChecks`.

---

## Справочник API

### Публичное API (`API Gateway`, `:8080`)

| Метод | Путь | Описание |
|-------|------|----------|
| `GET` | `/` | Стартовая HTML-страница с формой загрузки и ссылками |
| `GET` | `/health` | Статус Gateway и доступность `file-storing` / `file-analysis` |
| `GET` | `/swagger`, `/openapi.yaml` | Интерактивный Swagger UI и OpenAPI 3.0 спецификация |
| `POST` | `/submissions` | Загрузить работу (`studentId`, `assignmentId`, `file`) и сразу получить отчёт (`201`) |
| `GET` | `/submissions/{id}` | Метаданные сдачи и последний отчёт |
| `POST` | `/submissions/{id}/analysis` | Повторно запустить анализ сохранённой сдачи (`201`) |
| `GET` | `/submissions/{id}/file` | Скачать исходный файл |
| `GET` | `/assignments/{assignmentId}/reports` | Сводка по заданию для преподавателя (JSON) |
| `GET` | `/assignments/{assignmentId}/dashboard` | HTML-таблица билдов по заданию |
| `GET` | `/submissions/{id}/card` | HTML-карточка конкретного билда с разбивкой по проверкам |

### Внутренние API (внутри сети Docker Compose)

- **File Storing (`:8081`):** `GET /health`, `POST /submissions`, `GET /submissions/{id}`, `GET /submissions/{id}/file`, `GET /assignments/{assignmentId}/submissions`.
- **File Analysis (`:8082`):** `GET /health`, `POST /reports`, `GET /reports/{id}`, `GET /submissions/{submissionId}/reports`, `GET /assignments/{assignmentId}/reports`.

---

## Структура проекта

```text
vyshbuild/
├── cmd/
│   ├── file-storing/     # Точка входа и Dockerfile File Storing Service
│   ├── file-analysis/    # Точка входа и Dockerfile File Analysis Service
│   └── gateway/          # Точка входа и Dockerfile API Gateway
├── internal/
│   ├── httpx/            # Общие HTTP-утилиты (JSON-ошибки, middleware, graceful shutdown)
│   ├── storing/          # Модель, LocalFileStore, PostgresRepository, сервис, HTTP-хендлеры и тесты
│   ├── analysis/         # Модель, ZIP-инспектор, 6 проверок, HTTP-клиент, PostgresRepository и тесты
│   └── gateway/          # Клиенты, оркестрация, HTML-шаблоны, openapi.yaml и end-to-end тесты
├── postman/
│   └── vyshbuild.postman_collection.json
├── samples/              # Тестовые ZIP-архивы под разные сценарии сборки
├── docker-compose.yml
├── go.mod
└── README.md
```
