package rest

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/discord-go/discord.go/channels"
	"github.com/discord-go/discord.go/messages"
	"github.com/discord-go/discord.go/snowflake"
)

// ThreadSearchTagSetting controls how Discord matches the tag filter.
type ThreadSearchTagSetting string

const (
	// ThreadSearchTagMatchAll requires a thread to contain every requested tag.
	ThreadSearchTagMatchAll ThreadSearchTagSetting = "match_all"
	// ThreadSearchTagMatchSome requires a thread to contain at least one requested tag.
	ThreadSearchTagMatchSome ThreadSearchTagSetting = "match_some"
)

// ThreadSearchSortMode selects how thread search results are ordered.
type ThreadSearchSortMode string

const (
	ThreadSearchSortRelevance       ThreadSearchSortMode = "relevance"
	ThreadSearchSortCreationTime    ThreadSearchSortMode = "creation_time"
	ThreadSearchSortLastMessageTime ThreadSearchSortMode = "last_message_time"
	ThreadSearchSortArchiveTime     ThreadSearchSortMode = "archive_time"
)

// ThreadSearchSortOrder selects ascending or descending result order.
type ThreadSearchSortOrder string

const (
	ThreadSearchSortAsc  ThreadSearchSortOrder = "asc"
	ThreadSearchSortDesc ThreadSearchSortOrder = "desc"
)

// ThreadSearchParams are the query parameters for SearchThreads.
type ThreadSearchParams struct {
	// Name filters threads by name (maximum 100 characters).
	Name *string
	// Slop is the allowed edit distance for name matching (0..100).
	Slop *int
	// MinID and MaxID bound the search to snowflake IDs in the inclusive range.
	MinID *snowflake.ID
	MaxID *snowflake.ID
	// Tag filters by forum tag IDs (maximum 20). Like the other list query
	// parameters in this package, the IDs are sent comma-separated.
	Tag []snowflake.ID
	// TagSetting controls whether all or some tags must match (default
	// match_some).
	TagSetting ThreadSearchTagSetting
	// Archived filters by archived state.
	Archived *bool
	// SortBy selects the ordering (default relevance).
	SortBy ThreadSearchSortMode
	// SortOrder selects ascending or descending order (default desc).
	SortOrder ThreadSearchSortOrder
	// Limit is the maximum number of results (1..25).
	Limit int
	// Offset skips results (0..9975).
	Offset int
}

func (p ThreadSearchParams) query() string {
	values := url.Values{}
	if p.Name != nil {
		values.Set("name", *p.Name)
	}
	if p.Slop != nil {
		values.Set("slop", strconv.Itoa(*p.Slop))
	}
	if p.MinID != nil {
		values.Set("min_id", p.MinID.String())
	}
	if p.MaxID != nil {
		values.Set("max_id", p.MaxID.String())
	}
	if len(p.Tag) > 0 {
		tags := make([]string, len(p.Tag))
		for i, id := range p.Tag {
			tags[i] = id.String()
		}
		values.Set("tag", strings.Join(tags, ","))
	}
	if p.TagSetting != "" {
		values.Set("tag_setting", string(p.TagSetting))
	}
	if p.Archived != nil {
		values.Set("archived", strconv.FormatBool(*p.Archived))
	}
	if p.SortBy != "" {
		values.Set("sort_by", string(p.SortBy))
	}
	if p.SortOrder != "" {
		values.Set("sort_order", string(p.SortOrder))
	}
	if p.Limit > 0 {
		values.Set("limit", strconv.Itoa(p.Limit))
	}
	if p.Offset > 0 {
		values.Set("offset", strconv.Itoa(p.Offset))
	}
	if encoded := values.Encode(); encoded != "" {
		return "?" + encoded
	}
	return ""
}

// ThreadSearchResponse is the result of SearchThreads.
type ThreadSearchResponse struct {
	Threads       []channels.Channel      `json:"threads"`
	Members       []channels.ThreadMember `json:"members"`
	HasMore       bool                    `json:"has_more"`
	FirstMessages []messages.Message      `json:"first_messages"`
	TotalResults  int                     `json:"total_results"`
}

// ThreadSearchIndexNotReadyError reports Discord's 202 response for an index
// that has not finished building. Its fields come from the
// SearchIndexNotReadyResponse body.
type ThreadSearchIndexNotReadyError struct {
	Message          string
	Code             int
	DocumentsIndexed int
	RetryAfter       int
}

func (e *ThreadSearchIndexNotReadyError) Error() string {
	return fmt.Sprintf("thread search index not ready: %s (code %d, documents indexed %d, retry after %d)", e.Message, e.Code, e.DocumentsIndexed, e.RetryAfter)
}

// SearchThreads searches a channel's threads. Discord returns HTTP 202 when the
// channel's search index is still being built. Client.Request treats every
// status below 400 as success and does not expose the status code, so this
// method detects the 202 body by its SearchIndexNotReadyResponse fields
// (message, code, documents_indexed, retry_after) and returns a
// *ThreadSearchIndexNotReadyError instead of an empty result. A 202 response
// that omits those fields (for example an empty body) cannot be distinguished
// from an empty 200 response through Request and is returned as a zero-valued
// result with no error.
func (c *Client) SearchThreads(ctx context.Context, channelID snowflake.ID, params ThreadSearchParams) (*ThreadSearchResponse, error) {
	var envelope struct {
		ThreadSearchResponse
		Message          *string `json:"message"`
		Code             *int    `json:"code"`
		DocumentsIndexed *int    `json:"documents_indexed"`
		RetryAfter       *int    `json:"retry_after"`
	}
	if err := c.Request(ctx, "GET", "/channels/"+channelID.String()+"/threads/search"+params.query(), nil, &envelope); err != nil {
		return nil, err
	}
	if envelope.Message != nil || envelope.Code != nil || envelope.DocumentsIndexed != nil || envelope.RetryAfter != nil {
		notReady := &ThreadSearchIndexNotReadyError{}
		if envelope.Message != nil {
			notReady.Message = *envelope.Message
		}
		if envelope.Code != nil {
			notReady.Code = *envelope.Code
		}
		if envelope.DocumentsIndexed != nil {
			notReady.DocumentsIndexed = *envelope.DocumentsIndexed
		}
		if envelope.RetryAfter != nil {
			notReady.RetryAfter = *envelope.RetryAfter
		}
		return nil, notReady
	}
	return &envelope.ThreadSearchResponse, nil
}
