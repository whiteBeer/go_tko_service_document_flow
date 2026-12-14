package handler

import (
	"net/http"

	"go_tko_service/internal/dto"
	"go_tko_service/internal/service"
)

type WeighGateHandler struct {
	svc *service.WeighGateService
}

func NewWeighGateHandler(svc *service.WeighGateService) *WeighGateHandler {
	return &WeighGateHandler{svc: svc}
}

func (h *WeighGateHandler) Cars(w http.ResponseWriter, r *http.Request) {
	plates, err := h.svc.Cars(r.Context(), r.URL.Query().Get("polygon_id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, plates)
}

func (h *WeighGateHandler) Weighings(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONObject(r)
	if err != nil {
		writeError(w, err)
		return
	}

	status, resp, err := h.svc.RecordWeighing(r.Context(), r.URL.Query().Get("polygon_id"), body)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, status, resp)
}

func (h *WeighGateHandler) Heartbeat(w http.ResponseWriter, r *http.Request) {
	body := decodeOptionalJSONObject(r)
	if err := h.svc.Heartbeat(r.Context(), r.URL.Query().Get("polygon_id"), body); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto.OkResponse{OK: true})
}
