package middleware

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestHasRoleHierarchy(t *testing.T) {
	tests := []struct {
		name      string
		userRoles []string
		required  []string
		want      bool
	}{
		{"admin has admin", []string{RoleAdmin}, []string{RoleAdmin}, true},
		{"admin inherits analytic", []string{RoleAdmin}, []string{RoleAnalytic}, true},
		{"admin inherits tko", []string{RoleAdmin}, []string{RoleTko}, true},
		{"analytic inherits tko", []string{RoleAnalytic}, []string{RoleTko}, true},
		{"analytic does not have admin", []string{RoleAnalytic}, []string{RoleAdmin}, false},
		{"tko has tko", []string{RoleTko}, []string{RoleTko}, true},
		{"tko does not have admin", []string{RoleTko}, []string{RoleAdmin}, false},
		{"user does not have tko", []string{RoleUser}, []string{RoleTko}, false},
		{"empty roles denied", nil, []string{RoleTko}, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := HasRole(tc.userRoles, tc.required...); got != tc.want {
				t.Fatalf("HasRole(%v, %v) = %v, want %v", tc.userRoles, tc.required, got, tc.want)
			}
		})
	}
}

func TestRequireRoleResponses(t *testing.T) {
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	t.Run("missing user returns 401 unauthorized", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		rec := httptest.NewRecorder()
		RequireTko()(okHandler).ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", rec.Code)
		}
		var body map[string]string
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		if body["error"] != "unauthorized" {
			t.Fatalf("error = %q, want unauthorized", body["error"])
		}
	})

	t.Run("insufficient role returns 403 access_denied", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		req = req.WithContext(WithUser(req.Context(), UserClaims{ID: 5, Roles: []string{RoleTko}}))
		rec := httptest.NewRecorder()
		RequireAdmin()(okHandler).ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", rec.Code)
		}
		var body map[string]string
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		if body["error"] != "access_denied" {
			t.Fatalf("error = %q, want access_denied (never forbidden)", body["error"])
		}
	})

	t.Run("analytic allowed on RequireTko", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		req = req.WithContext(WithUser(req.Context(), UserClaims{ID: 7, Roles: []string{RoleAnalytic}}))
		rec := httptest.NewRecorder()
		RequireTko()(okHandler).ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
	})
}

func TestAuthMiddlewareJWT(t *testing.T) {
	privKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	mw := NewAuthMiddlewareFromKey(&privKey.PublicKey)

	signToken := func(claims jwt.MapClaims) string {
		tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
		s, err := tok.SignedString(privKey)
		if err != nil {
			t.Fatalf("sign token: %v", err)
		}
		return s
	}

	var gotUser UserClaims
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, ok := GetUser(r.Context())
		if !ok {
			t.Error("expected user in context")
		}
		gotUser = u
		w.WriteHeader(http.StatusOK)
	})

	t.Run("valid RS256 token passes", func(t *testing.T) {
		tok := signToken(jwt.MapClaims{
			"id":       42,
			"username": "ivanov",
			"roles":    []string{RoleTko},
			"exp":      time.Now().Add(time.Hour).Unix(),
		})
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		mw.Handler(next).ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if gotUser.ID != 42 || gotUser.Username != "ivanov" || !HasRole(gotUser.Roles, RoleTko) {
			t.Fatalf("unexpected user claims: %+v", gotUser)
		}
	})

	t.Run("expired token rejected with 401", func(t *testing.T) {
		tok := signToken(jwt.MapClaims{
			"id":    42,
			"roles": []string{RoleAdmin},
			"exp":   time.Now().Add(-time.Minute).Unix(),
		})
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		mw.Handler(next).ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", rec.Code)
		}
	})

	t.Run("token without exp rejected with 401", func(t *testing.T) {
		tok := signToken(jwt.MapClaims{
			"id":    42,
			"roles": []string{RoleAdmin},
		})
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		mw.Handler(next).ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", rec.Code)
		}
	})

	t.Run("HS256 token rejected with 401", func(t *testing.T) {
		tok := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
			"id":  42,
			"exp": time.Now().Add(time.Hour).Unix(),
		})
		s, _ := tok.SignedString([]byte("secret"))
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Authorization", "Bearer "+s)
		rec := httptest.NewRecorder()
		mw.Handler(next).ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", rec.Code)
		}
	})
}

func TestRequireWeighGatePassword(t *testing.T) {
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	t.Run("empty configured key returns 503", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/cars?password=secret", nil)
		rec := httptest.NewRecorder()
		RequireWeighGatePassword("   ")(okHandler).ServeHTTP(rec, req)

		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503", rec.Code)
		}
		var body map[string]string
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		if body["error"] != "weigh_gate_not_configured" {
			t.Fatalf("error = %q, want weigh_gate_not_configured", body["error"])
		}
	})

	t.Run("wrong password returns 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/cars?password=wrong", nil)
		rec := httptest.NewRecorder()
		RequireWeighGatePassword("topsecret")(okHandler).ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", rec.Code)
		}
		var body map[string]string
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		if body["error"] != "weigh_gate_unauthorized" {
			t.Fatalf("error = %q, want weigh_gate_unauthorized", body["error"])
		}
	})

	t.Run("matching trimmed key returns 200", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/cars?password=topsecret", nil)
		rec := httptest.NewRecorder()
		RequireWeighGatePassword("  topsecret \n")(okHandler).ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
	})
}
