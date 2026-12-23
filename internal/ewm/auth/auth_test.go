package auth_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/auth"
	"github.com/EvgenEng/ewm-go/internal/ewm/user"
)

const secret = "0123456789abcdef0123456789abcdef"

type memStore struct {
	accounts map[string]auth.Account
	nextID   int64
}

func newMemStore() *memStore { return &memStore{accounts: map[string]auth.Account{}} }

func (m *memStore) Add(_ context.Context, u user.User, hash string, role auth.Role) (user.User, error) {
	key := user.EmailKey(u.Email)
	if _, ok := m.accounts[key]; ok {
		return user.User{}, apperr.New(apperr.Conflict, "a user with the email %s already exists", u.Email)
	}
	m.nextID++
	u.ID = m.nextID
	m.accounts[key] = auth.Account{User: u, Role: role, Hash: hash}
	return u, nil
}

func (m *memStore) FindByEmail(_ context.Context, email string) (auth.Account, error) {
	acc, ok := m.accounts[user.EmailKey(email)]
	if !ok {
		return auth.Account{}, apperr.New(apperr.NotFound, "no such user")
	}
	return acc, nil
}

type clock struct{ now time.Time }

func (c *clock) Now() time.Time { return c.now }

func newService(t *testing.T) (*auth.Service, *memStore, *clock) {
	t.Helper()
	store := newMemStore()
	clk := &clock{now: time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)}
	svc, err := auth.NewService(store, []byte(secret), time.Hour, auth.WithClock(clk.Now), auth.WithCost(bcrypt.MinCost))
	if err != nil {
		t.Fatal(err)
	}
	return svc, store, clk
}

func wantKind(t *testing.T, err error, want apperr.Kind) {
	t.Helper()
	if kind, ok := apperr.KindOf(err); !ok || kind != want {
		t.Errorf("error = %v, want kind %v", err, want)
	}
}

func TestNewServiceChecksItsSettings(t *testing.T) {
	if _, err := auth.NewService(newMemStore(), []byte("short"), time.Hour); err == nil {
		t.Error("a short secret was accepted")
	}
	if _, err := auth.NewService(newMemStore(), []byte(secret), 0); err == nil {
		t.Error("a zero lifetime was accepted")
	}
}

func TestRegisterStoresOnlyAHash(t *testing.T) {
	svc, store, _ := newService(t)
	u, err := svc.Register(context.Background(), "Иван Петров", "ivan@example.com", "correct horse")
	if err != nil || u.ID == 0 {
		t.Fatalf("Register = %+v, %v", u, err)
	}
	acc := store.accounts["ivan@example.com"]
	if acc.Role != auth.RoleUser {
		t.Errorf("role = %q, want USER", acc.Role)
	}
	if strings.Contains(acc.Hash, "correct horse") || bcrypt.CompareHashAndPassword([]byte(acc.Hash), []byte("correct horse")) != nil {
		t.Errorf("the stored value %q is not a hash of the password", acc.Hash)
	}
}

func TestRegisterRefusesBadInput(t *testing.T) {
	svc, _, _ := newService(t)
	ctx := context.Background()
	for name, tt := range map[string]struct{ name, email, password string }{
		"short password":   {"Иван", "a@example.com", "short"},
		"long password":    {"Иван", "b@example.com", strings.Repeat("x", 73)},
		"bad email":        {"Иван", "not-an-email", "correct horse"},
		"short name":       {"И", "c@example.com", "correct horse"},
		"empty everything": {"", "", ""},
	} {
		_, err := svc.Register(ctx, tt.name, tt.email, tt.password)
		if kind, ok := apperr.KindOf(err); !ok || kind != apperr.Invalid {
			t.Errorf("%s: error = %v, want invalid", name, err)
		}
	}
	if _, err := svc.Register(ctx, "Иван", "dup@example.com", "correct horse"); err != nil {
		t.Fatal(err)
	}
	_, err := svc.Register(ctx, "Другой", "DUP@example.com", "another horse")
	wantKind(t, err, apperr.Conflict)
}

func TestLoginIssuesAVerifiableToken(t *testing.T) {
	svc, _, clk := newService(t)
	ctx := context.Background()
	u, _ := svc.Register(ctx, "Иван Петров", "ivan@example.com", "correct horse")

	tok, err := svc.Login(ctx, "IVAN@example.com", "correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if !tok.Expires.Equal(clk.now.Add(time.Hour)) || tok.User.ID != u.ID || tok.Role != auth.RoleUser {
		t.Errorf("token = %+v", tok)
	}
	claims, err := svc.Verify(tok.Value)
	if err != nil || claims.UserID != u.ID || claims.Role != auth.RoleUser {
		t.Errorf("Verify = %+v, %v", claims, err)
	}
}

func TestLoginFailuresLookTheSame(t *testing.T) {
	svc, store, _ := newService(t)
	ctx := context.Background()
	if _, err := svc.Register(ctx, "Иван", "ivan@example.com", "correct horse"); err != nil {
		t.Fatal(err)
	}
	// a user that an administrator created without a password
	store.accounts["nopass@example.com"] = auth.Account{User: user.User{ID: 50, Name: "Без пароля", Email: "nopass@example.com"}, Role: auth.RoleUser}

	var messages []string
	for name, c := range map[string][2]string{
		"wrong password":   {"ivan@example.com", "wrong horse!"},
		"unknown email":    {"nobody@example.com", "correct horse"},
		"no password set":  {"nopass@example.com", ""},
		"no password, any": {"nopass@example.com", "correct horse"},
	} {
		_, err := svc.Login(ctx, c[0], c[1])
		wantKind(t, err, apperr.Unauthorized)
		if err != nil {
			messages = append(messages, name+": "+err.Error())
		}
	}
	for _, m := range messages[1:] {
		if m[strings.Index(m, ":")+2:] != messages[0][strings.Index(messages[0], ":")+2:] {
			t.Errorf("failures differ: %q and %q", messages[0], m)
		}
	}
}

func TestVerifyRefusesBadTokens(t *testing.T) {
	svc, _, clk := newService(t)
	ctx := context.Background()
	if _, err := svc.Register(ctx, "Иван", "ivan@example.com", "correct horse"); err != nil {
		t.Fatal(err)
	}
	good, _ := svc.Login(ctx, "ivan@example.com", "correct horse")

	sign := func(method jwt.SigningMethod, key any, c jwt.MapClaims) string {
		s, err := jwt.NewWithClaims(method, c).SignedString(key)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	valid := func() jwt.MapClaims {
		return jwt.MapClaims{
			"iss": "ewm-main-service", "sub": "1", "role": "USER",
			"iat": clk.now.Unix(), "exp": clk.now.Add(time.Hour).Unix(),
		}
	}
	with := func(k string, v any) jwt.MapClaims { c := valid(); c[k] = v; return c }
	without := func(k string) jwt.MapClaims { c := valid(); delete(c, k); return c }

	tests := map[string]string{
		"garbage":            "not.a.token",
		"empty":              "",
		"tampered":           good.Value[:len(good.Value)-3] + "AAA",
		"other secret":       sign(jwt.SigningMethodHS256, []byte(strings.Repeat("z", 32)), valid()),
		"alg none":           sign(jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, valid()),
		"other HMAC":         sign(jwt.SigningMethodHS512, []byte(secret), valid()),
		"other issuer":       sign(jwt.SigningMethodHS256, []byte(secret), with("iss", "someone")),
		"no expiry":          sign(jwt.SigningMethodHS256, []byte(secret), without("exp")),
		"no subject":         sign(jwt.SigningMethodHS256, []byte(secret), without("sub")),
		"subject not number": sign(jwt.SigningMethodHS256, []byte(secret), with("sub", "ivan")),
		"unknown role":       sign(jwt.SigningMethodHS256, []byte(secret), with("role", "ROOT")),
		"no role":            sign(jwt.SigningMethodHS256, []byte(secret), without("role")),
	}
	for name, token := range tests {
		_, err := svc.Verify(token)
		if kind, ok := apperr.KindOf(err); !ok || kind != apperr.Unauthorized {
			t.Errorf("%s: error = %v, want unauthorized", name, err)
		}
	}
	// the control: a hand-signed token with the right parts is fine
	if _, err := svc.Verify(sign(jwt.SigningMethodHS256, []byte(secret), valid())); err != nil {
		t.Errorf("a valid token was refused: %v", err)
	}

	clk.now = clk.now.Add(time.Hour + time.Second)
	_, err := svc.Verify(good.Value)
	wantKind(t, err, apperr.Unauthorized)
	if err == nil || !strings.Contains(err.Error(), "expired") {
		t.Errorf("an old token: %v, want it to say so", err)
	}
}

func TestEnsureAdminIsIdempotent(t *testing.T) {
	svc, store, _ := newService(t)
	ctx := context.Background()
	if err := svc.EnsureAdmin(ctx, "root@example.com", "first password"); err != nil {
		t.Fatal(err)
	}
	hash := store.accounts["root@example.com"].Hash
	if err := svc.EnsureAdmin(ctx, "ROOT@example.com", "other password"); err != nil {
		t.Fatalf("the second call = %v", err)
	}
	acc := store.accounts["root@example.com"]
	if acc.Role != auth.RoleAdmin || acc.Hash != hash {
		t.Errorf("the account changed: %+v", acc)
	}
	if err := svc.EnsureAdmin(ctx, "bad", "first password"); err == nil {
		t.Error("an invalid email was accepted")
	}
	tok, err := svc.Login(ctx, "root@example.com", "first password")
	if err != nil || tok.Role != auth.RoleAdmin {
		t.Errorf("admin login = %+v, %v", tok, err)
	}
}
