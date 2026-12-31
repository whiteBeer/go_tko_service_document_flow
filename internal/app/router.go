package app

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	chiMiddleware "github.com/go-chi/chi/v5/middleware"

	"go_tko_service/internal/handler"
	"go_tko_service/internal/middleware"
)

type Handlers struct {
	Health           *handler.HealthHandler
	WeighGate        *handler.WeighGateHandler
	Polygon          *handler.PolygonHandler
	Organization     *handler.OrganizationHandler
	Vehicle          *handler.VehicleHandler
	MachineryVehicle *handler.MachineryVehicleHandler
	Analytics        *handler.AnalyticsHandler
}

func SetupRouter(h Handlers, authMw *middleware.AuthMiddleware, weighGateAPIKey string) *chi.Mux {
	r := chi.NewRouter()

	r.Use(middleware.RequestLogger())
	r.Use(chiMiddleware.Recoverer)
	r.Use(chiMiddleware.StripSlashes)
	r.Use(chiMiddleware.Timeout(30 * time.Second))

	r.NotFound(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"not_found"}`))
	})

	// Внутренний health-check (без авторизации, наружу через nginx не проксируется)
	r.Get("/health", h.Health.Health)

	// Публичные маршруты для весовых станций weigh-gate.exe (?password=...)
	r.Group(func(r chi.Router) {
		r.Use(middleware.RequireWeighGatePassword(weighGateAPIKey))

		r.Get("/spa/api/tko/weigh-gate/cars", h.WeighGate.Cars)
		r.Post("/spa/api/tko/weigh-gate/weighings", h.WeighGate.Weighings)
		r.Post("/spa/api/tko/weigh-gate/heartbeat", h.WeighGate.Heartbeat)
	})

	// Защищённые SPA API маршруты (RS256 JWT)
	r.Group(func(r chi.Router) {
		r.Use(authMw.Handler)

		// Полигоны: GET списка используется и в /tko-fill (RequireTko),
		// а весь раздел /weighing (редактирование, активность, взвешивания, организации, ТС) — только ROLE_ADMIN.
		r.With(middleware.RequireTko()).Get("/spa/api/tko/polygons", h.Polygon.List)
		r.With(middleware.RequireAdmin()).Post("/spa/api/tko/polygons", h.Polygon.Create)
		r.With(middleware.RequireAdmin()).Put("/spa/api/tko/polygons/reorder", h.Polygon.Reorder)
		r.With(middleware.RequireAdmin()).Patch("/spa/api/tko/polygons/{id:[0-9]+}", h.Polygon.Update)
		r.With(middleware.RequireAdmin()).Get("/spa/api/tko/polygons/activity", h.Polygon.ListActivity)

		r.With(middleware.RequireAdmin()).Get("/spa/api/tko/polygons/weighings", h.Polygon.ListWeighings)
		r.With(middleware.RequireAdmin()).Get("/spa/api/tko/polygons/weighings/{id:[0-9]+}/photo", h.Polygon.GetWeighingPhoto)
		r.With(middleware.RequireAdmin()).Patch("/spa/api/tko/polygons/weighings/{id:[0-9]+}", h.Polygon.UpdateWeighing)
		r.With(middleware.RequireAdmin()).Delete("/spa/api/tko/polygons/weighings/{id:[0-9]+}", h.Polygon.DeleteWeighing)

		// Справочник организаций-перевозчиков полигонов ТКО
		r.Group(func(r chi.Router) {
			r.Use(middleware.RequireAdmin())

			r.Get("/spa/api/tko/polygons/organizations", h.Organization.List)
			r.Post("/spa/api/tko/polygons/organizations", h.Organization.Create)
			r.Patch("/spa/api/tko/polygons/organizations/{id:[0-9]+}", h.Organization.Update)
			r.Delete("/spa/api/tko/polygons/organizations/{id:[0-9]+}", h.Organization.Delete)
		})

		// Справочник ТС полигонов ТКО
		r.Group(func(r chi.Router) {
			r.Use(middleware.RequireAdmin())

			r.Get("/spa/api/tko/polygons/vehicles", h.Vehicle.List)
			r.Post("/spa/api/tko/polygons/vehicles", h.Vehicle.Create)
			r.Post("/spa/api/tko/polygons/vehicles/import", h.Vehicle.Import)
			r.Get("/spa/api/tko/polygons/vehicles/{id:[0-9]+}", h.Vehicle.Get)
			r.Patch("/spa/api/tko/polygons/vehicles/{id:[0-9]+}", h.Vehicle.Update)
			r.Delete("/spa/api/tko/polygons/vehicles/{id:[0-9]+}", h.Vehicle.Delete)
		})

		// Справочник видов техники для суточной аналитики ТКО
		r.Group(func(r chi.Router) {
			r.Use(middleware.RequireTko())

			r.Get("/spa/api/tko/machinery-vehicles", h.MachineryVehicle.List)
			r.Post("/spa/api/tko/machinery-vehicles", h.MachineryVehicle.Create)
			r.Patch("/spa/api/tko/machinery-vehicles/{id:[0-9]+}", h.MachineryVehicle.Update)
			r.Delete("/spa/api/tko/machinery-vehicles/{id:[0-9]+}", h.MachineryVehicle.Delete)
		})

		// Аналитика ТКО, заполнение и экспорт .xlsx
		r.Group(func(r chi.Router) {
			r.Use(middleware.RequireTko())

			r.Get("/spa/api/tko/analytics", h.Analytics.WeekGrid)
			r.Put("/spa/api/tko/analytics", h.Analytics.SaveWeek)
			r.Get("/spa/api/tko/analytics/summary", h.Analytics.Summary)
			r.Get("/spa/api/tko/analytics/week", h.Analytics.WeekSummary)
			r.Get("/spa/api/tko/analytics/export", h.Analytics.Export)
			r.Get("/spa/api/tko/analytics/custom-period", h.Analytics.CustomPeriod)
			r.Get("/spa/api/tko/analytics/filled-polygons", h.Analytics.FilledPolygons)
		})
	})

	return r
}
