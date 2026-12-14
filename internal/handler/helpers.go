package handler

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"go_tko_service/internal/dto"
)

const maxJSONBodyBytes = 4 << 20 // 4 MiB — достаточно для массового импорта 500 номеров и больших форм

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)

	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(body); err != nil {
		slog.Error("Не удалось записать JSON-ответ", "error", err)
	}
}

func writeError(w http.ResponseWriter, err error) {
	var apiErr *dto.APIError
	if errors.As(err, &apiErr) {
		writeJSON(w, apiErr.Status, apiErr.Body())
		return
	}

	slog.Error("Внутренняя ошибка обработчика", "error", err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": dto.ErrInternal})
}

// decodeJSONObject декодирует тело запроса строго как JSON-объект (с сохранением чисел через json.Number).
func decodeJSONObject(r *http.Request) (map[string]any, error) {
	val, err := decodeJSONAny(r)
	if err != nil {
		return nil, err
	}
	obj, ok := val.(map[string]any)
	if !ok {
		return nil, dto.BadRequest(dto.ErrInvalidJSON)
	}
	return obj, nil
}

// decodeJSONAny декодирует тело запроса как произвольное JSON-значение (массив или объект).
func decodeJSONAny(r *http.Request) (any, error) {
	limited := io.LimitReader(r.Body, maxJSONBodyBytes)
	dec := json.NewDecoder(limited)
	dec.UseNumber()

	var val any
	if err := dec.Decode(&val); err != nil {
		return nil, dto.BadRequest(dto.ErrInvalidJSON)
	}
	return val, nil
}

// decodeOptionalJSONObject декодирует JSON-объект, а при пустом или некорректном теле возвращает пустую map (для heartbeat).
func decodeOptionalJSONObject(r *http.Request) map[string]any {
	obj, err := decodeJSONObject(r)
	if err != nil {
		return map[string]any{}
	}
	return obj
}

func queryInt(r *http.Request, key string, def int) int {
	raw := strings.TrimSpace(r.URL.Query().Get(key))
	if raw == "" {
		return def
	}
	val, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	return val
}

func queryInt64(r *http.Request, key string) int64 {
	raw := strings.TrimSpace(r.URL.Query().Get(key))
	if raw == "" {
		return 0
	}
	val, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0
	}
	return val
}

func urlParamInt64(r *http.Request, key string) int64 {
	val, err := strconv.ParseInt(chi.URLParam(r, key), 10, 64)
	if err != nil {
		return 0
	}
	return val
}
