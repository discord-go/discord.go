package oauth2

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestAuthorizationURL(t *testing.T) {
	client := New(Config{ClientID: "123", RedirectURI: "https://example.test/callback"})
	parsed, err := url.Parse(client.AuthorizationURL([]string{"identify", "guilds"}, "state"))
	if err != nil {
		t.Fatal(err)
	}
	query := parsed.Query()
	if query.Get("client_id") != "123" || query.Get("scope") != "identify guilds" || query.Get("state") != "state" {
		t.Fatalf("authorization query = %v", query)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func newRoundTripClient(transport roundTripFunc) *Client {
	return New(Config{HTTPClient: &http.Client{Transport: transport}})
}

func responseWithJSON(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestPublicKeys(t *testing.T) {
	var got *http.Request
	client := newRoundTripClient(func(req *http.Request) (*http.Response, error) {
		got = req
		return responseWithJSON(http.StatusOK, `{
			"keys": [{
				"kty": "EC",
				"use": "sig",
				"kid": "key-1",
				"n": "modulus",
				"e": "AQAB",
				"alg": "ES256"
			}]
		}`), nil
	})

	keys, err := client.PublicKeys(context.Background())
	if err != nil {
		t.Fatalf("PublicKeys error: %v", err)
	}
	if got == nil {
		t.Fatal("request was not sent")
	}
	if got.Method != http.MethodGet {
		t.Errorf("method = %q, want GET", got.Method)
	}
	if got.URL.String() != "https://discord.com/api/v10/oauth2/keys" {
		t.Errorf("URL = %q, want https://discord.com/api/v10/oauth2/keys", got.URL.String())
	}
	if auth := got.Header.Get("Authorization"); auth != "" {
		t.Errorf("Authorization = %q, want no header", auth)
	}
	if len(keys.Keys) != 1 {
		t.Fatalf("keys = %d, want 1", len(keys.Keys))
	}
	key := keys.Keys[0]
	if key.Kty != "EC" || key.Use != "sig" || key.Kid != "key-1" || key.N != "modulus" || key.E != "AQAB" || key.Alg != "ES256" {
		t.Errorf("key = %+v", key)
	}
}

func TestPublicKeysError(t *testing.T) {
	client := newRoundTripClient(func(req *http.Request) (*http.Response, error) {
		return responseWithJSON(http.StatusBadRequest, `{"message":"invalid request"}`), nil
	})

	if _, err := client.PublicKeys(context.Background()); err == nil || !strings.Contains(err.Error(), "invalid request") {
		t.Fatalf("error = %v, want upstream message", err)
	}
}

func TestUserInfo(t *testing.T) {
	var got *http.Request
	client := newRoundTripClient(func(req *http.Request) (*http.Response, error) {
		got = req
		return responseWithJSON(http.StatusOK, `{
			"sub": "42",
			"email": "user@example.com",
			"email_verified": true,
			"preferred_username": "user",
			"nickname": "Nick",
			"picture": "https://cdn.example/avatar.png",
			"locale": "en-US"
		}`), nil
	})

	info, err := client.UserInfo(context.Background(), "access-token")
	if err != nil {
		t.Fatalf("UserInfo error: %v", err)
	}
	if got == nil {
		t.Fatal("request was not sent")
	}
	if got.Method != http.MethodGet {
		t.Errorf("method = %q, want GET", got.Method)
	}
	if got.URL.String() != "https://discord.com/api/v10/oauth2/userinfo" {
		t.Errorf("URL = %q, want https://discord.com/api/v10/oauth2/userinfo", got.URL.String())
	}
	if auth := got.Header.Get("Authorization"); auth != "Bearer access-token" {
		t.Errorf("Authorization = %q, want Bearer access-token", auth)
	}
	if info.Sub != "42" {
		t.Errorf("sub = %q, want 42", info.Sub)
	}
	if info.Email == nil || *info.Email != "user@example.com" {
		t.Errorf("email = %v, want user@example.com", info.Email)
	}
	if !info.EmailVerified {
		t.Error("email_verified = false, want true")
	}
	if info.PreferredUsername != "user" {
		t.Errorf("preferred_username = %q, want user", info.PreferredUsername)
	}
	if info.Nickname == nil || *info.Nickname != "Nick" {
		t.Errorf("nickname = %v, want Nick", info.Nickname)
	}
	if info.Picture != "https://cdn.example/avatar.png" || info.Locale != "en-US" {
		t.Errorf("picture = %q, locale = %q", info.Picture, info.Locale)
	}
}

func TestUserInfoNullableFields(t *testing.T) {
	client := newRoundTripClient(func(req *http.Request) (*http.Response, error) {
		return responseWithJSON(http.StatusOK, `{"sub":"42","email":null,"nickname":null}`), nil
	})

	info, err := client.UserInfo(context.Background(), "access-token")
	if err != nil {
		t.Fatalf("UserInfo error: %v", err)
	}
	if info.Sub != "42" || info.Email != nil || info.Nickname != nil {
		t.Errorf("userinfo = %+v, want sub 42 with nil email and nickname", info)
	}
}

func TestUserInfoError(t *testing.T) {
	client := newRoundTripClient(func(req *http.Request) (*http.Response, error) {
		return responseWithJSON(http.StatusUnauthorized, `{"message":"401: Unauthorized"}`), nil
	})

	if _, err := client.UserInfo(context.Background(), "bad-token"); err == nil || !strings.Contains(err.Error(), "401: Unauthorized") {
		t.Fatalf("error = %v, want upstream message", err)
	}
}
