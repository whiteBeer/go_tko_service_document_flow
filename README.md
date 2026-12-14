# TKO Microservice (`go_tko_service_document_flow`)

Микросервис полигонов ТКО, справочника ТС, весовых станций (`weigh-gate`) и суточной/сводной аналитики ТКО (включая экспорт `.xlsx`).

## Развёртывание

### 1. Сеть и окружение
Убедитесь, что существует внешняя Docker-сеть `project-net`:
```bash
docker network create project-net
```
Создайте `.env` из шаблона и заполните `WEIGH_GATE_API_KEY`, `DIRECTORY_SERVICE_TOKEN` и (при миграции) `SOURCE_PG_DSN`:
```bash
cp .env.example .env
```

### 2. Сборка бинарника для Linux-контейнера
На Windows (PowerShell):
```powershell
$env:GOOS='linux'; $env:GOARCH='amd64'; $env:CGO_ENABLED='0'; go build -o main ./cmd/main.go
```
На Linux / macOS:
```bash
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o main ./cmd/main.go
```

### 3. Запуск контейнеров и миграции схемы (`goose`)
```bash
docker compose up -d tko_db
set -a; source .env; set +a
~/go/bin/goose up
docker compose up -d --build tko_service
```
В `.env` уже заданы `GOOSE_DRIVER`, `GOOSE_DBSTRING` и `GOOSE_MIGRATION_DIR`. Если переменные не экспортированы в shell, можно передать строку подключения явно:
```bash
~/go/bin/goose -dir migrations postgres "postgresql://root:password@localhost:5435/tko_db?sslmode=disable" up
```

## Развёртывание на сервере (пошагово)

> **Важно:** `symfony_documents_flow` обновляйте и мигрируйте **последним шагом** — после переноса и сверки данных в `tko_db` (миграция Symfony удаляет старые таблицы `analytics_tko` и `polygon`).

1. **Бэкап БД Symfony** перед началом работ:
   ```bash
   docker exec postgres sh -c 'pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Fc' > ~/symfony_before_tko_$(date +%F_%H%M).dump
   ```
2. **Убедитесь, что запущен `go_directory_document_flow`** (в одной Docker-сети `project-net` и в одном родительском каталоге с `symfony_documents_flow`).
3. **Клонируйте `go_tko_service_document_flow`** рядом с `symfony_documents_flow` (в `docker-compose.yml` используются относительные пути `../postgres_data_tko` и `../symfony_documents_flow/config/jwt/public.pem`) и настройте `.env`:
   - `ENV=prod`
   - `DB_PORT` — свободный порт на хосте (по умолчанию `5435`; если занят, укажите другой, внутри контейнера сервис всё равно использует `5432`)
   - `DB_PASSWORD` — надёжный пароль
   - `WEIGH_GATE_API_KEY` — пароль для `weigh-gate.exe`
   - `DIRECTORY_SERVICE_TOKEN` — тот же токен, что в `go_directory_document_flow/.env`
   - `SOURCE_PG_DSN` — DSN БД Symfony через внутреннюю сеть `project-net` (`postgresql://<USER>:<PASS>@postgres:5432/<DB>?sslmode=disable`)
4. **Поднимите БД и накатите миграции:**
   ```bash
   docker compose up -d tko_db
   set -a; source .env; set +a
   ~/go/bin/goose up
   ```
5. **Соберите бинарник и запустите сервис:**
   ```bash
   GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o main ./cmd/main.go
   docker compose up -d --build tko_service
   docker logs --tail 20 tko_service
   ```
   В логах должно появиться `TKO service starting port=8091`.
6. **Перенесите данные из Symfony в `tko_db` и проверьте отчёт сверки (`[OK]`):**
   ```bash
   docker exec tko_service ./main -migrate-pg -truncate
   ```
7. **Обновите `pulse_front_document_flow` и перезагрузите Nginx:**
   ```bash
   cd ../pulse_front_document_flow
   git pull && npm ci && npm run build
   docker compose restart next
   docker exec analytics_nginx nginx -t && docker exec analytics_nginx nginx -s reload
   ```
8. **При необходимости долейте взвешивания, очистите `SOURCE_PG_DSN` в `.env` и перезапустите `tko_service`:**
   ```bash
   cd ../go_tko_service_document_flow
   docker exec tko_service ./main -sync-weighings
   # очистите SOURCE_PG_DSN= в .env
   docker compose up -d tko_service
   ```
9. **Только после проверки работы в браузере обновите `symfony_documents_flow`** (`git pull`, `cache:clear`/`cache:warmup` от `www-data`, затем `doctrine:migrations:migrate`).

## Миграция данных из Symfony Postgres → `tko_db`

Укажите в `.env` переменную `SOURCE_PG_DSN` с read-only доступом к БД Symfony.

### Первичная миграция (с сохранением всех ID и переводом naive-дат из `UTC` в `TIMESTAMPTZ(0)`)
```bash
# Локально (Windows/Linux):
go run ./cmd/main.go -migrate-pg -truncate

# Или внутри контейнера tko_service:
docker exec tko_service ./main -migrate-pg -truncate
```
Флаг `-truncate` предварительно очищает все 5 таблиц (`weighings`, `vehicle_polygons`, `vehicles`, `analytics_tko`, `polygons`) перед чистой заливкой. По завершении выводится отчёт сверки числа строк (включая `vehicle_polygons`), `SUM` всех 9 числовых метрик `analytics_tko`, а также `SUM(weight_kg)` и `MIN/MAX(weighed_at)` по `weighings`.

### Идемпотентный долив взвешиваний после переключения Nginx
Если в зазоре перезагрузки nginx в Symfony успели прийти новые события от `weigh-gate.exe`, выполните:
```bash
docker exec tko_service ./main -sync-weighings
```
Команда безопасно дотягивает недостающие взвешивания (`ON CONFLICT (polygon_id, plate, weight_kg, weighed_at) DO NOTHING`), обновляет свежие поля `weigh_gate_*` у полигонов и актуализирует последовательность `weighings_id_seq`.

## Резервное копирование и DbGate

### Бэкап (`pg_dump` / `pg_restore`)
```bash
docker exec tko_postgres pg_dump -U root -d tko_db -Fc > tko_db_backup.dump
docker exec -i tko_postgres pg_restore -U root -d tko_db --clean --if-exists < tko_db_backup.dump
```

### DbGate (порт `8095`)
```bash
docker compose -f docker-compose.dbgate.yml up -d
# Остановка:
docker compose -f docker-compose.dbgate.yml down
```

### Полезные команды
```bash
docker compose logs -f tko_service
go test ./...
```
