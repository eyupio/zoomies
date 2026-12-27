package controller

import (
	"fmt"
	"time"

	"github.com/eyupio/zoomies/internal/config"
)

// certificateNotice is how long before the certificate ends it is said to be.
//
// shortcut: a certificate issued for less than this is always on the list, until
// the listener can take up a renewed one without a restart.
const certificateNotice = 14 * 24 * time.Hour

// SetServedCertificateExpiry records when the certificate the listener is serving
// stops being accepted. The API calls it, because it owns the listener and the
// problems list is where an operator looks.
func (c *Controller) SetServedCertificateExpiry(t time.Time) { c.certificateEnds.Store(&t) }

// certificateProblems is tls.certificate_expiring, from a fortnight before the
// served certificate ends. The files are read only when the controller starts, so
// one renewed on disk and not yet served is still about to end.
func (c *Controller) certificateProblems() []Problem {
	ends := c.certificateEnds.Load()
	if ends == nil || ends.Sub(c.Now()) >= certificateNotice {
		return nil
	}
	// The dates and not a countdown, so that the list does not change every pass.
	at := ends.UTC().Format(time.RFC3339)
	setting := "server.tls.cert_file"
	refused := "browsers, agents and GitHub's webhooks refuse to connect."
	fix := "renew the certificate at server.tls.cert_file and server.tls.key_file if that has not happened, then restart the controller: " +
		"it reads them only when it starts."
	if c.cfg().Server.TLS.Mode == config.TLSSelfSigned {
		setting = "server.tls.mode" // There is no file to name.
		// GitHub never delivered to this one, so it has nothing to stop doing.
		refused = "browsers and agents refuse to connect."
		when := "now"
		if remade := ends.Add(-24 * time.Hour); c.Now().Before(remade) {
			when = "after " + remade.UTC().Format(time.RFC3339)
		}
		fix = "restart the controller " + when + ": from a day before the end, starting makes a new self-signed certificate. " +
			"Agents that pinned the old one with agent.ca_file need the new one."
	}
	p := Problem{
		Code:     "tls.certificate_expiring",
		Severity: config.SeverityWarning,
		Setting:  setting,
		Title:    "the TLS certificate this controller serves is about to expire",
		Detail:   fmt.Sprintf("it stops being valid at %s. From then on %s", at, refused),
		Fix:      fix,
	}
	if !c.Now().Before(*ends) {
		p.Severity = config.SeverityError
		p.Title = "the TLS certificate this controller serves has expired"
		p.Detail = fmt.Sprintf("it stopped being valid at %s, so %s", at, refused)
	}
	return []Problem{p}
}
