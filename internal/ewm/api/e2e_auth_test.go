package api_test

import (
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"

	"github.com/EvgenEng/ewm-go/internal/ewm/api"
	"github.com/EvgenEng/ewm-go/internal/ewm/auth"
	"github.com/EvgenEng/ewm-go/internal/ewm/postgres"
)

const (
	e2eSecret   = "0123456789abcdef0123456789abcdef"
	adminEmail  = "admin@example.com"
	adminSecret = "admin password 1"
)

// newE2EAuth is the end-to-end fixture with authentication on, a real user
// table behind it and an administrator that exists from the start.
func newE2EAuth(t *testing.T) *fixture {
	t.Helper()
	return newE2EWith(t, func(pool *pgxpool.Pool) api.Option {
		svc, err := auth.NewService(postgres.NewAuthStore(pool), []byte(e2eSecret), time.Hour, auth.WithCost(bcrypt.MinCost))
		if err != nil {
			t.Fatal(err)
		}
		if err := svc.EnsureAdmin(t.Context(), adminEmail, adminSecret); err != nil {
			t.Fatal(err)
		}
		return api.WithAuth(svc)
	})
}

// login returns the token of the user, failing the test if the login is refused.
func (f *fixture) login(t *testing.T, email, password string) string {
	t.Helper()
	got := f.expect(t, http.StatusOK, http.MethodPost, "/auth/login", `{"email":"`+email+`","password":"`+password+`"}`)
	token, _ := got["token"].(string)
	if token == "" || got["tokenType"] != "Bearer" {
		t.Fatalf("login = %v", got)
	}
	return token
}

func (f *fixture) expectAs(t *testing.T, token string, want int, method, path, body string) map[string]any {
	t.Helper()
	resp := f.doAs(t, token, method, path, body)
	if resp.StatusCode != want {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("%s %s = %d, want %d: %s", method, path, resp.StatusCode, want, raw)
	}
	return decode[map[string]any](t, resp)
}

func (f *fixture) status(t *testing.T, token, method, path, body string) int {
	t.Helper()
	resp := f.doAs(t, token, method, path, body)
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

func TestEndToEndAuthentication(t *testing.T) {
	f := newE2EAuth(t)

	// The administrator from the settings can log in and works everywhere.
	admin := f.login(t, adminEmail, adminSecret)
	if got := f.status(t, admin, http.MethodGet, "/admin/users", ""); got != http.StatusOK {
		t.Fatalf("admin lists users: %d", got)
	}

	// Anyone may register, and the new user is an ordinary one.
	reg := f.expect(t, http.StatusCreated, http.MethodPost, "/auth/register",
		`{"name":"Иван Петров","email":"ivan@example.com","password":"ivan password 1"}`)
	ivan := idOf(t, reg)
	if _, leaked := reg["password"]; leaked {
		t.Errorf("the response gives the password back: %v", reg)
	}
	f.expect(t, http.StatusConflict, http.MethodPost, "/auth/register",
		`{"name":"Другой","email":"IVAN@example.com","password":"other password 1"}`)
	f.expect(t, http.StatusBadRequest, http.MethodPost, "/auth/register",
		`{"name":"Анна","email":"anna@example.com","password":"short"}`)

	// The administrator can add a user with a password as well.
	f.expect(t, http.StatusUnauthorized, http.MethodPost, "/admin/users", `{"name":"Анна","email":"anna@example.com"}`)
	created := f.expectAs(t, admin, http.StatusCreated, http.MethodPost, "/admin/users",
		`{"name":"Анна","email":"anna@example.com","password":"anna password 1"}`)
	anna := idOf(t, created)

	// Wrong credentials look the same whatever is wrong.
	for _, body := range []string{
		`{"email":"ivan@example.com","password":"wrong password"}`,
		`{"email":"nobody@example.com","password":"ivan password 1"}`,
	} {
		f.expect(t, http.StatusUnauthorized, http.MethodPost, "/auth/login", body)
	}

	userToken := f.login(t, "Ivan@Example.com", "ivan password 1")
	own := "/users/" + strconv.FormatInt(ivan, 10) + "/events"
	other := "/users/" + strconv.FormatInt(anna, 10) + "/events"

	for _, tc := range []struct {
		name, token, method, path, body string
		want                            int
	}{
		{"public without a token", "", http.MethodGet, "/categories", "", http.StatusOK},
		{"public with garbage", "garbage", http.MethodGet, "/categories", "", http.StatusOK},
		{"own area without a token", "", http.MethodGet, own, "", http.StatusUnauthorized},
		{"own area with garbage", "garbage", http.MethodGet, own, "", http.StatusUnauthorized},
		{"own area", userToken, http.MethodGet, own, "", http.StatusOK},
		{"another user's area", userToken, http.MethodGet, other, "", http.StatusForbidden},
		{"the administrator in a user's area", admin, http.MethodGet, other, "", http.StatusOK},
		{"admin area as a user", userToken, http.MethodGet, "/admin/users", "", http.StatusForbidden},
		{"admin area without a token", "", http.MethodGet, "/admin/users", "", http.StatusUnauthorized},
		{"admin creates a category", admin, http.MethodPost, "/admin/categories", `{"name":"Концерты"}`, http.StatusCreated},
		{"user creates a category", userToken, http.MethodPost, "/admin/categories", `{"name":"Выставки"}`, http.StatusForbidden},
	} {
		if got := f.status(t, tc.token, tc.method, tc.path, tc.body); got != tc.want {
			t.Errorf("%s: %s %s = %d, want %d", tc.name, tc.method, tc.path, got, tc.want)
		}
	}

	// A refusal explains itself in the usual error body and in the header.
	resp := f.doAs(t, "", http.MethodGet, own, "")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized || !strings.HasPrefix(resp.Header.Get("WWW-Authenticate"), "Bearer") {
		t.Errorf("401 = %d, WWW-Authenticate = %q", resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
	}
}

// A user that was created without a password cannot log in at all.
func TestEndToEndUserWithoutPassword(t *testing.T) {
	f := newE2EAuth(t)
	admin := f.login(t, adminEmail, adminSecret)
	f.expectAs(t, admin, http.StatusCreated, http.MethodPost, "/admin/users", `{"name":"Анна","email":"anna@example.com"}`)
	for _, password := range []string{"", "anything at all"} {
		f.expect(t, http.StatusUnauthorized, http.MethodPost, "/auth/login", `{"email":"anna@example.com","password":"`+password+`"}`)
	}
}

// Without the option the service stays as open as it was.
func TestEndToEndAuthenticationOff(t *testing.T) {
	f := newE2E(t)
	f.expect(t, http.StatusNotFound, http.MethodPost, "/auth/login", `{"email":"a@example.com","password":"password 1"}`)
	f.expect(t, http.StatusNotFound, http.MethodPost, "/auth/register", `{"name":"Анна","email":"anna@example.com","password":"password 1"}`)
	if got := f.status(t, "", http.MethodGet, "/admin/users", ""); got != http.StatusOK {
		t.Errorf("GET /admin/users = %d, want 200", got)
	}
}
