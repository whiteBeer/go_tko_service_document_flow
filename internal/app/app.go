package app

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"go_tko_service/internal/client"
	"go_tko_service/internal/config"
	"go_tko_service/internal/handler"
	"go_tko_service/internal/middleware"
	"go_tko_service/internal/repository"
	"go_tko_service/internal/service"
)

type App struct {
	router       *chi.Mux
	cfg          *config.Config
	weighGateSvc *service.WeighGateService
}

func NewApp(cfg *config.Config, db *pgxpool.Pool) (*App, error) {
	authMw, err := middleware.NewAuthMiddleware(cfg.JWTPublicKeyPath)
	if err != nil {
		return nil, fmt.Errorf("failed to init auth middleware: %w", err)
	}

	polygonRepo := repository.NewPolygonRepository(db)
	weighingRepo := repository.NewWeighingRepository(db)
	orgRepo := repository.NewOrganizationRepository(db)
	vehicleRepo := repository.NewVehicleRepository(db)
	machineryRepo := repository.NewMachineryVehicleRepository(db)
	analyticsRepo := repository.NewAnalyticsRepository(db)

	dirClient := client.NewHTTPDirectoryClient(cfg.DirectoryURL, cfg.DirectoryServiceToken)

	var photoStorage service.WeighingPhotoStorage
	if cfg.MinioEndpoint != "" {
		minioSvc, err := service.NewMinioService(
			cfg.MinioEndpoint,
			cfg.MinioAccessKeyID,
			cfg.MinioSecretAccessKey,
			cfg.MinioUseSSL,
			cfg.MinioWeighingBucket,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to init minio service: %w", err)
		}
		photoStorage = minioSvc
	}

	weighGateSvc := service.NewWeighGateService(polygonRepo, vehicleRepo, weighingRepo, photoStorage, cfg.Clock)
	polygonSvc := service.NewPolygonService(polygonRepo, weighingRepo, vehicleRepo, photoStorage, cfg.WeighGateAPIKey, cfg.Clock)
	orgSvc := service.NewOrganizationService(orgRepo, dirClient, cfg.Clock)
	vehicleSvc := service.NewVehicleService(vehicleRepo, polygonRepo, orgRepo, dirClient, cfg.Clock)
	machinerySvc := service.NewMachineryVehicleService(machineryRepo, polygonRepo, cfg.Clock)
	analyticsSvc := service.NewAnalyticsService(polygonRepo, analyticsRepo, machineryRepo, dirClient, cfg.Clock)

	r := SetupRouter(Handlers{
		Health:           handler.NewHealthHandler(db),
		WeighGate:        handler.NewWeighGateHandler(weighGateSvc),
		Polygon:          handler.NewPolygonHandler(polygonSvc),
		Organization:     handler.NewOrganizationHandler(orgSvc),
		Vehicle:          handler.NewVehicleHandler(vehicleSvc),
		MachineryVehicle: handler.NewMachineryVehicleHandler(machinerySvc),
		Analytics:        handler.NewAnalyticsHandler(analyticsSvc),
	}, authMw, cfg.WeighGateAPIKey)

	return &App{
		router:       r,
		cfg:          cfg,
		weighGateSvc: weighGateSvc,
	}, nil
}

func (a *App) Run() error {
	addr := fmt.Sprintf(":%s", a.cfg.Port)
	srv := &http.Server{
		Addr:         addr,
		Handler:      a.router,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 35 * time.Second,
		IdleTimeout:  120 * time.Second,
	}

	bgCtx, bgCancel := context.WithCancel(context.Background())
	defer bgCancel()

	if a.weighGateSvc != nil {
		go a.runWeighGateStaleWatcher(bgCtx)
	}

	go func() {
		slog.Info("TKO service starting", "port", a.cfg.Port)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("Ошибка старта HTTP-сервера", "error", err)
			os.Exit(1)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	slog.Info("Shutting down TKO service...")
	bgCancel()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("Server forced to shutdown", "error", err)
	}

	slog.Info("TKO service exited properly")
	return nil
}

func (a *App) runWeighGateStaleWatcher(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			tickCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			expired, err := a.weighGateSvc.ExpireStalePolygons(tickCtx)
			cancel()
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				slog.Error("Ошибка проверки таймаута весовых станций", "error", err)
			} else if expired > 0 {
				slog.Info("Зафиксирована потеря связи с весовыми станциями по таймауту", "count", expired)
			}
		}
	}
}
