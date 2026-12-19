# ewm-go

[![ci](https://github.com/EvgenEng/ewm-go/actions/workflows/ci.yml/badge.svg)](https://github.com/EvgenEng/ewm-go/actions/workflows/ci.yml)
[![Go](https://img.shields.io/badge/go-1.26-00ADD8?logo=go)](go.mod)
[![License: MIT](https://img.shields.io/badge/license-MIT-green.svg)](LICENSE)

«Explore With Me» на Go: афиша мероприятий из двух сервисов. Это переписанный с нуля
учебный проект [java-explore-with-me](https://github.com/EvgenEng/java-explore-with-me)
(Spring Boot, Hibernate, учебные CI/CD).

| Сервис | Статус |
| --- | --- |
| **stats-service** — сбор и подсчёт посещений эндпоинтов | готов |
| **main-service** — события, категории, подборки, заявки, комментарии | в работе |

## Что было и что стало

Контракт API остался прежним (те же эндпоинты, форматы и коды ответов, что в OpenAPI-спецификациях
исходного проекта). Изменилось всё, что находится под ним.

| | Java-версия | ewm-go |
| --- | --- | --- |
| HTTP | Spring MVC | `net/http` и маршрутизатор из стандартной библиотеки |
| База данных | Hibernate, `ddl-auto=create-drop` (данные пропадают при перезапуске) | `pgx`, SQL-запросы вручную, миграции [goose](https://github.com/pressly/goose) |
| Схема | создаётся из аннотаций | версионируемые миграции, встроенные в бинарник |
| Тесты | только Postman-коллекции | модульные и интеграционные на настоящей PostgreSQL, сквозной тест через HTTP, детектор гонок |
| Конфигурация | `application.properties` с паролями в compose | переменные окружения, проверка при старте |
| Логи | `show-sql` | структурные (`log/slog`), журнал запросов |
| Остановка | — | корректное завершение: текущие запросы дорабатывают |
| CI | чужой workflow учебного курса | свой: vet, тесты с PostgreSQL, golangci-lint, сборка образа и проверка стека |
| Образ | JDK и Maven | статический бинарник в distroless, запуск не от root |

## stats-service

### API

`POST /hit` записывает обращение к эндпоинту. Ответ `201 Created`.

```json
{"app": "ewm-main-service", "uri": "/events/1", "ip": "192.163.0.1", "timestamp": "2022-09-06 11:00:23"}
```

`GET /stats` возвращает число посещений, самые популярные URI первыми.

| Параметр | Описание |
| --- | --- |
| `start`, `end` | обязательные, границы включены, формат `yyyy-MM-dd HH:mm:ss` (UTC) |
| `uris` | необязательный, адреса через повтор параметра (`uris=/a&uris=/b`) или через запятую |
| `unique` | `true` — считать каждый IP-адрес один раз для каждого URI |

```
GET /stats?start=2022-09-01 00:00:00&end=2022-09-30 23:59:59&uris=/events/1&unique=true

[{"app": "ewm-main-service", "uri": "/events/1", "hits": 2}]
```

`GET /healthz` отвечает `200`, если база доступна, иначе `503`.

Ошибки приходят в формате `ApiError` из спецификации:

```json
{"status": "BAD_REQUEST", "reason": "Incorrectly made request.", "message": "start: is required", "timestamp": "2026-01-01 12:00:00"}
```

Внутренние ошибки клиенту не раскрываются: подробности только в журнале.

### Запуск

Нужен Docker.

```bash
docker compose up --build
curl localhost:9090/healthz
```

Пароль базы по умолчанию `postgres`; чтобы задать свой, скопируйте `.env.example` в `.env`.

### Конфигурация

| Переменная | По умолчанию | |
| --- | --- | --- |
| `DATABASE_URL` | — | обязательная, например `postgres://user:pass@host:5432/db?sslmode=disable` |
| `HTTP_ADDR` | `:9090` | адрес, который слушает сервис |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |
| `LOG_FORMAT` | `text` | `text` или `json` |
| `SHUTDOWN_TIMEOUT` | `10s` | сколько ждать завершения текущих запросов |

При старте сервис ждёт базу до 30 секунд и сам применяет миграции.

## Разработка

Нужен Go 1.26 или новее.

```bash
go test ./...                       # интеграционные тесты пропускаются без базы
```

Чтобы они выполнились, запустите PostgreSQL и укажите её адрес. Каждый тест работает в собственной
временной схеме, поэтому подойдёт любая база, в том числе рабочая.

```bash
docker run -d --name ewm-test-db -e POSTGRES_PASSWORD=postgres -p 5432:5432 postgres:17

# PowerShell
$env:TEST_DATABASE_URL = "postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable"
go test -race ./...
```

Запуск без Docker:

```bash
DATABASE_URL="postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable" go run ./cmd/stats-service
```

### Структура

```
cmd/stats-service/        точка входа: конфигурация, сборка зависимостей, запуск
internal/stats/           предметная область: Hit, Query, проверка данных, Service
internal/stats/api/       HTTP-обработчики
internal/stats/postgres/  хранилище и миграции
internal/httpx/           общее для сервисов: формат ошибок, JSON, middleware, остановка
internal/pgdb/            подключение к PostgreSQL и применение миграций
```

Интерфейсы объявлены там, где используются (`api.Service`, `stats.Store`), поэтому каждый слой
проверяется отдельно подставными реализациями, а база нужна только хранилищу и сквозному тесту.

### Решения

- **Время** хранится как `timestamptz` и считается UTC: формат API не содержит часового пояса.
- **IP-адрес** хранится как `inet`. Адрес вида `::ffff:10.0.0.1` приводится к `10.0.0.1`, чтобы
  один посетитель не считался дважды при подсчёте уникальных.
- **Один SQL-запрос** обслуживает все четыре сочетания параметров (`uris` и `unique`), вместо
  четырёх копий, как в исходном проекте.
- **Индексы** по `(ts)` и `(uri, ts)` покрывают оба вида выборки.

## Лицензия

[MIT](LICENSE)
