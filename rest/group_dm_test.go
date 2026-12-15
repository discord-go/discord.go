package rest

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/discord-go/discord.go/channels"
	"github.com/discord-go/discord.go/snowflake"
)

func TestAddGroupDMRecipient(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			t.Errorf("method = %s, want PUT", r.Method)
		}
		if r.URL.Path != "/channels/100/recipients/200" {
			t.Errorf("path = %q, want /channels/100/recipients/200", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bot token" {
			t.Errorf("Authorization = %q, want Bot token", got)
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("Content-Type = %q, want application/json", got)
		}
		var body struct {
			AccessToken *string `json:"access_token"`
			Nick        *string `json:"nick"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		if body.AccessToken == nil || *body.AccessToken != "user-access-token" {
			t.Errorf("access_token = %v, want user-access-token", body.AccessToken)
		}
		if body.Nick == nil || *body.Nick != "buddy" {
			t.Errorf("nick = %v, want buddy", body.Nick)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"id":"100","type":3,"name":null}`)
	}))
	defer server.Close()

	c := New("token", nil, &testHTTPClient{})
	c.BaseURL = server.URL

	accessToken := "user-access-token"
	nick := "buddy"
	channel, err := c.AddGroupDMRecipient(context.Background(), snowflake.ID(100), snowflake.ID(200), AddGroupDMRecipientParams{
		AccessToken: &accessToken,
		Nick:        &nick,
	})
	if err != nil {
		t.Fatalf("AddGroupDMRecipient error: %v", err)
	}
	if channel == nil {
		t.Fatal("channel is nil")
	}
	if channel.ID != 100 || channel.Type != channels.ChannelTypeGroupDM {
		t.Errorf("channel = %+v", channel)
	}
}

func TestAddGroupDMRecipientNoContentAndEmptyParams(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != "/channels/100/recipients/200" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer user-token" {
			t.Errorf("Authorization = %q, want Bearer user-token", got)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		if string(body) != "{}" {
			t.Errorf("body = %q, want {}", body)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	c := New("", nil, &testHTTPClient{})
	c.BaseURL = server.URL
	c.SetBearerToken("user-token")

	channel, err := c.AddGroupDMRecipient(context.Background(), snowflake.ID(100), snowflake.ID(200), AddGroupDMRecipientParams{})
	if err != nil {
		t.Fatalf("AddGroupDMRecipient error: %v", err)
	}
	if channel != nil {
		t.Errorf("channel = %+v, want nil for 204 response", channel)
	}
}

func TestRemoveGroupDMRecipient(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			t.Errorf("method = %s, want DELETE", r.Method)
		}
		if r.URL.Path != "/channels/100/recipients/200" {
			t.Errorf("path = %q, want /channels/100/recipients/200", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bot token" {
			t.Errorf("Authorization = %q, want Bot token", got)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	c := New("token", nil, &testHTTPClient{})
	c.BaseURL = server.URL

	if err := c.RemoveGroupDMRecipient(context.Background(), snowflake.ID(100), snowflake.ID(200)); err != nil {
		t.Fatalf("RemoveGroupDMRecipient error: %v", err)
	}
}
