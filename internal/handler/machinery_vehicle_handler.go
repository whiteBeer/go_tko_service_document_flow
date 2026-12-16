package handler

import (
	"net/http"

	"go_tko_service/internal/dto"
	"go_tko_service/internal/service"
)

type MachineryVehicleHandler struct {
	svc *service.MachineryVehicleService
}

func NewMachineryVehicleHandler(svc *service.MachineryVehicleService) *MachineryVehicleHandler {
	return &MachineryVehicleHandler{svc: svc}
}

func (h *MachineryVehicleHandler) List(w http.ResponseWriter, r *http.Request) {
	resp, err := h.svc.List(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *MachineryVehicleHandler) Create(w http.ResponseWriter, r *http.Request) {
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
	writeJSON(w, http.StatusCreated, dto.TkoMachineryVehicleDetailResponse{Data: *item})
}

func (h *MachineryVehicleHandler) Update(w http.ResponseWriter, r *http.Request) {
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
	writeJSON(w, http.StatusOK, dto.TkoMachineryVehicleDetailResponse{Data: *item})
}

func (h *MachineryVehicleHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id := urlParamInt64(r, "id")
	if err := h.svc.Delete(r.Context(), id); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *MachineryVehicleHandler) SetPolygonDefaults(w http.ResponseWriter, r *http.Request) {
	polygonID := urlParamInt64(r, "id")
	body, err := decodeJSONObject(r)
	if err != nil {
		writeError(w, err)
		return
	}
	if err := h.svc.SetPolygonDefaults(r.Context(), polygonID, body); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
