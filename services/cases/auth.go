package main

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

const (
	issuer      = "fraud-cases"
	sessionTime = 8 * time.Hour
)

var errBadCredentials = errors.New("wrong username or password")

type user struct {
	Name string `json:"username"`
	Role string `json:"role"`
}

type claims struct {
	Role string `json:"role"`
	jwt.RegisteredClaims
}

type auth struct {
	pool   *pgxpool.Pool
	secret []byte
	// Compared against when the user does not exist, so both answers take as long.
	decoy []byte
}

func newAuth(pool *pgxpool.Pool, secret string) (auth, error) {
	key := []byte(secret)
	if len(key) == 0 {
		key = make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return auth{}, err
		}
	} else if len(key) < 32 {
		return auth{}, errors.New("JWT_SECRET must be at least 32 bytes")
	}
	decoy, err := bcrypt.GenerateFromPassword([]byte("no such user"), bcrypt.DefaultCost)
	return auth{pool: pool, secret: key, decoy: decoy}, err
}

// seed creates the two demo accounts. Existing ones are left alone.
func (a auth) seed(ctx context.Context, password string) error {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	for _, account := range []user{{"analyst", "analyst"}, {"admin", "admin"}} {
		if _, err := a.pool.Exec(ctx,
			"INSERT INTO analysts (username, password_hash, role) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING",
			account.Name, string(hash), account.Role); err != nil {
			return err
		}
	}
	return nil
}

func (a auth) signIn(ctx context.Context, username, password string) (user, string, error) {
	found := user{Name: username}
	var hash []byte
	err := a.pool.QueryRow(ctx, "SELECT password_hash, role FROM analysts WHERE username = $1", username).
		Scan(&hash, &found.Role)
	if errors.Is(err, pgx.ErrNoRows) {
		_ = bcrypt.CompareHashAndPassword(a.decoy, []byte(password))
		return user{}, "", errBadCredentials
	}
	if err != nil {
		return user{}, "", err
	}
	if bcrypt.CompareHashAndPassword(hash, []byte(password)) != nil {
		return user{}, "", errBadCredentials
	}
	token, err := a.token(found, time.Now())
	return found, token, err
}

func (a auth) token(u user, now time.Time) (string, error) {
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims{
		Role: u.Role,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    issuer,
			Subject:   u.Name,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(sessionTime)),
		},
	}).SignedString(a.secret)
}

func (a auth) verify(token string) (user, error) {
	var parsed claims
	_, err := jwt.ParseWithClaims(token, &parsed, func(*jwt.Token) (any, error) { return a.secret, nil },
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(issuer),
		jwt.WithExpirationRequired())
	if err != nil {
		return user{}, err
	}
	return user{Name: parsed.Subject, Role: parsed.Role}, nil
}

type signedIn func(http.ResponseWriter, *http.Request, user)

// require lets a request through only with a valid token and, when role is given, that role.
func (a auth) require(role string, next signedIn) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		u, err := a.verify(token)
		switch {
		case !found || err != nil:
			writeError(w, http.StatusUnauthorized, "sign in again")
		case role != "" && u.Role != role:
			writeError(w, http.StatusForbidden, "only an "+role+" can do this")
		default:
			next(w, r, u)
		}
	}
}
