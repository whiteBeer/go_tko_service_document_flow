package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"go_tko_service/internal/dto"
	"go_tko_service/internal/helper"
)

type Vehicle struct {
	ID                  int64
	LicenseNumber       string
	PolygonIDs          []int64
	Model               *string
	Type                *string
	Volume              *float64
	NetWeight           *float64
	CompactionRatio     *float64
	FuelConsumptionNorm *float64
	PlannedWriteOff      *string
	OrganizationID       *int64
	OrganizationName     *string
	OrganizationIsActive *bool
	DriverID             *int64
	Status              string
	CreatedByID         *int64
	UpdatedByID         *int64
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

type VehicleWriteInput struct {
	LicenseNumber       string
	Model               *string
	Type                *string
	Volume              *string // NUMERIC(14,3) в строковом формате "0.000"
	NetWeight           *string
	CompactionRatio     *string
	FuelConsumptionNorm *string
	PlannedWriteOff     *string // "YYYY-MM-DD"
	OrganizationID      *int64
	DriverID            *int64
	Status              string
	PolygonIDs          []int64
	UpdatePolygons      bool
	ActorID             int64
	Now                 time.Time
}

type VehicleFilters struct {
	PolygonID      *int64
	OrganizationID *int64
	Status         string
	Search         string
}

type VehiclePage struct {
	Items      []Vehicle
	Total      int64
	Page       int
	Limit      int
	TotalPages int
}

type VehicleRepository struct {
	db *pgxpool.Pool
}

func NewVehicleRepository(db *pgxpool.Pool) *VehicleRepository {
	return &VehicleRepository{db: db}
}

const vehicleSelectCols = `
	v.id,
	v.license_number,
	v.model,
	v.type,
	v.volume::double precision,
	v.net_weight::double precision,
	v.compaction_ratio::double precision,
	v.fuel_consumption_norm::double precision,
	to_char(v.planned_write_off, 'YYYY-MM-DD'),
	v.organization_id,
	o.name,
	o.is_active,
	v.driver_id,
	v.status,
	v.created_by_id,
	v.updated_by_id,
	v.created_at,
	v.updated_at
`

func scanVehicle(row pgx.Row) (*Vehicle, error) {
	var v Vehicle
	err := row.Scan(
		&v.ID,
		&v.LicenseNumber,
		&v.Model,
		&v.Type,
		&v.Volume,
		&v.NetWeight,
		&v.CompactionRatio,
		&v.FuelConsumptionNorm,
		&v.PlannedWriteOff,
		&v.OrganizationID,
		&v.OrganizationName,
		&v.OrganizationIsActive,
		&v.DriverID,
		&v.Status,
		&v.CreatedByID,
		&v.UpdatedByID,
		&v.CreatedAt,
		&v.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	v.PolygonIDs = []int64{}
	return &v, nil
}

// FindActivePlates возвращает отсортированный список госномеров активных ТС для weigh-gate.
func (r *VehicleRepository) FindActivePlates(ctx context.Context, polygonID *int64) ([]string, error) {
	var (
		rows pgx.Rows
		err  error
	)
	if polygonID != nil {
		rows, err = r.db.Query(ctx, `
			SELECT v.license_number
			FROM vehicles v
			JOIN vehicle_polygons vp ON vp.vehicle_id = v.id
			WHERE v.status = $1 AND vp.polygon_id = $2
			ORDER BY v.license_number ASC
		`, dto.VehicleStatusActive, *polygonID)
	} else {
		rows, err = r.db.Query(ctx, `
			SELECT v.license_number
			FROM vehicles v
			WHERE v.status = $1
			ORDER BY v.license_number ASC
		`, dto.VehicleStatusActive)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	plates := make([]string, 0)
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		plates = append(plates, p)
	}
	return plates, rows.Err()
}

// FindIDByNormalizedPlate ищет ТС по нормализованному номеру среди ВСЕХ ТС (независимо от статуса и полигонов).
func (r *VehicleRepository) FindIDByNormalizedPlate(ctx context.Context, normalizedPlate string) (*int64, error) {
	if normalizedPlate == "" {
		return nil, nil
	}
	var id int64
	err := r.db.QueryRow(ctx, `SELECT id FROM vehicles WHERE license_number = $1 LIMIT 1`, normalizedPlate).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &id, nil
}

func (r *VehicleRepository) FindByID(ctx context.Context, id int64) (*Vehicle, error) {
	v, err := scanVehicle(r.db.QueryRow(ctx, `SELECT `+vehicleSelectCols+` FROM vehicles v LEFT JOIN organizations o ON o.id = v.organization_id WHERE v.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	pmap, err := r.loadPolygonIDsMap(ctx, []int64{v.ID})
	if err != nil {
		return nil, err
	}
	if pids, ok := pmap[v.ID]; ok {
		v.PolygonIDs = pids
	}
	return v, nil
}

func (r *VehicleRepository) FindPage(ctx context.Context, page, limit int, f VehicleFilters) (*VehiclePage, error) {
	where := []string{"1 = 1"}
	args := make([]any, 0, 8)
	nextArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}

	if f.PolygonID != nil {
		where = append(where, "EXISTS (SELECT 1 FROM vehicle_polygons vp WHERE vp.vehicle_id = v.id AND vp.polygon_id = "+nextArg(*f.PolygonID)+")")
	}
	if f.OrganizationID != nil {
		where = append(where, "v.organization_id = "+nextArg(*f.OrganizationID))
	}
	if f.Status != "" {
		where = append(where, "v.status = "+nextArg(f.Status))
	}
	if search := strings.TrimSpace(f.Search); search != "" {
		rawPattern := "%" + helper.EscapeLike(search) + "%"
		rawArg := nextArg(rawPattern)
		norm := helper.NormalizeLicenseNumber(search)
		if norm != "" {
			normPattern := "%" + helper.EscapeLike(norm) + "%"
			normArg := nextArg(normPattern)
			where = append(where, fmt.Sprintf(
				`(v.license_number ILIKE %s ESCAPE '\' OR COALESCE(v.model, '') ILIKE %s ESCAPE '\' OR COALESCE(v.type, '') ILIKE %s ESCAPE '\')`,
				normArg, rawArg, rawArg,
			))
		} else {
			where = append(where, fmt.Sprintf(
				`(COALESCE(v.model, '') ILIKE %s ESCAPE '\' OR COALESCE(v.type, '') ILIKE %s ESCAPE '\')`,
				rawArg, rawArg,
			))
		}
	}

	whereSQL := strings.Join(where, " AND ")

	var total int64
	if err := r.db.QueryRow(ctx, fmt.Sprintf(`SELECT COUNT(*) FROM vehicles v WHERE %s`, whereSQL), args...).Scan(&total); err != nil {
		return nil, err
	}

	totalPages := 1
	if total > 0 {
		totalPages = int((total + int64(limit) - 1) / int64(limit))
	}
	offset := (page - 1) * limit

	limitArg := nextArg(limit)
	offsetArg := nextArg(offset)

	rows, err := r.db.Query(ctx, fmt.Sprintf(`
		SELECT %s
		FROM vehicles v
		LEFT JOIN organizations o ON o.id = v.organization_id
		WHERE %s
		ORDER BY v.license_number ASC, v.id ASC
		LIMIT %s OFFSET %s
	`, vehicleSelectCols, whereSQL, limitArg, offsetArg), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]Vehicle, 0)
	ids := make([]int64, 0)
	for rows.Next() {
		v, err := scanVehicle(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, *v)
		ids = append(ids, v.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if len(ids) > 0 {
		pmap, err := r.loadPolygonIDsMap(ctx, ids)
		if err != nil {
			return nil, err
		}
		for i := range items {
			if pids, ok := pmap[items[i].ID]; ok {
				items[i].PolygonIDs = pids
			}
		}
	}

	return &VehiclePage{
		Items:      items,
		Total:      total,
		Page:       page,
		Limit:      limit,
		TotalPages: totalPages,
	}, nil
}

func (r *VehicleRepository) Create(ctx context.Context, in VehicleWriteInput) (*Vehicle, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	nowSec := in.Now.UTC().Truncate(time.Second)
	var id int64
	err = tx.QueryRow(ctx, `
		INSERT INTO vehicles (
			license_number, model, type,
			volume, net_weight, compaction_ratio, fuel_consumption_norm,
			planned_write_off, organization_id, driver_id,
			status, created_by_id, updated_by_id, created_at, updated_at
		) VALUES (
			$1, $2, $3,
			$4::numeric(14,3), $5::numeric(14,3), $6::numeric(14,3), $7::numeric(14,3),
			$8::date, $9, $10,
			$11, $12, $13, $14, $15
		)
		RETURNING id
	`,
		in.LicenseNumber, in.Model, in.Type,
		in.Volume, in.NetWeight, in.CompactionRatio, in.FuelConsumptionNorm,
		in.PlannedWriteOff, in.OrganizationID, in.DriverID,
		in.Status, in.ActorID, in.ActorID, nowSec, nowSec,
	).Scan(&id)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, ErrUniqueViolation
		}
		if isForeignKeyViolation(err) {
			return nil, ErrForeignKeyViolation
		}
		return nil, err
	}

	for _, pid := range in.PolygonIDs {
		if _, err := tx.Exec(ctx, `
			INSERT INTO vehicle_polygons (vehicle_id, polygon_id) VALUES ($1, $2) ON CONFLICT DO NOTHING
		`, id, pid); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return r.FindByID(ctx, id)
}

func (r *VehicleRepository) Update(ctx context.Context, id int64, in VehicleWriteInput) (*Vehicle, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	nowSec := in.Now.UTC().Truncate(time.Second)
	tag, err := tx.Exec(ctx, `
		UPDATE vehicles
		SET license_number = $1,
		    model = $2,
		    type = $3,
		    volume = $4::numeric(14,3),
		    net_weight = $5::numeric(14,3),
		    compaction_ratio = $6::numeric(14,3),
		    fuel_consumption_norm = $7::numeric(14,3),
		    planned_write_off = $8::date,
		    organization_id = $9,
		    driver_id = $10,
		    status = $11,
		    updated_by_id = $12,
		    updated_at = $13
		WHERE id = $14
	`,
		in.LicenseNumber, in.Model, in.Type,
		in.Volume, in.NetWeight, in.CompactionRatio, in.FuelConsumptionNorm,
		in.PlannedWriteOff, in.OrganizationID, in.DriverID,
		in.Status, in.ActorID, nowSec, id,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, ErrUniqueViolation
		}
		if isForeignKeyViolation(err) {
			return nil, ErrForeignKeyViolation
		}
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrNotFound
	}

	if in.UpdatePolygons {
		if _, err := tx.Exec(ctx, `DELETE FROM vehicle_polygons WHERE vehicle_id = $1`, id); err != nil {
			return nil, err
		}
		for _, pid := range in.PolygonIDs {
			if _, err := tx.Exec(ctx, `
				INSERT INTO vehicle_polygons (vehicle_id, polygon_id) VALUES ($1, $2) ON CONFLICT DO NOTHING
			`, id, pid); err != nil {
				return nil, err
			}
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return r.FindByID(ctx, id)
}

func (r *VehicleRepository) Delete(ctx context.Context, id int64) error {
	tag, err := r.db.Exec(ctx, `DELETE FROM vehicles WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ImportBulk вставляет уникальные госномера, пропуская уже существующие; возвращает (created, skipped).
func (r *VehicleRepository) ImportBulk(
	ctx context.Context,
	plates []string,
	polygonIDs []int64,
	actorID int64,
	now time.Time,
) (created, skipped int, err error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	nowSec := now.UTC().Truncate(time.Second)

	for _, plate := range plates {
		var newID int64
		qErr := tx.QueryRow(ctx, `
			INSERT INTO vehicles (license_number, status, created_by_id, updated_by_id, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (license_number) DO NOTHING
			RETURNING id
		`, plate, dto.VehicleStatusActive, actorID, actorID, nowSec, nowSec).Scan(&newID)
		if errors.Is(qErr, pgx.ErrNoRows) {
			skipped++
			continue
		}
		if qErr != nil {
			return 0, 0, qErr
		}

		for _, pid := range polygonIDs {
			if _, err := tx.Exec(ctx, `
				INSERT INTO vehicle_polygons (vehicle_id, polygon_id) VALUES ($1, $2) ON CONFLICT DO NOTHING
			`, newID, pid); err != nil {
				return 0, 0, err
			}
		}
		created++
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, 0, err
	}
	return created, skipped, nil
}

func (r *VehicleRepository) loadPolygonIDsMap(ctx context.Context, vehicleIDs []int64) (map[int64][]int64, error) {
	rows, err := r.db.Query(ctx, `
		SELECT vehicle_id, polygon_id
		FROM vehicle_polygons
		WHERE vehicle_id = ANY($1)
		ORDER BY vehicle_id ASC, polygon_id ASC
	`, vehicleIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	res := make(map[int64][]int64, len(vehicleIDs))
	for rows.Next() {
		var vid, pid int64
		if err := rows.Scan(&vid, &pid); err != nil {
			return nil, err
		}
		res[vid] = append(res[vid], pid)
	}
	return res, rows.Err()
}
