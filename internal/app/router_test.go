package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"go_tko_service/internal/handler"
	"go_tko_service/internal/helper"
	"go_tko_service/internal/middleware"
	"go_tko_service/internal/service"
)

type okPinger struct{ err error }

func (p okPinger) Ping(context.Context) error { return p.err }

func TestRouterAuthAndRoleMatrix(t *testing.T) {
	privKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	authMw := middleware.NewAuthMiddlewareFromKey(&privKey.PublicKey)

	makeJWT := func(roles ...string) string {
		tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
			"id":       10,
			"username": "tester",
			"roles":    roles,
			"exp":      time.Now().Add(time.Hour).Unix(),
		})
		s, err := tok.SignedString(privKey)
		if err != nil {
			t.Fatalf("sign jwt: %v", err)
		}
		return "Bearer " + s
	}

	r := SetupRouter(Handlers{
		Health:           handler.NewHealthHandler(okPinger{}),
		WeighGate:        handler.NewWeighGateHandler(service.NewWeighGateService(nil, nil, nil, nil, helper.NewClock())),
		Polygon:          handler.NewPolygonHandler(service.NewPolygonService(nil, nil, nil, nil, "gate-pass", helper.NewClock())),
		Organization:     handler.NewOrganizationHandler(service.NewOrganizationService(nil, nil, helper.NewClock())),
		Vehicle:          handler.NewVehicleHandler(service.NewVehicleService(nil, nil, nil, nil, helper.NewClock())),
		MachineryVehicle: handler.NewMachineryVehicleHandler(service.NewMachineryVehicleService(nil, nil, helper.NewClock())),
		Analytics:        handler.NewAnalyticsHandler(service.NewAnalyticsService(nil, nil, nil, nil, helper.NewClock())),
	}, authMw, "gate-pass")

	t.Run("GET /health returns 200 without auth", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
	})

	t.Run("weigh-gate rejects wrong password with 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/spa/api/tko/weigh-gate/cars?password=bad", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", rec.Code)
		}
	})

	t.Run("ROLE_USER gets 403 access_denied on TKO endpoints", func(t *testing.T) {
		endpoints := []struct{ method, path string }{
			{http.MethodGet, "/spa/api/tko/polygons"},
			{http.MethodGet, "/spa/api/tko/polygons/activity"},
			{http.MethodGet, "/spa/api/tko/polygons/weighings"},
			{http.MethodGet, "/spa/api/tko/polygons/weighings/1/photo"},
			{http.MethodGet, "/spa/api/tko/polygons/organizations"},
			{http.MethodPost, "/spa/api/tko/polygons/organizations"},
			{http.MethodPatch, "/spa/api/tko/polygons/organizations/1"},
			{http.MethodDelete, "/spa/api/tko/polygons/organizations/1"},
			{http.MethodGet, "/spa/api/tko/polygons/vehicles"},
			{http.MethodGet, "/spa/api/tko/machinery-vehicles"},
			{http.MethodPost, "/spa/api/tko/machinery-vehicles"},
			{http.MethodPatch, "/spa/api/tko/machinery-vehicles/1"},
			{http.MethodDelete, "/spa/api/tko/machinery-vehicles/1"},
			{http.MethodGet, "/spa/api/tko/analytics"},
			{http.MethodPut, "/spa/api/tko/analytics"},
			{http.MethodGet, "/spa/api/tko/analytics/summary"},
			{http.MethodGet, "/spa/api/tko/analytics/week"},
			{http.MethodGet, "/spa/api/tko/analytics/export"},
			{http.MethodGet, "/spa/api/tko/analytics/custom-period"},
			{http.MethodGet, "/spa/api/tko/analytics/filled-polygons"},
		}
		for _, ep := range endpoints {
			req := httptest.NewRequest(ep.method, ep.path, bytes.NewBufferString(`{}`))
			req.Header.Set("Authorization", makeJWT(middleware.RoleUser))
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Errorf("%s %s: status = %d, want 403", ep.method, ep.path, rec.Code)
			}
			var body map[string]string
			_ = json.Unmarshal(rec.Body.Bytes(), &body)
			if body["error"] != "access_denied" {
				t.Errorf("%s %s: error = %q, want access_denied", ep.method, ep.path, body["error"])
			}
		}
	})

	t.Run("ROLE_TKO gets 403 access_denied on admin-only /weighing endpoints", func(t *testing.T) {
		adminOnly := []struct{ method, path string }{
			{http.MethodPost, "/spa/api/tko/polygons"},
			{http.MethodPatch, "/spa/api/tko/polygons/1"},
			{http.MethodPut, "/spa/api/tko/polygons/reorder"},
			{http.MethodGet, "/spa/api/tko/polygons/activity"},
			{http.MethodGet, "/spa/api/tko/polygons/weighings"},
			{http.MethodGet, "/spa/api/tko/polygons/weighings/1/photo"},
			{http.MethodPatch, "/spa/api/tko/polygons/weighings/1"},
			{http.MethodDelete, "/spa/api/tko/polygons/weighings/1"},
			{http.MethodGet, "/spa/api/tko/polygons/organizations"},
			{http.MethodPost, "/spa/api/tko/polygons/organizations"},
			{http.MethodPatch, "/spa/api/tko/polygons/organizations/1"},
			{http.MethodDelete, "/spa/api/tko/polygons/organizations/1"},
			{http.MethodGet, "/spa/api/tko/polygons/vehicles"},
			{http.MethodPost, "/spa/api/tko/polygons/vehicles"},
		}
		for _, ep := range adminOnly {
			req := httptest.NewRequest(ep.method, ep.path, bytes.NewBufferString(`{}`))
			req.Header.Set("Authorization", makeJWT(middleware.RoleTko))
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Errorf("%s %s: status = %d, want 403", ep.method, ep.path, rec.Code)
			}
			var body map[string]string
			_ = json.Unmarshal(rec.Body.Bytes(), &body)
			if body["error"] != "access_denied" {
				t.Errorf("%s %s: error = %q, want access_denied", ep.method, ep.path, body["error"])
			}
		}
	})

	t.Run("ROLE_ADMIN reaches admin handler (gets 400 invalid_json on malformed body, not 403/404)", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPut, "/spa/api/tko/polygons/reorder", bytes.NewBufferString(`not-json`))
		req.Header.Set("Authorization", makeJWT(middleware.RoleAdmin))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
	})

	t.Run("ROLE_ADMIN reaches organization write handler (gets 400 invalid_json on malformed body)", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/spa/api/tko/polygons/organizations", bytes.NewBufferString(`not-json`))
		req.Header.Set("Authorization", makeJWT(middleware.RoleAdmin))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
	})

	t.Run("ROLE_TKO reaches custom-period handler (gets 400 start_date_and_end_date_required)", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/spa/api/tko/analytics/custom-period", nil)
		req.Header.Set("Authorization", makeJWT(middleware.RoleTko))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
		var body map[string]string
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		if body["error"] != "start_date_and_end_date_required" {
			t.Fatalf("error = %q, want start_date_and_end_date_required", body["error"])
		}
	})
}
