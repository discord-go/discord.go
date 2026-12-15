package rest

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/discord-go/discord.go/snowflake"
)

const threadSearchResponseJSON = `{
	"threads": [{
		"id": "100",
		"type": 11,
		"guild_id": "42",
		"name": "help",
		"owner_id": "7",
		"thread_metadata": {
			"archived": false,
			"auto_archive_duration": 60,
			"archive_timestamp": "2026-01-02T03:04:05Z",
			"locked": false
		},
		"message_count": 3,
		"member_count": 1,
		"total_message_sent": 3
	}],
	"members": [{
		"id": "100",
		"user_id": "7",
		"join_timestamp": "2026-01-02T03:04:05Z",
		"flags": 0
	}],
	"has_more": true,
	"first_messages": [{
		"id": "200",
		"channel_id": "100",
		"author": {"id": "7", "username": "user", "discriminator": "0", "avatar": null},
		"content": "hello",
		"timestamp": "2026-01-02T03:04:05Z",
		"edited_timestamp": null,
		"tts": false,
		"mention_everyone": false,
		"mentions": [],
		"mention_roles": [],
		"attachments": [],
		"embeds": [],
		"pinned": false,
		"type": 0
	}],
	"total_results": 3
}`

func TestSearchThreadsRequestAndDecode(t *testing.T) {
	var got *http.Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		io.WriteString(w, threadSearchResponseJSON)
	}))
	defer server.Close()

	c := New("token", nil, server.Client())
	c.BaseURL = server.URL

	name := "help"
	slop := 0
	minID := snowflake.ID(10)
	maxID := snowflake.ID(20)
	archived := false
	params := ThreadSearchParams{
		Name:       &name,
		Slop:       &slop,
		MinID:      &minID,
		MaxID:      &maxID,
		Tag:        []snowflake.ID{100, 200},
		TagSetting: ThreadSearchTagMatchAll,
		Archived:   &archived,
		SortBy:     ThreadSearchSortRelevance,
		SortOrder:  ThreadSearchSortDesc,
		Limit:      25,
		Offset:     100,
	}
	result, err := c.SearchThreads(context.Background(), snowflake.ID(42), params)
	if err != nil {
		t.Fatalf("SearchThreads returned error: %v", err)
	}
	if got == nil {
		t.Fatal("server did not receive a request")
	}
	if got.Method != http.MethodGet {
		t.Errorf("method = %s, want GET", got.Method)
	}
	if got.URL.EscapedPath() != "/channels/42/threads/search" {
		t.Errorf("path = %s", got.URL.EscapedPath())
	}
	const wantQuery = "archived=false&limit=25&max_id=20&min_id=10&name=help&offset=100&slop=0&sort_by=relevance&sort_order=desc&tag=100%2C200&tag_setting=match_all"
	if got.URL.RawQuery != wantQuery {
		t.Errorf("query = %q, want %q", got.URL.RawQuery, wantQuery)
	}
	if got.Header.Get("Authorization") != "Bot token" {
		t.Errorf("authorization = %q", got.Header.Get("Authorization"))
	}
	if len(result.Threads) != 1 || result.Threads[0].ID != 100 {
		t.Errorf("threads = %+v", result.Threads)
	}
	if len(result.Members) != 1 || result.Members[0].UserID == nil || *result.Members[0].UserID != 7 {
		t.Errorf("members = %+v", result.Members)
	}
	if !result.HasMore {
		t.Error("has_more = false, want true")
	}
	if len(result.FirstMessages) != 1 || result.FirstMessages[0].ID != 200 || result.FirstMessages[0].Content != "hello" {
		t.Errorf("first_messages = %+v", result.FirstMessages)
	}
	if result.TotalResults != 3 {
		t.Errorf("total_results = %d, want 3", result.TotalResults)
	}
}

func TestSearchThreadsOmitsEmptyQuery(t *testing.T) {
	var rawQuery string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawQuery = r.URL.RawQuery
		io.WriteString(w, `{"threads":[],"members":[],"has_more":false,"total_results":0}`)
	}))
	defer server.Close()

	c := New("token", nil, server.Client())
	c.BaseURL = server.URL

	result, err := c.SearchThreads(context.Background(), snowflake.ID(42), ThreadSearchParams{})
	if err != nil {
		t.Fatalf("SearchThreads returned error: %v", err)
	}
	if rawQuery != "" {
		t.Errorf("query = %q, want empty", rawQuery)
	}
	if result == nil || len(result.Threads) != 0 || result.TotalResults != 0 {
		t.Errorf("result = %+v", result)
	}
}

func TestSearchThreadsIndexNotReady(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		io.WriteString(w, `{"message":"Search index not ready","code":15000,"documents_indexed":12,"retry_after":5}`)
	}))
	defer server.Close()

	c := New("token", nil, server.Client())
	c.BaseURL = server.URL

	result, err := c.SearchThreads(context.Background(), snowflake.ID(42), ThreadSearchParams{})
	if result != nil {
		t.Errorf("result = %+v, want nil", result)
	}
	var notReady *ThreadSearchIndexNotReadyError
	if !errors.As(err, &notReady) {
		t.Fatalf("error = %v (%T), want *ThreadSearchIndexNotReadyError", err, err)
	}
	if notReady.Message != "Search index not ready" || notReady.Code != 15000 || notReady.DocumentsIndexed != 12 || notReady.RetryAfter != 5 {
		t.Errorf("not-ready error = %+v", notReady)
	}
}
