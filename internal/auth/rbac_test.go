package auth

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/eyupio/zoomies/internal/store"
)

// readVerbs are the actions that only look at something. Everything else
// changes the fleet, an account or a credential.
var readVerbs = map[string]bool{"read": true}

// TestEveryActionHasARole is the test that catches a new endpoint being added
// without anybody deciding who may call it: an action that is not in the RBAC
// table fails here rather than silently denying every request in production.
func TestEveryActionHasARole(t *testing.T) {
	actions := AllActions()
	if len(actions) == 0 {
		t.Fatal("AllActions is empty")
	}
	seen := map[string]bool{}
	for _, a := range actions {
		if !a.Known() {
			t.Errorf("%s is not in the RBAC table", a)
			continue
		}
		if role := a.MinRole(); !role.Valid() {
			t.Errorf("%s maps to %q, which is not a role", a, role)
		}
		res, verb := a.Resource(), a.Verb()
		if res == "" || verb == "" {
			t.Errorf("%s is not shaped like <resource>.<verb>", a)
		}
		if want := res + ":" + verb; a.Scope() != want {
			t.Errorf("%s.Scope() = %q; want %q", a, a.Scope(), want)
		}
		if seen[string(a)] {
			t.Errorf("%s is listed twice", a)
		}
		seen[string(a)] = true
	}

	// The actions the API surface promises. Losing one of these means an
	// endpoint has no policy behind it.
	for _, required := range []Action{
		ActionPoolsRead, ActionPoolsWrite, ActionPoolsDelete,
		ActionRunnersRead, ActionRunnersDrain, ActionRunnersDelete,
		ActionJobsRead,
		ActionJobsCancel, ActionProvisioningWrite,
		ActionHostsRead, ActionHostsCordon, ActionHostsDelete, ActionHostsAccept, ActionHostsCheck, ActionHostsUpdate, ActionHostsHousekeeping,
		ActionInstallationsRead, ActionInstallationsWrite, ActionInstallationsDelete,
		ActionAuditRead,
		ActionUsersRead, ActionUsersWrite,
		ActionTokensRead, ActionTokensWrite,
		ActionSettingsRead, ActionSettingsWrite,
		ActionMetricsRead, ActionEventsRead, ActionLogsRead, ActionJoinsWrite,
		ActionDiagnosticsRead, ActionUpdatesRead, ActionUpdatesCheck, ActionUpdatesApply, ActionUpdatesRollout,
	} {
		if !required.Known() {
			t.Errorf("%s is missing from the RBAC table", required)
		}
	}
}

// ownCredentials are the write actions a viewer holds because they act on
// the viewer's own credentials and nothing of the fleet's: a token minted this
// way carries no more than the viewer does.
var ownCredentials = map[Action]bool{ActionTokensOwn: true}

// ownershipChecked are write actions a viewer holds only as the coarse gate:
// every handler behind them also requires the caller to own what they change
// (context.manage: an installation an administrator delegated; context.publish:
// membership of the repository and, for a connection, its owner's consent to
// write there), so the role
// alone reaches nothing. Adding to this list is a security decision; the route
// walk in internal/api shows which handlers carry the second check.
var ownershipChecked = map[Action]bool{ActionContextManage: true, ActionContextPublish: true, ActionAssistantOwn: true}

// TestRoleAuthority walks the full action list for every role. A viewer must
// not be able to perform any write action -- that single assertion is what
// stops a new mutating endpoint from being given away for free.
func TestRoleAuthority(t *testing.T) {
	roles := []store.Role{store.RoleViewer, store.RoleOperator, store.RoleAdmin, store.RolePlatform}
	for _, role := range roles {
		for _, a := range AllActions() {
			id := &Identity{Kind: KindUser, ID: "usr_1", Name: "test", Role: role}
			got := id.Can(a)
			want := role.AtLeast(a.MinRole())
			if got != want {
				t.Errorf("%s may do %s = %v; want %v (minimum role %s)", role, a, got, want, a.MinRole())
			}
			if role == store.RoleViewer && got && !readVerbs[a.Verb()] && !ownCredentials[a] && !ownershipChecked[a] {
				t.Errorf("a viewer may perform the write action %s; every mutating action needs operator or admin", a)
			}
			if !got && Explain(id, a) == "" {
				t.Errorf("%s is denied %s with no explanation", role, a)
			}
			if got && Explain(id, a) != "" {
				t.Errorf("%s is allowed %s but Explain returned %q", role, a, Explain(id, a))
			}
		}
	}
}

func TestSecretsStayWithAdmins(t *testing.T) {
	// Reading a user list, a token list, a join token or the settings can
	// expose credentials or their metadata, so none of them is a viewer read.
	// The bundle is on that list because it contains the settings section: a
	// document assembled from admin-only material does not become viewer
	// material by being assembled.
	for _, a := range []Action{ActionUsersRead, ActionTokensRead, ActionJoinsRead, ActionSettingsRead, ActionDiagnosticsRead} {
		if a.MinRole() != store.RoleAdmin {
			t.Errorf("%s needs %s; want admin", a, a.MinRole())
		}
	}
}

// What an update would take is read out of this controller's own state and
// names nothing of the fleet's, so every role reads it: the operator who has to
// explain why a release has not been taken is the viewer's colleague, and a
// panel that hid the reason from half of them would be no use to either. The
// scope is a separate matter, and a token minted for something else does not
// reach it.
func TestEveryRoleMayReadWhatAnUpdateWouldTake(t *testing.T) {
	if got := ActionUpdatesRead.MinRole(); got != store.RoleViewer {
		t.Errorf("%s needs %s; want viewer", ActionUpdatesRead, got)
	}
	for _, role := range []store.Role{store.RoleViewer, store.RoleOperator, store.RoleAdmin, store.RolePlatform} {
		id := &Identity{Kind: KindUser, ID: "usr_1", Name: "test", Role: role}
		if !id.Can(ActionUpdatesRead) {
			t.Errorf("a %s may not read the update status", role)
		}
	}

	elsewhere := &Identity{Kind: KindToken, Name: "ci", Role: store.RolePlatform, Scopes: []string{"jobs:read"}}
	if elsewhere.Can(ActionUpdatesRead) {
		t.Error("a token scoped to jobs:read may read the update status")
	}
	if msg := Explain(elsewhere, ActionUpdatesRead); !strings.Contains(msg, `"updates:read"`) {
		t.Errorf("Explain = %q; want it to name the updates:read scope the token is missing", msg)
	}
	reads := &Identity{Kind: KindToken, Name: "dashboard", Role: store.RoleViewer, Scopes: []string{"updates:read"}}
	if !reads.Can(ActionUpdatesRead) {
		t.Error("a token scoped to updates:read may not read the update status")
	}
}

// Updating the controller restarts the process every fleet on the instance runs
// through, so it is the platform role's; asking GitHub for the release list
// spends the controller's requests and changes nothing, so it is an
// administrator's, like the other checks. An operator does neither.
func TestCheckingForAReleaseIsAnAdministratorsAndUpdatingTheControllerThePlatformRoles(t *testing.T) {
	for _, tc := range []struct {
		action Action
		want   store.Role
	}{
		{ActionUpdatesCheck, store.RoleAdmin},
		{ActionUpdatesApply, store.RolePlatform},
	} {
		if got := tc.action.MinRole(); got != tc.want {
			t.Errorf("%s needs %s; want %s", tc.action, got, tc.want)
		}
		operator := &Identity{Kind: KindUser, ID: "usr_o", Name: "olu", Role: store.RoleOperator}
		if operator.Can(tc.action) {
			t.Errorf("an operator may %s", tc.action)
		}
	}
	admin := &Identity{Kind: KindUser, ID: "usr_a", Name: "alex", Role: store.RoleAdmin}
	if !admin.Can(ActionUpdatesCheck) || admin.Can(ActionUpdatesApply) {
		t.Errorf("an administrator may check: %v, may update the controller: %v; want true, false",
			admin.Can(ActionUpdatesCheck), admin.Can(ActionUpdatesApply))
	}
}

// Updating a host replaces the binary of an agent that runs as root on a machine
// the controller does not own, and a failed one leaves that host with no agent,
// so an operator, who may cordon and drain it, may not; an administrator may, as
// they may delete one. The scope is its own, so that a token can be given the
// one without the other.
func TestUpdatingAHostIsAnAdministratorsAndHasAScopeOfItsOwn(t *testing.T) {
	if got := ActionHostsUpdate.MinRole(); got != store.RoleAdmin {
		t.Errorf("%s needs %s; want admin", ActionHostsUpdate, got)
	}
	if got := ActionHostsUpdate.Scope(); got != "hosts:update" {
		t.Errorf("the scope is %q, want hosts:update", got)
	}
	for _, tc := range []struct {
		role store.Role
		want bool
	}{
		{store.RoleViewer, false}, {store.RoleOperator, false}, {store.RoleAdmin, true}, {store.RolePlatform, true},
	} {
		id := &Identity{Kind: KindUser, ID: "usr_1", Name: "test", Role: tc.role}
		if got := id.Can(ActionHostsUpdate); got != tc.want {
			t.Errorf("a %s may update a host = %v, want %v", tc.role, got, tc.want)
		}
	}
	if msg := Explain(&Identity{Kind: KindUser, Role: store.RoleOperator}, ActionHostsUpdate); !strings.Contains(msg, "admin") {
		t.Errorf("refusing an operator says %q, which does not name the role they are missing", msg)
	}

	cordons := &Identity{Kind: KindToken, Name: "ci", Role: store.RolePlatform, Scopes: []string{"hosts:cordon"}}
	if cordons.Can(ActionHostsUpdate) {
		t.Error("a token scoped to hosts:cordon may update a host")
	}
	updates := &Identity{Kind: KindToken, Name: "rollout", Role: store.RoleAdmin, Scopes: []string{"hosts:update"}}
	if !updates.Can(ActionHostsUpdate) || updates.Can(ActionHostsCordon) {
		t.Errorf("a token scoped to hosts:update may update = %v, may cordon = %v; want true, false",
			updates.Can(ActionHostsUpdate), updates.Can(ActionHostsCordon))
	}
}

// A rollout walks every host behind the controller's release through the same
// update one host's button asks for, so it is the administrator's, as that button
// is, and not the platform's: it touches the fleet's machines and not the
// process every fleet runs through. Its scope is its own, so that a token that may
// update one host is not one that may update them all.
func TestARolloutIsAnAdministratorsAndHasAScopeOfItsOwn(t *testing.T) {
	if got := ActionUpdatesRollout.MinRole(); got != store.RoleAdmin {
		t.Errorf("%s needs %s; want admin", ActionUpdatesRollout, got)
	}
	if got := ActionUpdatesRollout.Scope(); got != "updates:rollout" {
		t.Errorf("the scope is %q, want updates:rollout", got)
	}
	operator := &Identity{Kind: KindUser, ID: "usr_o", Name: "olu", Role: store.RoleOperator}
	if operator.Can(ActionUpdatesRollout) {
		t.Error("an operator may start a rollout")
	}
	if msg := Explain(operator, ActionUpdatesRollout); !strings.Contains(msg, "admin") {
		t.Errorf("refusing an operator says %q, which does not name the role they are missing", msg)
	}
	oneHost := &Identity{Kind: KindToken, Name: "ci", Role: store.RolePlatform, Scopes: []string{"hosts:update"}}
	if oneHost.Can(ActionUpdatesRollout) {
		t.Error("a token scoped to hosts:update may start a rollout")
	}
}

// Building a test machine clones and starts a machine somebody pays for. It
// used to share providers.pause, the kill switch's scope, which is the one an
// operator hands to something that watches the bill so that it can stop
// spending, and a token holding it could then start spending. The scope is its
// own now, and the role is still the operator's, as pausing is.
func TestBuildingATestMachineIsAnOperatorsAndHasAScopeOfItsOwn(t *testing.T) {
	if got := ActionProvidersTest.MinRole(); got != store.RoleOperator {
		t.Errorf("%s needs %s; want operator", ActionProvidersTest, got)
	}
	if got := ActionProvidersTest.Scope(); got != "providers:test" {
		t.Errorf("the scope is %q, want providers:test", got)
	}
	for _, tc := range []struct {
		role store.Role
		want bool
	}{
		{store.RoleViewer, false}, {store.RoleOperator, true}, {store.RoleAdmin, true}, {store.RolePlatform, true},
	} {
		id := &Identity{Kind: KindUser, ID: "usr_1", Name: "test", Role: tc.role}
		if got := id.Can(ActionProvidersTest); got != tc.want {
			t.Errorf("a %s may build a test machine = %v, want %v", tc.role, got, tc.want)
		}
	}
	if msg := Explain(&Identity{Kind: KindUser, Role: store.RoleViewer}, ActionProvidersTest); !strings.Contains(msg, "operator") {
		t.Errorf("refusing a viewer says %q, which does not name the role they are missing", msg)
	}

	pauses := &Identity{Kind: KindToken, Name: "bill-watcher", Role: store.RoleOperator, Scopes: []string{"providers:pause"}}
	if pauses.Can(ActionProvidersTest) {
		t.Error("a token scoped to providers:pause may build a test machine")
	}
	if !pauses.Can(ActionProvidersPause) {
		t.Error("a token scoped to providers:pause may no longer press the kill switch")
	}
	if msg := Explain(pauses, ActionProvidersTest); !strings.Contains(msg, "providers:test") {
		t.Errorf("refusing the pause scope says %q, which does not name the scope to add", msg)
	}

	tests := &Identity{Kind: KindToken, Name: "ci", Role: store.RoleOperator, Scopes: []string{"providers:test"}}
	if !tests.Can(ActionProvidersTest) || tests.Can(ActionProvidersPause) {
		t.Errorf("a token scoped to providers:test may build = %v, may press the kill switch = %v; want true, false",
			tests.Can(ActionProvidersTest), tests.Can(ActionProvidersPause))
	}
	for _, scope := range []string{"providers:*", "*"} {
		both := &Identity{Kind: KindToken, Name: "ops", Role: store.RoleOperator, Scopes: []string{scope}}
		if !both.Can(ActionProvidersTest) || !both.Can(ActionProvidersPause) {
			t.Errorf("a token scoped to %s may build = %v, may press the kill switch = %v; want both",
				scope, both.Can(ActionProvidersTest), both.Can(ActionProvidersPause))
		}
	}
}

func TestUnknownActionIsDenied(t *testing.T) {
	admin := &Identity{Kind: KindUser, Role: store.RoleAdmin}
	if admin.Can("pools.nuke") {
		t.Error("an unknown action was allowed; authorisation must fail closed")
	}
	if msg := Explain(admin, "pools.nuke"); !strings.Contains(msg, "not an action") {
		t.Errorf("Explain for an unknown action = %q", msg)
	}
}

func TestNilIdentityIsDenied(t *testing.T) {
	var id *Identity
	if Allowed(id, ActionJobsRead) {
		t.Error("a nil identity was allowed to read jobs")
	}
	if msg := Explain(id, ActionJobsRead); !strings.Contains(msg, "signed in") {
		t.Errorf("Explain for a nil identity = %q", msg)
	}
}

func TestScopeNarrowing(t *testing.T) {
	cases := []struct {
		name   string
		scopes []string
		action Action
		want   bool
	}{
		{"empty scopes fall back to the role", nil, ActionPoolsDelete, true},
		{"exact match", []string{"pools:write"}, ActionPoolsWrite, true},
		{"other resource", []string{"pools:write"}, ActionRunnersDrain, false},
		{"other verb", []string{"pools:write"}, ActionPoolsDelete, false},
		{"acting implies reading", []string{"pools:write"}, ActionPoolsRead, true},
		{"reading does not imply acting", []string{"pools:read"}, ActionPoolsWrite, false},
		{"resource wildcard", []string{"runners:*"}, ActionRunnersDelete, true},
		{"resource wildcard is still one resource", []string{"runners:*"}, ActionPoolsWrite, false},
		{"global wildcard", []string{"*"}, ActionPoolsDelete, true},
		{"case and spacing are forgiven", []string{" Pools:Write "}, ActionPoolsWrite, true},
		{"several scopes", []string{"jobs:read", "runners:drain"}, ActionRunnersDrain, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id := &Identity{Kind: KindToken, Name: "ci", Role: store.RoleOperator, Scopes: tc.scopes}
			if got := id.Can(tc.action); got != tc.want {
				t.Fatalf("Can(%s) with scopes %v = %v; want %v", tc.action, tc.scopes, got, tc.want)
			}
		})
	}
}

func TestScopesNeverWidenARole(t *testing.T) {
	// A viewer token asking for an admin scope is still a viewer.
	id := &Identity{Kind: KindToken, Name: "ci", Role: store.RoleViewer, Scopes: []string{"*"}}
	if id.Can(ActionUsersWrite) {
		t.Error("a wildcard scope let a viewer manage users; scopes narrow, they never widen")
	}
}

func TestExplainNamesWhatIsMissing(t *testing.T) {
	token := &Identity{Kind: KindToken, Name: "ci", Role: store.RoleViewer}
	msg := Explain(token, ActionPoolsWrite)
	if msg != "this action needs the operator role; your token has viewer" {
		t.Errorf("Explain = %q; want it to name the required role and the one held", msg)
	}

	scoped := &Identity{Kind: KindToken, Name: "ci", Role: store.RoleOperator, Scopes: []string{"jobs:read"}}
	msg = Explain(scoped, ActionPoolsWrite)
	if !strings.Contains(msg, `"pools:write"`) || !strings.Contains(msg, "jobs:read") {
		t.Errorf("Explain = %q; want it to name the missing scope and the ones held", msg)
	}

	user := &Identity{Kind: KindUser, Name: "alice", Role: store.RoleViewer}
	if msg := Explain(user, ActionUsersWrite); !strings.Contains(msg, "your account has viewer") {
		t.Errorf("Explain for a user = %q; want it to say 'account', not 'token'", msg)
	}
}

func TestValidateScopes(t *testing.T) {
	if err := ValidateScopes([]string{"pools:read", "runners:*", "*", ""}); err != nil {
		t.Errorf("ValidateScopes on valid input: %v", err)
	}
	err := ValidateScopes([]string{"pools:read", "pool:read"})
	if err == nil {
		t.Fatal("a misspelled scope was accepted")
	}
	if !strings.Contains(err.Error(), "pool:read") || !strings.Contains(err.Error(), "pools:read") {
		t.Errorf("the error should name the bad scope and list the valid ones: %v", err)
	}
}

func TestSystemAndAgentIdentities(t *testing.T) {
	if !SystemIdentity().Can(ActionRunnersDelete) {
		t.Error("the system identity cannot remove runners, which is half its job")
	}
	agent := AgentIdentity(&store.Host{ID: "host_1", Name: "builder"}, "10.0.0.5")
	if agent.Can(ActionPoolsWrite) {
		t.Error("an agent identity may edit pools; agents are not fleet operators")
	}
	if agent.Kind != KindAgent || agent.Name != "builder" {
		t.Errorf("agent identity = %+v", agent)
	}
}

// A scope no route checks is one an operator can grant believing it does
// something. runners.create was such a scope: runners are created by the
// scheduler when a job queues, and no endpoint has ever asked for it.
func TestEveryActionIsOneSomethingChecks(t *testing.T) {
	for action := range actionRoles {
		if strings.TrimSpace(string(action)) == "" {
			t.Error("an empty action is in the role table")
		}
		if action == "runners.create" {
			t.Error("runners.create is back; no route checks it, so granting it means nothing")
		}
	}
}

// A token hands authority on, so it must not hand on more than its maker has:
// a leaked token narrowed to one resource would otherwise be one request away
// from an unscoped one that never expires.
func TestATokenCannotMintMoreThanItsMakerHolds(t *testing.T) {
	tests := []struct {
		name   string
		by     *Identity
		role   store.Role
		scopes []string
		wantOK bool
	}{
		{"a user mints anything up to their role", &Identity{Kind: KindUser, Role: store.RoleAdmin}, store.RoleAdmin, nil, true},
		{"an operator cannot mint an admin", &Identity{Kind: KindUser, Role: store.RoleOperator}, store.RoleAdmin, nil, false},
		{"an operator can mint a viewer", &Identity{Kind: KindUser, Role: store.RoleOperator}, store.RoleViewer, nil, true},
		{"a scoped token cannot mint an unscoped one", &Identity{Kind: KindToken, Role: store.RoleAdmin, Scopes: []string{"tokens:*"}}, store.RoleAdmin, nil, false},
		{"a scoped token cannot reach past its scopes", &Identity{Kind: KindToken, Role: store.RoleAdmin, Scopes: []string{"tokens:*"}}, store.RoleAdmin, []string{"pools:write"}, false},
		{"a scoped token can mint within its scopes", &Identity{Kind: KindToken, Role: store.RoleAdmin, Scopes: []string{"pools:*"}}, store.RoleAdmin, []string{"pools:write"}, true},
		{"a resource scope covers reading it", &Identity{Kind: KindToken, Role: store.RoleAdmin, Scopes: []string{"pools:write"}}, store.RoleViewer, []string{"pools:read"}, true},
		{"a wildcard is only minted by a wildcard", &Identity{Kind: KindToken, Role: store.RoleAdmin, Scopes: []string{"pools:*"}}, store.RoleViewer, []string{"*"}, false},
		{"a wildcard covers everything", &Identity{Kind: KindToken, Role: store.RoleAdmin, Scopes: []string{"*"}}, store.RoleAdmin, []string{"hosts:write"}, true},
		{"nobody mints nothing", nil, store.RoleViewer, nil, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := MintWithin(tc.by, tc.role, tc.scopes, nil)
			if tc.wantOK && err != nil {
				t.Fatalf("refused: %v", err)
			}
			if !tc.wantOK && err == nil {
				t.Fatal("allowed a token to carry more than its maker")
			}
			if err != nil && !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("a refusal has to be something the API answers 422 to, got %v", err)
			}
		})
	}
}

// A blank scope is dropped when a token is stored, so a list of nothing but
// blanks mints a token with no scopes at all, which means the whole role. The
// refusal of an unscoped token has to be made on the list that is stored, not
// on the one that was sent.
func TestAScopedTokenCannotMintWithScopesThatComeToNothing(t *testing.T) {
	by := &Identity{Kind: KindToken, Role: store.RoleAdmin, Scopes: []string{"pools:read", "tokens:own"}}
	for _, scopes := range [][]string{{""}, {" "}, {"", "  "}, nil} {
		if err := MintWithin(by, store.RoleAdmin, scopes, nil); err == nil {
			t.Errorf("a scoped token minted an unscoped one with scopes %q", scopes)
		} else if !errors.Is(err, ErrInvalidInput) {
			t.Errorf("scopes %q: a refusal has to be something the API answers 422 to, got %v", scopes, err)
		}
	}
}

// The fence and the backups moved above the fleet's administrator. A backup
// is the whole database under the key this host holds, and lifting the fence
// decides whether a restored instance acts on the world again; on an instance
// operated by one team for another, neither is the fleet's to take.
func TestTheFenceAndTheBackupsNeedThePlatformRole(t *testing.T) {
	moved := []Action{
		ActionRecoveryWrite,
		ActionBackupsRead, ActionBackupsWrite, ActionBackupsRestore,
		ActionUpdatesApply, ActionControllerRead,
	}
	admin := &Identity{Kind: KindUser, ID: "usr_a", Name: "alex", Role: store.RoleAdmin}
	platform := &Identity{Kind: KindUser, ID: "usr_p", Name: "pat", Role: store.RolePlatform}

	for _, a := range moved {
		if a.MinRole() != store.RolePlatform {
			t.Errorf("%s needs %s; want platform", a, a.MinRole())
		}
		if admin.Can(a) {
			t.Errorf("an administrator may still %s", a)
		}
		if !platform.Can(a) {
			t.Errorf("a platform account may not %s", a)
		}
		// A refusal an operator cannot act on is a support ticket.
		if msg := Explain(admin, a); !strings.Contains(msg, "platform") {
			t.Errorf("refusing %s to an admin says %q, which does not name the role they are missing", a, msg)
		}
	}
}

// Everything else an administrator could do, they still can. This is the
// guard against the change reaching further than the four actions above.
func TestNothingElseMovedOutOfReachOfAnAdministrator(t *testing.T) {
	moved := map[Action]bool{
		ActionRecoveryWrite: true,
		ActionBackupsRead:   true, ActionBackupsWrite: true, ActionBackupsRestore: true,
		ActionUpdatesApply: true, ActionControllerRead: true,
	}
	admin := &Identity{Kind: KindUser, ID: "usr_a", Name: "alex", Role: store.RoleAdmin}
	for _, a := range AllActions() {
		if moved[a] {
			continue
		}
		if !admin.Can(a) {
			t.Errorf("an administrator may no longer %s, and this change was not meant to touch it", a)
		}
	}
}

// With authentication off there is no second audience: whoever reaches the
// socket has the process. An instance started that way -- `make dev`, the
// browser suite, a loopback trial -- must not answer 403 on its own backups.
func TestWithAuthenticationOffEverythingIsReachable(t *testing.T) {
	dev := DevIdentity("127.0.0.1")
	for _, a := range AllActions() {
		if !dev.Can(a) {
			t.Errorf("with authentication disabled, %s is refused", a)
		}
	}
}

// The audit log is how an operator learns that an update nobody pressed for
// happened, so the planner's rows carry a name of their own, apart from the
// controller's housekeeping, and the role that may update the controller.
func TestTheAutoUpdateIdentityIsASystemActorOfItsOwn(t *testing.T) {
	id := AutoUpdateIdentity()
	if id.Kind != KindSystem || id.ID != "auto-update" || id.Name != "zoomies auto-update" || id.Role != store.RolePlatform {
		t.Errorf("auto-update identity = %+v", id)
	}
	if id.ID == SystemIdentity().ID || id.Name == SystemIdentity().Name {
		t.Error("the auto-update identity reads as the system identity in the audit log")
	}
	if !id.Can(ActionUpdatesApply) {
		t.Error("the auto-update identity may not apply an update")
	}
}

// An account signs in with its whole role, so a token narrowed to managing
// users that could make or take over an operator or administrator account
// would turn its one scope into everything the role reaches.
func TestAScopedCallerCannotManageAnAccountThatWouldOutreachItsScopes(t *testing.T) {
	scoped := &Identity{Kind: KindToken, Role: store.RoleAdmin, Scopes: []string{"users:write"}}
	whole := &Identity{Kind: KindUser, Role: store.RoleAdmin}
	for _, tc := range []struct {
		name    string
		by      *Identity
		role    store.Role
		refused bool
	}{
		{"a scoped token and an administrator account", scoped, store.RoleAdmin, true},
		{"a scoped token and an operator account", scoped, store.RoleOperator, true},
		{"a scoped token and a viewer account", scoped, store.RoleViewer, false},
		{"an unscoped administrator and an administrator account", whole, store.RoleAdmin, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := ManageWithin(tc.by, tc.role)
			if (err != nil) != tc.refused {
				t.Fatalf("ManageWithin = %v, want refused = %v", err, tc.refused)
			}
			if err != nil && !strings.Contains(err.Error(), "users:write") {
				t.Errorf("the refusal does not name the scopes the caller is limited to: %v", err)
			}
		})
	}
}

// A token's expiry is authority too: a leaked one-hour token that could mint
// a token that never expires would make the hour meaningless.
func TestATokenCannotMintOneThatOutlivesIt(t *testing.T) {
	end := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	before, after := end.Add(-time.Minute), end.Add(time.Minute)
	expiring := &Identity{Kind: KindToken, Role: store.RoleAdmin, ExpiresAt: &end}
	tests := []struct {
		name    string
		by      *Identity
		expires *time.Time
		wantOK  bool
	}{
		{"an expiring token cannot mint one that never expires", expiring, nil, false},
		{"an expiring token cannot mint one that lasts longer", expiring, &after, false},
		{"an expiring token can mint one that ends first", expiring, &before, true},
		{"an expiring token can mint one that ends with it", expiring, &end, true},
		{"a token that never expires mints one that never expires", &Identity{Kind: KindToken, Role: store.RoleAdmin}, nil, true},
		{"a signed-in user mints one that never expires", &Identity{Kind: KindUser, Role: store.RoleAdmin}, nil, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := MintWithin(tc.by, store.RoleAdmin, nil, tc.expires)
			if tc.wantOK != (err == nil) {
				t.Fatalf("MintWithin = %v, want allowed %v", err, tc.wantOK)
			}
			if err != nil && !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("a refusal has to be something the API answers 422 to, got %v", err)
			}
		})
	}
}
