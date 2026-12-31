package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"go_tko_service/internal/dto"
)

var (
	ErrNotFound        = errors.New("not found")
	ErrUniqueViolation = errors.New("unique violation")
)

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

type Polygon struct {
	ID                    int64
	Name                  string
	GpsLat                *float64
	GpsLng                *float64
	ContactName           *string
	ContactPhone          *string
	IsActive              bool
	SortOrder             int
	WeighGateOnline       bool
	WeighGateScaleStatus  *string
	WeighGateCameraStatus *string
	WeighGateScaleZeroKg  *int
	WeighGateLastSeenAt   *time.Time
}

type PolygonActivityRow struct {
	ID           int64
	PolygonID    int64
	PolygonName  string
	ScaleStatus  string
	CameraStatus string
	ScaleZeroKg  *int
	CreatedAt    time.Time
}

type PolygonActivityFilters struct {
	PolygonID          *int64
	ScaleStatus        string
	CameraStatus       string
	DateFromUTC        *time.Time
	DateToExclusiveUTC *time.Time
}

type PolygonActivityPage struct {
	Items      []PolygonActivityRow
	Total      int64
	Page       int
	Limit      int
	TotalPages int
}

type PolygonRepository struct {
	db *pgxpool.Pool
}

func NewPolygonRepository(db *pgxpool.Pool) *PolygonRepository {
	return &PolygonRepository{db: db}
}

const polygonSelectWithActivity = `
	SELECT p.id, p.name, p.gps_lat, p.gps_lng, p.contact_name, p.contact_phone,
	       p.is_active, p.sort_order,
	       COALESCE(a.is_online, FALSE),
	       a.scale_status, a.camera_status, a.scale_zero_kg, a.last_seen_at
	FROM polygons p
	LEFT JOIN LATERAL (
		SELECT is_online, scale_status, camera_status, scale_zero_kg, last_seen_at
		FROM polygons_activity
		WHERE polygon_id = p.id
		ORDER BY created_at DESC, id DESC
		LIMIT 1
	) a ON TRUE
`

func scanPolygon(row pgx.Row) (*Polygon, error) {
	var p Polygon
	err := row.Scan(
		&p.ID, &p.Name, &p.GpsLat, &p.GpsLng, &p.ContactName, &p.ContactPhone,
		&p.IsActive, &p.SortOrder,
		&p.WeighGateOnline, &p.WeighGateScaleStatus, &p.WeighGateCameraStatus, &p.WeighGateScaleZeroKg, &p.WeighGateLastSeenAt,
	)
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (r *PolygonRepository) FindAll(ctx context.Context) ([]Polygon, error) {
	rows, err := r.db.Query(ctx, polygonSelectWithActivity+` ORDER BY p.sort_order ASC, p.name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []Polygon
	for rows.Next() {
		p, err := scanPolygon(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, *p)
	}
	return result, rows.Err()
}

func (r *PolygonRepository) FindActive(ctx context.Context) ([]Polygon, error) {
	rows, err := r.db.Query(ctx, polygonSelectWithActivity+` WHERE p.is_active = TRUE ORDER BY p.sort_order ASC, p.name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []Polygon
	for rows.Next() {
		p, err := scanPolygon(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, *p)
	}
	return result, rows.Err()
}

func (r *PolygonRepository) FindByID(ctx context.Context, id int64) (*Polygon, error) {
	p, err := scanPolygon(r.db.QueryRow(ctx, polygonSelectWithActivity+` WHERE p.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return p, nil
}

func (r *PolygonRepository) CountByIDs(ctx context.Context, ids []int64) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	var count int
	if err := r.db.QueryRow(ctx, `SELECT COUNT(*) FROM polygons WHERE id = ANY($1)`, ids).Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

func (r *PolygonRepository) Create(ctx context.Context, p *Polygon) (*Polygon, error) {
	var created Polygon
	err := r.db.QueryRow(ctx, `
		INSERT INTO polygons (
			name, gps_lat, gps_lng, contact_name, contact_phone, is_active, sort_order
		) VALUES (
			$1, $2, $3, $4, $5, $6, (SELECT COALESCE(MAX(sort_order), 0) + 1 FROM polygons)
		)
		RETURNING id, name, gps_lat, gps_lng, contact_name, contact_phone, is_active, sort_order
	`, p.Name, p.GpsLat, p.GpsLng, p.ContactName, p.ContactPhone, p.IsActive).Scan(
		&created.ID, &created.Name, &created.GpsLat, &created.GpsLng,
		&created.ContactName, &created.ContactPhone, &created.IsActive, &created.SortOrder,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, ErrUniqueViolation
		}
		return nil, err
	}
	return &created, nil
}

func (r *PolygonRepository) Update(ctx context.Context, p *Polygon) (*Polygon, error) {
	query := `
		WITH updated AS (
			UPDATE polygons
			SET name = $1,
			    gps_lat = $2,
			    gps_lng = $3,
			    contact_name = $4,
			    contact_phone = $5,
			    is_active = $6
			WHERE id = $7
			RETURNING id, name, gps_lat, gps_lng, contact_name, contact_phone, is_active, sort_order
		)
		SELECT p.id, p.name, p.gps_lat, p.gps_lng, p.contact_name, p.contact_phone,
		       p.is_active, p.sort_order,
		       COALESCE(a.is_online, FALSE),
		       a.scale_status, a.camera_status, a.scale_zero_kg, a.last_seen_at
		FROM updated p
		LEFT JOIN LATERAL (
			SELECT is_online, scale_status, camera_status, scale_zero_kg, last_seen_at
			FROM polygons_activity
			WHERE polygon_id = p.id
			ORDER BY created_at DESC, id DESC
			LIMIT 1
		) a ON TRUE
	`

	updated, err := scanPolygon(r.db.QueryRow(
		ctx, query,
		p.Name, p.GpsLat, p.GpsLng, p.ContactName, p.ContactPhone, p.IsActive, p.ID,
	))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		if isUniqueViolation(err) {
			return nil, ErrUniqueViolation
		}
		return nil, err
	}
	return updated, nil
}

func (r *PolygonRepository) Reorder(ctx context.Context, entries []dto.PolygonReorderEntry) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	for _, entry := range entries {
		if _, err := tx.Exec(ctx, `UPDATE polygons SET sort_order = $1 WHERE id = $2`, entry.Position, entry.ID); err != nil {
			return err
		}
	}

	return tx.Commit(ctx)
}

// RecordWeighGateHeartbeat фиксирует heartbeat в polygons_activity:
// вставляет новую запись, только если статусы весов/камеры изменились (или записей ещё нет),
// иначе обновляет last_seen_at / is_online / scale_zero_kg у последней записи.
func (r *PolygonRepository) RecordWeighGateHeartbeat(
	ctx context.Context,
	polygonID int64,
	online bool,
	scaleStatus, cameraStatus string,
	scaleZeroKg *int,
	seenAt time.Time,
) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var lockedID int64
	if err := tx.QueryRow(ctx, `SELECT id FROM polygons WHERE id = $1 FOR UPDATE`, polygonID).Scan(&lockedID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}

	var (
		lastID           int64
		lastScaleStatus  string
		lastCameraStatus string
	)
	err = tx.QueryRow(ctx, `
		SELECT id, scale_status, camera_status
		FROM polygons_activity
		WHERE polygon_id = $1
		ORDER BY created_at DESC, id DESC
		LIMIT 1
	`, polygonID).Scan(&lastID, &lastScaleStatus, &lastCameraStatus)

	nowSec := seenAt.UTC().Truncate(time.Second)

	if errors.Is(err, pgx.ErrNoRows) || lastScaleStatus != scaleStatus || lastCameraStatus != cameraStatus {
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO polygons_activity (
				polygon_id, is_online, scale_status, camera_status, scale_zero_kg, created_at, last_seen_at
			) VALUES ($1, $2, $3, $4, $5, $6, $6)
		`, polygonID, online, scaleStatus, cameraStatus, scaleZeroKg, nowSec); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else {
		if _, err := tx.Exec(ctx, `
			UPDATE polygons_activity
			SET is_online = $1,
			    scale_zero_kg = $2,
			    last_seen_at = $3
			WHERE id = $4
		`, online, scaleZeroKg, nowSec, lastID); err != nil {
			return err
		}
	}

	return tx.Commit(ctx)
}

// ExpireStaleWeighGates находит полигоны с протухшим last_seen_at и фиксирует переход в offline.
func (r *PolygonRepository) ExpireStaleWeighGates(ctx context.Context, cutoffUTC, nowUTC time.Time) (int, error) {
	cutoffSec := cutoffUTC.UTC().Truncate(time.Second)
	nowSec := nowUTC.UTC().Truncate(time.Second)

	rows, err := r.db.Query(ctx, `
		SELECT latest.polygon_id
		FROM (
			SELECT DISTINCT ON (polygon_id)
				polygon_id, is_online, last_seen_at
			FROM polygons_activity
			ORDER BY polygon_id, created_at DESC, id DESC
		) latest
		WHERE latest.is_online = TRUE AND latest.last_seen_at < $1
	`, cutoffSec)
	if err != nil {
		return 0, err
	}
	var staleIDs []int64
	for rows.Next() {
		var pid int64
		if err := rows.Scan(&pid); err != nil {
			rows.Close()
			return 0, err
		}
		staleIDs = append(staleIDs, pid)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	expired := 0
	for _, pid := range staleIDs {
		ok, err := r.expireSinglePolygon(ctx, pid, cutoffSec, nowSec)
		if err != nil {
			return expired, err
		}
		if ok {
			expired++
		}
	}
	return expired, nil
}

func (r *PolygonRepository) expireSinglePolygon(ctx context.Context, polygonID int64, cutoffSec, nowSec time.Time) (bool, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var lockedID int64
	if err := tx.QueryRow(ctx, `SELECT id FROM polygons WHERE id = $1 FOR UPDATE`, polygonID).Scan(&lockedID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, err
	}

	var (
		lastID           int64
		lastOnline       bool
		lastScaleStatus  string
		lastCameraStatus string
		lastSeenAt       time.Time
	)
	err = tx.QueryRow(ctx, `
		SELECT id, is_online, scale_status, camera_status, last_seen_at
		FROM polygons_activity
		WHERE polygon_id = $1
		ORDER BY created_at DESC, id DESC
		LIMIT 1
	`, polygonID).Scan(&lastID, &lastOnline, &lastScaleStatus, &lastCameraStatus, &lastSeenAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	// Повторная проверка под блокировкой: если успел прийти свежий heartbeat — не трогаем
	if !lastOnline || !lastSeenAt.Before(cutoffSec) {
		return false, nil
	}

	if lastScaleStatus != dto.ScaleStatusOffline || lastCameraStatus != dto.CameraStatusOffline {
		if _, err := tx.Exec(ctx, `
			INSERT INTO polygons_activity (
				polygon_id, is_online, scale_status, camera_status, scale_zero_kg, created_at, last_seen_at
			) VALUES ($1, FALSE, $2, $3, NULL, $4, $4)
		`, polygonID, dto.ScaleStatusOffline, dto.CameraStatusOffline, nowSec); err != nil {
			return false, err
		}
	} else {
		if _, err := tx.Exec(ctx, `UPDATE polygons_activity SET is_online = FALSE WHERE id = $1`, lastID); err != nil {
			return false, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}

func (r *PolygonRepository) FindActivityPage(ctx context.Context, page, limit int, f PolygonActivityFilters) (*PolygonActivityPage, error) {
	where := []string{"1 = 1"}
	args := make([]any, 0, 8)
	nextArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}

	if f.PolygonID != nil {
		where = append(where, "a.polygon_id = "+nextArg(*f.PolygonID))
	}
	if f.ScaleStatus != "" {
		where = append(where, "a.scale_status = "+nextArg(f.ScaleStatus))
	}
	if f.CameraStatus != "" {
		where = append(where, "a.camera_status = "+nextArg(f.CameraStatus))
	}
	if f.DateFromUTC != nil {
		where = append(where, "a.created_at >= "+nextArg(f.DateFromUTC.UTC()))
	}
	if f.DateToExclusiveUTC != nil {
		where = append(where, "a.created_at < "+nextArg(f.DateToExclusiveUTC.UTC()))
	}

	whereSQL := strings.Join(where, " AND ")

	var total int64
	if err := r.db.QueryRow(ctx, fmt.Sprintf(`SELECT COUNT(*) FROM polygons_activity a WHERE %s`, whereSQL), args...).Scan(&total); err != nil {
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
		SELECT a.id,
		       a.polygon_id,
		       p.name,
		       a.scale_status,
		       a.camera_status,
		       a.scale_zero_kg,
		       a.created_at
		FROM polygons_activity a
		JOIN polygons p ON p.id = a.polygon_id
		WHERE %s
		ORDER BY a.created_at DESC, a.id DESC
		LIMIT %s OFFSET %s
	`, whereSQL, limitPlaceholder, offsetPlaceholder)

	rows, err := r.db.Query(ctx, listQuery, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]PolygonActivityRow, 0)
	for rows.Next() {
		var row PolygonActivityRow
		if err := rows.Scan(
			&row.ID,
			&row.PolygonID,
			&row.PolygonName,
			&row.ScaleStatus,
			&row.CameraStatus,
			&row.ScaleZeroKg,
			&row.CreatedAt,
		); err != nil {
			return nil, err
		}
		items = append(items, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return &PolygonActivityPage{
		Items:      items,
		Total:      total,
		Page:       page,
		Limit:      limit,
		TotalPages: totalPages,
	}, nil
}
