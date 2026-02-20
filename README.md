# Go + Jaeger (учебный проект)

Это **учебный проект** для знакомства с распределённым трейсингом в Go через OpenTelemetry и Jaeger.

Цель проекта:
- показать, как строится trace между двумя сервисами;
- показать ручные и автоматические span (HTTP, Postgres, Redis);
- дать простой стенд для практики и экспериментов.

## Что внутри

Проект состоит из 2 сервисов и инфраструктуры:

- `app1` — `transaction-service` (порт в контейнере `8080`)
  - endpoint: `POST /transaction`
  - имитирует обработку транзакции и создаёт span `process_transaction`.

- `app2` — `users-service` (порт в контейнере `8081`)
  - endpoint: `POST /create` — создаёт пользователя в Postgres;
  - endpoint: `GET /user?id=<id>` — читает пользователя из Redis (cache hit) или Postgres (cache miss), затем вызывает `app1`.

- `postgres` — хранение пользователей;
- `redis` — кэш пользователей;
- `jaeger` — приём и просмотр трейсинга.

## Трейсинг (OpenTelemetry)

В проекте используется OTLP по gRPC (`4317`):
- `app1` отправляет трейсы через `otlptracegrpc`;
- `app2` отправляет трейсы через `otlptracegrpc`.

В `app2` дополнительно:
- `otelsql` — автоинструментация SQL-запросов;
- `redisotel` — автоинструментация Redis;
- `otelhttp` — входящие и исходящие HTTP span + propagation (`traceparent`).

## Порты

Из `docker-compose.yml`:
- `app1`: `8082 -> 8080` (на хосте доступен по `localhost:8082`)
- `app2`: `8081 -> 8081`
- `postgres`: `5432 -> 5432`
- `redis`: `6379 -> 6379`
- `jaeger UI`: `16686 -> 16686`
- `jaeger OTLP gRPC`: `4317 -> 4317`
- `jaeger OTLP HTTP`: `4318 -> 4318`

## Запуск

```bash
docker compose up -d --build
```

Проверка контейнеров:

```bash
docker compose ps
```

## Быстрая проверка API

1. Создать пользователя:

```bash
curl -X POST http://localhost:8081/create
```

Ответ будет вида:

```json
{"id":1,"name":"user-12345"}
```

2. Получить пользователя (первый раз обычно `miss`):

```bash
curl -i "http://localhost:8081/user?id=1"
```

3. Повторить тот же запрос (обычно `hit`):

```bash
curl -i "http://localhost:8081/user?id=1"
```

Смотри заголовок `X-Cache`:
- `X-Cache: miss` — данные взяли из Postgres и положили в Redis;
- `X-Cache: hit` — данные отданы из Redis.

## Просмотр трейсинга

Открой Jaeger UI:
- `http://localhost:16686`

Ищи сервисы:
- `users-service`
- `transaction-service`

Пример цепочки в trace:
- входящий `GET /user` в `app2`;
- Redis lookup;
- Postgres query (если miss);
- исходящий вызов в `app1`;
- `POST /transaction` + внутренний span `process_transaction`.

## Важно

В контейнерной сети сервисы обращаются друг к другу по **внутренним портам**.

Если видишь ошибку вида:
- `dial tcp ...:8082: connect: connection refused`

значит межсервисный вызов использует хост-порт (`8082`) вместо контейнерного (`8080`).
Для вызова `app1` из `app2` должен использоваться адрес:
- `http://app1:8080/transaction`

## Назначение проекта

Это не production-решение, а **демо/учебный стенд**:
- часть задержек сделана через `time.Sleep` специально для наглядности trace;
- код и конфиги упрощены для обучения;
- удобно использовать для изучения контекстов, span-ов, propagation и отладки распределённых запросов.
