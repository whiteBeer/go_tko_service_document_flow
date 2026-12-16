package repository

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrMachineryVehicleNameExists = errors.New("machinery vehicle name already exists")
	ErrMachineryVehicleHasWorks   = errors.New("machinery vehicle has linked works")
)

type MachineryVehicle struct {
	ID                int64
	Name              string
	IsActive          bool
	SortOrder         int
	DefaultPolygonIDs []int64
	WorksCount        int64
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

type MachineryVehicleRepository struct {
	db *pgxpool.Pool
}

func NewMachineryVehicleRepository(db *pgxpool.Pool) *MachineryVehicleRepository {
	return &MachineryVehicleRepository{db: db}
}

const machineryVehicleSelectCols = `
	v.id,
	v.name,
	v.is_active,
	v.sort_order,
	COALESCE(
		(SELECT ARRAY_AGG(pm.polygon_id ORDER BY pm.polygon_id)
		 FROM analytics_tko_polygon_default_machinery pm
		 WHERE pm.machinery_vehicle_id = v.id),
		'{}'::bigint[]
	) AS default_polygon_ids,
	COUNT(w.id) AS works_count,
	v.created_at,
	v.updated_at
`

func scanMachineryVehicle(row pgx.Row) (*MachineryVehicle, error) {
	var v MachineryVehicle
	err := row.Scan(
		&v.ID,
		&v.Name,
		&v.IsActive,
		&v.SortOrder,
		&v.DefaultPolygonIDs,
		&v.WorksCount,
		&v.CreatedAt,
		&v.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	if v.DefaultPolygonIDs == nil {
		v.DefaultPolygonIDs = []int64{}
	}
	return &v, nil
}

func (r *MachineryVehicleRepository) FindAll(ctx context.Context) ([]MachineryVehicle, error) {
	rows, err := r.db.Query(ctx, `
		SELECT `+machineryVehicleSelectCols+`
		FROM analytics_tko_machinery_vehicles v
		LEFT JOIN analytics_tko_external_machinery_works w ON w.machinery_vehicle_id = v.id
		GROUP BY v.id
		ORDER BY v.sort_order ASC, v.name ASC, v.id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make([]MachineryVehicle, 0)
	for rows.Next() {
		v, err := scanMachineryVehicle(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, *v)
	}
	return result, rows.Err()
}

func (r *MachineryVehicleRepository) FindActiveDefaultsByPolygon(ctx context.Context, polygonID int64) ([]MachineryVehicle, error) {
	rows, err := r.db.Query(ctx, `
		SELECT v.id, v.name, v.is_active, pm.sort_order, v.created_at, v.updated_at
		FROM analytics_tko_polygon_default_machinery pm
		JOIN analytics_tko_machinery_vehicles v ON v.id = pm.machinery_vehicle_id
		WHERE pm.polygon_id = $1 AND v.is_active = TRUE
		ORDER BY pm.sort_order ASC, v.sort_order ASC, v.name ASC, v.id ASC
	`, polygonID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make([]MachineryVehicle, 0)
	for rows.Next() {
		var v MachineryVehicle
		if err := rows.Scan(
			&v.ID, &v.Name, &v.IsActive, &v.SortOrder, &v.CreatedAt, &v.UpdatedAt,
		); err != nil {
			return nil, err
		}
		result = append(result, v)
	}
	return result, rows.Err()
}

func (r *MachineryVehicleRepository) FindByID(ctx context.Context, id int64) (*MachineryVehicle, error) {
	v, err := scanMachineryVehicle(r.db.QueryRow(ctx, `
		SELECT `+machineryVehicleSelectCols+`
		FROM analytics_tko_machinery_vehicles v
		LEFT JOIN analytics_tko_external_machinery_works w ON w.machinery_vehicle_id = v.id
		WHERE v.id = $1
		GROUP BY v.id
	`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return v, nil
}

func (r *MachineryVehicleRepository) FindByIDs(ctx context.Context, ids []int64) (map[int64]MachineryVehicle, error) {
	result := make(map[int64]MachineryVehicle, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	rows, err := r.db.Query(ctx, `
		SELECT id, name, is_active, sort_order, created_at, updated_at
		FROM analytics_tko_machinery_vehicles
		WHERE id = ANY($1)
	`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var v MachineryVehicle
		if err := rows.Scan(
			&v.ID, &v.Name, &v.IsActive, &v.SortOrder, &v.CreatedAt, &v.UpdatedAt,
		); err != nil {
			return nil, err
		}
		result[v.ID] = v
	}
	return result, rows.Err()
}

func (r *MachineryVehicleRepository) Create(ctx context.Context, v *MachineryVehicle) (*MachineryVehicle, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	nowSec := v.CreatedAt.UTC().Truncate(time.Second)
	var id int64
	err = tx.QueryRow(ctx, `
		INSERT INTO analytics_tko_machinery_vehicles (name, is_active, sort_order, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id
	`, v.Name, v.IsActive, v.SortOrder, nowSec, nowSec).Scan(&id)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, ErrMachineryVehicleNameExists
		}
		return nil, err
	}

	if err := syncVehicleDefaultPolygonsTx(ctx, tx, id, v.DefaultPolygonIDs); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return r.FindByID(ctx, id)
}

func (r *MachineryVehicleRepository) Update(ctx context.Context, v *MachineryVehicle, syncDefaultPolygons bool) (*MachineryVehicle, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	nowSec := v.UpdatedAt.UTC().Truncate(time.Second)
	tag, err := tx.Exec(ctx, `
		UPDATE analytics_tko_machinery_vehicles
		SET name = $1,
		    is_active = $2,
		    sort_order = $3,
		    updated_at = $4
		WHERE id = $5
	`, v.Name, v.IsActive, v.SortOrder, nowSec, v.ID)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, ErrMachineryVehicleNameExists
		}
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrNotFound
	}

	if syncDefaultPolygons {
		if err := syncVehicleDefaultPolygonsTx(ctx, tx, v.ID, v.DefaultPolygonIDs); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return r.FindByID(ctx, v.ID)
}

func (r *MachineryVehicleRepository) SetPolygonDefaults(ctx context.Context, polygonID int64, vehicleIDs []int64) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `
		DELETE FROM analytics_tko_polygon_default_machinery
		WHERE polygon_id = $1
	`, polygonID); err != nil {
		return err
	}

	for idx, vid := range vehicleIDs {
		if _, err := tx.Exec(ctx, `
			INSERT INTO analytics_tko_polygon_default_machinery (polygon_id, machinery_vehicle_id, sort_order)
			VALUES ($1, $2, $3)
		`, polygonID, vid, idx); err != nil {
			return err
		}
	}

	return tx.Commit(ctx)
}

func (r *MachineryVehicleRepository) Delete(ctx context.Context, id int64) error {
	tag, err := r.db.Exec(ctx, `DELETE FROM analytics_tko_machinery_vehicles WHERE id = $1`, id)
	if err != nil {
		if isForeignKeyViolation(err) {
			return ErrMachineryVehicleHasWorks
		}
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func syncVehicleDefaultPolygonsTx(ctx context.Context, tx pgx.Tx, vehicleID int64, polygonIDs []int64) error {
	if len(polygonIDs) == 0 {
		_, err := tx.Exec(ctx, `
			DELETE FROM analytics_tko_polygon_default_machinery
			WHERE machinery_vehicle_id = $1
		`, vehicleID)
		return err
	}

	if _, err := tx.Exec(ctx, `
		DELETE FROM analytics_tko_polygon_default_machinery
		WHERE machinery_vehicle_id = $1 AND NOT (polygon_id = ANY($2))
	`, vehicleID, polygonIDs); err != nil {
		return err
	}

	for _, pid := range polygonIDs {
		if _, err := tx.Exec(ctx, `
			INSERT INTO analytics_tko_polygon_default_machinery (polygon_id, machinery_vehicle_id, sort_order)
			VALUES (
				$1,
				$2,
				(SELECT COALESCE(MAX(sort_order) + 1, 0) FROM analytics_tko_polygon_default_machinery WHERE polygon_id = $1)
			)
			ON CONFLICT (polygon_id, machinery_vehicle_id) DO NOTHING
		`, pid, vehicleID); err != nil {
			return err
		}
	}
	return nil
}
