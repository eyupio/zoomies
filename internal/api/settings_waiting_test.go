package api

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/eyupio/zoomies/internal/config"
	"github.com/eyupio/zoomies/internal/store"
)

// saveSettings sends one PATCH as somebody who runs the platform and returns
// the answer, so a test can read as the clicks an operator made.
func saveSettings(t *testing.T, h *harness, cookie string, body map[string]any) *response {
	t.Helper()
	return h.do(request{method: http.MethodPatch, path: "/api/v1/settings", cookie: cookie, body: body})
}

func settingRow(t *testing.T, resp *response, key string) settingView {
	t.Helper()
	var page settingsResponse
	resp.into(t, &page)
	for _, s := range page.Settings {
		if s.Key == key {
			return s
		}
	}
	t.Fatalf("%s is not on the settings page", key)
	return settingView{}
}

// nextStart is the configuration a controller restarted now would come up
// with, which is the thing a settings page must never leave unable to start.
func nextStart(t *testing.T, h *harness) *config.Config {
	t.Helper()
	rows, err := h.st.InstanceSettings(h.ctx)
	if err != nil {
		t.Fatalf("InstanceSettings: %v", err)
	}
	next, err := config.NextStart(h.ctrl.Config(), rows, h.key)
	if err != nil {
		t.Fatalf("NextStart: %v", err)
	}
	return next
}

// A row that shows only the running value reads as though the save was lost,
// and an editor opened from it puts the old value back over the new one.
func TestAWaitingSettingSaysWhatItWillBeAfterTheRestart(t *testing.T) {
	h := newHarness(t)
	admin, _ := h.user("admin", store.RolePlatform)
	cookie := h.session(admin)

	resp := saveSettings(t, h, cookie, map[string]any{"security.session_ttl": "48h"})
	resp.mustStatus(t, http.StatusOK, "save a setting that waits")
	row := settingRow(t, resp, "security.session_ttl")
	if !row.Pending || row.PendingValue != "48h" {
		t.Errorf("pending = %v, pending_value = %v, want the 48h that is waiting", row.Pending, row.PendingValue)
	}
	if row.Value == row.PendingValue {
		t.Errorf("value = %v, want what the controller is still running", row.Value)
	}
	if other := settingRow(t, resp, "server.bind"); other.PendingValue != nil {
		t.Errorf("server.bind has pending_value %v with nothing waiting", other.PendingValue)
	}
}

// A credential that is waiting is said to be waiting and nothing more.
func TestAWaitingCredentialNeverSaysItsValue(t *testing.T) {
	h := newHarness(t)
	admin, _ := h.user("admin", store.RolePlatform)
	resp := saveSettings(t, h, h.session(admin), map[string]any{"oidc.client_secret": "hunter2-client"})
	resp.mustStatus(t, http.StatusOK, "save a credential that waits")
	if row := settingRow(t, resp, "oidc.client_secret"); !row.Pending || row.PendingValue != nil {
		t.Errorf("pending = %v, pending_value = %v, want waiting with no value", row.Pending, row.PendingValue)
	}
	if strings.Contains(string(resp.body), "hunter2-client") {
		t.Error("the answer carries the credential")
	}
}

// The trail is read to find out what a setting was before somebody changed it,
// and while a change waits that is the waiting value, not the running one.
func TestTheAuditTrailSaysWhatAWaitingSettingWas(t *testing.T) {
	h := newHarness(t)
	admin, _ := h.user("admin", store.RolePlatform)
	cookie := h.session(admin)
	saveSettings(t, h, cookie, map[string]any{"security.session_ttl": "48h"}).mustStatus(t, http.StatusOK, "first save")
	saveSettings(t, h, cookie, map[string]any{"security.session_ttl": "72h"}).mustStatus(t, http.StatusOK, "second save")

	trail := string(h.do(request{method: http.MethodGet, path: "/api/v1/audit?target_kind=settings", cookie: cookie}).body)
	if !strings.Contains(trail, "48h") || !strings.Contains(trail, "72h") {
		t.Fatalf("the trail does not hold both saves:\n%s", trail)
	}
	if got := strings.Count(trail, "48h"); got != 2 {
		t.Errorf("48h appears %d times, want twice: as what the first save made it and what the second replaced\n%s", got, trail)
	}
}

// The page saves one row at a time, and every one of these waits for a restart.
// Checked against the running configuration, the switch is refused for an
// issuer that was saved a moment ago, and single sign-on cannot be set up here.
func TestSingleSignOnCanBeTurnedOnOneRowAtATime(t *testing.T) {
	h := newHarness(t)
	admin, _ := h.user("admin", store.RolePlatform)
	cookie := h.session(admin)
	for _, step := range []map[string]any{
		{"server.external_url": "https://zoomies.example.com"},
		{"oidc.issuer": "https://idp.example.com"},
		{"oidc.client_id": "zoomies"},
		{"oidc.client_secret": "s3cret"},
		{"oidc.enabled": true},
	} {
		saveSettings(t, h, cookie, step).mustStatus(t, http.StatusOK, "one row at a time")
	}
	next := nextStart(t, h)
	if !next.OIDC.Enabled || next.OIDC.Issuer != "https://idp.example.com" {
		t.Errorf("after a restart single sign-on is %+v", next.OIDC)
	}
	if errs := next.Validate().Errors(); len(errs) > 0 {
		t.Errorf("a controller restarted now would not start: %+v", errs)
	}
}

// Two saves that are each fine beside the running configuration can be fatal
// together, and the operator finds out when the controller does not come back.
func TestTwoWaitingChangesThatCannotStartTogetherAreRefused(t *testing.T) {
	h := newHarness(t, func(c *config.Config) {
		c.Server.Bind = "127.0.0.1:8080"
		c.Server.ExternalURL = ""
		c.Security.DisableAuth = false
	})
	admin, _ := h.user("admin", store.RolePlatform)
	cookie := h.session(admin)
	saveSettings(t, h, cookie, map[string]any{"server.external_url": "https://zoomies.example.com"}).
		mustStatus(t, http.StatusOK, "an external URL")
	resp := saveSettings(t, h, cookie, map[string]any{"security.disable_auth": true})
	resp.mustStatus(t, http.StatusUnprocessableEntity, "authentication off behind the waiting external URL")
	if msg := fieldRefusal(t, resp.body, "security.disable_auth"); !strings.Contains(msg, "authentication is disabled") {
		t.Errorf("the refusal does not say what is wrong: %q\n%s", msg, resp.body)
	}
	if errs := nextStart(t, h).Validate().Errors(); len(errs) > 0 {
		t.Errorf("a controller restarted now would not start: %+v", errs)
	}
}

// A live setting is in force at once, so a change still waiting cannot excuse
// it: a public status page saved after TLS would be served without TLS until
// somebody restarted.
func TestALiveChangeCannotLeanOnOneThatIsStillWaiting(t *testing.T) {
	h := newHarness(t, func(c *config.Config) {
		c.Server.Bind = "0.0.0.0:8080"
		c.Server.TLS.Mode = config.TLSOff
		c.Security.DisableAuth = false
	})
	admin, _ := h.user("admin", store.RolePlatform)
	cookie := h.session(admin)
	saveSettings(t, h, cookie, map[string]any{"server.tls.mode": "self-signed"}).mustStatus(t, http.StatusOK, "TLS, which waits")
	resp := saveSettings(t, h, cookie, map[string]any{"status.mode": "public"})
	resp.mustStatus(t, http.StatusUnprocessableEntity, "a public status page before the restart")
	if msg := fieldRefusal(t, resp.body, "status.mode"); !strings.Contains(msg, "restart Zoomies") {
		t.Errorf("the refusal does not say the restart is what is missing: %q\n%s", msg, resp.body)
	}
	if got := h.ctrl.Config().Status.Mode; got == config.StatusPublic {
		t.Error("the status page went public without TLS")
	}
	// A live change that leans on nothing is not held up by what is waiting.
	saveSettings(t, h, cookie, map[string]any{"scheduler.interval": "30s"}).mustStatus(t, http.StatusOK, "an unrelated live change")
}

// startedWith is a configuration assembled the way a start does it: a file
// underneath and the stored rows on top.
func startedWith(t *testing.T, c *config.Config, rows ...store.InstanceSetting) {
	t.Helper()
	if _, err := c.Rebuild(rows, nil); err != nil {
		t.Fatalf("Rebuild: %v", err)
	}
}

// Clearing a setting this process started with is a change like any other: the
// old value stays in force until the restart, so the page has to say so.
func TestClearingASettingTheControllerStartedWithWaitsForTheRestart(t *testing.T) {
	h := newHarness(t, func(c *config.Config) {
		c.Security.SessionTTL = 24 * time.Hour
		c.Note("security.session_ttl", config.SourceFile)
		startedWith(t, c, store.InstanceSetting{Key: "security.session_ttl", Value: "48h"})
	})
	admin, _ := h.user("admin", store.RolePlatform)
	resp := saveSettings(t, h, h.session(admin), map[string]any{"security.session_ttl": nil})
	resp.mustStatus(t, http.StatusOK, "clear it")
	row := settingRow(t, resp, "security.session_ttl")
	if !row.Pending || row.Value != "48h" || row.PendingValue != "24h" {
		t.Errorf("pending = %v, value = %v, pending_value = %v, want 48h now and the file's 24h after a restart",
			row.Pending, row.Value, row.PendingValue)
	}
}

// A live setting goes back to the file at once, which is what the page says it
// does. It used to go to the built-in default until the next restart.
func TestClearingALiveSettingGoesBackToTheFile(t *testing.T) {
	h := newHarness(t, func(c *config.Config) {
		c.Scheduler.Interval = 20 * time.Second
		c.Note("scheduler.interval", config.SourceFile)
		startedWith(t, c, store.InstanceSetting{Key: "scheduler.interval", Value: "45s"})
	})
	admin, _ := h.user("admin", store.RolePlatform)
	resp := saveSettings(t, h, h.session(admin), map[string]any{"scheduler.interval": nil})
	resp.mustStatus(t, http.StatusOK, "clear it")
	row := settingRow(t, resp, "scheduler.interval")
	if row.Value != "20s" || row.Source != string(config.SourceFile) || row.Pending {
		t.Errorf("value = %v from %s (pending %v), want the file's 20s", row.Value, row.Source, row.Pending)
	}
}

// An import is planned on what is stored too, or its preview calls a waiting
// value a change and its audit row names a value nobody had set.
func TestAnImportIsPlannedOnWhatIsStored(t *testing.T) {
	h := newHarness(t)
	admin, _ := h.user("admin", store.RolePlatform)
	cookie := h.session(admin)
	saveSettings(t, h, cookie, map[string]any{"security.session_ttl": "48h"}).mustStatus(t, http.StatusOK, "save")
	resp := h.do(request{method: http.MethodPost, path: "/api/v1/settings/import", cookie: cookie,
		body: map[string]any{"document": "security:\n  session_ttl: 48h\n", "dry_run": true}})
	resp.mustStatus(t, http.StatusOK, "preview")
	var out importResponse
	resp.into(t, &out)
	if len(out.Changes) != 1 || out.Changes[0].Action != importUnchangedAction {
		t.Errorf("changes = %+v, want the waiting 48h to be unchanged", out.Changes)
	}
}

// Saved in one request or in two, the certificate is not there until the
// restart and the page is public at once.
func TestALiveChangeCannotLeanOnOneSentWithIt(t *testing.T) {
	h := newHarness(t, func(c *config.Config) {
		c.Server.Bind = "0.0.0.0:8080"
		c.Server.TLS.Mode = config.TLSOff
		c.Security.DisableAuth = false
	})
	admin, _ := h.user("admin", store.RolePlatform)
	resp := saveSettings(t, h, h.session(admin), map[string]any{"server.tls.mode": "self-signed", "status.mode": "public"})
	resp.mustStatus(t, http.StatusUnprocessableEntity, "TLS and a public page together")
	if msg := fieldRefusal(t, resp.body, "status.mode"); !strings.Contains(msg, "restart Zoomies") {
		t.Errorf("the refusal does not say a restart is needed between them: %q", msg)
	}
	if got := h.ctrl.Config().Status.Mode; got == config.StatusPublic {
		t.Error("the status page went public without TLS")
	}
}

// Clearing asks for the file's value back, whatever it is. The file is written
// by whoever runs the process, so its values are not held to what the page
// accepts from somebody typing.
func TestClearingASettingAlwaysReachesTheFile(t *testing.T) {
	for _, tc := range []struct {
		key    string
		stored string
		file   func(*config.Config)
		want   any
	}{
		{"security.cookie_secure", "false", func(c *config.Config) { on := true; c.Security.CookieSecure = &on }, true},
		{"security.mcp_oauth", "true", func(c *config.Config) { off := false; c.Security.MCPOAuth = &off }, false},
		{"scheduler.interval", "30s", func(c *config.Config) { c.Scheduler.Interval = 500 * time.Millisecond }, "500ms"},
		{"github.api_base_url", "https://ghe.example.com/api/v3",
			func(c *config.Config) { c.GitHub.APIBaseURL = "https://10.0.0.5/api/v3" }, "https://10.0.0.5/api/v3"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			h := newHarness(t, func(c *config.Config) {
				tc.file(c)
				c.Note(tc.key, config.SourceFile)
				startedWith(t, c, store.InstanceSetting{Key: tc.key, Value: tc.stored})
			})
			admin, _ := h.user("admin", store.RolePlatform)
			resp := saveSettings(t, h, h.session(admin), map[string]any{tc.key: nil})
			resp.mustStatus(t, http.StatusOK, "clear it")
			if row := settingRow(t, resp, tc.key); row.Stored {
				t.Error("the row is still marked as stored, so the page still offers to clear it")
			}
			next := nextStart(t, h)
			got, err := next.Value(tc.key)
			if err != nil || got != tc.want || next.Source(tc.key) != config.SourceFile {
				t.Errorf("the next start has %v from %s (%v), want the file's %v", got, next.Source(tc.key), err, tc.want)
			}
		})
	}
}

// An optional switch nobody set in the file goes back to being worked out,
// not to what it was worked out as before the database was read.
func TestClearingAnOptionalSwitchNobodySetGoesBackToWorkingItOut(t *testing.T) {
	rows := []store.InstanceSetting{
		{Key: "security.cookie_secure", Value: "false"},
		{Key: "server.external_url", Value: "https://zoomies.example.com"},
	}
	h := newHarness(t, func(c *config.Config) {
		c.Server.ExternalURL = ""
		startedWith(t, c, rows...)
	})
	if err := h.st.ApplyInstanceSettings(h.ctx, "ada", rows, nil); err != nil {
		t.Fatalf("ApplyInstanceSettings: %v", err)
	}
	admin, _ := h.user("admin", store.RolePlatform)
	saveSettings(t, h, h.session(admin), map[string]any{"security.cookie_secure": nil}).mustStatus(t, http.StatusOK, "clear it")
	if next := nextStart(t, h); !next.CookieSecureValue() {
		t.Error("the cookies of a controller served over https are not marked Secure")
	}
}

// The export is what an import is compared with, so a value waiting for its
// restart has to be in it: without it, importing an instance's own export put
// the old value back.
func TestAnExportCarriesWhatIsStoredAndWaiting(t *testing.T) {
	h := newHarness(t)
	admin, _ := h.user("admin", store.RolePlatform)
	cookie := h.session(admin)
	saveSettings(t, h, cookie, map[string]any{"security.session_ttl": "48h"}).mustStatus(t, http.StatusOK, "save")
	resp := h.do(request{method: http.MethodGet, path: "/api/v1/settings/export?format=yaml", cookie: cookie})
	resp.mustStatus(t, http.StatusOK, "export")
	if !strings.Contains(string(resp.body), "session_ttl: 48h") {
		t.Errorf("the export does not have the waiting 48h:\n%s", resp.body)
	}
}
