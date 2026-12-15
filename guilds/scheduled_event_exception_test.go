package guilds

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestGuildScheduledEventExceptionJSONRoundTrip(t *testing.T) {
	data := []byte(`{
		"event_id": "7",
		"event_exception_id": "9",
		"scheduled_start_time": "2026-01-02T04:04:05Z",
		"scheduled_end_time": null,
		"is_canceled": true
	}`)

	var exception GuildScheduledEventException
	if err := json.Unmarshal(data, &exception); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if exception.EventID != 7 || exception.EventExceptionID != 9 {
		t.Errorf("IDs = %+v", exception)
	}
	if exception.ScheduledStartTime == nil || *exception.ScheduledStartTime != "2026-01-02T04:04:05Z" {
		t.Errorf("scheduled_start_time = %v", exception.ScheduledStartTime)
	}
	if exception.ScheduledEndTime != nil {
		t.Errorf("scheduled_end_time = %v, want nil", exception.ScheduledEndTime)
	}
	if !exception.IsCanceled {
		t.Error("is_canceled = false, want true")
	}

	encoded, err := json.Marshal(exception)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatalf("unmarshal encoded fields: %v", err)
	}
	if string(fields["event_id"]) != `"7"` || string(fields["event_exception_id"]) != `"9"` {
		t.Errorf("encoded IDs: event_id=%s event_exception_id=%s", fields["event_id"], fields["event_exception_id"])
	}
	if string(fields["scheduled_end_time"]) != "null" {
		t.Errorf("scheduled_end_time = %s, want null", fields["scheduled_end_time"])
	}
	var roundTrip GuildScheduledEventException
	if err := json.Unmarshal(encoded, &roundTrip); err != nil {
		t.Fatalf("round-trip unmarshal: %v", err)
	}
	if !reflect.DeepEqual(exception, roundTrip) {
		t.Errorf("round trip changed exception:\n got %+v\nwant %+v", roundTrip, exception)
	}
}

func TestGuildScheduledEventExceptionNonNullEndTime(t *testing.T) {
	data := []byte(`{
		"event_id": "7",
		"event_exception_id": "9",
		"scheduled_start_time": null,
		"scheduled_end_time": "2026-01-02T05:04:05Z",
		"is_canceled": false
	}`)
	var exception GuildScheduledEventException
	if err := json.Unmarshal(data, &exception); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if exception.ScheduledStartTime != nil {
		t.Errorf("scheduled_start_time = %v, want nil", exception.ScheduledStartTime)
	}
	if exception.ScheduledEndTime == nil || *exception.ScheduledEndTime != "2026-01-02T05:04:05Z" {
		t.Errorf("scheduled_end_time = %v", exception.ScheduledEndTime)
	}
	if exception.IsCanceled {
		t.Error("is_canceled = true, want false")
	}
}

func TestScheduledEventUserJSONRoundTrip(t *testing.T) {
	data := []byte(`{
		"guild_scheduled_event_id": "7",
		"guild_scheduled_event_exception_id": "9",
		"user_id": "55",
		"user": {"id": "55", "username": "alice", "discriminator": "0", "avatar": null},
		"member": {"nick": "Ali", "roles": ["10", "20"], "joined_at": "2026-01-02T03:04:05Z", "deaf": false, "mute": true},
		"response": 1
	}`)

	var eventUser ScheduledEventUser
	if err := json.Unmarshal(data, &eventUser); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if eventUser.GuildScheduledEventID != 7 || eventUser.UserID != 55 || eventUser.Response != ScheduledEventUserResponseInterested {
		t.Errorf("eventUser = %+v", eventUser)
	}
	if eventUser.GuildScheduledEventExceptionID == nil || *eventUser.GuildScheduledEventExceptionID != 9 {
		t.Errorf("exception id = %v, want 9", eventUser.GuildScheduledEventExceptionID)
	}
	if eventUser.User == nil || eventUser.User.Username != "alice" {
		t.Errorf("user = %+v", eventUser.User)
	}
	if eventUser.Member == nil || eventUser.Member.Nick == nil || *eventUser.Member.Nick != "Ali" || !eventUser.Member.Mute {
		t.Errorf("member = %+v", eventUser.Member)
	}
}
