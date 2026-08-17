// Package httpapi exposes the dispatch service over HTTP using the standard
// library ServeMux with method-based routing (Go 1.22+ patterns).
package httpapi

import (
	"encoding/json"
	"net/http"
	"time"

	"microgrid-dispatch/internal/domain"
	"microgrid-dispatch/internal/service"
)

// Server wraps the dispatch service with an HTTP mux.
type Server struct {
	svc *service.DispatchService
	mux *http.ServeMux
}

// New creates a new HTTP server backed by the dispatch service.
func New(svc *service.DispatchService) *Server {
	s := &Server{svc: svc, mux: http.NewServeMux()}
	s.routes()
	return s
}

// Handler returns the HTTP handler for use with http.Server.
func (s *Server) Handler() http.Handler {
	return s.mux
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /healthz", s.handleHealth)
	s.mux.HandleFunc("GET /api/state", s.handleState)
	s.mux.HandleFunc("GET /api/grid", s.handleGrid)
	s.mux.HandleFunc("GET /api/stations", s.handleStations)
	s.mux.HandleFunc("GET /api/cabins", s.handleCabins)
	s.mux.HandleFunc("GET /api/alarms", s.handleAlarms)

	s.mux.HandleFunc("POST /api/trip", s.handleTrip)
	s.mux.HandleFunc("POST /api/black-start", s.handleBlackStart)
	s.mux.HandleFunc("POST /api/black-start/complete", s.handleCompleteBlackStart)
	s.mux.HandleFunc("POST /api/sync", s.handleSync)
	s.mux.HandleFunc("POST /api/sync/complete", s.handleCompleteSync)
	s.mux.HandleFunc("POST /api/reset", s.handleReset)

	s.mux.HandleFunc("POST /api/cabins/{id}/telemetry", s.handleCabinTelemetry)
	s.mux.HandleFunc("POST /api/anomalies", s.handleReportAnomaly)
	s.mux.HandleFunc("GET /api/workorders", s.handleListWorkOrders)
	s.mux.HandleFunc("POST /api/workorders/{id}/dispatch", s.handleDispatchWorkOrder)
	s.mux.HandleFunc("POST /api/workorders/{id}/close", s.handleCloseWorkOrder)
	s.mux.HandleFunc("GET /api/inspections", s.handleListInspections)
	s.mux.HandleFunc("POST /api/inspections", s.handleScheduleInspection)
	s.mux.HandleFunc("POST /api/inspections/{id}/complete", s.handleCompleteInspection)
	s.mux.HandleFunc("POST /api/alarms/{id}/acknowledge", s.handleAckAlarm)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func decodeBody(r *http.Request, v any) error {
	if r.Body == nil {
		return nil
	}
	return json.NewDecoder(r.Body).Decode(v)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleState(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.svc.State())
}

func (s *Server) handleGrid(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.svc.State().Grid)
}

func (s *Server) handleStations(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.svc.State().Stations)
}

func (s *Server) handleCabins(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.svc.State().Cabins)
}

func (s *Server) handleAlarms(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.svc.State().Alarms)
}

func (s *Server) handleTrip(w http.ResponseWriter, _ *http.Request) {
	if err := s.svc.TripLine(); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.svc.State().Grid)
}

func (s *Server) handleBlackStart(w http.ResponseWriter, _ *http.Request) {
	if err := s.svc.BlackStart(); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.svc.State().Grid)
}

func (s *Server) handleCompleteBlackStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Success bool `json:"success"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := s.svc.CompleteBlackStart(req.Success); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.svc.State().Grid)
}

func (s *Server) handleSync(w http.ResponseWriter, _ *http.Request) {
	if err := s.svc.StartSync(); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.svc.State().Grid)
}

func (s *Server) handleCompleteSync(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Success bool `json:"success"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := s.svc.CompleteSync(req.Success); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.svc.State().Grid)
}

func (s *Server) handleReset(w http.ResponseWriter, _ *http.Request) {
	if err := s.svc.Reset(); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.svc.State().Grid)
}

func (s *Server) handleCabinTelemetry(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		SOC         float64 `json:"soc_percent"`
		Temperature float64 `json:"temperature_celsius"`
		VoltageDiff float64 `json:"voltage_diff_volts"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := s.svc.UpdateCabinTelemetry(id, req.SOC, req.Temperature, req.VoltageDiff); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.svc.State().Cabins)
}

func (s *Server) handleReportAnomaly(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CabinID string `json:"cabin_id"`
		Reason  string `json:"reason"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	wo, err := s.svc.ReportAnomaly(req.CabinID, req.Reason)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, wo)
}

func (s *Server) handleListWorkOrders(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.svc.State().WorkOrders)
}

func (s *Server) handleDispatchWorkOrder(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.svc.DispatchWorkOrder(id); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	wo, _ := s.svc.WorkOrder(id)
	writeJSON(w, http.StatusOK, wo)
}

func (s *Server) handleCloseWorkOrder(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.svc.CloseWorkOrder(id); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	wo, _ := s.svc.WorkOrder(id)
	writeJSON(w, http.StatusOK, wo)
}

func (s *Server) handleListInspections(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.svc.State().Inspections)
}

func (s *Server) handleScheduleInspection(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CabinID string    `json:"cabin_id"`
		At      time.Time `json:"at"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	insp, err := s.svc.ScheduleInspection(req.CabinID, req.At)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, insp)
}

func (s *Server) handleCompleteInspection(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Findings []domain.Finding `json:"findings"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := s.svc.CompleteInspection(id, req.Findings); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.svc.State().Inspections)
}

func (s *Server) handleAckAlarm(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.svc.AcknowledgeAlarm(id); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.svc.State().Alarms)
}
