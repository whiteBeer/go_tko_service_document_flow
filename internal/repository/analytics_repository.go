package repository

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// AnalyticsRecord представляет одну суточную запись analytics_tko (12 отображаемых метрик).
type AnalyticsRecord struct {
	ID         int64
	PolygonID  int64
	ReportDate string // YYYY-MM-DD

	GarbageTrucksVolume   *string
	GarbageTrucksWeight   *string
	ContainersVolume      *string
	ScrapTrucksVolume     *string
	ContainersScrapWeight *string
	VegetationVolume      *string
	ConstructionVolume    *string
	TerminalVolume        *string

	Smoke           *string
	FireWithoutMchs *string
	FireWithMchs    *string
	Irrigation      *string

	CreatedByID *int64
	CreatedAt   *time.Time
	UpdatedAt   *time.Time
}

// FilledDayRecord — полигон и дата (YYYY-MM-DD), за которую есть хотя бы одно заполненное значение.
type FilledDayRecord struct {
	PolygonID  int64
	ReportDate string
}

const filledTkoMetricsCondition = `(
	garbage_trucks_volume IS NOT NULL
	OR garbage_trucks_weight IS NOT NULL
	OR containers_volume IS NOT NULL
	OR scrap_trucks_volume IS NOT NULL
	OR containers_scrap_weight IS NOT NULL
	OR vegetation_volume IS NOT NULL
	OR construction_volume IS NOT NULL
	OR terminal_volume IS NOT NULL
	OR machinery_work IS NOT NULL
	OR NULLIF(btrim(smoke), '') IS NOT NULL
	OR NULLIF(btrim(fire_without_mchs), '') IS NOT NULL
	OR NULLIF(btrim(fire_with_mchs), '') IS NOT NULL
	OR NULLIF(btrim(irrigation), '') IS NOT NULL
)`

// MetricRaw возвращает сырое значение метрики по ключу (для циклов по TkoMetrics).
func (r *AnalyticsRecord) MetricRaw(key string) *string {
	switch key {
	case "garbage_trucks_volume":
		return r.GarbageTrucksVolume
	case "garbage_trucks_weight":
		return r.GarbageTrucksWeight
	case "containers_volume":
		return r.ContainersVolume
	case "scrap_trucks_volume":
		return r.ScrapTrucksVolume
	case "containers_scrap_weight":
		return r.ContainersScrapWeight
	case "vegetation_volume":
		return r.VegetationVolume
	case "construction_volume":
		return r.ConstructionVolume
	case "terminal_volume":
		return r.TerminalVolume
	case "smoke":
		return r.Smoke
	case "fire_without_mchs":
		return r.FireWithoutMchs
	case "fire_with_mchs":
		return r.FireWithMchs
	case "irrigation":
		return r.Irrigation
	default:
		return nil
	}
}

// AnalyticsAggRow — агрегированная строка (неделя + полигон).
// Числовые метрики — SUM (nullable *float64), текстовые — COUNT(NULLIF(btrim(...), ”)).
type AnalyticsAggRow struct {
	Bucket    string
	PolygonID int64

	GarbageTrucksVolume   *float64
	GarbageTrucksWeight   *float64
	ContainersVolume      *float64
	ScrapTrucksVolume     *float64
	ContainersScrapWeight *float64
	VegetationVolume      *float64
	ConstructionVolume    *float64
	TerminalVolume        *float64
	MachineryWork         *float64

	Smoke           *int64
	FireWithoutMchs *int64
	FireWithMchs    *int64
	Irrigation      *int64
}

// MetricFloat возвращает агрегированное значение метрики как *float64 (nil, если в БД NULL).
func (a *AnalyticsAggRow) MetricFloat(key string) *float64 {
	switch key {
	case "garbage_trucks_volume":
		return a.GarbageTrucksVolume
	case "garbage_trucks_weight":
		return a.GarbageTrucksWeight
	case "containers_volume":
		return a.ContainersVolume
	case "scrap_trucks_volume":
		return a.ScrapTrucksVolume
	case "containers_scrap_weight":
		return a.ContainersScrapWeight
	case "vegetation_volume":
		return a.VegetationVolume
	case "construction_volume":
		return a.ConstructionVolume
	case "terminal_volume":
		return a.TerminalVolume
	case "machinery_work":
		return a.MachineryWork
	case "smoke":
		return int64PtrToFloat(a.Smoke)
	case "fire_without_mchs":
		return int64PtrToFloat(a.FireWithoutMchs)
	case "fire_with_mchs":
		return int64PtrToFloat(a.FireWithMchs)
	case "irrigation":
		return int64PtrToFloat(a.Irrigation)
	default:
		return nil
	}
}

func int64PtrToFloat(p *int64) *float64 {
	if p == nil {
		return nil
	}
	v := float64(*p)
	return &v
}

// MachineryWorkRecord представляет одну сохранённую запись часов техники за день с метаданными справочника.
type MachineryWorkRecord struct {
	PolygonID   int64
	ReportDate  string
	VehicleID   int64
	VehicleName string
	IsActive    bool
	VehicleSort int
	WorkSort    int
	Hours       string
}

// MachineryWorkSaveInput описывает валидированную запись часов одного вида техники за день.
type MachineryWorkSaveInput struct {
	VehicleID int64
	Hours     string // "0.000"
	SortOrder int
}

// DaySaveInput описывает валидированный день для сохранения через PUT /spa/api/tko/analytics.
type DaySaveInput struct {
	ReportDate     string
	HasValue       bool
	Values         map[string]*string
	MachineryWorks []MachineryWorkSaveInput
	MachinerySum   *string
}

type AnalyticsRepository struct {
	db *pgxpool.Pool
}

func NewAnalyticsRepository(db *pgxpool.Pool) *AnalyticsRepository {
	return &AnalyticsRepository{db: db}
}

func (r *AnalyticsRepository) FindByPolygonAndDateRange(
	ctx context.Context,
	polygonID int64,
	fromDate, toDate string,
) ([]AnalyticsRecord, error) {
	rows, err := r.db.Query(ctx, `
		SELECT id,
		       polygon_id,
		       to_char(report_date, 'YYYY-MM-DD'),
		       garbage_trucks_volume::text,
		       garbage_trucks_weight::text,
		       containers_volume::text,
		       scrap_trucks_volume::text,
		       containers_scrap_weight::text,
		       vegetation_volume::text,
		       construction_volume::text,
		       terminal_volume::text,
		       smoke,
		       fire_without_mchs,
		       fire_with_mchs,
		       irrigation,
		       created_by_id,
		       created_at,
		       updated_at
		FROM analytics_tko
		WHERE polygon_id = $1
		  AND report_date BETWEEN $2::date AND $3::date
		ORDER BY report_date ASC
	`, polygonID, fromDate, toDate)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []AnalyticsRecord
	for rows.Next() {
		var rec AnalyticsRecord
		if err := rows.Scan(
			&rec.ID,
			&rec.PolygonID,
			&rec.ReportDate,
			&rec.GarbageTrucksVolume,
			&rec.GarbageTrucksWeight,
			&rec.ContainersVolume,
			&rec.ScrapTrucksVolume,
			&rec.ContainersScrapWeight,
			&rec.VegetationVolume,
			&rec.ConstructionVolume,
			&rec.TerminalVolume,
			&rec.Smoke,
			&rec.FireWithoutMchs,
			&rec.FireWithMchs,
			&rec.Irrigation,
			&rec.CreatedByID,
			&rec.CreatedAt,
			&rec.UpdatedAt,
		); err != nil {
			return nil, err
		}
		result = append(result, rec)
	}
	return result, rows.Err()
}

func (r *AnalyticsRepository) FindByDateRange(
	ctx context.Context,
	fromDate, toDate string,
) ([]AnalyticsRecord, error) {
	rows, err := r.db.Query(ctx, `
		SELECT id,
		       polygon_id,
		       to_char(report_date, 'YYYY-MM-DD'),
		       garbage_trucks_volume::text,
		       garbage_trucks_weight::text,
		       containers_volume::text,
		       scrap_trucks_volume::text,
		       containers_scrap_weight::text,
		       vegetation_volume::text,
		       construction_volume::text,
		       terminal_volume::text,
		       smoke,
		       fire_without_mchs,
		       fire_with_mchs,
		       irrigation
		FROM analytics_tko
		WHERE report_date BETWEEN $1::date AND $2::date
		ORDER BY polygon_id ASC, report_date ASC
	`, fromDate, toDate)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []AnalyticsRecord
	for rows.Next() {
		var rec AnalyticsRecord
		if err := rows.Scan(
			&rec.ID,
			&rec.PolygonID,
			&rec.ReportDate,
			&rec.GarbageTrucksVolume,
			&rec.GarbageTrucksWeight,
			&rec.ContainersVolume,
			&rec.ScrapTrucksVolume,
			&rec.ContainersScrapWeight,
			&rec.VegetationVolume,
			&rec.ConstructionVolume,
			&rec.TerminalVolume,
			&rec.Smoke,
			&rec.FireWithoutMchs,
			&rec.FireWithMchs,
			&rec.Irrigation,
		); err != nil {
			return nil, err
		}
		result = append(result, rec)
	}
	return result, rows.Err()
}

func (r *AnalyticsRepository) FindMachineryWorksByPolygonAndDateRange(
	ctx context.Context,
	polygonID int64,
	fromDate, toDate string,
) ([]MachineryWorkRecord, error) {
	rows, err := r.db.Query(ctx, `
		SELECT a.polygon_id,
		       to_char(a.report_date, 'YYYY-MM-DD'),
		       w.machinery_vehicle_id,
		       v.name,
		       v.is_active,
		       v.sort_order,
		       w.sort_order,
		       w.hours::text
		FROM analytics_tko_external_machinery_works w
		JOIN analytics_tko a ON a.id = w.analytics_tko_id
		JOIN analytics_tko_machinery_vehicles v ON v.id = w.machinery_vehicle_id
		WHERE a.polygon_id = $1
		  AND a.report_date BETWEEN $2::date AND $3::date
		ORDER BY w.sort_order ASC, v.sort_order ASC, v.name ASC, v.id ASC, a.report_date ASC
	`, polygonID, fromDate, toDate)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []MachineryWorkRecord
	for rows.Next() {
		var rec MachineryWorkRecord
		if err := rows.Scan(
			&rec.PolygonID,
			&rec.ReportDate,
			&rec.VehicleID,
			&rec.VehicleName,
			&rec.IsActive,
			&rec.VehicleSort,
			&rec.WorkSort,
			&rec.Hours,
		); err != nil {
			return nil, err
		}
		result = append(result, rec)
	}
	return result, rows.Err()
}

func (r *AnalyticsRepository) FindMachineryWorksByDateRange(
	ctx context.Context,
	fromDate, toDate string,
) ([]MachineryWorkRecord, error) {
	rows, err := r.db.Query(ctx, `
		SELECT a.polygon_id,
		       to_char(a.report_date, 'YYYY-MM-DD'),
		       w.machinery_vehicle_id,
		       v.name,
		       v.is_active,
		       v.sort_order,
		       w.sort_order,
		       w.hours::text
		FROM analytics_tko_external_machinery_works w
		JOIN analytics_tko a ON a.id = w.analytics_tko_id
		JOIN analytics_tko_machinery_vehicles v ON v.id = w.machinery_vehicle_id
		WHERE a.report_date BETWEEN $1::date AND $2::date
		ORDER BY a.polygon_id ASC, w.sort_order ASC, v.sort_order ASC, v.name ASC, v.id ASC, a.report_date ASC
	`, fromDate, toDate)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []MachineryWorkRecord
	for rows.Next() {
		var rec MachineryWorkRecord
		if err := rows.Scan(
			&rec.PolygonID,
			&rec.ReportDate,
			&rec.VehicleID,
			&rec.VehicleName,
			&rec.IsActive,
			&rec.VehicleSort,
			&rec.WorkSort,
			&rec.Hours,
		); err != nil {
			return nil, err
		}
		result = append(result, rec)
	}
	return result, rows.Err()
}

func (r *AnalyticsRepository) FindMinMaxReportDates(ctx context.Context) (minDate, maxDate *string, err error) {
	err = r.db.QueryRow(ctx, `
		SELECT to_char(MIN(report_date), 'YYYY-MM-DD'),
		       to_char(MAX(report_date), 'YYYY-MM-DD')
		FROM analytics_tko
	`).Scan(&minDate, &maxDate)
	return minDate, maxDate, err
}

// CountFilledDaysByPolygon возвращает число заполненных дней за диапазон дат для каждого полигона.
func (r *AnalyticsRepository) CountFilledDaysByPolygon(
	ctx context.Context,
	fromDate, toDate string,
) (map[int64]int, error) {
	rows, err := r.db.Query(ctx, `
		SELECT polygon_id, COUNT(*)::int
		FROM analytics_tko
		WHERE report_date BETWEEN $1::date AND $2::date
		  AND `+filledTkoMetricsCondition+`
		GROUP BY polygon_id
	`, fromDate, toDate)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make(map[int64]int)
	for rows.Next() {
		var polygonID int64
		var cnt int
		if err := rows.Scan(&polygonID, &cnt); err != nil {
			return nil, err
		}
		result[polygonID] = cnt
	}
	return result, rows.Err()
}

// FindFilledDaysByPolygon возвращает уникальные пары (полигон, дата) с заполненными данными за диапазон дат.
func (r *AnalyticsRepository) FindFilledDaysByPolygon(
	ctx context.Context,
	fromDate, toDate string,
) ([]FilledDayRecord, error) {
	rows, err := r.db.Query(ctx, `
		SELECT DISTINCT polygon_id, to_char(report_date, 'YYYY-MM-DD') AS report_date_text
		FROM analytics_tko
		WHERE report_date BETWEEN $1::date AND $2::date
		  AND `+filledTkoMetricsCondition+`
		ORDER BY polygon_id, report_date_text
	`, fromDate, toDate)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []FilledDayRecord
	for rows.Next() {
		var rec FilledDayRecord
		if err := rows.Scan(&rec.PolygonID, &rec.ReportDate); err != nil {
			return nil, err
		}
		result = append(result, rec)
	}
	return result, rows.Err()
}

// AggregateWeeklyByPolygon возвращает недельные агрегаты с разбивкой по полигонам за диапазон дат.
func (r *AnalyticsRepository) AggregateWeeklyByPolygon(ctx context.Context, fromDate, toDate string) ([]AnalyticsAggRow, error) {
	rows, err := r.db.Query(ctx, `
		SELECT to_char(date_trunc('week', report_date::timestamp), 'YYYY-MM-DD') AS week_start,
		       polygon_id,
		       SUM(garbage_trucks_volume)::double precision,
		       SUM(garbage_trucks_weight)::double precision,
		       SUM(containers_volume)::double precision,
		       SUM(scrap_trucks_volume)::double precision,
		       SUM(containers_scrap_weight)::double precision,
		       SUM(vegetation_volume)::double precision,
		       SUM(construction_volume)::double precision,
		       SUM(terminal_volume)::double precision,
		       SUM(machinery_work)::double precision,
		       COUNT(NULLIF(btrim(smoke), '')),
		       COUNT(NULLIF(btrim(fire_without_mchs), '')),
		       COUNT(NULLIF(btrim(fire_with_mchs), '')),
		       COUNT(NULLIF(btrim(irrigation), ''))
		FROM analytics_tko
		WHERE report_date BETWEEN $1::date AND $2::date
		GROUP BY week_start, polygon_id
		ORDER BY week_start, polygon_id
	`, fromDate, toDate)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []AnalyticsAggRow
	for rows.Next() {
		var row AnalyticsAggRow
		if err := rows.Scan(
			&row.Bucket,
			&row.PolygonID,
			&row.GarbageTrucksVolume,
			&row.GarbageTrucksWeight,
			&row.ContainersVolume,
			&row.ScrapTrucksVolume,
			&row.ContainersScrapWeight,
			&row.VegetationVolume,
			&row.ConstructionVolume,
			&row.TerminalVolume,
			&row.MachineryWork,
			&row.Smoke,
			&row.FireWithoutMchs,
			&row.FireWithMchs,
			&row.Irrigation,
		); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

// SaveDays транзакционно сохраняет дни формы ТКО:
// непустые дни сохраняет (upsert analytics_tko с суммой часов в machinery_work + синхронизация analytics_tko_external_machinery_works);
// пустые дни (все 12 метрик и техника пусты) удаляет из БД (дочерние работы техники удаляются каскадом).
func (r *AnalyticsRepository) SaveDays(
	ctx context.Context,
	polygonID int64,
	days []DaySaveInput,
	actorID int64,
	now time.Time,
) (int, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	nowSec := now.UTC().Truncate(time.Second)
	saved := 0

	for _, day := range days {
		if !day.HasValue {
			tag, err := tx.Exec(ctx, `
				DELETE FROM analytics_tko
				WHERE polygon_id = $1 AND report_date = $2::date
			`, polygonID, day.ReportDate)
			if err != nil {
				return 0, err
			}
			if tag.RowsAffected() > 0 {
				saved++
			}
			continue
		}

		// Атомарный upsert: обновляем 12 метрик, сумму часов в machinery_work и updated_at,
		// сохраняя subbotniki_volume, comment, created_by_id и created_at.
		var analyticsTkoID int64
		err := tx.QueryRow(ctx, `
			INSERT INTO analytics_tko (
				polygon_id, report_date,
				garbage_trucks_volume, garbage_trucks_weight, containers_volume,
				scrap_trucks_volume, containers_scrap_weight, vegetation_volume,
				construction_volume, terminal_volume,
				machinery_work,
				smoke, fire_without_mchs, fire_with_mchs, irrigation,
				created_by_id, created_at, updated_at
			) VALUES (
				$1, $2::date,
				$3::numeric(14,3), $4::numeric(14,3), $5::numeric(14,3),
				$6::numeric(14,3), $7::numeric(14,3), $8::numeric(14,3),
				$9::numeric(14,3), $10::numeric(14,3),
				$11::numeric(14,3),
				$12, $13, $14, $15,
				$16, $17, $18
			)
			ON CONFLICT (polygon_id, report_date) DO UPDATE SET
				garbage_trucks_volume   = EXCLUDED.garbage_trucks_volume,
				garbage_trucks_weight   = EXCLUDED.garbage_trucks_weight,
				containers_volume       = EXCLUDED.containers_volume,
				scrap_trucks_volume     = EXCLUDED.scrap_trucks_volume,
				containers_scrap_weight = EXCLUDED.containers_scrap_weight,
				vegetation_volume       = EXCLUDED.vegetation_volume,
				construction_volume     = EXCLUDED.construction_volume,
				terminal_volume         = EXCLUDED.terminal_volume,
				machinery_work          = EXCLUDED.machinery_work,
				smoke                   = EXCLUDED.smoke,
				fire_without_mchs       = EXCLUDED.fire_without_mchs,
				fire_with_mchs          = EXCLUDED.fire_with_mchs,
				irrigation              = EXCLUDED.irrigation,
				updated_at              = EXCLUDED.updated_at
			RETURNING id
		`,
			polygonID, day.ReportDate,
			day.Values["garbage_trucks_volume"],
			day.Values["garbage_trucks_weight"],
			day.Values["containers_volume"],
			day.Values["scrap_trucks_volume"],
			day.Values["containers_scrap_weight"],
			day.Values["vegetation_volume"],
			day.Values["construction_volume"],
			day.Values["terminal_volume"],
			day.MachinerySum,
			day.Values["smoke"],
			day.Values["fire_without_mchs"],
			day.Values["fire_with_mchs"],
			day.Values["irrigation"],
			actorID, nowSec, nowSec,
		).Scan(&analyticsTkoID)
		if err != nil {
			return 0, err
		}

		if len(day.MachineryWorks) == 0 {
			if _, err := tx.Exec(ctx, `
				DELETE FROM analytics_tko_external_machinery_works
				WHERE analytics_tko_id = $1
			`, analyticsTkoID); err != nil {
				return 0, err
			}
		} else {
			keepIDs := make([]int64, 0, len(day.MachineryWorks))
			for _, mw := range day.MachineryWorks {
				keepIDs = append(keepIDs, mw.VehicleID)
			}
			if _, err := tx.Exec(ctx, `
				DELETE FROM analytics_tko_external_machinery_works
				WHERE analytics_tko_id = $1 AND NOT (machinery_vehicle_id = ANY($2))
			`, analyticsTkoID, keepIDs); err != nil {
				return 0, err
			}
			for _, mw := range day.MachineryWorks {
				if _, err := tx.Exec(ctx, `
					INSERT INTO analytics_tko_external_machinery_works (
						analytics_tko_id, machinery_vehicle_id, hours, sort_order, created_at, updated_at
					) VALUES (
						$1, $2, $3::numeric(14,3), $4, $5, $6
					)
					ON CONFLICT (analytics_tko_id, machinery_vehicle_id) DO UPDATE SET
						hours      = EXCLUDED.hours,
						sort_order = EXCLUDED.sort_order,
						updated_at = EXCLUDED.updated_at
				`, analyticsTkoID, mw.VehicleID, mw.Hours, mw.SortOrder, nowSec, nowSec); err != nil {
					return 0, err
				}
			}
		}

		saved++
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return saved, nil
}
