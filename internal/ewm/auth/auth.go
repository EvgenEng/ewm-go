// Package auth registers accounts and issues and checks the tokens that prove
// who is calling the main service.
//
// Passwords are kept only as bcrypt hashes. A token is a JWT signed with a
// shared secret (HS256) that carries the user's ID and role and expires after
// a fixed time; it cannot be revoked before that.
package auth

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/user"
)

// Role says what an account may do.
type Role string

// The roles.
const (
	RoleUser  Role = "USER"
	RoleAdmin Role = "ADMIN"
)

// Limits of passwords and secrets.
const (
	minPasswordLen = 8
	maxPasswordLen = 72 // bcrypt reads no more than this many bytes
	minSecretLen   = 32
	issuer         = "ewm-main-service"
)

// Account is a user together with what is needed to let them in.
type Account struct {
	User user.User
	Role Role
	Hash string
}

// Store persists accounts.
type Store interface {
	// Add saves the user with a password hash and a role and returns the user
	// with its ID. It reports a conflict if the email is already registered.
	Add(ctx context.Context, u user.User, hash string, role Role) (user.User, error)
	// FindByEmail returns the account with the email, ignoring letter case, or
	// a not-found error. Users that were created without a password have an
	// empty hash.
	FindByEmail(ctx context.Context, email string) (Account, error)
}

// Claims is what a valid token says about its holder.
type Claims struct {
	UserID int64
	Role   Role
}

// Token is what a successful login returns.
type Token struct {
	Value   string
	Expires time.Time
	User    user.User
	Role    Role
}

// Service implements registration, login and the check of tokens.
type Service struct {
	store  Store
	secret []byte
	ttl    time.Duration
	cost   int
	now    func() time.Time
	// decoy is compared with when the email is unknown, so that a login takes
	// about the same time whether or not the account exists.
	decoy []byte
}

// Option changes a Service.
type Option func(*Service)

// WithClock replaces the clock; for tests.
func WithClock(now func() time.Time) Option { return func(s *Service) { s.now = now } }

// WithCost sets the bcrypt cost; for tests, which cannot wait for the default.
func WithCost(cost int) Option { return func(s *Service) { s.cost = cost } }

// NewService returns a Service whose tokens are signed with secret and live
// for ttl.
func NewService(store Store, secret []byte, ttl time.Duration, opts ...Option) (*Service, error) {
	if len(secret) < minSecretLen {
		return nil, fmt.Errorf("the secret must be at least %d bytes long", minSecretLen)
	}
	if ttl <= 0 {
		return nil, errors.New("the token lifetime must be positive")
	}
	s := &Service{store: store, secret: secret, ttl: ttl, cost: bcrypt.DefaultCost, now: time.Now}
	for _, opt := range opts {
		opt(s)
	}
	decoy, err := bcrypt.GenerateFromPassword([]byte("decoy"), s.cost)
	if err != nil {
		return nil, fmt.Errorf("prepare decoy hash: %w", err)
	}
	s.decoy = decoy
	return s, nil
}

func checkPassword(password string) error {
	if utf8.RuneCountInString(password) < minPasswordLen || len(password) > maxPasswordLen {
		return apperr.New(apperr.Invalid, "password: must be between %d characters and %d bytes", minPasswordLen, maxPasswordLen)
	}
	return nil
}

// Register creates a user with a password. The role is always USER.
func (s *Service) Register(ctx context.Context, name, email, password string) (user.User, error) {
	return s.add(ctx, name, email, password, RoleUser)
}

// EnsureAdmin creates an administrator with the email unless that address is
// already registered, in which case nothing is changed.
func (s *Service) EnsureAdmin(ctx context.Context, email, password string) error {
	_, err := s.add(ctx, "Administrator", email, password, RoleAdmin)
	if kind, ok := apperr.KindOf(err); ok && kind == apperr.Conflict {
		return nil
	}
	return err
}

func (s *Service) add(ctx context.Context, name, email, password string, role Role) (user.User, error) {
	u, err := user.New(name, email)
	if err != nil {
		return user.User{}, err
	}
	if err := checkPassword(password); err != nil {
		return user.User{}, err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), s.cost)
	if err != nil {
		return user.User{}, fmt.Errorf("hash password: %w", err)
	}
	saved, err := s.store.Add(ctx, u, string(hash), role)
	if err != nil {
		return user.User{}, fmt.Errorf("register: %w", err)
	}
	return saved, nil
}

// errBadLogin is the same for an unknown email, a wrong password and an
// account without a password, so that it does not tell which addresses exist.
func errBadLogin() error {
	return apperr.New(apperr.Unauthorized, "invalid email or password")
}

// Login checks the password and issues a token.
func (s *Service) Login(ctx context.Context, email, password string) (Token, error) {
	acc, err := s.store.FindByEmail(ctx, email)
	if err != nil {
		if kind, ok := apperr.KindOf(err); ok && kind == apperr.NotFound {
			_ = bcrypt.CompareHashAndPassword(s.decoy, []byte(password))
			return Token{}, errBadLogin()
		}
		return Token{}, fmt.Errorf("login: %w", err)
	}
	hash := []byte(acc.Hash)
	if acc.Hash == "" {
		hash = s.decoy
	}
	if err := bcrypt.CompareHashAndPassword(hash, []byte(password)); err != nil || acc.Hash == "" {
		return Token{}, errBadLogin()
	}

	now := s.now()
	exp := now.Add(s.ttl)
	claims := jwtClaims{
		Role: acc.Role,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    issuer,
			Subject:   strconv.FormatInt(acc.User.ID, 10),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(exp),
		},
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(s.secret)
	if err != nil {
		return Token{}, fmt.Errorf("sign token: %w", err)
	}
	return Token{Value: signed, Expires: exp, User: acc.User, Role: acc.Role}, nil
}

type jwtClaims struct {
	Role Role `json:"role"`
	jwt.RegisteredClaims
}

// Verify checks the signature, the issuer and the expiry of a token.
func (s *Service) Verify(token string) (Claims, error) {
	var c jwtClaims
	_, err := jwt.ParseWithClaims(token, &c, func(*jwt.Token) (any, error) { return s.secret, nil },
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(issuer),
		jwt.WithExpirationRequired(),
		jwt.WithTimeFunc(s.now),
	)
	if err != nil {
		if errors.Is(err, jwt.ErrTokenExpired) {
			return Claims{}, apperr.New(apperr.Unauthorized, "the token has expired")
		}
		return Claims{}, apperr.New(apperr.Unauthorized, "the token is not valid")
	}
	id, err := strconv.ParseInt(c.Subject, 10, 64)
	if err != nil || id < 1 || (c.Role != RoleUser && c.Role != RoleAdmin) {
		return Claims{}, apperr.New(apperr.Unauthorized, "the token is not valid")
	}
	return Claims{UserID: id, Role: c.Role}, nil
}
