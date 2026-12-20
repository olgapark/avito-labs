# TripGo

## Архитектура

Путь запроса

```text
HTTP / gRPC / Kafka consumer → usecase → repository → PostgreSQL
                                  ↓
                                domain
```

- `internal/http` - разбирает запросы, вызывает сценарии и переводит ошибки в HTTP-ответы.
- `internal/grpc` — преобразует protobuf-сообщения и вызывает те же сценарии, что и HTTP.
- `internal/consumer/tripcommands` — разбирает команды Kafka и отправляет необработанные сообщения в DLQ.
- `internal/usecase` - сценарии создания, получения и завершения поездки; управляет транзакциями.
- `internal/domain/trip` - модель поездки, валидация, переходы статусов и бизнес-ошибки. Не зависит от HTTP и БД.
- `internal/model` - общие имена доменных типов для обмена между слоями.
- `internal/repository/trip` - SQL-запросы и преобразование данных БД в модель поездки.
- `internal/infra` - подключение к PostgreSQL, менеджер транзакций, логи, метрики и трейсы.

Зависимости направлены к модели и домену. HTTP не импортирует конкретные usecase,
а usecase не импортирует репозиторий и инфраструктуру: они вызывают зависимости через интерфейсы.
`cmd/service` запускает приложение, а `internal/container` создаёт реализации и связывает их через конструкторы.

Интерфейсы объявлены в `contract.go` на стороне потребителя:

- В HTTP: `usecase` - только нужный обработчику метод `Execute`.
- В usecase: `tripRepository` - нужные сценарию операции с поездками; `txManager` - выполнение операций одной транзакцией; `metrics` - запись метрик.
- В репозитории и инфраструктуре: `database`, `beginner`, `activeTrips` - доступ к SQL, открытию транзакций и подсчёту активных поездок.

Так каждый пакет задаёт только нужные ему методы. Реализацию можно заменить,
а в unit-тестах передать моки без запуска HTTP-сервера и PostgreSQL.

Скриншоты из Grafana и Jaeger находятся в [screenshots/](screenshots/).

## gRPC API

| Метод | Назначение |
| --- | --- |
| `CreateTrip` | Создать поездку |
| `GetTrip` | Получить поездку по ID |
| `FinishTrip` | Завершить поездку |
| `AddPosition` | Сохранить координату поездки |
| `ListPositions` | Получить координаты поездки с фильтрацией по времени и лимитом |

| Ошибка | gRPC | HTTP |
| --- | --- | --- |
| Ошибка валидации | `INVALID_ARGUMENT` | `400` |
| `ErrTripNotFound` | `NOT_FOUND` | `404` |
| `ErrTripCompleted` | `FAILED_PRECONDITION` | `409` |
| `ErrDriverBusy` | `ALREADY_EXISTS` | `409` |
| Прочие ошибки | `INTERNAL` | `500` |

```bash
grpcurl -plaintext localhost:9091 list
grpcurl -plaintext -d '{"service":"tripgo.trip.v1.TripService"}' \
  localhost:9091 grpc.health.v1.Health/Check
```

## События и команды Kafka

Топики создаёт `tripgoctl`

| Топик | Назначение и формат | Ключ | Заголовки |
| --- | --- | --- | --- |
| `trip.events.v1` | Сервис публикует JSON `TripCompletedEvent` для внешних потребителей | `trip_id` | `event_type=trip.completed`, `event_id` (тот же UUID, что в JSON), `content-type=application/json`, `traceparent` |
| `trip.commands.v1` | Сервис читает JSON `CreateTripCommand` в группе `trip-service` | `driver_id` | `content-type=application/json`. При наличии `traceparent` сервис продолжает трейс |
| `trip.commands.v1.dlq` | Сервис сохраняет исходное тело необработанной команды, включая невалидный JSON | Исходный ключ | Исходные заголовки и `dlq.reason`, `dlq.error`, `dlq.original_topic`, `dlq.original_partition`, `dlq.original_offset`, `dlq.occurred_at` |

Ключ `driver_id` направляет команды для одного водителя в одну партицию.
Сервис обрабатывает сообщения внутри партиции по порядку, а разные партиции
обрабатывает параллельно с ограничением `CONSUMER_WORKERS`.

### Обработка команд и DLQ

1. Валидная команда создаёт поездку и сохраняет `command_id` в `processed_commands`
   в одной транзакции
2. При повторной доставке сохранённый `command_id` даёт результат `duplicate`
3. Ошибка разбора, валидации или создания поездки отправляет сообщение в DLQ.
   После подтверждения записи в DLQ consumer коммитит оффсет и обрабатывает
   следующие сообщения. `dlq.reason` содержит `invalid_message`, `validation`,
   `driver_busy` или `processing_error`, а `dlq.error` — текст ошибки.
4. Если публикация в DLQ или коммит оффсета завершились ошибкой, consumer может
   прочитать сообщение повторно. При сбое между записью в DLQ и коммитом оффсета
   запись в DLQ может продублироваться.

### Где может потеряться событие завершения поездки

Сервис публикует `trip.completed` после коммита транзакции PostgreSQL. Если
процесс упадёт между коммитом и публикацией или брокер окажется недоступен до
истечения таймаута, поездка останется завершённой, а событие может не попасть в
топик

## Опрос устаревших поездок

```text
Сканер → очередь → пул воркеров → Push Service
```  
Если очередь заполнена, сканер сразу пропускает задачу, пишет предупреждение
и увеличивает `tripgo.stale_checks{result="dropped"}`. Поездка снова попадёт
в выборку на следующем тике, если к тому моменту она всё ещё активна  

| Переменная | По умолчанию | Назначение |
| --- | --- | --- |
| `POSITION_CHECK_INTERVAL` | `30s` | Период сканирования |
| `POSITION_STALE_AFTER` | `60s` | Порог устаревания координаты или начала поездки |
| `POSITION_WORKERS` | `4` | Количество воркеров |
| `POSITION_QUEUE_SIZE` | `100` | Ёмкость очереди |
| `PUSH_GRPC_ADDR` | Из `.env`, который создаёт `tripgoctl` | Адрес gRPC-сервера Push Service |
| `PUSH_REQUEST_TIMEOUT` | `1s` | Общий бюджет задачи воркера, включая все попытки `SendPush` и паузы между ними |
| `DATABASE_QUERY_TIMEOUT` | Задаётся в `.env` | Таймаут запроса к PostgreSQL |
| `SHUTDOWN_TIMEOUT` | Задаётся в `.env` | Общий бюджет остановки сервиса |  

## Устойчивость

| Переменная | По умолчанию | Назначение |
| --- | --- | --- |
| `PUSH_RETRY_MAX_ATTEMPTS` | `3` | Максимум попыток, включая первую |
| `PUSH_ATTEMPT_TIMEOUT` | `200ms` | Таймаут одного вызова `SendPush` в пределах общего бюджета `PUSH_REQUEST_TIMEOUT` |
| `PUSH_BACKOFF_INITIAL` | `100ms` | Начальная пауза |
| `PUSH_BACKOFF_MAX` | `2s` | Верхняя граница паузы backoff |
| `PUSH_BACKOFF_MULTIPLIER` | `2.0` | Множитель роста паузы |
| `PUSH_BACKOFF_JITTER` | `0.2` | Доля случайного отклонения |
| `PUSH_RATE_LIMIT_RPS` | `20` | Скорость пополнения токенов в секунду |
| `PUSH_RATE_LIMIT_BURST` | `40` | Максимальный запас токенов |

Push Service вызывается повторно при `UNAVAILABLE`, `DEADLINE_EXCEEDED` и
`RESOURCE_EXHAUSTED`. При `RESOURCE_EXHAUSTED` метаданные `retry-after`
задают паузу, если содержат корректное значение. В остальных случаях
используется экспоненциальная задержка со случайным отклонением. Если пауза
исчерпает оставшийся бюджет, задача завершается сразу. `INVALID_ARGUMENT`,
отмена контекста и остальные постоянные ошибки завершают вызов.

Для публикации в Kafka действуют те же настройки backoff и числа попыток.
Повторяются временные ошибки брокера и сети, включая таймауты. Постоянные
ошибки вроде отказа в доступе возвращаются сразу. Общий бюджет публикации
задаёт `BROKER_REQUEST_TIMEOUT`.

Все воркеры делят один token bucket. Каждая попытка обращения к Push Service
тратит токен. Если токены закончились, задача сразу завершается с ошибкой и
освобождает воркер. Если координата всё ещё нужна, сканер снова подберёт поездку
на следующем тике.

## Вариант B. Кеш поездок

| Переменная | По умолчанию | Назначение |
| --- | --- | --- |
| `CACHE_TTL` | `30s` | Время жизни записи с момента загрузки |
| `CACHE_MAX_ENTRIES` | `10000` | Максимум записей во всех шардах |
| `CACHE_SHARDS` | `16` | Число шардов, не больше `CACHE_MAX_ENTRIES` |

Долю попаданий можно смотреть по `tripgo.cache.requests{result}` (`hit`, `miss`).
`tripgo.cache.size` показывает число записей, а `tripgo.cache.evictions{reason}`
считает удаления по причинам `capacity`, `expired` и `invalidated`.
Записи инвалидируются после фиксации транзакции создания поездки, сохранения
координаты или завершения поездки.

## Запуск

```bash
tripgoctl cluster start
tripgoctl environment start
tripgoctl connect
```

`tripgoctl environment start` создаёт `.env` с настройками окружения.
`.env.example` содержит пример переменных; значения подключения к БД нужно
подставить из своего окружения. Сгенерированный `.env` заменять примером не нужно.

Для запуска на хосте примените миграции из `.env`, включая `005` с таблицей
`processed_commands`, и запустите сервис.

```bash
make migrate-up
make migrate-status
make run
```

Для Docker Compose сначала поднимите окружение лабораторной работы 5 через
`tripgoctl`. Compose подключает приложение к сети `kind` и применяет миграции
к отдельной PostgreSQL в сервисе `postgres`.

```bash
export POSTGRES_PASSWORD='<пароль для PostgreSQL в Compose>'
docker compose up --build -d
curl -f http://localhost:8080/ready
```

В Compose Kafka-клиент подключается к Redpanda по
`tripgo-local-control-plane:30502`. Тот же адрес используется, когда брокер
возвращает `localhost:25092` в Kafka-метаданных. Для другого брокера задайте
`DOCKER_BROKER_BROKERS` и оставьте `DOCKER_BROKER_DIAL_OVERRIDE` пустой, если
адреса из метаданных доступны из контейнера.

Остановка Compose

```bash
docker compose down
```

## Тесты

```bash
make test
make migrate-up
make test-integration
make lint
```

## Список env-переменных  

- HTTP_PORT - порт хоста для публикации сервера через Docker Compose  
- `GRPC_ADDR` — адрес gRPC-сервера при запуске на хосте, по умолчанию `:9091`
- `GRPC_PORT` — порт хоста для gRPC в Docker Compose, по умолчанию `9091`
- `DOCKER_PUSH_GRPC_ADDR` — адрес Push Service для Compose, по умолчанию `tripgo-local-control-plane:30509`
- `BROKER_BROKERS` — адреса Kafka через запятую для запуска на хосте, задаются в `.env`
- `DOCKER_BROKER_BROKERS` — начальные адреса Kafka для Compose, по умолчанию `tripgo-local-control-plane:30502`
- `BROKER_DIAL_OVERRIDE` — необязательная подмена одного адреса Kafka в формате `исходный:порт=доступный:порт`. В Compose задаётся через `DOCKER_BROKER_DIAL_OVERRIDE`
- `BROKER_REQUEST_TIMEOUT` — таймаут публикации и запросов consumer к брокеру, по умолчанию `3s`
- `TRIP_EVENTS_TOPIC`, `TRIP_COMMANDS_TOPIC`, `TRIP_COMMANDS_DLQ_TOPIC` — имена топиков
- `CONSUMER_GROUP` — группа обработки команд, по умолчанию `trip-service`
- `CONSUMER_WORKERS` — максимум параллельно обрабатываемых партиций, по умолчанию `4`
- LOG_LEVEL - уровень подробности логов  
- SHUTDOWN_TIMEOUT - время ожидания сервера после получения сигнала на остановку
- DATABASE_URL - строка подключения к бд
- DATABASE_MAX_CONNS - макс. количество одновременных соединений
- DATABASE_MIN_CONNS - мин. количество одновременных соединений
- DATABASE_CONNECT_TIMEOUT - макс. время ожидания подключения приложения к бд
- DATABASE_QUERY_TIMEOUT - макс. время выполнения одного запроса к бд
- DATABASE_MAX_CONN_LIFETIME - макс. время жизни соединения между бд и приложением
- HTTP_READ_TIMEOUT - макс. время чтения запроса, включая тело
- HTTP_READ_HEADER_TIMEOUT - макс. время чтения заголовков запроса
- HTTP_WRITE_TIMEOUT - макс. время для записи ответа от сервера клиенту
- HTTP_IDLE_TIMEOUT - макс. время в течение которого http-соединение может оставаться открытым без активности
- POSTGRES_PASSWORD - пароль PostgreSQL в Docker Compose
- OTEL_SERVICE_NAME - имя сервиса в телеметрии
- OTEL_EXPORTER_OTLP_ENDPOINT - адрес коллектора для запуска приложения на хосте
- DOCKER_OTEL_EXPORTER_OTLP_ENDPOINT - адрес коллектора для приложения в Docker
- OTEL_EXPORTER_OTLP_PROTOCOL - протокол OTLP: `http/protobuf` или `grpc`
- OTEL_TRACES_SAMPLER - стратегия сэмплирования трейсов

## Решения

1. Был выбран уровень изоляции Read Committed.
  При выборе Repeatable Read:  транзакция 1 считывает поездку со статусом "active". После этого транзакция 2 может изменить её статус на "completed" и зафиксировать изменения, но транзакция 1 в рамках своего снимка продолжит видеть прежнее состояние. Если затем транзакция 1 сама попытается изменить эту же строку, может возникнуть конфликт, из-за которого транзакцию придётся откатить и повторить. Для нашего сервиса не нужна такая строгая изоляция, мы в таких случаях можем использовать UPDATE ... WHERE status = 'active'  

2. Менеджер транзакций реализован через метод `Do(ctx, fn)`.

  Он открывает транзакцию с уровнем изоляции Read Committed,
  сохраняет её в контексте и вызывает переданную функцию.
  Если функция завершилась успешно, то выполняется "commit". При ошибке или панике выполнится "rollback".

  Репозиторий получает транзакцию из контекста. Если её нет,
  запрос выполняется через пул соединений. Если `Do` вызывается внутри другой транзакции, новая транзакция не создаётся, а используется уже существующая.

  Создание поездки и запись в историю статусов выполняются в одном `Do`,
  поэтому сохраняются либо обе записи, либо ни одна.

3. Запрет на две активные поездки был сделан через частичный уникальный индекс.  

Он проверяет уникальность значений(driver_id), которые подходят под условие(status='active') и выведет ошибку.

## Docker

Сборка: 

```bash
docker compose up --build
```

Размер Docker образа приложения: 41.1MB
