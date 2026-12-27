package controller

import (
	"strings"
	"testing"

	"github.com/eyupio/zoomies/internal/config"
	"github.com/eyupio/zoomies/internal/store"
	"github.com/eyupio/zoomies/internal/updates"
)

// A setting that waits for a restart was said to be waiting on the settings
// page and nowhere else, so an operator who saved one and moved on ran the old
// value for weeks believing otherwise.
func TestASettingWaitingForARestartIsOnTheProblemsList(t *testing.T) {
	h := newHarness(t)
	if contains(h.problemCodes(), "settings.restart_pending") {
		t.Fatal("a fleet with nothing waiting is told to restart")
	}
	rows := []store.InstanceSetting{
		{Key: "server.bind", Value: "127.0.0.1:9191"},
		{Key: "scheduler.interval", Value: "44s"}, // live, so never waiting
	}
	if err := h.c.Store().ApplyInstanceSettings(h.ctx, "ada", rows, nil); err != nil {
		t.Fatalf("ApplyInstanceSettings: %v", err)
	}
	p := h.problem(t, "settings.restart_pending")
	if p.Title != "One setting is waiting for a restart" || !strings.Contains(p.Detail, "Listen address") && !strings.Contains(p.Detail, "server.bind") {
		t.Errorf("title = %q, detail = %q, want the one setting named", p.Title, p.Detail)
	}
	// Whoever runs the process is the only one who can restart it.
	if p.Severity != config.SeverityInfo || p.Audience != AudiencePlatform {
		t.Errorf("problem = %s for %s, want information for the platform", p.Severity, p.Audience)
	}
	if !strings.Contains(p.Fix, h.c.RestartHint()) {
		t.Errorf("fix = %q, want how to restart", p.Fix)
	}

	rows = []store.InstanceSetting{{Key: "security.session_ttl", Value: "49h"}}
	if err := h.c.Store().ApplyInstanceSettings(h.ctx, "ada", rows, nil); err != nil {
		t.Fatalf("ApplyInstanceSettings: %v", err)
	}
	if p := h.problem(t, "settings.restart_pending"); p.Title != "2 settings are waiting for a restart" {
		t.Errorf("title = %q", p.Title)
	}
}

// A command for the wrong kind of install sends somebody to a unit or a
// container that is not there.
func TestTheRestartHintFitsHowTheControllerIsRun(t *testing.T) {
	h := newHarness(t)
	for _, tc := range []struct {
		name string
		host updates.HelperHost
		want string
	}{
		{"a container", updates.HelperHost{GOOS: "linux", InContainer: true}, "sudo zoomies deployment restart"},
		{"a container a platform runs", updates.HelperHost{GOOS: "linux", InContainer: true}, "restart or redeploy it from there"},
		{"a systemd service", updates.HelperHost{GOOS: "linux", Systemd: true}, "sudo systemctl restart zoomies"},
		{"a host with systemd, but another unit", updates.HelperHost{GOOS: "linux", Systemd: true}, "restart it the way it was started"},
		{"started by hand", updates.HelperHost{GOOS: "darwin"}, "stop it and start it again"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withHelperHost(t, tc.host)
			if got := h.c.RestartHint(); !strings.Contains(got, tc.want) {
				t.Errorf("hint = %q, want %q in it", got, tc.want)
			}
		})
	}
}
