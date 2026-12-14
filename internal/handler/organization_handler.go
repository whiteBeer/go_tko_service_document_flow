package handler

import (
	"net/http"

	"go_tko_service/internal/dto"
	"go_tko_service/internal/service"
)

type OrganizationHandler struct {
	svc *service.OrganizationService
}

func NewOrganizationHandler(svc *service.OrganizationService) *OrganizationHandler {
	return &OrganizationHandler{svc: svc}
}

func (h *OrganizationHandler) List(w http.ResponseWriter, r *http.Request) {
	resp, err := h.svc.List(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *OrganizationHandler) Create(w http.ResponseWriter, r *http.Request) {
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
	writeJSON(w, http.StatusCreated, dto.TkoOrganizationDetailResponse{Data: *item})
}

func (h *OrganizationHandler) Update(w http.ResponseWriter, r *http.Request) {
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
	writeJSON(w, http.StatusOK, dto.TkoOrganizationDetailResponse{Data: *item})
}

func (h *OrganizationHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id := urlParamInt64(r, "id")
	if err := h.svc.Delete(r.Context(), id); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
