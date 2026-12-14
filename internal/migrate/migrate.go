package migrate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"go_tko_service/internal/helper"
)

// All 9 числовых метрик analytics_tko (включая subbotniki_volume) для автоматической сверки SUM.
var numericMetricsForVerify = []string{
	"garbage_trucks_volume",
	"garbage_trucks_weight",
	"containers_volume",
	"scrap_trucks_volume",
	"containers_scrap_weight",
	"vegetation_volume",
	"construction_volume",
	"terminal_volume",
	"subbotniki_volume",
}

// RunFullMigration переносит все 6 таблиц из PostgreSQL Symfony в целевую tko_db в одной транзакции.
func RunFullMigration(ctx context.Context, sourceDSN string, targetDB *pgxpool.Pool, truncate bool) error {
	sourceDB, err := connectSource(ctx, sourceDSN)
	if err != nil {
		return err
	}
	defer sourceDB.Close()

	slog.Info("Старт полной миграции Symfony Postgres -> tko_db", "truncate", truncate)

	caps, err := detectSourceSchemaCaps(ctx, sourceDB)
	if err != nil {
		return err
	}

	tx, err := targetDB.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin target tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if truncate {
		slog.Info("Очистка целевых таблиц (-truncate)...")
		if _, err := tx.Exec(ctx, `TRUNCATE weighings, vehicle_polygons, vehicles, organizations, analytics_tko, polygons CASCADE`); err != nil {
			return fmt.Errorf("truncate target tables: %w", err)
		}
	}

	validPolygons, err := migratePolygons(ctx, sourceDB, tx, caps.hasPolygonWeighGate)
	if err != nil {
		return err
	}

	if err := migrateAnalyticsTKO(ctx, sourceDB, tx); err != nil {
		return err
	}

	orgDskToLocal, err := migrateOrganizations(ctx, sourceDB, tx)
	if err != nil {
		return err
	}

	var skippedOrphans, skippedDups, skippedInvalid int64
	if caps.hasVehiclesTable {
		skippedOrphans, skippedDups, skippedInvalid, err = migrateVehiclesAndLinks(ctx, sourceDB, tx, validPolygons, orgDskToLocal)
		if err != nil {
			return err
		}
	} else {
		slog.Info("Таблица analytics_tko_vehicle отсутствует в источнике, перенос ТС пропущен")
	}

	if caps.hasWeighingsTable {
		if err := migrateWeighings(ctx, sourceDB, tx); err != nil {
			return err
		}
	} else {
		slog.Info("Таблица analytics_tko_polygon_weighing отсутствует в источнике, перенос взвешиваний пропущен")
	}

	for _, table := range []string{"polygons", "analytics_tko", "organizations", "vehicles", "weighings"} {
		if err := resetSequence(ctx, tx, table); err != nil {
			return err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit migration tx: %w", err)
	}

	slog.Info("Миграция завершена, запускаем автоматическую сверку...")
	return verifyMigration(ctx, sourceDB, targetDB, caps, skippedOrphans, skippedDups, skippedInvalid, true)
}

// RunSyncWeighings идемпотентно дотягивает новые взвешивания из Symfony и обновляет свежие поля weigh_gate_*.
func RunSyncWeighings(ctx context.Context, sourceDSN string, targetDB *pgxpool.Pool) error {
	sourceDB, err := connectSource(ctx, sourceDSN)
	if err != nil {
		return err
	}
	defer sourceDB.Close()

	slog.Info("Старт идемпотентного долива взвешиваний (-sync-weighings)...")

	caps, err := detectSourceSchemaCaps(ctx, sourceDB)
	if err != nil {
		return err
	}
	if !caps.hasWeighingsTable && !caps.hasPolygonWeighGate {
		slog.Info("В источнике отсутствуют таблицы/колонки weigh-gate, долив не требуется")
		return nil
	}

	tx, err := targetDB.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin sync tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	validPolygons, err := loadExistingIDs(ctx, tx, "polygons")
	if err != nil {
		return err
	}
	validVehicles, err := loadExistingIDs(ctx, tx, "vehicles")
	if err != nil {
		return err
	}

	inserted := 0
	skipped := 0
	if caps.hasWeighingsTable {
		// Долив новых взвешиваний без принудительного id (чтобы не конфликтовать с PK уже записанных в tko_db строк)
		rows, err := sourceDB.Query(ctx, `
			SELECT polygon_id,
			       vehicle_id,
			       plate,
			       weight_kg,
			       weighed_at AT TIME ZONE 'UTC',
			       COALESCE(created_at AT TIME ZONE 'UTC', NOW())
			FROM analytics_tko_polygon_weighing
			ORDER BY id ASC
		`)
		if err != nil {
			return fmt.Errorf("query source weighings: %w", err)
		}
		defer rows.Close()

		for rows.Next() {
			var (
				polygonID int64
				vehicleID *int64
				plate     string
				weightKg  int
				weighedAt time.Time
				createdAt time.Time
			)
			if err := rows.Scan(&polygonID, &vehicleID, &plate, &weightKg, &weighedAt, &createdAt); err != nil {
				return fmt.Errorf("scan source weighing: %w", err)
			}
			if !validPolygons[polygonID] {
				slog.Warn("Пропущено взвешивание для отсутствующего полигона", "polygon_id", polygonID, "plate", plate)
				skipped++
				continue
			}
			if vehicleID != nil && !validVehicles[*vehicleID] {
				vehicleID = nil
			}

			tag, err := tx.Exec(ctx, `
				INSERT INTO weighings (polygon_id, vehicle_id, plate, weight_kg, weighed_at, created_at)
				VALUES ($1, $2, $3, $4, $5, $6)
				ON CONFLICT (polygon_id, plate, weight_kg, weighed_at) DO NOTHING
			`, polygonID, vehicleID, plate, weightKg, weighedAt.UTC().Truncate(time.Second), createdAt.UTC().Truncate(time.Second))
			if err != nil {
				return fmt.Errorf("insert synced weighing: %w", err)
			}
			if tag.RowsAffected() > 0 {
				inserted++
			} else {
				skipped++
			}
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("iterate source weighings: %w", err)
		}
	}

	updatedPolygons := 0
	if caps.hasPolygonWeighGate {
		// Подтягиваем более свежие поля weigh_gate_* у полигонов (не затирая более новые heartbeat в tko_db)
		polyRows, err := sourceDB.Query(ctx, `
			SELECT id,
			       weigh_gate_online,
			       weigh_gate_camera_connected,
			       weigh_gate_scale_connected,
			       weigh_gate_last_seen_at AT TIME ZONE 'UTC'
			FROM polygon
			WHERE weigh_gate_last_seen_at IS NOT NULL
		`)
		if err != nil {
			return fmt.Errorf("query source polygon heartbeat: %w", err)
		}
		defer polyRows.Close()

		for polyRows.Next() {
			var (
				id              int64
				online          bool
				cameraConnected bool
				scaleConnected  bool
				lastSeen        *time.Time
			)
			if err := polyRows.Scan(&id, &online, &cameraConnected, &scaleConnected, &lastSeen); err != nil {
				return fmt.Errorf("scan source polygon heartbeat: %w", err)
			}
			if lastSeen == nil {
				continue
			}
			lsUTC := lastSeen.UTC().Truncate(time.Second)
			tag, err := tx.Exec(ctx, `
				UPDATE polygons
				SET weigh_gate_online = $1,
				    weigh_gate_camera_connected = $2,
				    weigh_gate_scale_connected = $3,
				    weigh_gate_last_seen_at = $4
				WHERE id = $5
				  AND (weigh_gate_last_seen_at IS NULL OR weigh_gate_last_seen_at < $4)
			`, online, cameraConnected, scaleConnected, lsUTC, id)
			if err != nil {
				return fmt.Errorf("update polygon heartbeat %d: %w", id, err)
			}
			if tag.RowsAffected() > 0 {
				updatedPolygons++
			}
		}
		if err := polyRows.Err(); err != nil {
			return fmt.Errorf("iterate source polygon heartbeat: %w", err)
		}
	}

	if err := resetSequence(ctx, tx, "weighings"); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit sync tx: %w", err)
	}

	slog.Info("Долив взвешиваний завершён", "inserted", inserted, "skipped_duplicates", skipped, "updated_polygons", updatedPolygons)
	return verifyMigration(ctx, sourceDB, targetDB, caps, 0, 0, 0, false)
}

func connectSource(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	if strings.TrimSpace(dsn) == "" {
		return nil, errors.New("SOURCE_PG_DSN is empty (set SOURCE_PG_DSN in .env or environment)")
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("connect source postgres: %w", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping source postgres: %w", err)
	}
	return pool, nil
}

type sourceSchemaCaps struct {
	hasPolygonWeighGate bool
	hasVehiclesTable    bool
	hasWeighingsTable   bool
}

func detectSourceSchemaCaps(ctx context.Context, src *pgxpool.Pool) (sourceSchemaCaps, error) {
	var caps sourceSchemaCaps
	if err := src.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM information_schema.columns
			WHERE table_schema = current_schema()
			  AND table_name = 'polygon'
			  AND column_name = 'weigh_gate_online'
		),
		EXISTS (
			SELECT 1 FROM information_schema.tables
			WHERE table_schema = current_schema()
			  AND table_name = 'analytics_tko_vehicle'
		),
		EXISTS (
			SELECT 1 FROM information_schema.tables
			WHERE table_schema = current_schema()
			  AND table_name = 'analytics_tko_polygon_weighing'
		)
	`).Scan(&caps.hasPolygonWeighGate, &caps.hasVehiclesTable, &caps.hasWeighingsTable); err != nil {
		return sourceSchemaCaps{}, fmt.Errorf("detect source schema capabilities: %w", err)
	}
	return caps, nil
}

func migratePolygons(ctx context.Context, src *pgxpool.Pool, tx pgx.Tx, hasWeighGateCols bool) (map[int64]bool, error) {
	query := `
		SELECT id,
		       name,
		       gps_lat,
		       gps_lng,
		       contact_name,
		       contact_phone,
		       is_active,
		       sort_order,
		       FALSE,
		       FALSE,
		       FALSE,
		       NULL::timestamptz
		FROM polygon
		ORDER BY id ASC
	`
	if hasWeighGateCols {
		query = `
		SELECT id,
		       name,
		       gps_lat,
		       gps_lng,
		       contact_name,
		       contact_phone,
		       is_active,
		       sort_order,
		       weigh_gate_online,
		       weigh_gate_camera_connected,
		       weigh_gate_scale_connected,
		       weigh_gate_last_seen_at AT TIME ZONE 'UTC'
		FROM polygon
		ORDER BY id ASC
	`
	}
	rows, err := src.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("query source polygon: %w", err)
	}
	defer rows.Close()

	valid := make(map[int64]bool)
	count := 0
	for rows.Next() {
		var (
			id              int64
			name            *string
			gpsLat          *float64
			gpsLng          *float64
			contactName     *string
			contactPhone    *string
			isActive        bool
			sortOrder       int
			online          bool
			cameraConnected bool
			scaleConnected  bool
			lastSeenAt      *time.Time
		)
		if err := rows.Scan(
			&id, &name, &gpsLat, &gpsLng, &contactName, &contactPhone,
			&isActive, &sortOrder, &online, &cameraConnected, &scaleConnected, &lastSeenAt,
		); err != nil {
			return nil, fmt.Errorf("scan source polygon: %w", err)
		}

		finalName := ""
		if name != nil {
			finalName = strings.TrimSpace(*name)
		}
		if finalName == "" {
			finalName = fmt.Sprintf("Полигон #%d", id)
			slog.Warn("У полигона в Symfony пустое name, подставляем fallback", "polygon_id", id, "fallback", finalName)
		}

		var lastSeenUTC *time.Time
		if lastSeenAt != nil {
			t := lastSeenAt.UTC().Truncate(time.Second)
			lastSeenUTC = &t
		}

		if _, err := tx.Exec(ctx, `
			INSERT INTO polygons (
				id, name, gps_lat, gps_lng, contact_name, contact_phone,
				is_active, sort_order,
				weigh_gate_online, weigh_gate_camera_connected, weigh_gate_scale_connected, weigh_gate_last_seen_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		`, id, finalName, gpsLat, gpsLng, contactName, contactPhone,
			isActive, sortOrder, online, cameraConnected, scaleConnected, lastSeenUTC,
		); err != nil {
			return nil, fmt.Errorf("insert polygon %d: %w", id, err)
		}
		valid[id] = true
		count++
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate source polygon: %w", err)
	}

	slog.Info("Перенесены полигоны", "count", count)
	return valid, nil
}

func migrateAnalyticsTKO(ctx context.Context, src *pgxpool.Pool, tx pgx.Tx) error {
	rows, err := src.Query(ctx, `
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
		       subbotniki_volume::text,
		       machinery_work,
		       smoke,
		       fire_without_mchs,
		       fire_with_mchs,
		       irrigation,
		       comment,
		       created_by,
		       COALESCE(created_at AT TIME ZONE 'UTC', NOW()),
		       COALESCE(updated_at AT TIME ZONE 'UTC', NOW())
		FROM analytics_tko
		ORDER BY id ASC
	`)
	if err != nil {
		return fmt.Errorf("query source analytics_tko: %w", err)
	}
	defer rows.Close()

	count := 0
	for rows.Next() {
		var (
			id                    int64
			polygonID             int64
			reportDate            string
			garbageTrucksVolume   *string
			garbageTrucksWeight   *string
			containersVolume      *string
			scrapTrucksVolume     *string
			containersScrapWeight *string
			vegetationVolume      *string
			constructionVolume    *string
			terminalVolume        *string
			subbotnikiVolume      *string
			machineryWork         *string
			smoke                 *string
			fireWithoutMchs       *string
			fireWithMchs          *string
			irrigation            *string
			comment               *string
			createdByID           *int64
			createdAt             time.Time
			updatedAt             time.Time
		)
		if err := rows.Scan(
			&id, &polygonID, &reportDate,
			&garbageTrucksVolume, &garbageTrucksWeight, &containersVolume,
			&scrapTrucksVolume, &containersScrapWeight, &vegetationVolume,
			&constructionVolume, &terminalVolume, &subbotnikiVolume,
			&machineryWork, &smoke, &fireWithoutMchs, &fireWithMchs, &irrigation, &comment,
			&createdByID, &createdAt, &updatedAt,
		); err != nil {
			return fmt.Errorf("scan source analytics_tko: %w", err)
		}

		if _, err := tx.Exec(ctx, `
			INSERT INTO analytics_tko (
				id, polygon_id, report_date,
				garbage_trucks_volume, garbage_trucks_weight, containers_volume,
				scrap_trucks_volume, containers_scrap_weight, vegetation_volume,
				construction_volume, terminal_volume, subbotniki_volume,
				machinery_work, smoke, fire_without_mchs, fire_with_mchs, irrigation, comment,
				created_by_id, created_at, updated_at
			) VALUES (
				$1, $2, $3::date,
				$4::numeric(14,3), $5::numeric(14,3), $6::numeric(14,3),
				$7::numeric(14,3), $8::numeric(14,3), $9::numeric(14,3),
				$10::numeric(14,3), $11::numeric(14,3), $12::numeric(14,3),
				$13, $14, $15, $16, $17, $18,
				$19, $20, $21
			)
		`,
			id, polygonID, reportDate,
			garbageTrucksVolume, garbageTrucksWeight, containersVolume,
			scrapTrucksVolume, containersScrapWeight, vegetationVolume,
			constructionVolume, terminalVolume, subbotnikiVolume,
			machineryWork, smoke, fireWithoutMchs, fireWithMchs, irrigation, comment,
			createdByID, createdAt.UTC().Truncate(time.Second), updatedAt.UTC().Truncate(time.Second),
		); err != nil {
			return fmt.Errorf("insert analytics_tko %d: %w", id, err)
		}
		count++
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate source analytics_tko: %w", err)
	}

	slog.Info("Перенесена аналитика ТКО", "count", count)
	return nil
}

type sourceOrgRow struct {
	id        int64
	name      string
	parentID  *int64
	inn       *string
	phone     *string
	deletedAt *time.Time
	createdAt time.Time
	updatedAt time.Time
}

// migrateOrganizations переносит активные корневые организации (parent_id IS NULL AND deleted_at IS NULL)
// из таблицы organization Symfony и возвращает карту «любой dsk_org_id -> локальный organizations.id»
// (дочерние отделы автоматически поднимаются по цепочке parent_id к корню).
func migrateOrganizations(ctx context.Context, src *pgxpool.Pool, tx pgx.Tx) (map[int64]int64, error) {
	rows, err := src.Query(ctx, `
		SELECT id,
		       short_name,
		       parent_id,
		       inn,
		       phone,
		       deleted_at,
		       COALESCE(created_at AT TIME ZONE 'UTC', NOW()),
		       COALESCE(updated_at AT TIME ZONE 'UTC', NOW())
		FROM organization
		ORDER BY id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("query source organization: %w", err)
	}
	defer rows.Close()

	allRows := make([]sourceOrgRow, 0)
	parentByID := make(map[int64]*int64)
	for rows.Next() {
		var r sourceOrgRow
		if err := rows.Scan(&r.id, &r.name, &r.parentID, &r.inn, &r.phone, &r.deletedAt, &r.createdAt, &r.updatedAt); err != nil {
			return nil, fmt.Errorf("scan source organization: %w", err)
		}
		allRows = append(allRows, r)
		parentByID[r.id] = r.parentID
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate source organization: %w", err)
	}

	rootDskToLocal := make(map[int64]int64)
	for _, r := range allRows {
		if r.parentID != nil || r.deletedAt != nil {
			continue
		}
		name := helper.TruncateRunes(strings.TrimSpace(r.name), 255)
		if name == "" {
			continue
		}
		var inn *string
		if r.inn != nil {
			trimmed := strings.TrimSpace(*r.inn)
			if trimmed != "" {
				inn = &trimmed
			}
		}
		var phone *string
		if r.phone != nil {
			trimmed := helper.TruncateRunes(strings.TrimSpace(*r.phone), 100)
			if trimmed != "" {
				phone = &trimmed
			}
		}

		var localID int64
		if err := tx.QueryRow(ctx, `
			INSERT INTO organizations (name, dsk_org_id, inn, phone, is_active, created_at, updated_at)
			VALUES ($1, $2, $3, $4, TRUE, $5, $6)
			RETURNING id
		`, name, r.id, inn, phone, r.createdAt.UTC().Truncate(time.Second), r.updatedAt.UTC().Truncate(time.Second)).Scan(&localID); err != nil {
			return nil, fmt.Errorf("insert organization dsk_org_id=%d (%q): %w", r.id, name, err)
		}
		rootDskToLocal[r.id] = localID
	}

	dskToLocal := BuildOrgRootMapping(parentByID, rootDskToLocal)
	slog.Info("Перенесены корневые организации", "roots", len(rootDskToLocal), "mapped_nodes", len(dskToLocal))
	return dskToLocal, nil
}

// BuildOrgRootMapping строит отображение «любой id узла оргструктуры -> локальный organizations.id его корня».
func BuildOrgRootMapping(parentByID map[int64]*int64, rootDskToLocal map[int64]int64) map[int64]int64 {
	res := make(map[int64]int64, len(parentByID))
	for id := range parentByID {
		curr := id
		visited := make(map[int64]struct{}, 8)
		for {
			if _, seen := visited[curr]; seen {
				break
			}
			visited[curr] = struct{}{}
			parent, exists := parentByID[curr]
			if !exists {
				break
			}
			if parent == nil {
				if localID, ok := rootDskToLocal[curr]; ok {
					res[id] = localID
				}
				break
			}
			curr = *parent
		}
	}
	return res
}

func migrateVehiclesAndLinks(
	ctx context.Context,
	src *pgxpool.Pool,
	tx pgx.Tx,
	validPolygons map[int64]bool,
	orgDskToLocal map[int64]int64,
) (skippedOrphans, skippedDups, skippedInvalid int64, err error) {
	rows, err := src.Query(ctx, `
		SELECT id,
		       license_number,
		       polygon_ids,
		       model,
		       type,
		       volume::text,
		       compaction_ratio::text,
		       fuel_consumption_norm::text,
		       to_char(planned_write_off, 'YYYY-MM-DD'),
		       organization_id,
		       driver_id,
		       status,
		       created_by,
		       updated_by,
		       COALESCE(created_at AT TIME ZONE 'UTC', NOW()),
		       COALESCE(updated_at AT TIME ZONE 'UTC', NOW())
		FROM analytics_tko_vehicle
		ORDER BY id ASC
	`)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("query source analytics_tko_vehicle: %w", err)
	}
	defer rows.Close()

	vehicleCount := 0
	linkCount := 0

	for rows.Next() {
		var (
			id                  int64
			licenseNumber       string
			polygonIDsRaw       []byte
			model               *string
			vehicleType         *string
			volume              *string
			compactionRatio     *string
			fuelConsumptionNorm *string
			plannedWriteOff     *string
			organizationID      *int64
			driverID            *int64
			status              string
			createdByID         *int64
			updatedByID         *int64
			createdAt           time.Time
			updatedAt           time.Time
		)
		if err := rows.Scan(
			&id, &licenseNumber, &polygonIDsRaw, &model, &vehicleType,
			&volume, &compactionRatio, &fuelConsumptionNorm, &plannedWriteOff,
			&organizationID, &driverID, &status, &createdByID, &updatedByID,
			&createdAt, &updatedAt,
		); err != nil {
			return 0, 0, 0, fmt.Errorf("scan source vehicle: %w", err)
		}

		var mappedOrgID *int64
		if organizationID != nil {
			if localID, ok := orgDskToLocal[*organizationID]; ok {
				mappedOrgID = &localID
			} else {
				slog.Warn("Пропущен невалидный или удалённый organization_id при миграции ТС", "vehicle_id", id, "dsk_org_id", *organizationID)
			}
		}

		if _, err := tx.Exec(ctx, `
			INSERT INTO vehicles (
				id, license_number, model, type,
				volume, compaction_ratio, fuel_consumption_norm,
				planned_write_off, organization_id, driver_id,
				status, created_by_id, updated_by_id, created_at, updated_at
			) VALUES (
				$1, $2, $3, $4,
				$5::numeric(14,3), $6::numeric(14,3), $7::numeric(14,3),
				$8::date, $9, $10,
				$11, $12, $13, $14, $15
			)
		`,
			id, licenseNumber, model, vehicleType,
			volume, compactionRatio, fuelConsumptionNorm,
			plannedWriteOff, mappedOrgID, driverID,
			status, createdByID, updatedByID,
			createdAt.UTC().Truncate(time.Second), updatedAt.UTC().Truncate(time.Second),
		); err != nil {
			return 0, 0, 0, fmt.Errorf("insert vehicle %d: %w", id, err)
		}
		vehicleCount++

		pids, invalidCnt, parseErr := ParsePolygonIDsJSON(polygonIDsRaw)
		if parseErr != nil {
			slog.Warn("Некорректный JSON polygon_ids у ТС, пропускаем связи", "vehicle_id", id, "raw", string(polygonIDsRaw), "error", parseErr)
			continue
		}
		if invalidCnt > 0 {
			slog.Warn("Пропущены невалидные элементы в polygon_ids при миграции ТС", "vehicle_id", id, "invalid_count", invalidCnt)
			skippedInvalid += invalidCnt
		}

		seenForVehicle := make(map[int64]bool, len(pids))
		for _, pid := range pids {
			if !validPolygons[pid] {
				slog.Warn("Пропущен висячий polygon_id при миграции ТС", "vehicle_id", id, "polygon_id", pid)
				skippedOrphans++
				continue
			}
			if seenForVehicle[pid] {
				skippedDups++
				continue
			}
			seenForVehicle[pid] = true

			if _, err := tx.Exec(ctx, `
				INSERT INTO vehicle_polygons (vehicle_id, polygon_id) VALUES ($1, $2) ON CONFLICT DO NOTHING
			`, id, pid); err != nil {
				return 0, 0, 0, fmt.Errorf("insert vehicle_polygons (%d, %d): %w", id, pid, err)
			}
			linkCount++
		}
	}
	if err := rows.Err(); err != nil {
		return 0, 0, 0, fmt.Errorf("iterate source vehicles: %w", err)
	}

	slog.Info("Перенесены ТС и связи vehicle_polygons",
		"vehicles", vehicleCount,
		"vehicle_polygons", linkCount,
		"skipped_orphans", skippedOrphans,
		"skipped_duplicates", skippedDups,
		"skipped_invalid", skippedInvalid,
	)
	return skippedOrphans, skippedDups, skippedInvalid, nil
}

func migrateWeighings(ctx context.Context, src *pgxpool.Pool, tx pgx.Tx) error {
	rows, err := src.Query(ctx, `
		SELECT id,
		       polygon_id,
		       vehicle_id,
		       plate,
		       weight_kg,
		       weighed_at AT TIME ZONE 'UTC',
		       COALESCE(created_at AT TIME ZONE 'UTC', NOW())
		FROM analytics_tko_polygon_weighing
		ORDER BY id ASC
	`)
	if err != nil {
		return fmt.Errorf("query source weighings: %w", err)
	}
	defer rows.Close()

	count := 0
	for rows.Next() {
		var (
			id        int64
			polygonID int64
			vehicleID *int64
			plate     string
			weightKg  int
			weighedAt time.Time
			createdAt time.Time
		)
		if err := rows.Scan(&id, &polygonID, &vehicleID, &plate, &weightKg, &weighedAt, &createdAt); err != nil {
			return fmt.Errorf("scan source weighing: %w", err)
		}

		if _, err := tx.Exec(ctx, `
			INSERT INTO weighings (id, polygon_id, vehicle_id, plate, weight_kg, weighed_at, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
		`, id, polygonID, vehicleID, plate, weightKg, weighedAt.UTC().Truncate(time.Second), createdAt.UTC().Truncate(time.Second)); err != nil {
			return fmt.Errorf("insert weighing %d: %w", id, err)
		}
		count++
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate source weighings: %w", err)
	}

	slog.Info("Перенесены взвешивания", "count", count)
	return nil
}

// resetSequence безопасно выставляет sequence (корректно работает и на пустых таблицах).
func resetSequence(ctx context.Context, tx pgx.Tx, table string) error {
	query := fmt.Sprintf(
		`SELECT setval(pg_get_serial_sequence('%s', 'id'), COALESCE(MAX(id), 1), MAX(id) IS NOT NULL) FROM %s`,
		table, table,
	)
	var seqVal int64
	if err := tx.QueryRow(ctx, query).Scan(&seqVal); err != nil {
		return fmt.Errorf("reset sequence for %s: %w", table, err)
	}
	slog.Info("Последовательность актуализирована", "table", table, "last_value", seqVal)
	return nil
}

func loadExistingIDs(ctx context.Context, tx pgx.Tx, table string) (map[int64]bool, error) {
	rows, err := tx.Query(ctx, fmt.Sprintf(`SELECT id FROM %s`, table))
	if err != nil {
		return nil, fmt.Errorf("load ids from %s: %w", table, err)
	}
	defer rows.Close()

	ids := make(map[int64]bool)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids[id] = true
	}
	return ids, rows.Err()
}

// ParsePolygonIDsJSON разбирает jsonb массив polygon_ids из Symfony (числа или числовые строки)
// и возвращает валидные положительные ID + число пропущенных невалидных/неположительных элементов.
func ParsePolygonIDsJSON(raw []byte) ([]int64, int64, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil, 0, nil
	}

	dec := json.NewDecoder(strings.NewReader(trimmed))
	dec.UseNumber()

	var arr []any
	if err := dec.Decode(&arr); err != nil {
		return nil, 0, err
	}

	out := make([]int64, 0, len(arr))
	var invalidCount int64
	for _, entry := range arr {
		id, ok := helper.ParsePositiveInt64(entry)
		if !ok {
			invalidCount++
			continue
		}
		out = append(out, id)
	}
	return out, invalidCount, nil
}

func verifyMigration(
	ctx context.Context,
	src, dst *pgxpool.Pool,
	caps sourceSchemaCaps,
	skippedOrphans, skippedDups, skippedInvalid int64,
	strict bool,
) error {
	var mismatches []string

	fmt.Println("\n==================== ОТЧЁТ СВЕРКИ МИГРАЦИИ ====================")

	// 1. Количество строк по всем 6 таблицам
	countChecks := []struct {
		label    string
		enabled  bool
		srcQuery string
		dstQuery string
		adjust   int64
	}{
		{"polygons", true, `SELECT COUNT(*) FROM polygon`, `SELECT COUNT(*) FROM polygons`, 0},
		{"analytics_tko", true, `SELECT COUNT(*) FROM analytics_tko`, `SELECT COUNT(*) FROM analytics_tko`, 0},
		{"organizations", true, `SELECT COUNT(*) FROM organization WHERE parent_id IS NULL AND deleted_at IS NULL`, `SELECT COUNT(*) FROM organizations`, 0},
		{"vehicles", caps.hasVehiclesTable, `SELECT COUNT(*) FROM analytics_tko_vehicle`, `SELECT COUNT(*) FROM vehicles`, 0},
		{
			"vehicle_polygons",
			caps.hasVehiclesTable,
			`SELECT COALESCE(SUM(jsonb_array_length(polygon_ids)), 0) FROM analytics_tko_vehicle WHERE jsonb_typeof(polygon_ids) = 'array'`,
			`SELECT COUNT(*) FROM vehicle_polygons`,
			skippedOrphans + skippedDups + skippedInvalid,
		},
		{"weighings", caps.hasWeighingsTable, `SELECT COUNT(*) FROM analytics_tko_polygon_weighing`, `SELECT COUNT(*) FROM weighings`, 0},
	}

	for _, chk := range countChecks {
		if !chk.enabled {
			fmt.Printf("[%-8s] %-18s (отсутствует в БД-источнике)\n", "SKIPPED", chk.label)
			continue
		}
		var srcCnt, dstCnt int64
		if err := src.QueryRow(ctx, chk.srcQuery).Scan(&srcCnt); err != nil {
			return fmt.Errorf("verify count src %s: %w", chk.label, err)
		}
		if err := dst.QueryRow(ctx, chk.dstQuery).Scan(&dstCnt); err != nil {
			return fmt.Errorf("verify count dst %s: %w", chk.label, err)
		}
		ok := dstCnt == srcCnt-chk.adjust
		if !strict && chk.label == "weighings" && dstCnt >= srcCnt {
			ok = true
		}
		status := "OK"
		if !ok {
			status = "MISMATCH"
			mismatches = append(mismatches, fmt.Sprintf("count %s: src=%d dst=%d (skipped=%d)", chk.label, srcCnt, dstCnt, chk.adjust))
		}
		fmt.Printf("[%-8s] %-18s src=%-8d dst=%-8d (skipped=%d)\n", status, chk.label, srcCnt, dstCnt, chk.adjust)
	}

	// 2. Суммы всех 9 числовых метрик analytics_tko (допуск 0.000)
	fmt.Println("---------------------------------------------------------------")
	for _, col := range numericMetricsForVerify {
		var srcSum, dstSum string
		q := fmt.Sprintf(`SELECT COALESCE(SUM(%s), 0)::numeric(20, 3)::text FROM analytics_tko`, col)
		if err := src.QueryRow(ctx, q).Scan(&srcSum); err != nil {
			return fmt.Errorf("verify sum src %s: %w", col, err)
		}
		if err := dst.QueryRow(ctx, q).Scan(&dstSum); err != nil {
			return fmt.Errorf("verify sum dst %s: %w", col, err)
		}
		status := "OK"
		if srcSum != dstSum {
			status = "MISMATCH"
			mismatches = append(mismatches, fmt.Sprintf("SUM(%s): src=%s dst=%s", col, srcSum, dstSum))
		}
		fmt.Printf("[%-8s] SUM(%-23s) src=%-15s dst=%s\n", status, col, srcSum, dstSum)
	}

	// 3. Weighings: SUM(weight_kg), MIN(weighed_at), MAX(weighed_at)
	fmt.Println("---------------------------------------------------------------")
	if !caps.hasWeighingsTable {
		fmt.Printf("[%-8s] weighings SUM/MIN/MAX (отсутствует в БД-источнике)\n", "SKIPPED")
	} else {
		var (
			srcWeight, dstWeight int64
			srcMin, srcMax       *time.Time
			dstMin, dstMax       *time.Time
		)
		if err := src.QueryRow(ctx, `
			SELECT COALESCE(SUM(weight_kg), 0),
			       MIN(weighed_at AT TIME ZONE 'UTC'),
			       MAX(weighed_at AT TIME ZONE 'UTC')
			FROM analytics_tko_polygon_weighing
		`).Scan(&srcWeight, &srcMin, &srcMax); err != nil {
			return fmt.Errorf("verify weighings src: %w", err)
		}
		if err := dst.QueryRow(ctx, `
			SELECT COALESCE(SUM(weight_kg), 0),
			       MIN(weighed_at),
			       MAX(weighed_at)
			FROM weighings
		`).Scan(&dstWeight, &dstMin, &dstMax); err != nil {
			return fmt.Errorf("verify weighings dst: %w", err)
		}

		weightStatus := "OK"
		if strict && srcWeight != dstWeight {
			weightStatus = "MISMATCH"
			mismatches = append(mismatches, fmt.Sprintf("weighings SUM(weight_kg): src=%d dst=%d", srcWeight, dstWeight))
		}
		fmt.Printf("[%-8s] weighings SUM(weight_kg)  src=%-15d dst=%d\n", weightStatus, srcWeight, dstWeight)

		srcMinStr, dstMinStr := formatTimePtr(srcMin), formatTimePtr(dstMin)
		minStatus := "OK"
		if strict && srcMinStr != dstMinStr {
			minStatus = "MISMATCH"
			mismatches = append(mismatches, fmt.Sprintf("weighings MIN(weighed_at): src=%s dst=%s", srcMinStr, dstMinStr))
		}
		fmt.Printf("[%-8s] weighings MIN(weighed_at) src=%-22s dst=%s\n", minStatus, srcMinStr, dstMinStr)

		srcMaxStr, dstMaxStr := formatTimePtr(srcMax), formatTimePtr(dstMax)
		maxStatus := "OK"
		if strict && srcMaxStr != dstMaxStr {
			maxStatus = "MISMATCH"
			mismatches = append(mismatches, fmt.Sprintf("weighings MAX(weighed_at): src=%s dst=%s", srcMaxStr, dstMaxStr))
		}
		fmt.Printf("[%-8s] weighings MAX(weighed_at) src=%-22s dst=%s\n", maxStatus, srcMaxStr, dstMaxStr)
	}
	fmt.Println("===============================================================")

	if strict && len(mismatches) > 0 {
		return fmt.Errorf("verification failed with %d mismatches: %s", len(mismatches), strings.Join(mismatches, "; "))
	}
	return nil
}

func formatTimePtr(t *time.Time) string {
	if t == nil {
		return "NULL"
	}
	return t.UTC().Truncate(time.Second).Format(time.RFC3339)
}
