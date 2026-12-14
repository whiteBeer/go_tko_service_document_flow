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
goose up
docker compose up -d --build tko_service
```
В `.env` уже заданы `GOOSE_DRIVER`, `GOOSE_DBSTRING` и `GOOSE_MIGRATION_DIR`, поэтому достаточно выполнить `goose up` (если переменные окружения загружены в сессию) либо:
```bash
goose -dir migrations postgres "postgresql://root:password@localhost:5435/tko_db?sslmode=disable" up
```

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
