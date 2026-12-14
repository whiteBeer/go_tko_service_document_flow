package repository

import (
	"context"
	"errors"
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
	ID                       int64
	Name                     string
	GpsLat                   *float64
	GpsLng                   *float64
	ContactName              *string
	ContactPhone             *string
	IsActive                 bool
	SortOrder                int
	WeighGateOnline          bool
	WeighGateCameraConnected bool
	WeighGateScaleConnected  bool
	WeighGateLastSeenAt      *time.Time
}

type PolygonRepository struct {
	db *pgxpool.Pool
}

func NewPolygonRepository(db *pgxpool.Pool) *PolygonRepository {
	return &PolygonRepository{db: db}
}

const polygonColumns = `
	id, name, gps_lat, gps_lng, contact_name, contact_phone,
	is_active, sort_order,
	weigh_gate_online, weigh_gate_camera_connected, weigh_gate_scale_connected, weigh_gate_last_seen_at
`

func scanPolygon(row pgx.Row) (*Polygon, error) {
	var p Polygon
	err := row.Scan(
		&p.ID, &p.Name, &p.GpsLat, &p.GpsLng, &p.ContactName, &p.ContactPhone,
		&p.IsActive, &p.SortOrder,
		&p.WeighGateOnline, &p.WeighGateCameraConnected, &p.WeighGateScaleConnected, &p.WeighGateLastSeenAt,
	)
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (r *PolygonRepository) FindAll(ctx context.Context) ([]Polygon, error) {
	rows, err := r.db.Query(ctx, `SELECT `+polygonColumns+` FROM polygons ORDER BY sort_order ASC, name ASC`)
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
	rows, err := r.db.Query(ctx, `SELECT `+polygonColumns+` FROM polygons WHERE is_active = TRUE ORDER BY sort_order ASC, name ASC`)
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
	p, err := scanPolygon(r.db.QueryRow(ctx, `SELECT `+polygonColumns+` FROM polygons WHERE id = $1`, id))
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
	query := `
		INSERT INTO polygons (
			name, gps_lat, gps_lng, contact_name, contact_phone, is_active, sort_order
		) VALUES (
			$1, $2, $3, $4, $5, $6, (SELECT COALESCE(MAX(sort_order), 0) + 1 FROM polygons)
		)
		RETURNING ` + polygonColumns

	created, err := scanPolygon(r.db.QueryRow(
		ctx, query,
		p.Name, p.GpsLat, p.GpsLng, p.ContactName, p.ContactPhone, p.IsActive,
	))
	if err != nil {
		if isUniqueViolation(err) {
			return nil, ErrUniqueViolation
		}
		return nil, err
	}
	return created, nil
}

func (r *PolygonRepository) Update(ctx context.Context, p *Polygon) (*Polygon, error) {
	query := `
		UPDATE polygons
		SET name = $1,
		    gps_lat = $2,
		    gps_lng = $3,
		    contact_name = $4,
		    contact_phone = $5,
		    is_active = $6
		WHERE id = $7
		RETURNING ` + polygonColumns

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

func (r *PolygonRepository) UpdateWeighGateHeartbeat(
	ctx context.Context,
	polygonID int64,
	online, cameraConnected, scaleConnected bool,
	seenAt time.Time,
) error {
	tag, err := r.db.Exec(ctx, `
		UPDATE polygons
		SET weigh_gate_online = $1,
		    weigh_gate_camera_connected = $2,
		    weigh_gate_scale_connected = $3,
		    weigh_gate_last_seen_at = $4
		WHERE id = $5
	`, online, cameraConnected, scaleConnected, seenAt.UTC().Truncate(time.Second), polygonID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
