-- +goose Up

-- Справочник видов техники для суточной аналитики ТКО
CREATE TABLE analytics_tko_machinery_vehicles (
    id         BIGSERIAL PRIMARY KEY,
    name       VARCHAR(255) NOT NULL,
    is_active  BOOLEAN NOT NULL DEFAULT TRUE,
    sort_order INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ(0) NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ(0) NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX uniq_analytics_tko_machinery_vehicles_name_lower
    ON analytics_tko_machinery_vehicles (LOWER(TRIM(name)));
CREATE INDEX idx_analytics_tko_machinery_vehicles_active_sort
    ON analytics_tko_machinery_vehicles (is_active, sort_order);

-- Набор видов техники по умолчанию для каждого полигона (с порядком строк)
CREATE TABLE analytics_tko_polygon_default_machinery (
    polygon_id           BIGINT NOT NULL REFERENCES polygons(id) ON DELETE CASCADE,
    machinery_vehicle_id BIGINT NOT NULL REFERENCES analytics_tko_machinery_vehicles(id) ON DELETE CASCADE,
    sort_order           INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (polygon_id, machinery_vehicle_id)
);

CREATE INDEX idx_tko_polygon_default_machinery_vehicle
    ON analytics_tko_polygon_default_machinery (machinery_vehicle_id);

-- Суточная работа техники по видам (часы)
CREATE TABLE analytics_tko_external_machinery_works (
    id                   BIGSERIAL PRIMARY KEY,
    analytics_tko_id     BIGINT NOT NULL REFERENCES analytics_tko(id) ON DELETE CASCADE,
    machinery_vehicle_id BIGINT NOT NULL REFERENCES analytics_tko_machinery_vehicles(id) ON DELETE RESTRICT,
    hours                NUMERIC(14, 3) NOT NULL CHECK (hours >= 0),
    sort_order           INTEGER NOT NULL DEFAULT 0,
    created_at           TIMESTAMPTZ(0) NOT NULL DEFAULT NOW(),
    updated_at           TIMESTAMPTZ(0) NOT NULL DEFAULT NOW(),
    CONSTRAINT uniq_analytics_tko_ext_machinery_day_vehicle UNIQUE (analytics_tko_id, machinery_vehicle_id)
);

CREATE INDEX idx_analytics_tko_ext_machinery_vehicle_id
    ON analytics_tko_external_machinery_works (machinery_vehicle_id);

-- Очищаем исторический текст в machinery_work и переводим колонку в NUMERIC(14, 3) для суммы часов
UPDATE analytics_tko SET machinery_work = NULL;

ALTER TABLE analytics_tko
    ALTER COLUMN machinery_work TYPE NUMERIC(14, 3) USING NULL::numeric(14, 3);

-- +goose Down

ALTER TABLE analytics_tko
    ALTER COLUMN machinery_work TYPE TEXT USING machinery_work::text;

DROP TABLE IF EXISTS analytics_tko_external_machinery_works;
DROP TABLE IF EXISTS analytics_tko_polygon_default_machinery;
DROP TABLE IF EXISTS analytics_tko_machinery_vehicles;
