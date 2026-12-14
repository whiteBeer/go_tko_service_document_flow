package handler

import (
	"net/http"

	"go_tko_service/internal/dto"
	"go_tko_service/internal/middleware"
	"go_tko_service/internal/service"
)

type VehicleHandler struct {
	svc *service.VehicleService
}

func NewVehicleHandler(svc *service.VehicleService) *VehicleHandler {
	return &VehicleHandler{svc: svc}
}

func (h *VehicleHandler) List(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	resp, err := h.svc.List(
		r.Context(),
		queryInt(r, "page", 1),
		queryInt(r, "page_size", 25),
		q.Get("polygon_id"),
		q.Get("organization_id"),
		q.Get("status"),
		q.Get("search"),
	)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *VehicleHandler) Get(w http.ResponseWriter, r *http.Request) {
	id := urlParamInt64(r, "id")
	item, err := h.svc.Get(r.Context(), id)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto.VehicleDetailResponse{Data: *item})
}

func (h *VehicleHandler) Create(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONObject(r)
	if err != nil {
		writeError(w, err)
		return
	}

	user, _ := middleware.GetUser(r.Context())
	item, err := h.svc.Create(r.Context(), body, user.ID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, dto.VehicleDetailResponse{Data: *item})
}

func (h *VehicleHandler) Update(w http.ResponseWriter, r *http.Request) {
	id := urlParamInt64(r, "id")
	body, err := decodeJSONObject(r)
	if err != nil {
		writeError(w, err)
		return
	}

	user, _ := middleware.GetUser(r.Context())
	item, err := h.svc.Update(r.Context(), id, body, user.ID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto.VehicleDetailResponse{Data: *item})
}

func (h *VehicleHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id := urlParamInt64(r, "id")
	if err := h.svc.Delete(r.Context(), id); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *VehicleHandler) Import(w http.ResponseWriter, r *http.Request) {
	rawBody, err := decodeJSONAny(r)
	if err != nil {
		writeError(w, err)
		return
	}

	user, _ := middleware.GetUser(r.Context())
	resp, err := h.svc.Import(r.Context(), rawBody, user.ID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}
