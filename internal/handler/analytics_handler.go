package handler

import (
	"fmt"
	"net/http"

	"go_tko_service/internal/middleware"
	"go_tko_service/internal/service"
)

type AnalyticsHandler struct {
	svc *service.AnalyticsService
}

func NewAnalyticsHandler(svc *service.AnalyticsService) *AnalyticsHandler {
	return &AnalyticsHandler{svc: svc}
}

func (h *AnalyticsHandler) WeekGrid(w http.ResponseWriter, r *http.Request) {
	resp, err := h.svc.BuildWeekGrid(
		r.Context(),
		queryInt64(r, "polygon_id"),
		r.URL.Query().Get("week"),
	)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *AnalyticsHandler) SaveWeek(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONObject(r)
	if err != nil {
		writeError(w, err)
		return
	}

	user, _ := middleware.GetUser(r.Context())
	resp, err := h.svc.SaveWeek(r.Context(), body, user.ID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *AnalyticsHandler) Summary(w http.ResponseWriter, r *http.Request) {
	resp, err := h.svc.BuildSummary(
		r.Context(),
		queryInt(r, "limit", 0),
		queryInt(r, "offset", 0),
	)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *AnalyticsHandler) WeekSummary(w http.ResponseWriter, r *http.Request) {
	resp, err := h.svc.BuildWeekSummary(
		r.Context(),
		r.URL.Query().Get("week"),
	)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *AnalyticsHandler) CustomPeriod(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	resp, err := h.svc.BuildCustomPeriod(
		r.Context(),
		queryInt64(r, "polygon_id"),
		q.Get("startDate"),
		q.Get("endDate"),
	)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *AnalyticsHandler) ViewWeeks(w http.ResponseWriter, r *http.Request) {
	resp, err := h.svc.BuildViewWeeks(
		r.Context(),
		queryInt64(r, "polygon_id"),
		r.URL.Query().Get("month"),
	)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *AnalyticsHandler) ViewMonths(w http.ResponseWriter, r *http.Request) {
	resp, err := h.svc.BuildViewMonths(
		r.Context(),
		queryInt64(r, "polygon_id"),
		r.URL.Query().Get("year"),
	)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *AnalyticsHandler) Export(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	filename, data, err := h.svc.ExportXlsx(
		r.Context(),
		q.Get("level"),
		q.Get("period"),
		queryInt64(r, "polygon_id"),
	)
	if err != nil {
		writeError(w, err)
		return
	}

	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
