package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/eyupio/zoomies/internal/store"
)

// A password somebody else set is known to two people, so an account carrying
// one does nothing but choose its own. Asking in the UI alone left the API open
// to whoever used it first. Every route is walked so that one added later is
// refused without anybody having to remember.
func TestAnAccountWithAPasswordSomebodyElseSetCanOnlyChangeIt(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ids := h.fixtures()
	u, _ := h.user("newcomer", store.RolePlatform)
	u.MustChangePassword = true

	open := []string{"/api/v1/auth/session", "/api/v1/auth/password", "/api/v1/auth/logout"}
	for _, rt := range routeTable(ids) {
		if rt.public {
			continue
		}
		// Every time, because one of these routes is the one that clears it.
		if err := h.st.UpdateUser(h.ctx, u); err != nil {
			t.Fatal(err)
		}
		res := h.do(request{method: rt.method, path: rt.path, body: rt.body, cookie: h.session(u)})
		if slices.Contains(open, rt.path) {
			if res.status == http.StatusForbidden || res.status == http.StatusUnauthorized {
				t.Errorf("%s %s answered %d, and it is how the account gets out of this: %s", rt.method, rt.path, res.status, truncate(res.body))
			}
			continue
		}
		if res.status != http.StatusForbidden || !strings.Contains(res.errorMessage(t), "/api/v1/auth/password") {
			t.Errorf("%s %s answered %d without saying to change the password: %s", rt.method, rt.path, res.status, truncate(res.body))
		}
	}

	changed := h.do(request{method: http.MethodPost, path: "/api/v1/auth/password", cookie: h.session(u),
		body: map[string]any{"new_password": "a password of their own"}})
	changed.mustStatus(t, http.StatusNoContent, "choosing a password")
	h.do(request{method: http.MethodGet, path: "/api/v1/hosts", cookie: h.session(u)}).
		mustStatus(t, http.StatusOK, "the fleet, once the password is theirs")
}

// Whoever signs in with single sign-on may have a local password they have
// never typed, on an instance that moved from one to the other. Being made to
// choose a new one before doing anything would stop their work over a password
// they do not use.
func TestAnAccountOnSingleSignOnIsNotStoppedOverALocalPassword(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	u, _ := h.user("moved", store.RoleViewer)
	u.MustChangePassword, u.OIDCSubject = true, "idp|moved"
	if err := h.st.UpdateUser(h.ctx, u); err != nil {
		t.Fatal(err)
	}
	h.do(request{method: http.MethodGet, path: "/api/v1/hosts", cookie: h.session(u)}).
		mustStatus(t, http.StatusOK, "the fleet, for an account on single sign-on")
}
