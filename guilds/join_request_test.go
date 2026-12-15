package guilds

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func TestGuildJoinRequestJSONRoundTrip(t *testing.T) {
	data := []byte(`{
		"id": "1",
		"created_at": "2026-01-02T03:04:05.123456789Z",
		"reviewed_at": "2026-01-03T04:05:06Z",
		"application_status": "APPROVED",
		"rejection_reason": null,
		"guild_id": "42",
		"user_id": "7",
		"user": {"id": "7", "username": "applicant", "discriminator": "0", "avatar": null},
		"actioned_by_user": {"id": "8", "username": "moderator", "discriminator": "0", "avatar": null},
		"form_responses": [
			{"field_type": "TERMS", "label": "Rules", "required": true, "values": ["one", "two"], "response": true},
			{"field_type": "MULTIPLE_CHOICE", "label": "Pick", "choices": ["a", "b"], "response": 1},
			{"field_type": "TEXT_INPUT", "label": "Name", "placeholder": "Your name", "response": "Sam"},
			{"field_type": "PARAGRAPH", "label": "Story", "description": "Optional", "response": "Long answer"}
		]
	}`)

	var request GuildJoinRequest
	if err := json.Unmarshal(data, &request); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if request.ID != 1 || request.GuildID != 42 || request.UserID != 7 {
		t.Errorf("IDs = %+v", request)
	}
	wantCreated := time.Date(2026, 1, 2, 3, 4, 5, 123456789, time.UTC)
	if !request.CreatedAt.Equal(wantCreated) {
		t.Errorf("created_at = %v, want %v", request.CreatedAt, wantCreated)
	}
	if request.ReviewedAt == nil || !request.ReviewedAt.Equal(time.Date(2026, 1, 3, 4, 5, 6, 0, time.UTC)) {
		t.Errorf("reviewed_at = %v", request.ReviewedAt)
	}
	if request.ApplicationStatus == nil || *request.ApplicationStatus != GuildJoinRequestStatusApproved {
		t.Errorf("application_status = %v", request.ApplicationStatus)
	}
	if request.RejectionReason != nil {
		t.Errorf("rejection_reason = %v, want nil", request.RejectionReason)
	}
	if request.User == nil || request.User.ID != 7 || request.User.Username != "applicant" {
		t.Errorf("user = %+v", request.User)
	}
	if request.ActionedByUser == nil || request.ActionedByUser.ID != 8 {
		t.Errorf("actioned_by_user = %+v", request.ActionedByUser)
	}
	if len(request.FormResponses) != 4 {
		t.Fatalf("form_responses = %+v", request.FormResponses)
	}
	terms := request.FormResponses[0]
	if terms.FieldType != GuildJoinRequestFormFieldTerms || terms.Response != true || len(terms.Values) != 2 {
		t.Errorf("terms response = %+v", terms)
	}
	if terms.Required == nil || !*terms.Required || terms.Label == nil || *terms.Label != "Rules" {
		t.Errorf("terms metadata = %+v", terms)
	}
	choice := request.FormResponses[1]
	if choice.FieldType != GuildJoinRequestFormFieldMultipleChoice || choice.Response != float64(1) {
		t.Errorf("choice response = %+v", choice)
	}
	text := request.FormResponses[2]
	if text.FieldType != GuildJoinRequestFormFieldTextInput || text.Response != "Sam" {
		t.Errorf("text response = %+v", text)
	}
	if text.Placeholder == nil || *text.Placeholder != "Your name" {
		t.Errorf("text placeholder = %v", text.Placeholder)
	}
	paragraph := request.FormResponses[3]
	if paragraph.FieldType != GuildJoinRequestFormFieldParagraph || paragraph.Response != "Long answer" {
		t.Errorf("paragraph response = %+v", paragraph)
	}
	if paragraph.Description == nil || *paragraph.Description != "Optional" {
		t.Errorf("paragraph description = %v", paragraph.Description)
	}

	encoded, err := json.Marshal(request)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var roundTrip GuildJoinRequest
	if err := json.Unmarshal(encoded, &roundTrip); err != nil {
		t.Fatalf("round-trip unmarshal: %v", err)
	}
	if !reflect.DeepEqual(request, roundTrip) {
		t.Errorf("round trip changed request:\n got %+v\nwant %+v", roundTrip, request)
	}
}

func TestGuildJoinRequestNullableFields(t *testing.T) {
	data := []byte(`{
		"id": "1",
		"created_at": "2026-01-02T03:04:05Z",
		"reviewed_at": null,
		"application_status": null,
		"rejection_reason": null,
		"guild_id": "42",
		"user_id": "7",
		"user": null,
		"actioned_by_user": null,
		"form_responses": null
	}`)

	var request GuildJoinRequest
	if err := json.Unmarshal(data, &request); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if request.ReviewedAt != nil {
		t.Errorf("reviewed_at = %v, want nil", request.ReviewedAt)
	}
	if request.ApplicationStatus != nil {
		t.Errorf("application_status = %v, want nil", request.ApplicationStatus)
	}
	if request.RejectionReason != nil {
		t.Errorf("rejection_reason = %v, want nil", request.RejectionReason)
	}
	if request.User != nil || request.ActionedByUser != nil {
		t.Errorf("users = %+v, %+v, want nil", request.User, request.ActionedByUser)
	}
	if request.FormResponses != nil {
		t.Errorf("form_responses = %+v, want nil", request.FormResponses)
	}

	encoded, err := json.Marshal(request)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatalf("unmarshal encoded fields: %v", err)
	}
	for _, name := range []string{"reviewed_at", "application_status", "rejection_reason"} {
		if string(fields[name]) != "null" {
			t.Errorf("%s = %s, want null", name, fields[name])
		}
	}
}

func TestGuildJoinRequestStatusConstants(t *testing.T) {
	tests := map[GuildJoinRequestApplicationStatus]string{
		GuildJoinRequestStatusStarted:   "STARTED",
		GuildJoinRequestStatusSubmitted: "SUBMITTED",
		GuildJoinRequestStatusRejected:  "REJECTED",
		GuildJoinRequestStatusApproved:  "APPROVED",
	}
	for status, want := range tests {
		if string(status) != want {
			t.Errorf("status = %q, want %q", status, want)
		}
	}
}
