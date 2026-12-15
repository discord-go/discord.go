package rest

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/discord-go/discord.go/guilds"
	"github.com/discord-go/discord.go/snowflake"
)

const scheduledEventExceptionJSON = `{"event_id":"7","event_exception_id":"9","scheduled_start_time":"2026-01-02T04:04:05Z","scheduled_end_time":null,"is_canceled":true}`

func TestCreateScheduledEventExceptionRequestAndDecode(t *testing.T) {
	var got *http.Request
	var gotBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		body, _ := io.ReadAll(r.Body)
		gotBody = string(body)
		io.WriteString(w, scheduledEventExceptionJSON)
	}))
	defer server.Close()

	c := New("token", nil, server.Client())
	c.BaseURL = server.URL

	original := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	start := original.Add(time.Hour)
	end := original.Add(2 * time.Hour)
	canceled := true
	result, err := c.CreateScheduledEventException(context.Background(), snowflake.ID(42), snowflake.ID(7), CreateScheduledEventExceptionParams{
		OriginalScheduledStartTime: original,
		ScheduledStartTime:         &start,
		ScheduledEndTime:           &end,
		IsCanceled:                 &canceled,
	})
	if err != nil {
		t.Fatalf("CreateScheduledEventException returned error: %v", err)
	}
	if got == nil {
		t.Fatal("server did not receive a request")
	}
	if got.Method != http.MethodPost {
		t.Errorf("method = %s, want POST", got.Method)
	}
	if got.URL.EscapedPath() != "/guilds/42/scheduled-events/7/exceptions" {
		t.Errorf("path = %s", got.URL.EscapedPath())
	}
	const wantBody = `{"original_scheduled_start_time":"2026-01-02T03:04:05Z","scheduled_start_time":"2026-01-02T04:04:05Z","scheduled_end_time":"2026-01-02T05:04:05Z","is_canceled":true}`
	if gotBody != wantBody {
		t.Errorf("body = %s, want %s", gotBody, wantBody)
	}
	if got.Header.Get("Content-Type") != "application/json" {
		t.Errorf("content-type = %q", got.Header.Get("Content-Type"))
	}
	if result == nil || result.EventID != 7 || result.EventExceptionID != 9 || !result.IsCanceled {
		t.Fatalf("result = %+v", result)
	}
	if result.ScheduledStartTime == nil || *result.ScheduledStartTime != "2026-01-02T04:04:05Z" {
		t.Errorf("scheduled_start_time = %v", result.ScheduledStartTime)
	}
	if result.ScheduledEndTime != nil {
		t.Errorf("scheduled_end_time = %v, want nil", result.ScheduledEndTime)
	}
}

func TestModifyScheduledEventExceptionRequestAndDecode(t *testing.T) {
	start := time.Date(2026, 1, 2, 4, 4, 5, 0, time.UTC)
	end := time.Date(2026, 1, 2, 5, 4, 5, 0, time.UTC)
	startPtr := &start
	endPtr := &end
	var clearedTime *time.Time
	var clearedBool *bool
	canceledValue := true
	canceledPtr := &canceledValue
	falseValue := false
	falsePtr := &falseValue
	tests := []struct {
		name     string
		params   ModifyScheduledEventExceptionParams
		wantBody string
	}{
		{
			name:     "omitted fields",
			params:   ModifyScheduledEventExceptionParams{},
			wantBody: `{}`,
		},
		{
			name: "set fields",
			params: ModifyScheduledEventExceptionParams{
				ScheduledStartTime: &startPtr,
				ScheduledEndTime:   &endPtr,
				IsCanceled:         &canceledPtr,
			},
			wantBody: `{"scheduled_start_time":"2026-01-02T04:04:05Z","scheduled_end_time":"2026-01-02T05:04:05Z","is_canceled":true}`,
		},
		{
			name: "explicit null clears fields",
			params: ModifyScheduledEventExceptionParams{
				ScheduledStartTime: &clearedTime,
				IsCanceled:         &clearedBool,
			},
			wantBody: `{"scheduled_start_time":null,"is_canceled":null}`,
		},
		{
			name: "false is not omitted",
			params: ModifyScheduledEventExceptionParams{
				IsCanceled: &falsePtr,
			},
			wantBody: `{"is_canceled":false}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got *http.Request
			var gotBody string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got = r
				body, _ := io.ReadAll(r.Body)
				gotBody = string(body)
				io.WriteString(w, scheduledEventExceptionJSON)
			}))
			defer server.Close()

			c := New("token", nil, server.Client())
			c.BaseURL = server.URL

			result, err := c.ModifyScheduledEventException(context.Background(), snowflake.ID(42), snowflake.ID(7), snowflake.ID(9), tt.params)
			if err != nil {
				t.Fatalf("ModifyScheduledEventException returned error: %v", err)
			}
			if got == nil {
				t.Fatal("server did not receive a request")
			}
			if got.Method != http.MethodPatch {
				t.Errorf("method = %s, want PATCH", got.Method)
			}
			if got.URL.EscapedPath() != "/guilds/42/scheduled-events/7/exceptions/9" {
				t.Errorf("path = %s", got.URL.EscapedPath())
			}
			if gotBody != tt.wantBody {
				t.Errorf("body = %s, want %s", gotBody, tt.wantBody)
			}
			if result == nil || result.EventExceptionID != 9 {
				t.Errorf("result = %+v", result)
			}
		})
	}
}

func TestDeleteScheduledEventExceptionRequest(t *testing.T) {
	var got *http.Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	c := New("token", nil, server.Client())
	c.BaseURL = server.URL

	if err := c.DeleteScheduledEventException(context.Background(), snowflake.ID(42), snowflake.ID(7), snowflake.ID(9)); err != nil {
		t.Fatalf("DeleteScheduledEventException returned error: %v", err)
	}
	if got == nil {
		t.Fatal("server did not receive a request")
	}
	if got.Method != http.MethodDelete {
		t.Errorf("method = %s, want DELETE", got.Method)
	}
	if got.URL.EscapedPath() != "/guilds/42/scheduled-events/7/exceptions/9" {
		t.Errorf("path = %s", got.URL.EscapedPath())
	}
}

func TestGetScheduledEventUserCountsRequestAndDecode(t *testing.T) {
	var queries []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		if r.URL.EscapedPath() != "/guilds/42/scheduled-events/7/users/counts" {
			t.Errorf("path = %s", r.URL.EscapedPath())
		}
		queries = append(queries, r.URL.RawQuery)
		io.WriteString(w, `{"guild_scheduled_event_count":5,"guild_scheduled_event_exception_counts":{"11":2,"22":3}}`)
	}))
	defer server.Close()

	c := New("token", nil, server.Client())
	c.BaseURL = server.URL

	result, err := c.GetScheduledEventUserCounts(context.Background(), snowflake.ID(42), snowflake.ID(7), []snowflake.ID{11, 22})
	if err != nil {
		t.Fatalf("GetScheduledEventUserCounts returned error: %v", err)
	}
	if len(queries) != 1 {
		t.Fatalf("queries = %v", queries)
	}
	const wantQuery = "guild_scheduled_event_exception_ids=11%2C22"
	if queries[0] != wantQuery {
		t.Errorf("query = %q, want %q", queries[0], wantQuery)
	}
	if result == nil || result.GuildScheduledEventCount != 5 {
		t.Fatalf("result = %+v", result)
	}
	if result.GuildScheduledEventExceptionCounts["11"] != 2 || result.GuildScheduledEventExceptionCounts["22"] != 3 {
		t.Errorf("exception counts = %v", result.GuildScheduledEventExceptionCounts)
	}

	if _, err := c.GetScheduledEventUserCounts(context.Background(), snowflake.ID(42), snowflake.ID(7), nil); err != nil {
		t.Fatalf("GetScheduledEventUserCounts without ids returned error: %v", err)
	}
	if len(queries) != 2 || queries[1] != "" {
		t.Errorf("queries = %v, want second query empty", queries)
	}
}

func TestListScheduledEventExceptionUsersRequestAndDecode(t *testing.T) {
	var methods, paths, queries, auths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method)
		paths = append(paths, r.URL.EscapedPath())
		queries = append(queries, r.URL.RawQuery)
		auths = append(auths, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `[{"guild_scheduled_event_id":"7","guild_scheduled_event_exception_id":"9","user_id":"55","user":{"id":"55","username":"alice"},"member":{"nick":"Ali","roles":["10","20"],"joined_at":"2026-01-02T03:04:05Z","deaf":false,"mute":true},"response":1}]`)
	}))
	defer server.Close()

	c := New("token", nil, server.Client())
	c.BaseURL = server.URL

	before := snowflake.ID(100)
	after := snowflake.ID(200)
	eventUsers, err := c.ListScheduledEventExceptionUsers(context.Background(), snowflake.ID(42), snowflake.ID(7), snowflake.ID(9), ScheduledEventExceptionUsersParams{
		Limit:      50,
		WithMember: true,
		Before:     &before,
		After:      &after,
	})
	if err != nil {
		t.Fatalf("ListScheduledEventExceptionUsers returned error: %v", err)
	}
	if len(eventUsers) != 1 {
		t.Fatalf("len(eventUsers) = %d, want 1", len(eventUsers))
	}
	eventUser := eventUsers[0]
	if eventUser.GuildScheduledEventID != 7 || eventUser.UserID != 55 || eventUser.Response != guilds.ScheduledEventUserResponseInterested {
		t.Errorf("eventUser = %+v", eventUser)
	}
	if eventUser.GuildScheduledEventExceptionID == nil || *eventUser.GuildScheduledEventExceptionID != 9 {
		t.Errorf("exception_id = %v, want 9", eventUser.GuildScheduledEventExceptionID)
	}
	if eventUser.User == nil || eventUser.User.ID != 55 || eventUser.User.Username != "alice" {
		t.Errorf("user = %+v", eventUser.User)
	}
	if eventUser.Member == nil {
		t.Fatal("member is nil")
	}
	if eventUser.Member.Nick == nil || *eventUser.Member.Nick != "Ali" {
		t.Errorf("nick = %v, want Ali", eventUser.Member.Nick)
	}
	if len(eventUser.Member.Roles) != 2 || eventUser.Member.Roles[0] != 10 || eventUser.Member.Roles[1] != 20 {
		t.Errorf("roles = %v, want [10 20]", eventUser.Member.Roles)
	}
	if !eventUser.Member.Mute || eventUser.Member.Deaf {
		t.Errorf("mute=%v deaf=%v, want mute=true deaf=false", eventUser.Member.Mute, eventUser.Member.Deaf)
	}

	if _, err := c.ListScheduledEventExceptionUsers(context.Background(), snowflake.ID(42), snowflake.ID(7), snowflake.ID(9), ScheduledEventExceptionUsersParams{}); err != nil {
		t.Fatalf("ListScheduledEventExceptionUsers with empty params returned error: %v", err)
	}

	const wantPath = "/guilds/42/scheduled-events/7/9/users"
	if len(methods) != 2 {
		t.Fatalf("requests = %d, want 2", len(methods))
	}
	for i := range methods {
		if methods[i] != http.MethodGet {
			t.Errorf("request %d method = %s, want GET", i, methods[i])
		}
		if paths[i] != wantPath {
			t.Errorf("request %d path = %q, want %q", i, paths[i], wantPath)
		}
		if auths[i] != "Bot token" {
			t.Errorf("request %d Authorization = %q, want Bot token", i, auths[i])
		}
	}
	const wantQuery = "after=200&before=100&limit=50&with_member=true"
	if queries[0] != wantQuery {
		t.Errorf("query = %q, want %q", queries[0], wantQuery)
	}
	if queries[1] != "" {
		t.Errorf("empty params query = %q, want empty", queries[1])
	}
}
