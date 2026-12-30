package network

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"

	"scansnap-api/internal/httperr"
)

type AllowList struct {
	prefixes []netip.Prefix
}

func ParseAllowListCSV(raw string) (*AllowList, error) {
	var prefixes []netip.Prefix
	for _, part := range strings.Split(raw, ",") {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(trimmed)
		if err != nil {
			return nil, fmt.Errorf("invalid CIDR %q: %w", trimmed, err)
		}
		prefixes = append(prefixes, canonicalizePrefix(prefix))
	}
	if len(prefixes) == 0 {
		return nil, errors.New("no valid CIDR ranges provided")
	}
	return &AllowList{prefixes: prefixes}, nil
}

func (a *AllowList) IsAllowed(ip netip.Addr) bool {
	if !ip.IsValid() {
		return false
	}
	canonical := ip.Unmap()
	for _, p := range a.prefixes {
		if p.Contains(canonical) {
			return true
		}
	}
	return false
}

func (a *AllowList) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		addrPort, err := netip.ParseAddrPort(r.RemoteAddr)
		if err != nil {
			slog.Warn("request rejected due to unparseable remote address",
				"remote_addr", r.RemoteAddr,
				"path", r.URL.Path,
			)
			httperr.Forbidden("access denied").WriteJSON(w)
			return
		}
		ip := addrPort.Addr().Unmap()
		if !a.IsAllowed(ip) {
			slog.Warn("request rejected by IP allowlist",
				"client_ip", ip.String(),
				"path", r.URL.Path,
			)
			httperr.Forbidden(fmt.Sprintf("access denied for IP %s", ip)).WriteJSON(w)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func canonicalizePrefix(p netip.Prefix) netip.Prefix {
	if p.Addr().Is4In6() && p.Bits() >= 96 {
		return netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96).Masked()
	}
	return p.Masked()
}
