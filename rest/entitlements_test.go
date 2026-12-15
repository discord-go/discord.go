package rest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/discord-go/discord.go/snowflake"
)

func TestListSKUs(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/applications/123/skus" {
			t.Errorf("Unexpected path: %s", r.URL.Path)
		}
		if r.Method != "GET" {
			t.Errorf("Unexpected method: %s", r.Method)
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`[{"id":"456","name":"sku1"}]`))
	}))
	defer ts.Close()

	c := New("token", nil, &mockHTTPClient{
		DoFunc: func(req *http.Request) (*http.Response, error) {
			return http.DefaultClient.Do(req)
		},
	})
	c.BaseURL = ts.URL

	id, _ := snowflake.Parse("123")
	skus, err := c.ListSKUs(context.Background(), id)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}
	if len(skus) != 1 || skus[0].ID.String() != "456" {
		t.Errorf("Expected 1 sku with id 456, got %v", skus)
	}
}

func TestListEntitlements(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/applications/123/entitlements" {
			t.Errorf("Unexpected path: %s", r.URL.Path)
		}
		if r.Method != "GET" {
			t.Errorf("Unexpected method: %s", r.Method)
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`[{"id":"456","type":8}]`))
	}))
	defer ts.Close()

	c := New("token", nil, &mockHTTPClient{
		DoFunc: func(req *http.Request) (*http.Response, error) {
			return http.DefaultClient.Do(req)
		},
	})
	c.BaseURL = ts.URL

	id, _ := snowflake.Parse("123")
	entitlements, err := c.ListEntitlements(context.Background(), id)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}
	if len(entitlements) != 1 || entitlements[0].ID.String() != "456" {
		t.Errorf("Expected 1 entitlement with id 456, got %v", entitlements)
	}
}

func TestGetEntitlement(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/applications/123/entitlements/456" {
			t.Errorf("Unexpected path: %s", r.URL.Path)
		}
		if r.Method != "GET" {
			t.Errorf("Unexpected method: %s", r.Method)
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"id":"456","type":8}`))
	}))
	defer ts.Close()

	c := New("token", nil, &mockHTTPClient{
		DoFunc: func(req *http.Request) (*http.Response, error) {
			return http.DefaultClient.Do(req)
		},
	})
	c.BaseURL = ts.URL

	appID, _ := snowflake.Parse("123")
	entID, _ := snowflake.Parse("456")
	entitlement, err := c.GetEntitlement(context.Background(), appID, entID)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}
	if entitlement.ID.String() != "456" {
		t.Errorf("Expected entitlement id 456, got %s", entitlement.ID.String())
	}
}

func TestGetCurrentUserApplicationEntitlements(t *testing.T) {
	var methods, paths, queries, auths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method)
		paths = append(paths, r.URL.Path)
		queries = append(queries, r.URL.RawQuery)
		auths = append(auths, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`[{"id":"456","sku_id":"789","application_id":"123","user_id":"42","type":8,"deleted":false,"starts_at":"2026-01-01T00:00:00Z","ends_at":null}]`))
	}))
	defer server.Close()

	c := New("", nil, server.Client())
	c.BaseURL = server.URL
	c.SetBearerToken("user-token")

	entitlements, err := c.GetCurrentUserApplicationEntitlements(context.Background(), snowflake.ID(123), CurrentUserApplicationEntitlementsParams{
		SKUIds:          []snowflake.ID{456, 789},
		ExcludeConsumed: true,
	})
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}
	if len(entitlements) != 1 {
		t.Fatalf("Expected 1 entitlement, got %v", entitlements)
	}
	entitlement := entitlements[0]
	if entitlement.ID != 456 || entitlement.SKUID != 789 || entitlement.ApplicationID != 123 || entitlement.UserID != 42 || entitlement.Type != 8 {
		t.Errorf("Unexpected entitlement: %+v", entitlement)
	}
	if entitlement.StartsAt == nil || *entitlement.StartsAt != "2026-01-01T00:00:00Z" {
		t.Errorf("StartsAt = %v", entitlement.StartsAt)
	}
	if entitlement.EndsAt != nil {
		t.Errorf("EndsAt = %v, want nil", entitlement.EndsAt)
	}

	if _, err := c.GetCurrentUserApplicationEntitlements(context.Background(), snowflake.ID(123), CurrentUserApplicationEntitlementsParams{}); err != nil {
		t.Fatalf("Unexpected error for empty params: %v", err)
	}

	const wantPath = "/users/@me/applications/123/entitlements"
	if len(methods) != 2 {
		t.Fatalf("Requests = %d, want 2", len(methods))
	}
	for i := range methods {
		if methods[i] != http.MethodGet {
			t.Errorf("request %d method = %s, want GET", i, methods[i])
		}
		if paths[i] != wantPath {
			t.Errorf("request %d path = %q, want %q", i, paths[i], wantPath)
		}
		if auths[i] != "Bearer user-token" {
			t.Errorf("request %d Authorization = %q, want Bearer user-token", i, auths[i])
		}
	}
	const wantQuery = "exclude_consumed=true&sku_ids=456%2C789"
	if queries[0] != wantQuery {
		t.Errorf("query = %q, want %q", queries[0], wantQuery)
	}
	if queries[1] != "" {
		t.Errorf("query with empty params = %q, want empty", queries[1])
	}
}

func TestCreateTestEntitlement(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/applications/123/entitlements" {
			t.Errorf("Unexpected path: %s", r.URL.Path)
		}
		if r.Method != "POST" {
			t.Errorf("Unexpected method: %s", r.Method)
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"id":"456","type":8}`))
	}))
	defer ts.Close()

	c := New("token", nil, &mockHTTPClient{
		DoFunc: func(req *http.Request) (*http.Response, error) {
			return http.DefaultClient.Do(req)
		},
	})
	c.BaseURL = ts.URL

	appID, _ := snowflake.Parse("123")
	skuID, _ := snowflake.Parse("789")
	ownerID, _ := snowflake.Parse("101")
	entitlement, err := c.CreateTestEntitlement(context.Background(), appID, CreateTestEntitlementParams{SKUID: skuID, OwnerID: ownerID, OwnerType: 1})
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}
	if entitlement.ID.String() != "456" {
		t.Errorf("Expected entitlement id 456, got %s", entitlement.ID.String())
	}
}

func TestDeleteTestEntitlement(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/applications/123/entitlements/456" {
			t.Errorf("Unexpected path: %s", r.URL.Path)
		}
		if r.Method != "DELETE" {
			t.Errorf("Unexpected method: %s", r.Method)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer ts.Close()

	c := New("token", nil, &mockHTTPClient{
		DoFunc: func(req *http.Request) (*http.Response, error) {
			return http.DefaultClient.Do(req)
		},
	})
	c.BaseURL = ts.URL

	appID, _ := snowflake.Parse("123")
	entID, _ := snowflake.Parse("456")
	err := c.DeleteTestEntitlement(context.Background(), appID, entID)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}
}

func TestConsumeEntitlement(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/applications/123/entitlements/456/consume" {
			t.Errorf("Unexpected path: %s", r.URL.Path)
		}
		if r.Method != "POST" {
			t.Errorf("Unexpected method: %s", r.Method)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer ts.Close()

	c := New("token", nil, &mockHTTPClient{
		DoFunc: func(req *http.Request) (*http.Response, error) {
			return http.DefaultClient.Do(req)
		},
	})
	c.BaseURL = ts.URL

	appID, _ := snowflake.Parse("123")
	entID, _ := snowflake.Parse("456")
	err := c.ConsumeEntitlement(context.Background(), appID, entID)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}
}
