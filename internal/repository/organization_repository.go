package repository

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrForeignKeyViolation = errors.New("foreign key violation")
	ErrOrgNameExists       = errors.New("organization name already exists")
	ErrOrgDskIDExists      = errors.New("organization dsk_org_id already exists")
	ErrOrgHasVehicles      = errors.New("organization has linked vehicles")
)

func isForeignKeyViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23503"
}

func pgConstraintName(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.ConstraintName
	}
	return ""
}

type Organization struct {
	ID            int64
	Name          string
	DskOrgID      *int64
	INN           *string
	Phone         *string
	IsActive      bool
	VehiclesCount int64
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

type OrganizationRepository struct {
	db *pgxpool.Pool
}

func NewOrganizationRepository(db *pgxpool.Pool) *OrganizationRepository {
	return &OrganizationRepository{db: db}
}

const organizationSelectCols = `
	o.id,
	o.name,
	o.dsk_org_id,
	o.inn,
	o.phone,
	o.is_active,
	COUNT(v.id) AS vehicles_count,
	o.created_at,
	o.updated_at
`

func scanOrganization(row pgx.Row) (*Organization, error) {
	var o Organization
	err := row.Scan(
		&o.ID,
		&o.Name,
		&o.DskOrgID,
		&o.INN,
		&o.Phone,
		&o.IsActive,
		&o.VehiclesCount,
		&o.CreatedAt,
		&o.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &o, nil
}

func mapOrgUniqueErr(err error) error {
	if !isUniqueViolation(err) {
		return err
	}
	if strings.Contains(pgConstraintName(err), "dsk_org_id") {
		return ErrOrgDskIDExists
	}
	return ErrOrgNameExists
}

func (r *OrganizationRepository) FindAll(ctx context.Context) ([]Organization, error) {
	rows, err := r.db.Query(ctx, `
		SELECT `+organizationSelectCols+`
		FROM organizations o
		LEFT JOIN vehicles v ON v.organization_id = o.id
		GROUP BY o.id
		ORDER BY o.name ASC, o.id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make([]Organization, 0)
	for rows.Next() {
		o, err := scanOrganization(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, *o)
	}
	return result, rows.Err()
}

func (r *OrganizationRepository) FindByID(ctx context.Context, id int64) (*Organization, error) {
	o, err := scanOrganization(r.db.QueryRow(ctx, `
		SELECT `+organizationSelectCols+`
		FROM organizations o
		LEFT JOIN vehicles v ON v.organization_id = o.id
		WHERE o.id = $1
		GROUP BY o.id
	`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return o, nil
}

func (r *OrganizationRepository) Create(ctx context.Context, org *Organization) (*Organization, error) {
	nowSec := org.CreatedAt.UTC().Truncate(time.Second)
	var id int64
	err := r.db.QueryRow(ctx, `
		INSERT INTO organizations (name, dsk_org_id, inn, phone, is_active, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id
	`, org.Name, org.DskOrgID, org.INN, org.Phone, org.IsActive, nowSec, nowSec).Scan(&id)
	if err != nil {
		return nil, mapOrgUniqueErr(err)
	}
	return r.FindByID(ctx, id)
}

func (r *OrganizationRepository) Update(ctx context.Context, org *Organization) (*Organization, error) {
	nowSec := org.UpdatedAt.UTC().Truncate(time.Second)
	tag, err := r.db.Exec(ctx, `
		UPDATE organizations
		SET name = $1,
		    dsk_org_id = $2,
		    inn = $3,
		    phone = $4,
		    is_active = $5,
		    updated_at = $6
		WHERE id = $7
	`, org.Name, org.DskOrgID, org.INN, org.Phone, org.IsActive, nowSec, org.ID)
	if err != nil {
		return nil, mapOrgUniqueErr(err)
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrNotFound
	}
	return r.FindByID(ctx, org.ID)
}

func (r *OrganizationRepository) Delete(ctx context.Context, id int64) error {
	tag, err := r.db.Exec(ctx, `DELETE FROM organizations WHERE id = $1`, id)
	if err != nil {
		if isForeignKeyViolation(err) {
			return ErrOrgHasVehicles
		}
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
