-- +goose Up

-- Переносим отслеживание состояния весовой (камера / весы) из таблицы polygons
-- в таблицу истории polygons_activity. Таблица создаётся пустой.
ALTER TABLE polygons
    DROP COLUMN IF EXISTS weigh_gate_online,
    DROP COLUMN IF EXISTS weigh_gate_camera_connected,
    DROP COLUMN IF EXISTS weigh_gate_scale_connected,
    DROP COLUMN IF EXISTS weigh_gate_last_seen_at;

CREATE TABLE polygons_activity (
    id            BIGSERIAL PRIMARY KEY,
    polygon_id    BIGINT NOT NULL REFERENCES polygons(id) ON DELETE CASCADE,
    is_online     BOOLEAN NOT NULL DEFAULT TRUE,
    scale_status  VARCHAR(20) NOT NULL CHECK (scale_status IN ('ok', 'malfunction', 'offline')),
    camera_status VARCHAR(20) NOT NULL CHECK (camera_status IN ('ok', 'offline')),
    scale_zero_kg INTEGER,
    created_at    TIMESTAMPTZ(0) NOT NULL DEFAULT NOW(),
    last_seen_at  TIMESTAMPTZ(0) NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_polygons_activity_polygon_created_at
    ON polygons_activity (polygon_id, created_at DESC, id DESC);
CREATE INDEX idx_polygons_activity_created_at
    ON polygons_activity (created_at DESC, id DESC);

-- +goose Down

DROP TABLE IF EXISTS polygons_activity;

ALTER TABLE polygons
    ADD COLUMN IF NOT EXISTS weigh_gate_online           BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS weigh_gate_camera_connected BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS weigh_gate_scale_connected  BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS weigh_gate_last_seen_at     TIMESTAMPTZ(0);
