package oidc

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
)

func TestKeySetReloadsRotatedKey(t *testing.T) {
	oldKey := NewSigningKey(t, "old")
	newKey := NewSigningKey(t, "new")
	keys := jose.JSONWebKeySet{
		Keys: []jose.JSONWebKey{oldKey.Public()},
	}
	var requests atomic.Int32
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/.well-known/openid-configuration":
			WriteProviderMetadata(t, response, server.URL)
		case "/jwks":
			requests.Add(1)
			_ = json.NewEncoder(response).Encode(keys)
		default:
			http.NotFound(response, request)
		}
	}))
	defer server.Close()

	client := NewTestClient(t, server, ClientOptions{
		Authentication: ClientAuthentication{ClientID: "apps"},
	})
	claims := IDTokenClaims{JWTClaims: JWTClaims{
		Issuer: server.URL, Subject: "user-1", Audience: Audience{"apps"},
		Expiry: NewUnixTime(time.Now().Add(time.Hour)), IssuedAt: NewUnixTime(time.Now()),
	}}
	if _, err := client.VerifyIDToken(context.Background(), SignJWT(t, oldKey, "JWT", claims), IDTokenChecks{}); err != nil {
		t.Fatal(err)
	}
	keys = jose.JSONWebKeySet{
		Keys: []jose.JSONWebKey{newKey.Public()},
	}
	if _, err := client.VerifyIDToken(context.Background(), SignJWT(t, newKey, "JWT", claims), IDTokenChecks{}); err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 2 {
		t.Fatalf("JWKS requests = %d", requests.Load())
	}
}

func TestKeySetThrottlesUnknownKeyRefresh(t *testing.T) {
	knownKey := NewSigningKey(t, "known")
	unknownKey := NewSigningKey(t, "unknown")
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		requests.Add(1)
		_ = json.NewEncoder(response).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{knownKey.Public()}})
	}))
	defer server.Close()
	keys := &KeySet{URL: server.URL, Client: server.Client()}
	raw := SignJWT(t, unknownKey, "JWT", IDTokenClaims{JWTClaims: JWTClaims{
		Issuer: "test", Subject: "user-1", Audience: Audience{"apps"},
		Expiry: NewUnixTime(time.Now().Add(time.Hour)), IssuedAt: NewUnixTime(time.Now()),
	}})
	for range 10 {
		if _, _, err := keys.Verify(context.Background(), raw, []string{"RS256"}); err == nil {
			t.Fatal("unknown key verified")
		}
	}
	if requests.Load() != 1 {
		t.Fatalf("JWKS requests = %d, want 1", requests.Load())
	}
}

func TestKeySetCoalescesConcurrentRefreshes(t *testing.T) {
	knownKey := NewSigningKey(t, "known")
	unknownKey := NewSigningKey(t, "unknown")
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		requests.Add(1)
		time.Sleep(20 * time.Millisecond)
		_ = json.NewEncoder(response).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{knownKey.Public()}})
	}))
	defer server.Close()
	keys := &KeySet{URL: server.URL, Client: server.Client()}
	raw := SignJWT(t, unknownKey, "JWT", IDTokenClaims{JWTClaims: JWTClaims{
		Issuer: "test", Subject: "user-1", Audience: Audience{"apps"},
		Expiry: NewUnixTime(time.Now().Add(time.Hour)), IssuedAt: NewUnixTime(time.Now()),
	}})
	var wait sync.WaitGroup
	for range 16 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			_, _, _ = keys.Verify(context.Background(), raw, []string{"RS256"})
		}()
	}
	wait.Wait()
	if requests.Load() != 1 {
		t.Fatalf("JWKS requests = %d, want 1", requests.Load())
	}
}

func TestKeySetKeepsKeysAfterRefreshFailure(t *testing.T) {
	knownKey := NewSigningKey(t, "known")
	unknownKey := NewSigningKey(t, "unknown")
	var fail atomic.Bool
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		requests.Add(1)
		if fail.Load() {
			http.Error(response, "unavailable", http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(response).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{knownKey.Public()}})
	}))
	defer server.Close()
	keys := &KeySet{URL: server.URL, Client: server.Client()}
	claims := IDTokenClaims{JWTClaims: JWTClaims{
		Issuer: "test", Subject: "user-1", Audience: Audience{"apps"},
		Expiry: NewUnixTime(time.Now().Add(time.Hour)), IssuedAt: NewUnixTime(time.Now()),
	}}
	known := SignJWT(t, knownKey, "JWT", claims)
	if _, _, err := keys.Verify(context.Background(), known, []string{"RS256"}); err != nil {
		t.Fatal(err)
	}
	fail.Store(true)
	unknown := SignJWT(t, unknownKey, "JWT", claims)
	if _, _, err := keys.Verify(context.Background(), unknown, []string{"RS256"}); err == nil {
		t.Fatal("unknown key verified")
	}
	if _, _, err := keys.Verify(context.Background(), known, []string{"RS256"}); err != nil {
		t.Fatalf("cached key lost after refresh failure: %v", err)
	}
	if requests.Load() != 2 {
		t.Fatalf("JWKS requests = %d, want 2", requests.Load())
	}
}
