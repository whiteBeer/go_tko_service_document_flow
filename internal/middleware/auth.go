package middleware

import (
	"context"
	"crypto/rsa"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"strings"

	"github.com/golang-jwt/jwt/v5"
)

type contextKey string

const UserContextKey contextKey = "user"

// UserClaims описывает полезную нагрузку JWT-токена Symfony.
type UserClaims struct {
	ID       int64    `json:"id"`
	Username string   `json:"username"`
	Roles    []string `json:"roles"`
}

type AuthMiddleware struct {
	publicKey *rsa.PublicKey
}

// NewAuthMiddleware загружает публичный RSA-ключ из PEM-файла.
func NewAuthMiddleware(publicKeyPath string) (*AuthMiddleware, error) {
	keyBytes, err := os.ReadFile(publicKeyPath)
	if err != nil {
		slog.Error("Ошибка чтения публичного ключа JWT", "path", publicKeyPath, "error", err)
		return nil, err
	}

	pubKey, err := jwt.ParseRSAPublicKeyFromPEM(keyBytes)
	if err != nil {
		slog.Error("Ошибка парсинга публичного ключа JWT", "error", err)
		return nil, err
	}

	return &AuthMiddleware{publicKey: pubKey}, nil
}

// NewAuthMiddlewareFromKey инициализирует middleware напрямую из rsa.PublicKey (для тестов).
func NewAuthMiddlewareFromKey(pubKey *rsa.PublicKey) *AuthMiddleware {
	return &AuthMiddleware{publicKey: pubKey}
}

// Handler проверяет RS256 JWT с обязательным exp и кладёт UserClaims в контекст.
func (m *AuthMiddleware) Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader := r.Header.Get("Authorization")
		if authHeader == "" {
			writeUnauthorized(w)
			return
		}

		parts := strings.SplitN(authHeader, " ", 2)
		if len(parts) != 2 || !strings.EqualFold(parts[0], "bearer") || strings.TrimSpace(parts[1]) == "" {
			writeUnauthorized(w)
			return
		}

		tokenStr := strings.TrimSpace(parts[1])
		token, err := jwt.Parse(tokenStr, func(token *jwt.Token) (any, error) {
			if _, ok := token.Method.(*jwt.SigningMethodRSA); !ok {
				return nil, errors.New("unexpected signing method")
			}
			return m.publicKey, nil
		}, jwt.WithExpirationRequired(), jwt.WithValidMethods([]string{jwt.SigningMethodRS256.Alg()}))

		if err != nil || !token.Valid {
			writeUnauthorized(w)
			return
		}

		claims, ok := token.Claims.(jwt.MapClaims)
		if !ok {
			writeUnauthorized(w)
			return
		}

		var userClaims UserClaims

		if idVal, exists := claims["id"]; exists {
			switch v := idVal.(type) {
			case float64:
				userClaims.ID = int64(v)
			case int64:
				userClaims.ID = v
			}
		}

		if usernameVal, exists := claims["username"]; exists {
			if usernameStr, ok := usernameVal.(string); ok {
				userClaims.Username = usernameStr
			}
		}

		if rolesVal, exists := claims["roles"]; exists {
			if rolesSlice, ok := rolesVal.([]any); ok {
				for _, rVal := range rolesSlice {
					if rStr, ok := rVal.(string); ok {
						userClaims.Roles = append(userClaims.Roles, rStr)
					}
				}
			}
		}

		if userClaims.ID <= 0 {
			writeUnauthorized(w)
			return
		}

		ctx := context.WithValue(r.Context(), UserContextKey, userClaims)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// GetUser достаёт данные пользователя из контекста запроса.
func GetUser(ctx context.Context) (UserClaims, bool) {
	user, ok := ctx.Value(UserContextKey).(UserClaims)
	return user, ok
}

// WithUser кладёт UserClaims в контекст (удобно для модульных тестов).
func WithUser(ctx context.Context, user UserClaims) context.Context {
	return context.WithValue(ctx, UserContextKey, user)
}

func writeUnauthorized(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
}
