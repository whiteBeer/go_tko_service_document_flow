-- +goose Up

-- ============================================================================
-- НАЧАЛЬНАЯ СХЕМА БД TKO SERVICE
-- Все временные метки хранятся в TIMESTAMPTZ(0) (UTC без микросекунд).
-- Связь «ТС <-> Полигоны» вынесена в нормализованную таблицу vehicle_polygons.
-- ============================================================================

-- Полигоны ТКО
CREATE TABLE polygons (
    id                          BIGSERIAL PRIMARY KEY,
    name                        VARCHAR(255) NOT NULL UNIQUE,
    gps_lat                     DOUBLE PRECISION,
    gps_lng                     DOUBLE PRECISION,
    contact_name                VARCHAR(255),
    contact_phone               VARCHAR(64),
    is_active                   BOOLEAN NOT NULL DEFAULT TRUE,
    sort_order                  INTEGER NOT NULL DEFAULT 0,
    weigh_gate_online           BOOLEAN NOT NULL DEFAULT FALSE,
    weigh_gate_camera_connected BOOLEAN NOT NULL DEFAULT FALSE,
    weigh_gate_scale_connected  BOOLEAN NOT NULL DEFAULT FALSE,
    weigh_gate_last_seen_at     TIMESTAMPTZ(0)
);

-- Суточная аналитика ТКО по полигонам
CREATE TABLE analytics_tko (
    id                      BIGSERIAL PRIMARY KEY,
    polygon_id              BIGINT NOT NULL REFERENCES polygons(id) ON DELETE RESTRICT,
    report_date             DATE NOT NULL,
    garbage_trucks_volume   NUMERIC(14, 3),
    garbage_trucks_weight   NUMERIC(14, 3),
    containers_volume       NUMERIC(14, 3),
    scrap_trucks_volume     NUMERIC(14, 3),
    containers_scrap_weight NUMERIC(14, 3),
    vegetation_volume       NUMERIC(14, 3),
    construction_volume     NUMERIC(14, 3),
    terminal_volume         NUMERIC(14, 3),
    subbotniki_volume       NUMERIC(14, 3),
    machinery_work          TEXT,
    smoke                   TEXT,
    fire_without_mchs       TEXT,
    fire_with_mchs          TEXT,
    irrigation              TEXT,
    comment                 TEXT,
    created_by_id           BIGINT,
    created_at              TIMESTAMPTZ(0) NOT NULL DEFAULT NOW(),
    updated_at              TIMESTAMPTZ(0) NOT NULL DEFAULT NOW(),
    CONSTRAINT uniq_analytics_tko_polygon_date UNIQUE (polygon_id, report_date)
);

-- Отдельный индекс по report_date для выборок по диапазонам дат;
-- пара (polygon_id, report_date) уже покрыта UNIQUE-ограничением.
CREATE INDEX idx_analytics_tko_report_date ON analytics_tko (report_date);

-- Организации-перевозчики полигонов ТКО (плоский справочник: свои филиалы и сторонние контрагенты)
CREATE TABLE organizations (
    id         BIGSERIAL PRIMARY KEY,
    name       VARCHAR(255) NOT NULL,
    dsk_org_id BIGINT UNIQUE,
    inn        VARCHAR(12),
    phone      VARCHAR(100),
    is_active  BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ(0) NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ(0) NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX uniq_organizations_name_lower ON organizations (LOWER(TRIM(name)));
CREATE INDEX idx_organizations_is_active ON organizations (is_active);

-- Справочник транспортных средств полигонов ТКО
CREATE TABLE vehicles (
    id                    BIGSERIAL PRIMARY KEY,
    license_number        VARCHAR(64) NOT NULL UNIQUE,
    model                 VARCHAR(255),
    type                  VARCHAR(255),
    volume                NUMERIC(14, 3),
    compaction_ratio      NUMERIC(14, 3),
    fuel_consumption_norm NUMERIC(14, 3),
    planned_write_off     DATE,
    organization_id       BIGINT REFERENCES organizations(id) ON DELETE RESTRICT,
    driver_id             BIGINT,
    status                VARCHAR(20) NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'inactive', 'written_off')),
    created_by_id         BIGINT,
    updated_by_id         BIGINT,
    created_at            TIMESTAMPTZ(0) NOT NULL DEFAULT NOW(),
    updated_at            TIMESTAMPTZ(0) NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_vehicles_status ON vehicles (status);
CREATE INDEX idx_vehicles_organization_id ON vehicles (organization_id);
CREATE INDEX idx_vehicles_driver_id ON vehicles (driver_id);

-- Связь N:M «автомобиль <-> полигоны»
CREATE TABLE vehicle_polygons (
    vehicle_id BIGINT NOT NULL REFERENCES vehicles(id) ON DELETE CASCADE,
    polygon_id BIGINT NOT NULL REFERENCES polygons(id) ON DELETE CASCADE,
    PRIMARY KEY (vehicle_id, polygon_id)
);

CREATE INDEX idx_vehicle_polygons_polygon ON vehicle_polygons (polygon_id, vehicle_id);

-- Журнал взвешиваний (поступает от weigh-gate)
CREATE TABLE weighings (
    id           BIGSERIAL PRIMARY KEY,
    polygon_id   BIGINT NOT NULL REFERENCES polygons(id) ON DELETE RESTRICT,
    vehicle_id   BIGINT REFERENCES vehicles(id) ON DELETE SET NULL,
    plate        VARCHAR(64) NOT NULL,
    weight_kg    INTEGER NOT NULL,
    weighed_at   TIMESTAMPTZ(0) NOT NULL,
    created_at   TIMESTAMPTZ(0) NOT NULL DEFAULT NOW(),
    CONSTRAINT uniq_weighings_dedup UNIQUE (polygon_id, plate, weight_kg, weighed_at)
);

CREATE INDEX idx_weighings_polygon_weighed_at ON weighings (polygon_id, weighed_at DESC);
CREATE INDEX idx_weighings_weighed_at ON weighings (weighed_at DESC);
CREATE INDEX idx_weighings_vehicle_id ON weighings (vehicle_id);
CREATE INDEX idx_weighings_plate ON weighings (plate);

-- +goose Down
DROP TABLE IF EXISTS weighings;
DROP TABLE IF EXISTS vehicle_polygons;
DROP TABLE IF EXISTS vehicles;
DROP TABLE IF EXISTS organizations;
DROP TABLE IF EXISTS analytics_tko;
DROP TABLE IF EXISTS polygons;
