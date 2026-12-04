package oidc

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	jose "github.com/go-jose/go-jose/v4"
)

const defaultKeySetRefreshCooldown = 30 * time.Second

// KeySet verifies signatures with keys loaded from a JWKS endpoint.
type KeySet struct {
	URL    string
	Client *http.Client

	mu              sync.RWMutex
	keys            jose.JSONWebKeySet
	lastAttempt     time.Time
	refreshing      chan struct{}
	refreshErr      error
	refreshCooldown time.Duration
}

// JWTHeader contains the protected header values used during verification.
type JWTHeader struct {
	Type string
}

// Verify verifies a compact JWS using the cached provider keys. It reloads the
// JWKS once when the current keys do not verify the signature. Reloads are
// coalesced and throttled so an unknown key cannot force one in-flight request
// per call.
func (k *KeySet) Verify(ctx context.Context, raw string, algorithms []string) ([]byte, JWTHeader, error) {
	allowed := make([]jose.SignatureAlgorithm, len(algorithms))
	for index, algorithm := range algorithms {
		allowed[index] = jose.SignatureAlgorithm(algorithm)
	}
	signed, err := jose.ParseSignedCompact(raw, allowed)
	if err != nil {
		return nil, JWTHeader{}, err
	}
	signedHeader := signed.Signatures[0].Header
	typeValue, _ := signedHeader.ExtraHeaders[jose.HeaderType].(string)
	header := JWTHeader{Type: typeValue}

	k.mu.RLock()
	keys := k.keys
	k.mu.RUnlock()
	if payload, ok := verifyWithKeys(signed, keys); ok {
		return payload, header, nil
	}
	if err := k.refresh(ctx); err != nil {
		return nil, JWTHeader{}, err
	}
	k.mu.RLock()
	keys = k.keys
	k.mu.RUnlock()
	if payload, ok := verifyWithKeys(signed, keys); ok {
		k.acceptRefreshedKeys()
		return payload, header, nil
	}
	return nil, JWTHeader{}, fmt.Errorf("oidc: JWT signature is invalid")
}

func (k *KeySet) refresh(ctx context.Context) error {
	k.mu.Lock()
	if done := k.refreshing; done != nil {
		k.mu.Unlock()
		select {
		case <-done:
			k.mu.RLock()
			err := k.refreshErr
			k.mu.RUnlock()
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	cooldown := k.refreshCooldown
	if cooldown <= 0 {
		cooldown = defaultKeySetRefreshCooldown
	}
	if !k.lastAttempt.IsZero() && time.Since(k.lastAttempt) < cooldown {
		k.mu.Unlock()
		return fmt.Errorf("oidc: JWKS refresh is throttled")
	}
	k.lastAttempt = time.Now()
	done := make(chan struct{})
	k.refreshing = done
	client := k.Client
	url := k.URL
	k.mu.Unlock()

	keys, err := fetchKeys(ctx, client, url)

	k.mu.Lock()
	if err == nil {
		k.keys = keys
	}
	k.refreshErr = err
	k.refreshing = nil
	close(done)
	k.mu.Unlock()
	return err
}

// acceptRefreshedKeys lets a later key rotation refresh again immediately after
// a token signed by the newly loaded key verifies successfully.
func (k *KeySet) acceptRefreshedKeys() {
	k.mu.Lock()
	k.lastAttempt = time.Time{}
	k.mu.Unlock()
}

func fetchKeys(ctx context.Context, client *http.Client, url string) (jose.JSONWebKeySet, error) {
	if client == nil {
		client = http.DefaultClient
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return jose.JSONWebKeySet{}, err
	}
	response, err := client.Do(request)
	if err != nil {
		return jose.JSONWebKeySet{}, err
	}
	var keys jose.JSONWebKeySet
	if err := DecodeEndpointResponse(response, &keys); err != nil {
		return jose.JSONWebKeySet{}, err
	}
	return keys, nil
}

func verifyWithKeys(signed *jose.JSONWebSignature, set jose.JSONWebKeySet) ([]byte, bool) {
	kid := signed.Signatures[0].Header.KeyID
	keys := set.Keys
	if kid != "" {
		keys = set.Key(kid)
	}
	for _, key := range keys {
		payload, err := signed.Verify(key.Key)
		if err != nil {
			continue
		}
		return payload, true
	}
	return nil, false
}
