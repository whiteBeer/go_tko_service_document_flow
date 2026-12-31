package config

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"

	"go_tko_service/internal/helper"
)

type Config struct {
	Env              string
	Port             string
	JWTPublicKeyPath string

	DBHost     string
	DBPort     int
	DBUser     string
	DBPassword string
	DBName     string

	WeighGateAPIKey       string
	DirectoryURL          string
	DirectoryServiceToken string
	SourcePGDSN           string

	MinioEndpoint        string
	MinioAccessKeyID     string
	MinioSecretAccessKey string
	MinioUseSSL          bool
	MinioWeighingBucket  string

	Clock helper.Clock
}

func Load() *Config {
	if err := godotenv.Load(); err != nil {
		slog.Warn("Предупреждение: .env файл не найден, используются системные переменные окружения")
	}

	return &Config{
		Env:              getEnv("ENV", "local"),
		Port:             getEnv("SERVER_PORT", "8091"),
		JWTPublicKeyPath: getEnv("JWT_PUBLIC_KEY_PATH", "../symfony_documents_flow/config/jwt/public.pem"),

		DBHost:     getEnv("DB_HOST", "localhost"),
		DBPort:     getEnvAsInt("DB_PORT", 5435),
		DBUser:     getEnv("DB_USER", "root"),
		DBPassword: getEnv("DB_PASSWORD", "password"),
		DBName:     getEnv("DB_NAME", "tko_db"),

		WeighGateAPIKey:       strings.TrimSpace(getEnv("WEIGH_GATE_API_KEY", "")),
		DirectoryURL:          strings.TrimRight(getEnv("DIRECTORY_URL", "http://directory_service:8093"), "/"),
		DirectoryServiceToken: getEnv("DIRECTORY_SERVICE_TOKEN", ""),
		SourcePGDSN:           getEnv("SOURCE_PG_DSN", ""),

		MinioEndpoint:        strings.TrimSpace(getEnv("MINIO_ENDPOINT", "")),
		MinioAccessKeyID:     getEnv("MINIO_ACCESS_KEY", "minioadmin"),
		MinioSecretAccessKey: getEnv("MINIO_SECRET_KEY", "minioadmin"),
		MinioUseSSL:          getEnvAsBool("MINIO_USE_SSL", false),
		MinioWeighingBucket:  strings.TrimSpace(getEnv("MINIO_TKO_WEIGHING_BUCKET", "tko-weighing")),

		Clock: helper.NewClock(),
	}
}

func ConnectDB(conf *Config) (*pgxpool.Pool, error) {
	// TIMESTAMPTZ(0): храним и вычисляем все метки времени в UTC.
	connStr := fmt.Sprintf(
		"host=%s port=%d user=%s password=%s dbname=%s sslmode=disable",
		conf.DBHost,
		conf.DBPort,
		conf.DBUser,
		conf.DBPassword,
		conf.DBName,
	)

	const maxAttempts = 12

	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		pool, err := pgxpool.New(context.Background(), connStr)
		if err == nil {
			pingCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			pingErr := pool.Ping(pingCtx)
			cancel()
			if pingErr == nil {
				if attempt > 1 {
					slog.Info("Соединение с PostgreSQL установлено", "attempt", attempt)
				}
				return pool, nil
			}
			lastErr = pingErr
			pool.Close()
		} else {
			lastErr = err
		}

		slog.Warn("Ожидание готовности PostgreSQL", "attempt", attempt, "max", maxAttempts, "error", lastErr)
		time.Sleep(5 * time.Second)
	}

	return nil, fmt.Errorf("failed to connect to database after %d attempts: %w", maxAttempts, lastErr)
}

// ValidateSchema проверяет наличие всех таблиц схемы до запуска HTTP-сервера.
func ValidateSchema(db *pgxpool.Pool) error {
	requiredTables := []string{
		"polygons",
		"polygons_activity",
		"analytics_tko",
		"analytics_tko_machinery_vehicles",
		"analytics_tko_polygon_default_machinery",
		"analytics_tko_external_machinery_works",
		"organizations",
		"vehicles",
		"vehicle_polygons",
		"weighings",
	}

	for _, table := range requiredTables {
		var exists bool
		query := `SELECT EXISTS (
			SELECT 1 FROM information_schema.tables
			WHERE table_schema = 'public' AND table_name = $1
		)`
		if err := db.QueryRow(context.Background(), query, table).Scan(&exists); err != nil {
			return fmt.Errorf("failed to check table %q existence: %w", table, err)
		}
		if !exists {
			return fmt.Errorf("database schema is not initialized: table %q does not exist (run 'goose up')", table)
		}
	}
	return nil
}

func getEnv(key, fallback string) string {
	if value, exists := os.LookupEnv(key); exists {
		return value
	}
	return fallback
}

func getEnvAsInt(key string, fallback int) int {
	valueStr := getEnv(key, "")
	if value, err := strconv.Atoi(valueStr); err == nil {
		return value
	}
	return fallback
}

func getEnvAsBool(key string, fallback bool) bool {
	valueStr := getEnv(key, "")
	if value, err := strconv.ParseBool(valueStr); err == nil {
		return value
	}
	return fallback
}
