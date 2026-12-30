package test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"scansnap-api/internal/httperr"
)

func TestAppErrorStatusAndJSON(t *testing.T) {
	cases := []struct {
		err        *httperr.AppError
		wantStatus int
		wantCode   string
	}{
		{httperr.BadRequest("bad"), http.StatusBadRequest, "bad_request"},
		{httperr.Forbidden("denied"), http.StatusForbidden, "forbidden"},
		{httperr.NotFound("missing"), http.StatusNotFound, "not_found"},
		{httperr.Conflict("busy"), http.StatusConflict, "conflict"},
		{httperr.Timeout("slow"), http.StatusGatewayTimeout, "timeout"},
		{httperr.Internal("boom"), http.StatusInternalServerError, "internal_error"},
	}

	for _, tc := range cases {
		rec := httptest.NewRecorder()
		tc.err.WriteJSON(rec)

		if rec.Code != tc.wantStatus {
			t.Errorf("status = %d; want %d", rec.Code, tc.wantStatus)
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
			t.Errorf("Content-Type = %q; want application/json", ct)
		}
		var body struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("failed to decode JSON body: %v", err)
		}
		if body.Code != tc.wantCode || body.Error != tc.err.Message {
			t.Errorf("body = %+v; want code=%q error=%q", body, tc.wantCode, tc.err.Message)
		}
	}
}
