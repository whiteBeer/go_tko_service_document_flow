package middleware

import (
	"crypto/subtle"
	"net/http"
	"strings"
)

// RequireWeighGatePassword проверяет общий пароль ?password= для станций weigh-gate.exe.
// Пустой WEIGH_GATE_API_KEY -> 503 weigh_gate_not_configured; несовпадение -> 401 weigh_gate_unauthorized.
func RequireWeighGatePassword(apiKey string) func(next http.Handler) http.Handler {
	expected := []byte(strings.TrimSpace(apiKey))

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if len(expected) == 0 {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"error":"weigh_gate_not_configured"}`))
				return
			}

			provided := r.URL.Query().Get("password")
			if provided == "" || subtle.ConstantTimeCompare([]byte(provided), expected) != 1 {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"weigh_gate_unauthorized"}`))
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}
