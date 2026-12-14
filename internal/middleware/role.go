package middleware

import "net/http"

const (
	RoleAdmin    = "ROLE_ADMIN"
	RoleAnalytic = "ROLE_ANALYTIC"
	RoleTko      = "ROLE_TKO"
	RoleUser     = "ROLE_USER"
)

// roleHierarchy повторяет релевантную часть role_hierarchy из symfony_documents_flow/config/packages/security.yaml.
// Карта развёрнута транзитивно заранее, т.к. HasRole раскрывает ровно один уровень.
var roleHierarchy = map[string][]string{
	RoleAdmin:    {RoleAnalytic, RoleTko, RoleUser},
	RoleAnalytic: {RoleTko, RoleUser},
	RoleTko:      {RoleUser},
}

// HasRole проверяет наличие хотя бы одной требуемой роли с учётом иерархии.
func HasRole(userRoles []string, required ...string) bool {
	granted := make(map[string]struct{}, len(userRoles)*2)
	for _, role := range userRoles {
		granted[role] = struct{}{}
		for _, inherited := range roleHierarchy[role] {
			granted[inherited] = struct{}{}
		}
	}

	for _, req := range required {
		if _, ok := granted[req]; ok {
			return true
		}
	}
	return false
}

// IsAdmin возвращает true, если пользователь обладает ROLE_ADMIN.
func IsAdmin(userRoles []string) bool {
	return HasRole(userRoles, RoleAdmin)
}

// RequireRole пропускает запрос при наличии любой из требуемых ролей; иначе 403 {"error":"access_denied"}.
func RequireRole(required ...string) func(next http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			user, ok := GetUser(r.Context())
			if !ok {
				writeUnauthorized(w)
				return
			}

			if !HasRole(user.Roles, required...) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":"access_denied"}`))
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// RequireTko допускает ROLE_TKO, ROLE_ANALYTIC и ROLE_ADMIN.
func RequireTko() func(next http.Handler) http.Handler {
	return RequireRole(RoleTko)
}

// RequireAdmin допускает только ROLE_ADMIN.
func RequireAdmin() func(next http.Handler) http.Handler {
	return RequireRole(RoleAdmin)
}
