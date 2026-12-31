package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"go_tko_service/internal/helper"
)

type PolygonWeighingStats struct {
	TodayCount    int64
	TotalCount    int64
	LastWeighedAt *time.Time
}

type WeighingRow struct {
	ID                   int64
	PolygonID            int64
	PolygonName          string
	VehicleID            *int64
	VehicleLicenseNumber *string
	VehicleModel         *string
	VehicleType          *string
	VehicleVolume        *float64
	VehicleNetWeight     *float64
	VehicleStatus        *string
	Plate                string
	WeightKg             int
	PhotoKey             *string
	WeighedAt            time.Time
	CreatedAt            time.Time
}

type WeighingFilters struct {
	PolygonID          *int64
	DateFromUTC        *time.Time
	DateToExclusiveUTC *time.Time
	Plate              string
	HasVehicle         *bool
}

type WeighingPage struct {
	Items         []WeighingRow
	Total         int64
	TotalWeightKg int64
	Page          int
	Limit         int
	TotalPages    int
}

type WeighingRepository struct {
	db *pgxpool.Pool
}

func NewWeighingRepository(db *pgxpool.Pool) *WeighingRepository {
	return &WeighingRepository{db: db}
}

// GetPolygonStats возвращает статистику взвешиваний по каждому полигону (за сегодня и всего).
func (r *WeighingRepository) GetPolygonStats(ctx context.Context, todayStartUTC time.Time) (map[int64]PolygonWeighingStats, error) {
	rows, err := r.db.Query(ctx, `
		SELECT polygon_id,
		       COUNT(*) AS total_count,
		       COUNT(*) FILTER (WHERE weighed_at >= $1) AS today_count,
		       MAX(weighed_at) AS last_weighed_at
		FROM weighings
		GROUP BY polygon_id
	`, todayStartUTC.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make(map[int64]PolygonWeighingStats)
	for rows.Next() {
		var pid int64
		var st PolygonWeighingStats
		if err := rows.Scan(&pid, &st.TotalCount, &st.TodayCount, &st.LastWeighedAt); err != nil {
			return nil, err
		}
		result[pid] = st
	}
	return result, rows.Err()
}

// GetSinglePolygonStats возвращает статистику взвешиваний для одного полигона.
func (r *WeighingRepository) GetSinglePolygonStats(ctx context.Context, polygonID int64, todayStartUTC time.Time) (PolygonWeighingStats, error) {
	var st PolygonWeighingStats
	err := r.db.QueryRow(ctx, `
		SELECT COUNT(*) AS total_count,
		       COUNT(*) FILTER (WHERE weighed_at >= $1) AS today_count,
		       MAX(weighed_at) AS last_weighed_at
		FROM weighings
		WHERE polygon_id = $2
	`, todayStartUTC.UTC(), polygonID).Scan(&st.TotalCount, &st.TodayCount, &st.LastWeighedAt)
	if err != nil {
		return PolygonWeighingStats{}, err
	}
	return st, nil
}

func (r *WeighingRepository) FindDuplicateID(
	ctx context.Context,
	polygonID int64,
	plate string,
	weightKg int,
	weighedAtUTC time.Time,
) (int64, bool, error) {
	var id int64
	err := r.db.QueryRow(ctx, `
		SELECT id
		FROM weighings
		WHERE polygon_id = $1 AND plate = $2 AND weight_kg = $3 AND weighed_at = $4
		LIMIT 1
	`, polygonID, plate, weightKg, weighedAtUTC.UTC().Truncate(time.Second)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return id, true, nil
}

// CreateAndMarkOnline атомарно записывает событие взвешивания и продлевает last_seen_at
// у текущей последней записи полигона в polygons_activity, если она находится в статусе онлайн.
func (r *WeighingRepository) CreateAndMarkOnline(
	ctx context.Context,
	polygonID int64,
	vehicleID *int64,
	plate string,
	weightKg int,
	weighedAtUTC time.Time,
	photoKey *string,
	nowUTC time.Time,
) (int64, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	nowSec := nowUTC.UTC().Truncate(time.Second)
	var id int64
	err = tx.QueryRow(ctx, `
		INSERT INTO weighings (polygon_id, vehicle_id, plate, weight_kg, weighed_at, photo_key, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id
	`, polygonID, vehicleID, plate, weightKg, weighedAtUTC.UTC().Truncate(time.Second), photoKey, nowSec).Scan(&id)
	if err != nil {
		if isUniqueViolation(err) {
			return 0, ErrUniqueViolation
		}
		return 0, err
	}

	if _, err := tx.Exec(ctx, `
		UPDATE polygons_activity
		SET last_seen_at = $1
		WHERE id = (
			SELECT id
			FROM polygons_activity
			WHERE polygon_id = $2
			ORDER BY created_at DESC, id DESC
			LIMIT 1
		) AND is_online = TRUE
	`, nowSec, polygonID); err != nil {
		return 0, err
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return id, nil
}

func (r *WeighingRepository) FindPage(ctx context.Context, page, limit int, f WeighingFilters) (*WeighingPage, error) {
	where := []string{"1 = 1"}
	args := make([]any, 0, 8)
	nextArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}

	if f.PolygonID != nil {
		where = append(where, "w.polygon_id = "+nextArg(*f.PolygonID))
	}
	if f.DateFromUTC != nil {
		where = append(where, "w.weighed_at >= "+nextArg(f.DateFromUTC.UTC()))
	}
	if f.DateToExclusiveUTC != nil {
		where = append(where, "w.weighed_at < "+nextArg(f.DateToExclusiveUTC.UTC()))
	}
	if plate := strings.TrimSpace(f.Plate); plate != "" {
		normalized := helper.NormalizeLicenseNumber(plate)
		if normalized == "" {
			where = append(where, "1 = 0")
		} else {
			pattern := "%" + helper.EscapeLike(normalized) + "%"
			where = append(where, "w.plate ILIKE "+nextArg(pattern)+` ESCAPE '\'`)
		}
	}
	if f.HasVehicle != nil {
		if *f.HasVehicle {
			where = append(where, "w.vehicle_id IS NOT NULL")
		} else {
			where = append(where, "w.vehicle_id IS NULL")
		}
	}

	whereSQL := strings.Join(where, " AND ")

	var total, totalWeight int64
	summaryQuery := fmt.Sprintf(`SELECT COUNT(*), COALESCE(SUM(w.weight_kg), 0) FROM weighings w WHERE %s`, whereSQL)
	if err := r.db.QueryRow(ctx, summaryQuery, args...).Scan(&total, &totalWeight); err != nil {
		return nil, err
	}

	totalPages := 1
	if total > 0 {
		totalPages = int((total + int64(limit) - 1) / int64(limit))
	}
	offset := (page - 1) * limit

	limitPlaceholder := nextArg(limit)
	offsetPlaceholder := nextArg(offset)

	listQuery := fmt.Sprintf(`
		SELECT w.id,
		       w.polygon_id,
		       p.name,
		       w.vehicle_id,
		       v.license_number,
		       v.model,
		       v.type,
		       v.volume::double precision,
		       v.net_weight::double precision,
		       v.status,
		       w.plate,
		       w.weight_kg,
		       w.photo_key,
		       w.weighed_at,
		       w.created_at
		FROM weighings w
		JOIN polygons p ON p.id = w.polygon_id
		LEFT JOIN vehicles v ON v.id = w.vehicle_id
		WHERE %s
		ORDER BY w.weighed_at DESC, w.id DESC
		LIMIT %s OFFSET %s
	`, whereSQL, limitPlaceholder, offsetPlaceholder)

	rows, err := r.db.Query(ctx, listQuery, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]WeighingRow, 0)
	for rows.Next() {
		var row WeighingRow
		if err := rows.Scan(
			&row.ID,
			&row.PolygonID,
			&row.PolygonName,
			&row.VehicleID,
			&row.VehicleLicenseNumber,
			&row.VehicleModel,
			&row.VehicleType,
			&row.VehicleVolume,
			&row.VehicleNetWeight,
			&row.VehicleStatus,
			&row.Plate,
			&row.WeightKg,
			&row.PhotoKey,
			&row.WeighedAt,
			&row.CreatedAt,
		); err != nil {
			return nil, err
		}
		items = append(items, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return &WeighingPage{
		Items:         items,
		Total:         total,
		TotalWeightKg: totalWeight,
		Page:          page,
		Limit:         limit,
		TotalPages:    totalPages,
	}, nil
}

func (r *WeighingRepository) FindByID(ctx context.Context, id int64) (*WeighingRow, error) {
	var row WeighingRow
	err := r.db.QueryRow(ctx, `
		SELECT w.id,
		       w.polygon_id,
		       p.name,
		       w.vehicle_id,
		       v.license_number,
		       v.model,
		       v.type,
		       v.volume::double precision,
		       v.net_weight::double precision,
		       v.status,
		       w.plate,
		       w.weight_kg,
		       w.photo_key,
		       w.weighed_at,
		       w.created_at
		FROM weighings w
		JOIN polygons p ON p.id = w.polygon_id
		LEFT JOIN vehicles v ON v.id = w.vehicle_id
		WHERE w.id = $1
	`, id).Scan(
		&row.ID,
		&row.PolygonID,
		&row.PolygonName,
		&row.VehicleID,
		&row.VehicleLicenseNumber,
		&row.VehicleModel,
		&row.VehicleType,
		&row.VehicleVolume,
		&row.VehicleNetWeight,
		&row.VehicleStatus,
		&row.Plate,
		&row.WeightKg,
		&row.PhotoKey,
		&row.WeighedAt,
		&row.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func (r *WeighingRepository) Update(ctx context.Context, id int64, plate string, vehicleID *int64, weightKg int) (*WeighingRow, error) {
	tag, err := r.db.Exec(ctx, `
		UPDATE weighings
		SET plate = $1,
		    vehicle_id = $2,
		    weight_kg = $3
		WHERE id = $4
	`, plate, vehicleID, weightKg, id)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, ErrUniqueViolation
		}
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrNotFound
	}
	return r.FindByID(ctx, id)
}

func (r *WeighingRepository) Delete(ctx context.Context, id int64) (*string, error) {
	var photoKey *string
	err := r.db.QueryRow(ctx, `DELETE FROM weighings WHERE id = $1 RETURNING photo_key`, id).Scan(&photoKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return photoKey, nil
}
