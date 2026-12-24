package api

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/eyupio/zoomies/internal/auth"
	"github.com/eyupio/zoomies/internal/events"
	"github.com/eyupio/zoomies/internal/store"
)

// The event stream carries every audit row as it is written, and GET /audit
// filters what a caller may read of one. The stream did not: a viewer with the
// Overview open was sent the whole document of a settings change, backup
// directory and all, the moment the platform made it. The browser-level
// audience test found it.
func TestAnAuditFrameIsFilteredAsTheAuditLogIs(t *testing.T) {
	h := newHarness(t)
	viewer, _ := h.user("watcher", store.RoleViewer)
	admin, _ := h.user("fleet-admin", store.RoleAdmin)
	plat, _ := h.user("operator-of-record", store.RolePlatform)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	asViewer, _ := h.openStream(t, ctx, "/api/v1/events", h.session(viewer), nil)
	asAdmin, _ := h.openStream(t, ctx, "/api/v1/events", h.session(admin), nil)
	asPlatform, _ := h.openStream(t, ctx, "/api/v1/events", h.session(plat), nil)
	for _, frames := range []<-chan sseFrame{asViewer, asAdmin, asPlatform} {
		await(t, frames, "the opening comment", func(f sseFrame) bool { return f.comment != "" })
	}

	const where = "/srv/the-platforms-backups"
	h.do(request{
		method: http.MethodPatch, path: "/api/v1/settings", cookie: h.session(plat),
		body: map[string]any{"backup.directory": where, "scheduler.interval": "12s"},
	}).mustStatus(t, http.StatusOK, "change a platform and a fleet setting together")

	isSettings := func(f sseFrame) bool {
		return f.event == string(events.KindAudit) && strings.Contains(f.data, `"target_kind":"settings"`)
	}
	if f := await(t, asViewer, "the viewer's audit frame", isSettings); strings.Contains(f.data, where) || strings.Contains(f.data, "12s") {
		t.Errorf("a viewer's audit frame carries the settings document: %s", f.data)
	}
	f := await(t, asAdmin, "the administrator's audit frame", isSettings)
	if strings.Contains(f.data, where) {
		t.Errorf("an administrator's audit frame carries the platform's backup directory: %s", f.data)
	}
	if !strings.Contains(f.data, "12s") {
		t.Errorf("an administrator's audit frame lost the fleet's own change: %s", f.data)
	}
	if f := await(t, asPlatform, "the platform's audit frame", isSettings); !strings.Contains(f.data, where) {
		t.Errorf("the platform's audit frame is missing its own change: %s", f.data)
	}

	// And the list says the same thing to the same people.
	listed := h.do(request{method: http.MethodGet, path: "/api/v1/audit", cookie: h.session(admin)})
	listed.mustStatus(t, http.StatusOK, "list the audit log as admin")
	if strings.Contains(string(listed.body), where) {
		t.Errorf("an administrator's audit log carries the platform's backup directory")
	}
}

// A viewer may read the audit log and may not read somebody else's token or
// where the backups go. The row about each used to hand over the document: the
// filter looked for "api_token", which no row is written as, and had never
// heard of a backup remote.
func TestAnAuditRowDoesNotShowAViewerWhatItsResourceWouldRefuse(t *testing.T) {
	h := newHarness(t)
	viewer, _ := h.user("watcher", store.RoleViewer)
	plat, _ := h.user("operator-of-record", store.RolePlatform)
	asPlatform := h.session(plat)
	h.do(request{
		method: http.MethodPost, path: "/api/v1/tokens", cookie: asPlatform,
		body: map[string]any{"name": "the-platforms-scraper", "role": "platform"},
	}).mustStatus(t, http.StatusCreated, "mint a token")
	h.do(request{
		method: http.MethodPost, path: "/api/v1/backups/remotes", cookie: asPlatform,
		body: map[string]any{"name": "offsite", "endpoint": "https://s3.internal.example", "bucket": "the-platforms-bucket",
			"access_key_id": "AKIAEXAMPLE", "secret_access_key": "not-a-real-one"},
	}).mustStatus(t, http.StatusCreated, "add a backup remote")

	for kind, secret := range map[string]string{"token": "the-platforms-scraper", "backup_remote": "the-platforms-bucket"} {
		path := "/api/v1/audit?target_kind=" + kind
		seen := h.do(request{method: http.MethodGet, path: path, cookie: h.session(viewer)})
		seen.mustStatus(t, http.StatusOK, "read the audit log as a viewer")
		if !strings.Contains(string(seen.body), kind+".create") {
			t.Errorf("a viewer's audit log lost the %s row itself, which says who did what: %s", kind, seen.body)
		}
		if strings.Contains(string(seen.body), secret) {
			t.Errorf("a viewer's audit log carries the %s document: %s", kind, seen.body)
		}
		if all := h.do(request{method: http.MethodGet, path: path, cookie: asPlatform}); !strings.Contains(string(all.body), secret) {
			t.Errorf("the platform's audit log lost the %s document: %s", kind, all.body)
		}
	}
}

// Who is the first to read the document of each kind a viewer cannot, by the
// role its own route asks for.
func TestAuditDocumentsFollowTheRoleTheirResourceAsksFor(t *testing.T) {
	roles := []store.Role{store.RoleViewer, store.RoleOperator, store.RoleAdmin, store.RolePlatform}
	for _, tc := range []struct {
		kind, action string
		from         store.Role
	}{
		{"pool", "pool.update", store.RoleViewer},
		{"user", "user.update", store.RoleAdmin},
		{"token", "token.revoke", store.RoleAdmin},
		{"join_token", "join_token.create", store.RoleAdmin},
		{"mcp_client", "mcp_client.create", store.RoleAdmin},
		{"mcp_connection", "mcp_connection.grant", store.RoleAdmin},
		{"assistant_provider", "assistant.provider.create", store.RoleAdmin},
		{"eli_repair", "assistant.repair_request", store.RoleAdmin},
		{"eli_repair_watch", "assistant.repair_watch_admit", store.RoleAdmin},
		{"eli_repair_watch_repository", "assistant.repair_watch_repository_admit", store.RoleAdmin},
		{"repository", "assistant.repair_policy", store.RoleAdmin},
		{"ai_context", "context.publish", store.RoleAdmin},
		{"provider_setup", "provider_setup.create", store.RoleAdmin},
		{"backup", "backup.take", store.RolePlatform},
		{"backup_remote", "backup_remote.create", store.RolePlatform},
		// The error of a delivery that failed quotes the receiver's whole
		// address, which is a platform setting and may hold a key. The row is
		// about a pool, so its kind alone would let every viewer read it.
		{"pool", "capacity_demand.failed", store.RolePlatform},
	} {
		for _, role := range roles {
			row := auditRowFor(store.AuditEvent{Action: tc.action, TargetKind: tc.kind, Before: `{"a":1}`, After: `{"a":2}`},
				&auth.Identity{Kind: auth.KindUser, Role: role})
			want := role.AtLeast(tc.from)
			if got := row.Before != "" && row.After != ""; got != want || (row.Before == "") != (row.After == "") {
				t.Errorf("%s about a %s, read by a %s: before %q, after %q, want them shown: %v", tc.action, tc.kind, role, row.Before, row.After, want)
			}
		}
	}
}

// Every kind an audit row is written about is either guarded or listed here as
// one a viewer may read, so that a new kind is a decision and not a leak. And
// every guard is for a kind something writes, because one that is not guards
// nothing: that is how "api_token" went unnoticed.
func TestEveryAuditedKindHasBeenDecided(t *testing.T) {
	viewerReadable := []string{
		"host", "installation", "job", "kennel_repository", "pool", "runner", "size_pin", "toolchains", "update", "webhook", "workflow_run",
		// Sign-ins: a role, a reason, a count. The address is withheld by rank.
		"auth",
		// Counts, flags, and the reason for a recovery hold, which GET /recovery shows too.
		"instance",
		// That a repair on offer was answered, and no document.
		"eli_opportunity",
	}
	written := auditedKinds(t)
	if len(written) < 20 {
		t.Fatalf("found only %d audited kinds, so this is not reading the calls that write them: %v", len(written), written)
	}
	for _, kind := range written {
		_, guarded := auditReadActions[kind]
		switch listed := slices.Contains(viewerReadable, kind); {
		case !guarded && !listed:
			t.Errorf("nobody has decided who may read an audit row about a %q: add it to auditReadActions with the action its own "+
				"route asks for, or to the list here if a viewer may read everything its rows say", kind)
		case guarded && listed:
			t.Errorf("%q is both guarded by auditReadActions and listed here as a viewer's to read; take it out of one", kind)
		}
	}
	for kind := range auditReadActions {
		if !slices.Contains(written, kind) {
			t.Errorf("auditReadActions guards %q, and no audit row is written about one: is it spelt as the row spells it?", kind)
		}
	}
}

// auditedKinds is every target kind the shipped code writes an audit row about,
// read from the calls themselves. A kind worked out at run time is not found:
// those are the pools and hosts a remedy changes.
func auditedKinds(t *testing.T) []string {
	t.Helper()
	// Where each of the auditor's methods takes the kind.
	position := map[string]int{"Created": 2, "Updated": 2, "Deleted": 2, "Act": 3, "Record": 3}
	var kinds []string
	add := func(e ast.Expr) {
		if lit, ok := e.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			if kind, err := strconv.Unquote(lit.Value); err == nil && !slices.Contains(kinds, kind) {
				kinds = append(kinds, kind)
			}
		}
	}
	for _, root := range []string{"..", filepath.Join("..", "..", "cmd")} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err != nil {
				return err
			}
			ast.Inspect(file, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.CallExpr:
					method, ok := n.Fun.(*ast.SelectorExpr)
					if !ok || !isAuditor(method.X) {
						return true
					}
					if at, ok := position[method.Sel.Name]; ok && at < len(n.Args) {
						add(n.Args[at])
					}
				case *ast.CompositeLit:
					if typ, ok := n.Type.(*ast.SelectorExpr); !ok || typ.Sel.Name != "AuditEvent" {
						return true
					}
					for _, elt := range n.Elts {
						if kv, ok := elt.(*ast.KeyValueExpr); ok {
							if key, ok := kv.Key.(*ast.Ident); ok && key.Name == "TargetKind" {
								add(kv.Value)
							}
						}
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	slices.Sort(kinds)
	return kinds
}

// isAuditor is whether an expression is the auditor, as this code reaches it:
// x.Auditor(), or a field called audit.
func isAuditor(e ast.Expr) bool {
	if call, ok := e.(*ast.CallExpr); ok {
		sel, ok := call.Fun.(*ast.SelectorExpr)
		return ok && sel.Sel.Name == "Auditor"
	}
	sel, ok := e.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "audit"
}
