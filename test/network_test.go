package test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"scansnap-api/internal/config"
	"scansnap-api/internal/network"
)

func TestAllowListRangesAndMappedIPv6(t *testing.T) {
	list, err := network.ParseAllowListCSV(config.DefaultAllowedCIDRs)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	allowed := []string{
		"127.0.0.1",
		"::1",
		"::ffff:127.0.0.1",
		"10.0.0.5",
		"172.16.1.10",
		"172.31.255.254",
		"192.168.1.42",
		"::ffff:192.168.1.42",
		"100.64.0.1",
		"100.127.255.254",
		"::ffff:100.64.12.34",
		"fd7a:115c:a1e0::1234",
	}
	for _, raw := range allowed {
		ip := netip.MustParseAddr(raw)
		if !list.IsAllowed(ip) {
			t.Errorf("expected %s to be allowed", raw)
		}
	}

	denied := []string{
		"1.1.1.1",
		"8.8.8.8",
		"100.63.255.255",
		"100.128.0.0",
		"172.15.255.255",
		"172.32.0.1",
		"::ffff:8.8.8.8",
		"2001:db8::1",
		"fd00::1",
	}
	for _, raw := range denied {
		ip := netip.MustParseAddr(raw)
		if list.IsAllowed(ip) {
			t.Errorf("expected %s to be denied", raw)
		}
	}
}

func TestParseAllowListCSVEdgeCases(t *testing.T) {
	list, err := network.ParseAllowListCSV(" 127.0.0.0/8 , , ::1/128 ")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !list.IsAllowed(netip.MustParseAddr("127.0.0.1")) {
		t.Error("expected 127.0.0.1 to be allowed")
	}
	if !list.IsAllowed(netip.MustParseAddr("::1")) {
		t.Error("expected ::1 to be allowed")
	}
	if list.IsAllowed(netip.MustParseAddr("192.168.1.1")) {
		t.Error("expected 192.168.1.1 to be denied")
	}

	mapped, err := network.ParseAllowListCSV("::ffff:192.168.10.0/120")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !mapped.IsAllowed(netip.MustParseAddr("192.168.10.5")) {
		t.Error("expected canonical IPv4 to match mapped IPv6 CIDR")
	}
	if mapped.IsAllowed(netip.MustParseAddr("192.168.11.5")) {
		t.Error("expected out-of-subnet IPv4 to be denied")
	}

	for _, invalid := range []string{"", " , , ", "not-a-cidr"} {
		if _, err := network.ParseAllowListCSV(invalid); err == nil {
			t.Errorf("expected error for %q, got nil", invalid)
		}
	}
}

func TestAllowListMiddleware(t *testing.T) {
	list, err := network.ParseAllowListCSV(config.DefaultAllowedCIDRs)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	handler := list.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	okReq := httptest.NewRequest(http.MethodGet, "/health", nil)
	okReq.RemoteAddr = "[::ffff:192.168.1.5]:12345"
	okRec := httptest.NewRecorder()
	handler.ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK {
		t.Errorf("allowed request status = %d; want 200", okRec.Code)
	}

	denyReq := httptest.NewRequest(http.MethodGet, "/health", nil)
	denyReq.RemoteAddr = "203.0.113.10:12345"
	denyRec := httptest.NewRecorder()
	handler.ServeHTTP(denyRec, denyReq)
	if denyRec.Code != http.StatusForbidden {
		t.Errorf("denied request status = %d; want 403", denyRec.Code)
	}

	var body struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(denyRec.Body.Bytes(), &body); err != nil {
		t.Fatalf("failed to decode 403 JSON: %v", err)
	}
	if body.Code != "forbidden" {
		t.Errorf("code = %q; want forbidden", body.Code)
	}
}
