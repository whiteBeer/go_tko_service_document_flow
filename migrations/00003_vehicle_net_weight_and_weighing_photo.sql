-- +goose Up

ALTER TABLE vehicles
    ADD COLUMN net_weight NUMERIC(14, 3);

ALTER TABLE weighings
    ADD COLUMN photo_key VARCHAR(255);

-- +goose Down

ALTER TABLE weighings
    DROP COLUMN IF EXISTS photo_key;

ALTER TABLE vehicles
    DROP COLUMN IF EXISTS net_weight;
