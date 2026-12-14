package main

import (
	"context"
	"flag"
	"log/slog"
	"os"

	"go_tko_service/internal/app"
	"go_tko_service/internal/config"
	"go_tko_service/internal/logger"
	"go_tko_service/internal/migrate"
)

func main() {
	migratePG := flag.Bool("migrate-pg", false, "Перенести данные из Symfony PostgreSQL (SOURCE_PG_DSN) в tko_db")
	truncate := flag.Bool("truncate", false, "Очистить целевые таблицы перед -migrate-pg")
	syncWeighings := flag.Bool("sync-weighings", false, "Идемпотентный долив новых взвешиваний из Symfony PostgreSQL в tko_db")
	flag.Parse()

	cfg := config.Load()
	logger.Setup(cfg.Env)

	db, err := config.ConnectDB(cfg)
	if err != nil {
		slog.Error("Не удалось подключиться к PostgreSQL", "error", err)
		os.Exit(1)
	}
	defer db.Close()

	if err := config.ValidateSchema(db); err != nil {
		slog.Error("Проверка схемы БД не пройдена", "error", err)
		slog.Error("Подсказка: выполните 'goose up' для применения migrations/00001_init_tko_schema.sql")
		os.Exit(1)
	}

	if *migratePG {
		if err := migrate.RunFullMigration(context.Background(), cfg.SourcePGDSN, db, *truncate); err != nil {
			slog.Error("Ошибка миграции данных", "error", err)
			os.Exit(1)
		}
		return
	}

	if *syncWeighings {
		if err := migrate.RunSyncWeighings(context.Background(), cfg.SourcePGDSN, db); err != nil {
			slog.Error("Ошибка долива взвешиваний", "error", err)
			os.Exit(1)
		}
		return
	}

	application, err := app.NewApp(cfg, db)
	if err != nil {
		slog.Error("Не удалось инициализировать приложение", "error", err)
		os.Exit(1)
	}

	if err := application.Run(); err != nil {
		slog.Error("Ошибка работы приложения", "error", err)
		os.Exit(1)
	}
}
