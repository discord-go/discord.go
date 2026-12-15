package rest

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/discord-go/discord.go/guilds"
	"github.com/discord-go/discord.go/snowflake"
)

const guildJoinRequestJSON = `{
	"id": "1",
	"created_at": "2026-01-02T03:04:05Z",
	"reviewed_at": null,
	"application_status": "SUBMITTED",
	"rejection_reason": null,
	"guild_id": "42",
	"user_id": "7",
	"user": {"id": "7", "username": "applicant", "discriminator": "0", "avatar": null},
	"actioned_by_user": null,
	"form_responses": [{
		"field_type": "TEXT_INPUT",
		"label": "Why do you want to join?",
		"description": "Optional",
		"required": true,
		"placeholder": "Answer here",
		"response": "hello"
	}]
}`

func TestGetGuildJoinRequestsRequestAndDecode(t *testing.T) {
	var got *http.Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		io.WriteString(w, `{"total":2,"guild_join_requests":[`+guildJoinRequestJSON+`]}`)
	}))
	defer server.Close()

	c := New("token", nil, server.Client())
	c.BaseURL = server.URL

	before := snowflake.ID(30)
	after := snowflake.ID(20)
	result, err := c.GetGuildJoinRequests(context.Background(), snowflake.ID(42), GuildJoinRequestListParams{
		Status: guilds.GuildJoinRequestStatusRejected,
		Limit:  50,
		Before: &before,
		After:  &after,
	})
	if err != nil {
		t.Fatalf("GetGuildJoinRequests returned error: %v", err)
	}
	if got == nil {
		t.Fatal("server did not receive a request")
	}
	if got.Method != http.MethodGet {
		t.Errorf("method = %s, want GET", got.Method)
	}
	if got.URL.EscapedPath() != "/guilds/42/requests" {
		t.Errorf("path = %s", got.URL.EscapedPath())
	}
	const wantQuery = "after=20&before=30&limit=50&status=REJECTED"
	if got.URL.RawQuery != wantQuery {
		t.Errorf("query = %q, want %q", got.URL.RawQuery, wantQuery)
	}
	if got.Header.Get("Authorization") != "Bot token" {
		t.Errorf("authorization = %q", got.Header.Get("Authorization"))
	}
	if result.Total != 2 || len(result.GuildJoinRequests) != 1 {
		t.Fatalf("result = %+v", result)
	}
	request := result.GuildJoinRequests[0]
	if request.ID != 1 || request.GuildID != 42 || request.UserID != 7 {
		t.Errorf("request IDs = %+v", request)
	}
	if request.ApplicationStatus == nil || *request.ApplicationStatus != guilds.GuildJoinRequestStatusSubmitted {
		t.Errorf("application_status = %v", request.ApplicationStatus)
	}
	if request.ReviewedAt != nil || request.RejectionReason != nil {
		t.Errorf("nullable fields not nil: reviewed_at=%v rejection_reason=%v", request.ReviewedAt, request.RejectionReason)
	}
	if request.User == nil || request.User.ID != 7 || request.User.Username != "applicant" {
		t.Errorf("user = %+v", request.User)
	}
	if len(request.FormResponses) != 1 || request.FormResponses[0].FieldType != guilds.GuildJoinRequestFormFieldTextInput {
		t.Errorf("form_responses = %+v", request.FormResponses)
	}
	if request.FormResponses[0].Response != "hello" {
		t.Errorf("form response = %v", request.FormResponses[0].Response)
	}
}

func TestEmptyGuildJoinRequestQuery(t *testing.T) {
	var rawQuery string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawQuery = r.URL.RawQuery
		io.WriteString(w, `{"total":0,"guild_join_requests":[]}`)
	}))
	defer server.Close()

	c := New("token", nil, server.Client())
	c.BaseURL = server.URL

	result, err := c.GetGuildJoinRequests(context.Background(), snowflake.ID(42), GuildJoinRequestListParams{})
	if err != nil {
		t.Fatalf("GetGuildJoinRequests returned error: %v", err)
	}
	if rawQuery != "" {
		t.Errorf("query = %q, want empty", rawQuery)
	}
	if result.Total != 0 || len(result.GuildJoinRequests) != 0 {
		t.Errorf("result = %+v", result)
	}
}

func TestActionGuildJoinRequestRequestAndDecode(t *testing.T) {
	reason := "spam"
	tests := []struct {
		name      string
		params    GuildJoinRequestActionParams
		wantBody  string
		wantState guilds.GuildJoinRequestApplicationStatus
	}{
		{
			name:      "reject with reason",
			params:    GuildJoinRequestActionParams{Action: guilds.GuildJoinRequestStatusRejected, RejectionReason: &reason},
			wantBody:  `{"action":"REJECTED","rejection_reason":"spam"}`,
			wantState: guilds.GuildJoinRequestStatusRejected,
		},
		{
			name:      "approve without reason",
			params:    GuildJoinRequestActionParams{Action: guilds.GuildJoinRequestStatusApproved},
			wantBody:  `{"action":"APPROVED"}`,
			wantState: guilds.GuildJoinRequestStatusApproved,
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
				io.WriteString(w, `{"id":"9","created_at":"2026-01-02T03:04:05Z","reviewed_at":"2026-01-03T03:04:05Z","application_status":"`+string(tt.wantState)+`","rejection_reason":null,"guild_id":"42","user_id":"7"}`)
			}))
			defer server.Close()

			c := New("token", nil, server.Client())
			c.BaseURL = server.URL

			result, err := c.ActionGuildJoinRequest(context.Background(), snowflake.ID(42), snowflake.ID(9), tt.params)
			if err != nil {
				t.Fatalf("ActionGuildJoinRequest returned error: %v", err)
			}
			if got == nil {
				t.Fatal("server did not receive a request")
			}
			if got.Method != http.MethodPatch {
				t.Errorf("method = %s, want PATCH", got.Method)
			}
			if got.URL.EscapedPath() != "/guilds/42/requests/9" {
				t.Errorf("path = %s", got.URL.EscapedPath())
			}
			if gotBody != tt.wantBody {
				t.Errorf("body = %s, want %s", gotBody, tt.wantBody)
			}
			if got.Header.Get("Content-Type") != "application/json" {
				t.Errorf("content-type = %q", got.Header.Get("Content-Type"))
			}
			if result.ID != 9 || result.ApplicationStatus == nil || *result.ApplicationStatus != tt.wantState {
				t.Errorf("result = %+v", result)
			}
			if result.ReviewedAt == nil {
				t.Error("reviewed_at = nil, want set")
			}
		})
	}
}
