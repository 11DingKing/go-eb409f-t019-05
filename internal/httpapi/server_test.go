package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"microgrid-dispatch/internal/config"
	"microgrid-dispatch/internal/domain"
	"microgrid-dispatch/internal/service"
)

func newTestServer(t *testing.T) (*Server, *service.DispatchService) {
	t.Helper()
	cfg := config.Default()
	cfg.DataFile = t.TempDir() + "/state.json"
	svc, err := service.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return New(svc), svc
}

func TestHTTPAPI_Health(t *testing.T) {
	srv, _ := newTestServer(t)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("health: code %d", rec.Code)
	}
	var body map[string]string
	json.Unmarshal(rec.Body.Bytes(), &body)
	if body["status"] != "ok" {
		t.Fatalf("health body: %s", rec.Body.String())
	}
}

func TestHTTPAPI_BlackStartFlow(t *testing.T) {
	srv, _ := newTestServer(t)
	postJSON(t, srv, "/api/trip", nil, http.StatusOK)
	postJSON(t, srv, "/api/black-start", nil, http.StatusOK)
	postJSON(t, srv, "/api/black-start/complete", map[string]bool{"success": true}, http.StatusOK)
	postJSON(t, srv, "/api/sync", nil, http.StatusOK)
	postJSON(t, srv, "/api/sync/complete", map[string]bool{"success": true}, http.StatusOK)

	body := getJSON(t, srv, "/api/grid")
	var grid domain.GridSnapshot
	if err := json.Unmarshal(body, &grid); err != nil {
		t.Fatal(err)
	}
	if grid.State != domain.StateGridConnected {
		t.Fatalf("expected grid_connected, got %s", grid.State)
	}
}

func TestHTTPAPI_BlackStartFailureRecovery(t *testing.T) {
	srv, _ := newTestServer(t)
	postJSON(t, srv, "/api/trip", nil, http.StatusOK)
	postJSON(t, srv, "/api/black-start", nil, http.StatusOK)
	// Fail main -> switch to backup.
	postJSON(t, srv, "/api/black-start/complete", map[string]bool{"success": false}, http.StatusOK)
	body := getJSON(t, srv, "/api/grid")
	var grid domain.GridSnapshot
	json.Unmarshal(body, &grid)
	if grid.State != domain.StateBlackStarting {
		t.Fatalf("expected black_starting after fail, got %s", grid.State)
	}
	if grid.ActiveBranch != domain.BranchBackup {
		t.Fatalf("expected backup branch, got %s", grid.ActiveBranch)
	}
	// Retry succeeds.
	postJSON(t, srv, "/api/black-start/complete", map[string]bool{"success": true}, http.StatusOK)
	body = getJSON(t, srv, "/api/grid")
	json.Unmarshal(body, &grid)
	if grid.State != domain.StateOffGridRunning {
		t.Fatalf("expected off_grid_running, got %s", grid.State)
	}
}

func TestHTTPAPI_ReportAnomalyAndWorkOrder(t *testing.T) {
	srv, _ := newTestServer(t)
	body := postJSON(t, srv, "/api/anomalies", map[string]string{
		"cabin_id": "CABIN-01",
		"reason":   "temperature high",
	}, http.StatusCreated)
	var wo domain.WorkOrder
	if err := json.Unmarshal(body, &wo); err != nil {
		t.Fatal(err)
	}
	if wo.ID == "" {
		t.Fatal("expected work order ID")
	}

	postJSON(t, srv, "/api/workorders/"+wo.ID+"/dispatch", nil, http.StatusOK)
	postJSON(t, srv, "/api/workorders/"+wo.ID+"/close", nil, http.StatusOK)

	listBody := getJSON(t, srv, "/api/workorders")
	var wos []domain.WorkOrder
	json.Unmarshal(listBody, &wos)
	if len(wos) != 1 || wos[0].Status != domain.WorkOrderStatusClosed {
		t.Fatalf("expected 1 closed work order, got %+v", wos)
	}
}

func TestHTTPAPI_InspectionFlow(t *testing.T) {
	srv, _ := newTestServer(t)
	body := postJSON(t, srv, "/api/inspections", map[string]any{
		"cabin_id": "CABIN-01",
		"at":       "2026-08-17T10:00:00Z",
	}, http.StatusCreated)
	var insp domain.Inspection
	if err := json.Unmarshal(body, &insp); err != nil {
		t.Fatal(err)
	}
	if insp.ID == "" {
		t.Fatal("expected inspection ID")
	}

	findings := []domain.Finding{
		{CabinID: "CABIN-01", Temperature: 45, VoltageDiff: 10, Abnormal: true, Note: "overheating"},
	}
	body = postJSON(t, srv, "/api/inspections/"+insp.ID+"/complete", map[string]any{
		"findings": findings,
	}, http.StatusOK)
	var insps []domain.Inspection
	json.Unmarshal(body, &insps)

	// An abnormal finding should have created a work order.
	wos := getJSON(t, srv, "/api/workorders")
	var workOrders []domain.WorkOrder
	json.Unmarshal(wos, &workOrders)
	if len(workOrders) != 1 {
		t.Fatalf("expected 1 work order from abnormal finding, got %d", len(workOrders))
	}
}

func TestHTTPAPI_BadRequest(t *testing.T) {
	srv, _ := newTestServer(t)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/anomalies", bytes.NewBufferString("not json")))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
}

func TestHTTPAPI_NotFound(t *testing.T) {
	srv, _ := newTestServer(t)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/nonexistent", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
}

// helpers

func postJSON(t *testing.T, srv *Server, path string, body any, wantCode int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, &buf))
	if rec.Code != wantCode {
		t.Fatalf("POST %s: code %d, want %d, body: %s", path, rec.Code, wantCode, rec.Body.String())
	}
	return rec.Body.Bytes()
}

func getJSON(t *testing.T, srv *Server, path string) []byte {
	t.Helper()
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s: code %d, want 200, body: %s", path, rec.Code, rec.Body.String())
	}
	return rec.Body.Bytes()
}
