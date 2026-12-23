package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/api"
	"github.com/EvgenEng/ewm-go/internal/ewm/auth"
	"github.com/EvgenEng/ewm-go/internal/ewm/user"
	"github.com/EvgenEng/ewm-go/internal/openapitest"
)

// fakeAuth knows three tokens: "admin", "user7" (the user 7) and "expired".
type fakeAuth struct {
	registered              user.User
	password, loginPassword string
	err                     error
}

func (f *fakeAuth) Register(_ context.Context, name, email, password string) (user.User, error) {
	f.password = password
	f.registered = user.User{ID: 11, Name: name, Email: email}
	return f.registered, f.err
}

func (f *fakeAuth) Login(_ context.Context, email, password string) (auth.Token, error) {
	f.loginPassword = password
	if f.err != nil {
		return auth.Token{}, f.err
	}
	return auth.Token{
		Value: "user7", Expires: time.Date(2027, 1, 10, 13, 0, 0, 0, time.UTC),
		User: user.User{ID: 7, Name: "Иван", Email: email}, Role: auth.RoleUser,
	}, nil
}

func (f *fakeAuth) Verify(token string) (auth.Claims, error) {
	switch token {
	case "admin":
		return auth.Claims{UserID: 1, Role: auth.RoleAdmin}, nil
	case "user7":
		return auth.Claims{UserID: 7, Role: auth.RoleUser}, nil
	case "expired":
		return auth.Claims{}, apperr.New(apperr.Unauthorized, "the token has expired")
	}
	return auth.Claims{}, apperr.New(apperr.Unauthorized, "the token is not valid")
}

// concrete turns "GET /users/{userId}/events/{eventId}" into a method and a
// path in which the user is 7 and every other parameter is 1.
func concrete(pattern string) (method, path string) {
	method, path, _ = strings.Cut(pattern, " ")
	path = strings.ReplaceAll(path, "{userId}", "7")
	for {
		i := strings.IndexByte(path, '{')
		if i < 0 {
			return method, path
		}
		j := strings.IndexByte(path, '}')
		path = path[:i] + "1" + path[j+1:]
	}
}

// Who may call what is stated here from the outside, by the place of a route
// in the URL, not by reusing the rule of the code under test.
func TestEveryRouteIsGuarded(t *testing.T) {
	f := newFixture(t, fakePinger{}, api.WithAuth(&fakeAuth{}))
	for _, pattern := range api.Patterns() {
		method, path := concrete(pattern)
		_, urlPath, _ := strings.Cut(pattern, " ")
		isAdmin := strings.HasPrefix(urlPath, "/admin/")
		isOwner := strings.HasPrefix(urlPath, "/users/{userId}")
		other := strings.Replace(path, "/users/7", "/users/8", 1)

		status := func(token, p string) int {
			return f.doAs(t, token, method, p, "").StatusCode
		}
		refused := func(code int) bool { return code == http.StatusUnauthorized || code == http.StatusForbidden }

		switch {
		case isAdmin:
			expect(t, pattern, "no token", status("", path), http.StatusUnauthorized)
			expect(t, pattern, "a bad token", status("nonsense", path), http.StatusUnauthorized)
			expect(t, pattern, "an expired token", status("expired", path), http.StatusUnauthorized)
			expect(t, pattern, "a user's token", status("user7", path), http.StatusForbidden)
			if refused(status("admin", path)) {
				t.Errorf("%s: the administrator was refused", pattern)
			}
		case isOwner:
			expect(t, pattern, "no token", status("", path), http.StatusUnauthorized)
			expect(t, pattern, "an expired token", status("expired", path), http.StatusUnauthorized)
			expect(t, pattern, "another user", status("user7", other), http.StatusForbidden)
			if refused(status("user7", path)) {
				t.Errorf("%s: the owner was refused", pattern)
			}
			if refused(status("admin", other)) {
				t.Errorf("%s: the administrator was refused", pattern)
			}
		default:
			if refused(status("", path)) {
				t.Errorf("%s is public but refused a call without a token", pattern)
			}
			if refused(status("nonsense", path)) {
				t.Errorf("%s is public but looked at a bad token", pattern)
			}
		}
	}
}

func expect(t *testing.T, pattern, what string, got, want int) {
	t.Helper()
	if got != want {
		t.Errorf("%s with %s = %d, want %d", pattern, what, got, want)
	}
}

func TestAuthorizationHeaderForms(t *testing.T) {
	f := newFixture(t, fakePinger{}, api.WithAuth(&fakeAuth{}))
	for header, want := range map[string]int{
		"Bearer admin":  http.StatusOK,
		"bearer admin":  http.StatusOK,
		"BEARER  admin": http.StatusOK,
		"Basic admin":   http.StatusUnauthorized,
		"admin":         http.StatusUnauthorized,
		"Bearer":        http.StatusUnauthorized,
		"Bearer ":       http.StatusUnauthorized,
	} {
		req, _ := http.NewRequest(http.MethodGet, f.srv.URL+"/admin/users", nil)
		req.Header.Set("Authorization", header)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("Authorization %q = %d, want %d", header, resp.StatusCode, want)
		}
		if want == http.StatusUnauthorized && !strings.HasPrefix(resp.Header.Get("WWW-Authenticate"), "Bearer") {
			t.Errorf("Authorization %q: a 401 without WWW-Authenticate", header)
		}
	}
}

func TestNothingIsGuardedWhileAuthIsOff(t *testing.T) {
	f := newFixture(t, fakePinger{})
	for _, path := range []string{"/admin/users", "/users/7/events"} {
		if code := f.do(t, http.MethodGet, path, "").StatusCode; code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", path, code)
		}
	}
	for _, path := range []string{"/auth/login", "/auth/register"} {
		resp := f.do(t, http.MethodPost, path, `{"email":"a@example.com","password":"x"}`)
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("POST %s = %d, want 404 while authentication is off", path, resp.StatusCode)
		}
	}
	if code := f.do(t, http.MethodPost, "/admin/users", `{"name":"Иван","email":"i@example.com","password":"secret password"}`).StatusCode; code != http.StatusBadRequest {
		t.Errorf("a password with authentication off = %d, want 400", code)
	}
}

func TestRegisterAndLogin(t *testing.T) {
	fa := &fakeAuth{}
	f := newFixture(t, fakePinger{}, api.WithAuth(fa))

	resp := f.do(t, http.MethodPost, "/auth/register", `{"name":"Иван Петров","email":"ivan@example.com","password":"correct horse"}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("register = %d, want 201", resp.StatusCode)
	}
	got := decode[map[string]any](t, resp)
	if got["email"] != "ivan@example.com" || got["id"] != float64(11) {
		t.Errorf("register body = %v", got)
	}
	if _, leaked := got["password"]; leaked || fa.password != "correct horse" {
		t.Errorf("the password must reach the service and never come back: %v, %q", got, fa.password)
	}

	resp = f.do(t, http.MethodPost, "/auth/login", `{"email":"ivan@example.com","password":"correct horse"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login = %d, want 200", resp.StatusCode)
	}
	tok := decode[map[string]any](t, resp)
	user, _ := tok["user"].(map[string]any)
	if tok["token"] != "user7" || tok["tokenType"] != "Bearer" || tok["expiresAt"] != "2027-01-10 13:00:00" ||
		tok["role"] != "USER" || user["id"] != float64(7) {
		t.Errorf("login body = %v", tok)
	}

	fa.err = apperr.New(apperr.Unauthorized, "invalid email or password")
	if code := f.do(t, http.MethodPost, "/auth/login", `{"email":"ivan@example.com","password":"nope"}`).StatusCode; code != http.StatusUnauthorized {
		t.Errorf("a failed login = %d, want 401", code)
	}
	fa.err = nil
	for _, body := range []string{`{`, `{"email":"a@example.com","extra":1}`, ``} {
		if code := f.do(t, http.MethodPost, "/auth/login", body).StatusCode; code != http.StatusBadRequest {
			t.Errorf("login with %q = %d, want 400", body, code)
		}
	}
}

func TestAdminCreatesAUserWithAPassword(t *testing.T) {
	fa := &fakeAuth{}
	f := newFixture(t, fakePinger{}, api.WithAuth(fa))

	resp := f.doAs(t, "admin", http.MethodPost, "/admin/users", `{"name":"Иван Петров","email":"ivan@example.com","password":"correct horse"}`)
	if resp.StatusCode != http.StatusCreated || fa.password != "correct horse" {
		t.Errorf("with a password: %d, password %q", resp.StatusCode, fa.password)
	}
	fa.password = ""
	resp = f.doAs(t, "admin", http.MethodPost, "/admin/users", `{"name":"Иван Петров","email":"ivan@example.com"}`)
	if resp.StatusCode != http.StatusCreated || fa.password != "" || f.users.created[1] != "ivan@example.com" {
		t.Errorf("without a password: %d, auth saw %q, users saw %v", resp.StatusCode, fa.password, f.users.created)
	}
}

// The document must say what the code does: an operation asks for a token
// exactly when the router refuses a call without one, and then it documents
// both refusals.
func TestOpenAPISecurityMatchesTheGuard(t *testing.T) {
	contract := openapitest.Load(t, api.OpenAPI())
	f := newFixture(t, fakePinger{}, api.WithAuth(&fakeAuth{}))
	for _, pattern := range api.Patterns() {
		method, path := concrete(pattern)
		resp := f.doAs(t, "", method, path, "")
		_ = resp.Body.Close()
		guarded := resp.StatusCode == http.StatusUnauthorized

		if got := contract.RequiresAuth(t, pattern); got != guarded && pattern != "POST /auth/login" {
			t.Errorf("%s: the document says security = %v, the router says %v", pattern, got, guarded)
		}
		for _, code := range []int{http.StatusUnauthorized, http.StatusForbidden} {
			if guarded && !contract.HasResponse(t, pattern, code) {
				t.Errorf("%s: the response %d is not documented", pattern, code)
			}
		}
	}
}
