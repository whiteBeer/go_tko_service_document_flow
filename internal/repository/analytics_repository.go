package repository

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// AnalyticsRecord представляет одну суточную запись analytics_tko (13 активных метрик).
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

	MachineryWork   *string
	Smoke           *string
	FireWithoutMchs *string
	FireWithMchs    *string
	Irrigation      *string
}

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
	case "machinery_work":
		return r.MachineryWork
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

// AnalyticsAggRow — агрегированная строка (бакет недели/месяца или неделя+полигон).
// Числовые метрики — SUM (nullable *float64), текстовые — COUNT(NULLIF(btrim(...), '')) (non-nil *int64, когда строка есть).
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

	MachineryWork   *int64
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
		return int64PtrToFloat(a.MachineryWork)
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

// DaySaveInput описывает валидированный день для сохранения через PUT /spa/api/tko/analytics.
type DaySaveInput struct {
	ReportDate string
	HasValue   bool
	Values     map[string]*string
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
		       machinery_work,
		       smoke,
		       fire_without_mchs,
		       fire_with_mchs,
		       irrigation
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
			&rec.MachineryWork,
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

func (r *AnalyticsRepository) FindMinMaxReportDates(ctx context.Context) (minDate, maxDate *string, err error) {
	err = r.db.QueryRow(ctx, `
		SELECT to_char(MIN(report_date), 'YYYY-MM-DD'),
		       to_char(MAX(report_date), 'YYYY-MM-DD')
		FROM analytics_tko
	`).Scan(&minDate, &maxDate)
	return minDate, maxDate, err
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
		       COUNT(NULLIF(btrim(machinery_work), '')),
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

// AggregateByPolygon группирует записи полигона по неделе ('week') или месяцу ('month').
func (r *AnalyticsRepository) AggregateByPolygon(
	ctx context.Context,
	polygonID int64,
	fromDate, toDate, unit string,
) (map[string]AnalyticsAggRow, error) {
	if unit != "month" {
		unit = "week"
	}

	rows, err := r.db.Query(ctx, `
		SELECT to_char(date_trunc($1, report_date::timestamp), 'YYYY-MM-DD') AS bucket,
		       SUM(garbage_trucks_volume)::double precision,
		       SUM(garbage_trucks_weight)::double precision,
		       SUM(containers_volume)::double precision,
		       SUM(scrap_trucks_volume)::double precision,
		       SUM(containers_scrap_weight)::double precision,
		       SUM(vegetation_volume)::double precision,
		       SUM(construction_volume)::double precision,
		       SUM(terminal_volume)::double precision,
		       COUNT(NULLIF(btrim(machinery_work), '')),
		       COUNT(NULLIF(btrim(smoke), '')),
		       COUNT(NULLIF(btrim(fire_without_mchs), '')),
		       COUNT(NULLIF(btrim(fire_with_mchs), '')),
		       COUNT(NULLIF(btrim(irrigation), ''))
		FROM analytics_tko
		WHERE polygon_id = $2
		  AND report_date BETWEEN $3::date AND $4::date
		GROUP BY bucket
		ORDER BY bucket
	`, unit, polygonID, fromDate, toDate)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	byBucket := make(map[string]AnalyticsAggRow)
	for rows.Next() {
		var row AnalyticsAggRow
		row.PolygonID = polygonID
		if err := rows.Scan(
			&row.Bucket,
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
		byBucket[row.Bucket] = row
	}
	return byBucket, rows.Err()
}

// SaveDays транзакционно сохраняет дни формы ТКО:
// новые пустые дни пропускает; существующие обновляет (даже при очистке в NULL),
// не затирая subbotniki_volume, comment и created_by_id.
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
		if day.HasValue {
			// Атомарный upsert: при конфликте (polygon_id, report_date) обновляем только 13 метрик и updated_at,
			// сохраняя subbotniki_volume, comment, created_by_id и created_at.
			_, err := tx.Exec(ctx, `
				INSERT INTO analytics_tko (
					polygon_id, report_date,
					garbage_trucks_volume, garbage_trucks_weight, containers_volume,
					scrap_trucks_volume, containers_scrap_weight, vegetation_volume,
					construction_volume, terminal_volume,
					machinery_work, smoke, fire_without_mchs, fire_with_mchs, irrigation,
					created_by_id, created_at, updated_at
				) VALUES (
					$1, $2::date,
					$3::numeric(14,3), $4::numeric(14,3), $5::numeric(14,3),
					$6::numeric(14,3), $7::numeric(14,3), $8::numeric(14,3),
					$9::numeric(14,3), $10::numeric(14,3),
					$11, $12, $13, $14, $15,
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
				day.Values["machinery_work"],
				day.Values["smoke"],
				day.Values["fire_without_mchs"],
				day.Values["fire_with_mchs"],
				day.Values["irrigation"],
				actorID, nowSec, nowSec,
			)
			if err != nil {
				return 0, err
			}
			saved++
			continue
		}

		// Пустой день: новую строку не создаём, но если запись уже есть — очищаем 13 метрик в NULL
		tag, err := tx.Exec(ctx, `
			UPDATE analytics_tko
			SET garbage_trucks_volume   = NULL,
			    garbage_trucks_weight   = NULL,
			    containers_volume       = NULL,
			    scrap_trucks_volume     = NULL,
			    containers_scrap_weight = NULL,
			    vegetation_volume       = NULL,
			    construction_volume     = NULL,
			    terminal_volume         = NULL,
			    machinery_work          = NULL,
			    smoke                   = NULL,
			    fire_without_mchs       = NULL,
			    fire_with_mchs          = NULL,
			    irrigation              = NULL,
			    updated_at              = $1
			WHERE polygon_id = $2 AND report_date = $3::date
		`, nowSec, polygonID, day.ReportDate)
		if err != nil {
			return 0, err
		}
		if tag.RowsAffected() > 0 {
			saved++
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return saved, nil
}
