package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func testAPI(t *testing.T) api {
	t.Helper()
	signIn, err := newAuth(nil, strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	return api{auth: signIn, hub: newHub()}
}

func call(a api, method, path, token string) int {
	request := httptest.NewRequest(method, path, strings.NewReader("{}"))
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	recorder := httptest.NewRecorder()
	a.routes().ServeHTTP(recorder, request)
	return recorder.Code
}

var protected = []struct{ method, path string }{
	{"GET", "/api/live"},
	{"GET", "/api/activity"},
	{"GET", "/api/overview"},
	{"GET", "/api/cases"},
	{"GET", "/api/cases/abc"},
	{"POST", "/api/cases/abc/resolve"},
	{"GET", "/api/rules"},
	{"PUT", "/api/rules/velocity"},
	{"POST", "/api/rules/velocity/what-if"},
	{"POST", "/api/demo/card_testing"},
}

func TestEveryRouteNeedsAValidToken(t *testing.T) {
	a := testAPI(t)
	analyst := user{"analyst", "analyst"}
	expired, _ := a.auth.token(analyst, time.Now().Add(-sessionTime-time.Minute))
	good, _ := a.auth.token(analyst, time.Now())
	other := testAPI(t)
	other.auth.secret = []byte(strings.Repeat("x", 32))
	foreign, _ := other.auth.token(user{"admin", "admin"}, time.Now())
	unsigned, _ := jwt.NewWithClaims(jwt.SigningMethodNone, claims{Role: "admin", RegisteredClaims: jwt.RegisteredClaims{
		Issuer: issuer, Subject: "admin", ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))}}).
		SignedString(jwt.UnsafeAllowNoneSignatureType)
	parts := strings.Split(good, ".")
	forged := parts[0] + "." + strings.Split(foreign, ".")[1] + "." + parts[2]

	for _, route := range protected {
		for name, token := range map[string]string{
			"none": "", "garbage": "abc", "expired": expired, "other key": foreign, "unsigned": unsigned, "edited": forged,
		} {
			if got := call(a, route.method, route.path, token); got != http.StatusUnauthorized {
				t.Errorf("%s %s with %s token: %d", route.method, route.path, name, got)
			}
		}
	}
}

func TestOnlyAnAdminChangesRules(t *testing.T) {
	a := testAPI(t)
	token, _ := a.auth.token(user{"analyst", "analyst"}, time.Now())
	if got := call(a, "PUT", "/api/rules/velocity", token); got != http.StatusForbidden {
		t.Fatalf("an analyst changing a rule got %d", got)
	}
}

func TestAShortSecretIsRefused(t *testing.T) {
	if _, err := newAuth(nil, "secret"); err == nil {
		t.Fatal("accepted a guessable secret")
	}
}

func TestASlowViewerIsDroppedAndOthersKeepUp(t *testing.T) {
	h := newHub()
	slow, fast := h.join(), h.join()
	for range 200 {
		h.send([]byte("x"))
		<-fast
	}
	drained := 0
	for range slow {
		drained++
	}
	if drained != cap(slow) {
		t.Fatalf("slow viewer read %d", drained)
	}
	h.leave(slow) // leaving twice must be safe
	h.leave(fast)
}
