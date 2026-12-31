package handler

import (
	"fmt"
	"io"
	"net/http"
	"strconv"

	"go_tko_service/internal/dto"
	"go_tko_service/internal/middleware"
	"go_tko_service/internal/service"
)

type PolygonHandler struct {
	svc *service.PolygonService
}

func NewPolygonHandler(svc *service.PolygonService) *PolygonHandler {
	return &PolygonHandler{svc: svc}
}

func (h *PolygonHandler) List(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.GetUser(r.Context())
	resp, err := h.svc.List(r.Context(), middleware.IsAdmin(user.Roles))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *PolygonHandler) Create(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONObject(r)
	if err != nil {
		writeError(w, err)
		return
	}

	item, err := h.svc.Create(r.Context(), body)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, dto.PolygonDetailResponse{Data: *item})
}

func (h *PolygonHandler) Update(w http.ResponseWriter, r *http.Request) {
	id := urlParamInt64(r, "id")
	body, err := decodeJSONObject(r)
	if err != nil {
		writeError(w, err)
		return
	}

	item, err := h.svc.Update(r.Context(), id, body)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto.PolygonDetailResponse{Data: *item})
}

func (h *PolygonHandler) Reorder(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONObject(r)
	if err != nil {
		writeError(w, err)
		return
	}

	if err := h.svc.Reorder(r.Context(), body); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto.OkResponse{OK: true})
}

func (h *PolygonHandler) ListActivity(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	resp, err := h.svc.ListActivity(
		r.Context(),
		queryInt(r, "page", 1),
		queryInt(r, "page_size", 25),
		q.Get("polygon_id"),
		q.Get("scale_status"),
		q.Get("camera_status"),
		q.Get("date_from"),
		q.Get("date_to"),
	)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *PolygonHandler) ListWeighings(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	resp, err := h.svc.ListWeighings(
		r.Context(),
		queryInt(r, "page", 1),
		queryInt(r, "page_size", 25),
		q.Get("polygon_id"),
		q.Get("date_from"),
		q.Get("date_to"),
		q.Get("plate"),
		q.Get("has_vehicle"),
	)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *PolygonHandler) UpdateWeighing(w http.ResponseWriter, r *http.Request) {
	id := urlParamInt64(r, "id")
	body, err := decodeJSONObject(r)
	if err != nil {
		writeError(w, err)
		return
	}

	item, err := h.svc.UpdateWeighing(r.Context(), id, body)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto.WeighingDetailResponse{Data: *item})
}

func (h *PolygonHandler) GetWeighingPhoto(w http.ResponseWriter, r *http.Request) {
	id := urlParamInt64(r, "id")
	reader, size, contentType, err := h.svc.GetWeighingPhoto(r.Context(), id)
	if err != nil {
		writeError(w, err)
		return
	}
	defer func() { _ = reader.Close() }()

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`inline; filename="weighing-%d.jpg"`, id))
	if size > 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	}
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, reader)
}

func (h *PolygonHandler) DeleteWeighing(w http.ResponseWriter, r *http.Request) {
	id := urlParamInt64(r, "id")
	if err := h.svc.DeleteWeighing(r.Context(), id); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
