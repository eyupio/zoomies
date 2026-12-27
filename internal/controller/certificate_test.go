package controller

import (
	"strings"
	"testing"
	"time"

	"github.com/eyupio/zoomies/internal/config"
)

// A certificate is read once, when the controller starts, so nothing else says
// it is about to end until every browser, agent and webhook is refused at once.
func TestAServedCertificateNearItsEndIsAProblem(t *testing.T) {
	const day = 24 * time.Hour
	for _, tc := range []struct {
		name string
		left time.Duration
		mode config.TLSMode
		want config.Severity
		fix  string
	}{
		{"30 days left", 30 * day, config.TLSFiles, "", ""},
		{"13 days left", 13 * day, config.TLSFiles, config.SeverityWarning, "renew"},
		{"expired", -time.Hour, config.TLSFiles, config.SeverityError, "renew"},
		{"self-signed", 13 * day, config.TLSSelfSigned, config.SeverityWarning, "agent.ca_file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.cfg.Server.TLS.Mode = tc.mode
			ends := h.c.Now().Add(tc.left)
			h.c.SetServedCertificateExpiry(ends)
			p := h.problemOrNil("tls.certificate_expiring")
			if tc.want == "" {
				if p != nil {
					t.Fatalf("raised %+v", p)
				}
				return
			}
			if p == nil {
				t.Fatal("no tls.certificate_expiring problem")
			}
			setting := "server.tls.cert_file"
			if tc.mode == config.TLSSelfSigned {
				setting = "server.tls.mode" // The file is normally not set there.
			}
			if p.Setting != setting {
				t.Errorf("setting = %q, want %q", p.Setting, setting)
			}
			if p.Severity != tc.want || p.Audience != AudiencePlatform {
				t.Errorf("severity %q for %q, want %q for the platform", p.Severity, p.Audience, tc.want)
			}
			// The date, not a countdown: a list that says something new on
			// every pass is sent again on every pass.
			if !strings.Contains(p.Detail, ends.UTC().Format(time.RFC3339)) {
				t.Errorf("detail %q does not say when", p.Detail)
			}
			if !strings.Contains(p.Fix, tc.fix) || !strings.Contains(p.Fix, "restart") {
				t.Errorf("fix = %q, want it to say %q and to restart", p.Fix, tc.fix)
			}
		})
	}

	// GitHub never trusted a self-signed certificate, so it has nothing to stop
	// doing, and a restart makes a new one only once the last day has begun.
	t.Run("self-signed says only what is true of it", func(t *testing.T) {
		h := newHarness(t)
		h.cfg.Server.TLS.Mode = config.TLSSelfSigned
		for _, tc := range []struct {
			left time.Duration
			fix  string
		}{{13 * day, "restart the controller after "}, {time.Hour, "restart the controller now"}, {-time.Hour, "restart the controller now"}} {
			h.c.SetServedCertificateExpiry(h.c.Now().Add(tc.left))
			p := h.problemOrNil("tls.certificate_expiring")
			if p == nil || strings.Contains(p.Detail, "GitHub") || !strings.HasPrefix(p.Fix, tc.fix) {
				t.Errorf("%s left: %+v, want no word of GitHub and a fix that starts %q", tc.left, p, tc.fix)
			}
		}
	})

	t.Run("no TLS", func(t *testing.T) {
		if p := newHarness(t).problemOrNil("tls.certificate_expiring"); p != nil {
			t.Fatalf("raised %+v", p)
		}
	})
}
