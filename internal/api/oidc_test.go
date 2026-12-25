package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/eyupio/zoomies/internal/config"
	"github.com/eyupio/zoomies/internal/store"
)

// fakeIssuer serves just enough OpenID discovery for NewOIDC to build a
// provider. It never issues a token: these tests are about the half of the
// handshake this server owns.
func fakeIssuer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                srv.URL,
			"authorization_endpoint":                srv.URL + "/authorize",
			"token_endpoint":                        srv.URL + "/token",
			"jwks_uri":                              srv.URL + "/jwks",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	return srv
}

func oidcHarness(t *testing.T) *harness {
	t.Helper()
	issuer := fakeIssuer(t)
	return newHarness(t, func(c *config.Config) {
		c.OIDC = config.OIDC{Enabled: true, Issuer: issuer.URL, ClientID: "zoomies", ClientSecret: "secret"}
	})
}

// loginError is the reason a failed sign-in was sent back to the login page with.
func loginError(t *testing.T, res *response) string {
	t.Helper()
	if res.status != http.StatusFound {
		t.Fatalf("status = %d, want a redirect to the login page; body %s", res.status, res.body)
	}
	// The address carries none of it: anybody can write a link, and the page
	// would show their words under this controller's name.
	if loc := res.header.Get("Location"); loc != "/login" {
		t.Fatalf("Location = %q, want /login and nothing after it", loc)
	}
	for _, c := range (&http.Response{Header: res.header}).Cookies() {
		if c.Name == SignInErrorCookie {
			reason, err := url.PathUnescape(c.Value)
			if err != nil || c.Path != "/login" || c.HttpOnly || c.MaxAge <= 0 {
				t.Fatalf("cookie = %+v, want one the login page alone can read, once", c)
			}
			return reason
		}
	}
	t.Fatal("the login page was not told why the sign-in failed")
	return ""
}

// The provider's own words are shown on the login page, so they are taken only
// from an answer to a sign-in this browser began. A link to the callback with a
// message of the sender's choosing gets the controller's words instead.
func TestAMessageFromTheIdentityProviderIsShownOnlyToTheBrowserThatAsked(t *testing.T) {
	h := oidcHarness(t)
	const words = "call 555-0100 to unlock your account"
	refused := "/api/v1/auth/oidc/callback?error=access_denied&error_description=" + url.QueryEscape(words)

	for _, path := range []string{refused, refused + "&state=guessed"} {
		reason := loginError(t, h.do(request{method: http.MethodGet, path: path}))
		if strings.Contains(reason, "555") || !strings.Contains(reason, "identity provider refused") {
			t.Errorf("a link to the callback put %q on the login page", reason)
		}
	}
	reason := loginError(t, h.do(request{method: http.MethodGet, path: refused + "&state=mine",
		headers: map[string]string{"Cookie": oidcStateCookie + "=mine"}}))
	if !strings.Contains(reason, words) {
		t.Errorf("the provider's reason was lost for the person it was for: %q", reason)
	}
	long := loginError(t, h.do(request{method: http.MethodGet, headers: map[string]string{"Cookie": oidcStateCookie + "=mine"},
		path: "/api/v1/auth/oidc/callback?error=x&state=mine&error_description=" + strings.Repeat("%C3%A9", 5000)}))
	if n := len([]rune(long)); n == 0 || n > 400 {
		t.Errorf("a reason of 5000 characters became %d, and a browser drops a cookie over 4 KB", n)
	}
}

// The callback must only finish a handshake in the browser that started it.
// The server remembering the state proves the handshake began here; the cookie
// proves it began in this browser -- without it, an attacker could start their
// own sign-in, keep the callback URL, and have a victim load it, signing the
// victim in as the attacker.
func TestOIDCCallbackIsBoundToTheBrowserThatStartedIt(t *testing.T) {
	h := oidcHarness(t)
	if h.api.oidcFailure() != nil {
		t.Fatalf("single sign-on did not set up: %v", h.api.oidcFailure())
	}

	start := h.do(request{method: http.MethodGet, path: "/api/v1/auth/oidc/start"})
	if start.status != http.StatusFound {
		t.Fatalf("start: status = %d, want 302; body %s", start.status, start.body)
	}
	to, err := url.Parse(start.header.Get("Location"))
	if err != nil {
		t.Fatalf("start: Location %q: %v", start.header.Get("Location"), err)
	}
	state := to.Query().Get("state")
	if state == "" {
		t.Fatalf("start: no state in %s", to)
	}
	var cookie *http.Cookie
	for _, c := range (&http.Response{Header: start.header}).Cookies() {
		if c.Name == oidcStateCookie {
			cookie = c
		}
	}
	if cookie == nil || cookie.Value != state || !cookie.HttpOnly {
		t.Fatalf("start: state cookie = %+v, want an HttpOnly cookie carrying %q", cookie, state)
	}

	callback := "/api/v1/auth/oidc/callback?code=abc&state=" + url.QueryEscape(state)

	// No cookie: a link somebody else made.
	reason := loginError(t, h.do(request{method: http.MethodGet, path: callback}))
	if !strings.Contains(reason, "did not start in this browser") {
		t.Fatalf("without the cookie the callback was not refused; reason %q", reason)
	}

	// The wrong cookie: a browser mid-way through a different sign-in.
	reason = loginError(t, h.do(request{method: http.MethodGet, path: callback,
		headers: map[string]string{"Cookie": oidcStateCookie + "=someone-elses"}}))
	if !strings.Contains(reason, "did not start in this browser") {
		t.Fatalf("with another browser's cookie the callback was not refused; reason %q", reason)
	}

	// The right cookie: the check passes and the handshake proceeds to the
	// token exchange, which the fake issuer refuses. That failure, and not
	// the browser check, is what comes back -- so the refusals above did not
	// spend the state.
	reason = loginError(t, h.do(request{method: http.MethodGet, path: callback,
		headers: map[string]string{"Cookie": oidcStateCookie + "=" + state}}))
	if strings.Contains(reason, "did not start in this browser") || strings.Contains(reason, "already been used") {
		t.Fatalf("with its own cookie the browser was refused: %q", reason)
	}
}

// The single sign-on start endpoint is unauthenticated and mints a fresh
// entry in a bounded state cache on every call, so an attacker who can reach
// it can fill that cache in one burst and lock every real sign-in out with
// ErrTooManyPendingSignIns until the ten-minute TTL expires. The address is
// rate-limited on the login limiter for that reason -- both endpoints begin a
// sign-in -- and the refusal carries the Retry-After the browser can wait on.
func TestOIDCStartIsRateLimited(t *testing.T) {
	h := newHarness(t, func(c *config.Config) {
		issuer := fakeIssuer(t)
		c.OIDC = config.OIDC{Enabled: true, Issuer: issuer.URL, ClientID: "zoomies", ClientSecret: "secret"}
		c.Security.RateLimitLogins = 2
	})
	if h.api.oidcFailure() != nil {
		t.Fatalf("single sign-on did not set up: %v", h.api.oidcFailure())
	}
	for i := 0; i < 2; i++ {
		res := h.do(request{method: http.MethodGet, path: "/api/v1/auth/oidc/start"})
		if res.status != http.StatusFound {
			t.Fatalf("attempt %d: status = %d, want 302 while inside the limit", i+1, res.status)
		}
	}
	res := h.do(request{method: http.MethodGet, path: "/api/v1/auth/oidc/start"})
	if res.status != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429 once the limit is spent; body %s", res.status, res.body)
	}
	if res.header.Get("Retry-After") == "" {
		t.Errorf("no Retry-After on the refusal: %v", res.header)
	}
}

// With single sign-on on, an administrator can make an account ahead of its
// owner's first sign-in, which links it by username. The CLI and the Users
// panel both offer this; the API has to actually allow it.
func TestCreateUserWithoutPasswordWhenSSOIsOn(t *testing.T) {
	h := oidcHarness(t)
	admin, _ := h.user("root", store.RoleAdmin)
	cookie := h.session(admin)

	created := h.do(request{method: http.MethodPost, path: "/api/v1/users", cookie: cookie,
		body: map[string]any{"username": "alex", "role": "operator"}})
	created.mustStatus(t, http.StatusCreated, "create an SSO-only account")
	var alex userResponse
	created.into(t, &alex)
	if alex.MustChangePassword {
		t.Error("an account with no password has none to change")
	}

	// It cannot be signed in to with a password, and the refusal gives nothing
	// away: an account with no password has nothing that could prove it is
	// yours, so saying "this one uses SSO" would just enumerate the ones that
	// do. The reason is in the controller's log and the audit trail instead.
	login := h.do(request{method: http.MethodPost, path: "/api/v1/auth/login",
		body: map[string]any{"username": "alex", "password": testPassword}})
	login.mustStatus(t, http.StatusUnauthorized, "password login to an SSO-only account")
	unknown := h.do(request{method: http.MethodPost, path: "/api/v1/auth/login",
		body: map[string]any{"username": "nobody-at-all", "password": testPassword}})
	if login.errorMessage(t) != unknown.errorMessage(t) {
		t.Errorf("the refusals differ, which enumerates SSO accounts:\n sso:     %s\n unknown: %s",
			login.errorMessage(t), unknown.errorMessage(t))
	}
}

func cookieNamed(res *response, name string) *http.Cookie {
	for _, c := range (&http.Response{Header: res.header}).Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// Signing out of this controller does not sign the person out of the identity
// provider, so the next press of "Sign in with SSO" would be answered at once,
// as the same person, with no password asked. The sign-out remembers that in
// the browser, and the next start asks the provider for prompt=login, once.
func TestSSOAfterASignOutAsksTheProviderToAuthenticateAgain(t *testing.T) {
	h := oidcHarness(t)
	h.user("alice", store.RoleOperator)
	login := h.do(request{method: http.MethodPost, path: "/api/v1/auth/login", body: map[string]any{
		"username": "alice", "password": testPassword,
	}})
	login.mustStatus(t, http.StatusOK, "login")

	plain := h.do(request{method: http.MethodGet, path: "/api/v1/auth/oidc/start"})
	if loc, _ := url.Parse(plain.header.Get("Location")); loc.Query().Get("prompt") != "" {
		t.Fatalf("a first sign-in asked for prompt=%q, want none", loc.Query().Get("prompt"))
	}

	out := h.do(request{method: http.MethodPost, path: "/api/v1/auth/logout", cookie: login.cookie.Value})
	out.mustStatus(t, http.StatusNoContent, "logout")
	again := cookieNamed(out, oidcReauthCookie)
	if again == nil || again.MaxAge <= 0 || !again.HttpOnly || again.Path != oidcCookiePath {
		t.Fatalf("sign-out left no reauthentication marker: %+v", again)
	}

	start := h.do(request{method: http.MethodGet, path: "/api/v1/auth/oidc/start",
		headers: map[string]string{"Cookie": oidcReauthCookie + "=1"}})
	loc, err := url.Parse(start.header.Get("Location"))
	if err != nil || loc.Query().Get("prompt") != "login" {
		t.Fatalf("after a sign-out the provider was sent %q, want prompt=login", start.header.Get("Location"))
	}
	if spent := cookieNamed(start, oidcReauthCookie); spent == nil || spent.MaxAge >= 0 {
		t.Fatalf("the marker was not spent by the start that used it: %+v", spent)
	}
}

// A controller with no single sign-on has nothing to remember.
func TestSigningOutWithoutSSOLeavesNoReauthenticationMarker(t *testing.T) {
	h := newHarness(t)
	h.user("alice", store.RoleOperator)
	login := h.do(request{method: http.MethodPost, path: "/api/v1/auth/login", body: map[string]any{
		"username": "alice", "password": testPassword,
	}})
	out := h.do(request{method: http.MethodPost, path: "/api/v1/auth/logout", cookie: login.cookie.Value})
	if c := cookieNamed(out, oidcReauthCookie); c != nil {
		t.Fatalf("sign-out set %+v on a controller with no single sign-on", c)
	}
}
