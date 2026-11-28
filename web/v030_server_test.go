package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Apollonyon/FOESim/sim"
)

func TestV030_ServerSSEAndValidation(t *testing.T) {
	deSc, err := sim.LoadScenario("../scenarios/de2025.json")
	if err != nil {
		t.Fatalf("load de2025: %v", err)
	}
	frSc, err := sim.LoadScenario("../scenarios/fr2024.json")
	if err != nil {
		t.Fatalf("load fr2024: %v", err)
	}
	euSc, err := sim.LoadScenario("../scenarios/eu27.json")
	if err != nil {
		t.Fatalf("load eu27: %v", err)
	}

	reg, err := sim.NewScenarioRegistry("eu27", []sim.ScenarioEntry{
		{ID: "eu27", Scenario: euSc},
		{ID: "de2025", Scenario: deSc},
		{ID: "fr2024", Scenario: frSc},
	})
	if err != nil {
		t.Fatalf("NewScenarioRegistry: %v", err)
	}
	srv := NewServerWithRegistry(reg)
	handler := srv.Handler()

	// 1. /api/scenarios lists de2025 (630) and fr2024 (539) plus embedded GeoPacks.
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/api/scenarios", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/scenarios status=%d", rec.Code)
	}
	var catalog scenariosListPayload
	if err := json.Unmarshal(rec.Body.Bytes(), &catalog); err != nil {
		t.Fatalf("decode catalog: %v", err)
	}
	foundDE, foundFR := false, false
	for _, s := range catalog.Scenarios {
		if s.ID == "de2025" && s.Seats == 630 {
			foundDE = true
		}
		if s.ID == "fr2024" && s.Seats == 539 {
			foundFR = true
		}
	}
	if !foundDE || !foundFR {
		t.Fatalf("expected de2025(630) and fr2024(539) in catalog, got %+v", catalog.Scenarios)
	}

	// 2. DE 2025 SSE stream completes cleanly with 630 seats and first_votes.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/api/stream?scenario=de2025&duration_ms=0&uncertainty=0&waves=1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("DE stream status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "event: exit_poll") || !strings.Contains(body, "event: complete") {
		t.Fatalf("DE stream missing exit_poll or complete event")
	}
	if !strings.Contains(body, `"first_votes"`) {
		t.Fatalf("DE stream expected first_votes (Erststimme) in precinct payloads")
	}
	if !strings.Contains(body, `"cdu":208`) {
		t.Fatalf("DE stream expected calibrated cdu:208 seats in payload")
	}

	// 3. FR 2024 SSE stream emits district_runoff and completes cleanly.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/api/stream?scenario=fr2024&duration_ms=0&uncertainty=0&waves=1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("FR stream status=%d", rec.Code)
	}
	frBody := rec.Body.String()
	if !strings.Contains(frBody, `"district_runoff"`) || !strings.Contains(frBody, "event: complete") {
		t.Fatalf("FR stream missing district_runoff or complete event")
	}

	// 4. EU-27 IRV override emits stv_traces in complete payload.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/api/stream?scenario=eu27&duration_ms=0&uncertainty=0&waves=1&method=irv", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("EU IRV stream status=%d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"stv_traces"`) {
		t.Fatalf("expected stv_traces in IRV complete payload")
	}

	// 5. Security validation: POST /api/runs rejects malformed national_rules & runoff bounds.
	badCases := []struct {
		name   string
		mutate func(*sim.Scenario)
	}{
		{"bad_national_mode", func(s *sim.Scenario) { s.Rules.Mode = "malicious_mode" }},
		{"bad_national_method", func(s *sim.Scenario) { s.Rules.Mode = sim.NationalModePR; s.Rules.Method = sim.MethodFPTP }},
		{"oversized_total_seats", func(s *sim.Scenario) { s.Rules.Mode = sim.NationalModePR; s.Rules.TotalSeats = 99999 }},
		{"bad_threshold", func(s *sim.Scenario) { s.Rules.Mode = sim.NationalModePR; s.Rules.Threshold = 1.5 }},
		{"bad_split_ticket", func(s *sim.Scenario) { s.Rules.SplitTicket = -0.2 }},
		{"bad_runoff_max_finalists", func(s *sim.Scenario) { s.Regions[0].Runoff.MaxFinalists = 50 }},
		{"bad_runoff_qualify", func(s *sim.Scenario) { s.Regions[0].Runoff.QualifyShare = 1.5 }},
	}
	for _, tc := range badCases {
		sc := deSc
		sc.Regions = append([]sim.Region(nil), deSc.Regions...)
		tc.mutate(&sc)
		raw, _ := json.Marshal(sc)
		req := httptest.NewRequest("POST", "/api/runs", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		r := httptest.NewRecorder()
		handler.ServeHTTP(r, req)
		if r.Code != http.StatusBadRequest {
			t.Fatalf("case %s: expected 400 Bad Request, got %d (%s)", tc.name, r.Code, r.Body.String())
		}
	}
}
