package rest

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/discord-go/discord.go/application"
	"github.com/discord-go/discord.go/snowflake"
)

func TestGetApplication(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		if r.URL.Path != "/applications/123" {
			t.Errorf("path = %q, want /applications/123", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bot token" {
			t.Errorf("Authorization = %q, want Bot token", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{
			"id": "123",
			"name": "Test App",
			"icon": null,
			"description": "A test application",
			"type": 4,
			"conjure_project_id": "111",
			"vibegrations_project_id": "222",
			"max_participants": 25,
			"eligible_oauth2_scopes": ["identify", "email"],
			"flags_new": "8192",
			"verify_key": "key"
		}`)
	}))
	defer server.Close()

	c := New("token", nil, &testHTTPClient{})
	c.BaseURL = server.URL

	app, err := c.GetApplication(context.Background(), snowflake.ID(123))
	if err != nil {
		t.Fatalf("GetApplication error: %v", err)
	}
	if app.ID != 123 || app.Name != "Test App" {
		t.Fatalf("application = %+v", app)
	}
	if app.Type == nil || *app.Type != 4 {
		t.Errorf("Type = %v, want 4", app.Type)
	}
	if app.ConjureProjectID != 111 || app.VibegrationsProjectID != 222 {
		t.Errorf("project IDs = %d, %d; want 111, 222", app.ConjureProjectID, app.VibegrationsProjectID)
	}
	if app.MaxParticipants == nil || *app.MaxParticipants != 25 {
		t.Errorf("MaxParticipants = %v, want 25", app.MaxParticipants)
	}
	if want := []string{"identify", "email"}; !reflect.DeepEqual(app.EligibleOAuth2Scopes, want) {
		t.Errorf("EligibleOAuth2Scopes = %v, want %v", app.EligibleOAuth2Scopes, want)
	}
	if app.FlagsNewValue() != 8192 {
		t.Errorf("FlagsNewValue = %d, want 8192", app.FlagsNewValue())
	}
}

func TestUpdateApplicationRequestAndDecode(t *testing.T) {
	localizations := map[string]string{"fr": "nouvelle description"}
	description := ApplicationDescription{
		Default:       "new description",
		Localizations: &localizations,
	}
	descriptionPtr := &description
	var clearedLocalizations map[string]string
	descriptionClearedLocs := ApplicationDescription{
		Default:       "only default",
		Localizations: &clearedLocalizations,
	}
	descriptionClearedLocsPtr := &descriptionClearedLocs
	var clearedIcon *string
	teamID := snowflake.ID(77)
	teamIDPtr := &teamID
	flags := 7
	flagsPtr := &flags
	maxParticipants := -1
	maxParticipantsPtr := &maxParticipants
	tags := []string{"one", "two"}
	tagsPtr := &tags
	installParams := application.InstallParams{Scopes: []string{"bot"}}
	installParamsPtr := &installParams
	config := map[string]*application.IntegrationTypeConfig{
		"0": {OAuth2InstallParams: &installParams},
	}
	configPtr := &config
	customInstallURL := "https://example.com/install"
	customInstallURLPtr := &customInstallURL
	var clearedWebhooksURL *string

	tests := []struct {
		name     string
		params   UpdateApplicationParams
		wantBody string
	}{
		{
			name:     "omitted fields",
			params:   UpdateApplicationParams{},
			wantBody: `{}`,
		},
		{
			name: "clear description localizations",
			params: UpdateApplicationParams{
				Description: &descriptionClearedLocsPtr,
			},
			wantBody: `{"description":{"default":"only default","localizations":null}}`,
		},
		{
			name: "set and clear fields",
			params: UpdateApplicationParams{
				Description:            &descriptionPtr,
				Icon:                   &clearedIcon,
				TeamID:                 &teamIDPtr,
				Flags:                  &flagsPtr,
				MaxParticipants:        &maxParticipantsPtr,
				Tags:                   &tagsPtr,
				CustomInstallURL:       &customInstallURLPtr,
				InstallParams:          &installParamsPtr,
				IntegrationTypesConfig: &configPtr,
				EventWebhooksURL:       &clearedWebhooksURL,
			},
			wantBody: `{"description":{"default":"new description","localizations":{"fr":"nouvelle description"}},"icon":null,"team_id":"77","flags":7,"max_participants":-1,"tags":["one","two"],"custom_install_url":"https://example.com/install","install_params":{"scopes":["bot"],"permissions":"0"},"integration_types_config":{"0":{"oauth2_install_params":{"scopes":["bot"],"permissions":"0"}}},"event_webhooks_url":null}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotMethod, gotPath, gotAuth, gotContentType, gotBody string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotMethod = r.Method
				gotPath = r.URL.Path
				gotAuth = r.Header.Get("Authorization")
				gotContentType = r.Header.Get("Content-Type")
				body, _ := io.ReadAll(r.Body)
				gotBody = string(body)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{
					"id": "123",
					"name": "Updated App",
					"description": "new description",
					"type": 4,
					"flags": 7,
					"flags_new": "7",
					"max_participants": -1,
					"tags": ["one", "two"],
					"verify_key": "key",
					"eligible_oauth2_scopes": ["identify"]
				}`)
			}))
			defer server.Close()

			c := New("token", nil, server.Client())
			c.BaseURL = server.URL

			app, err := c.UpdateApplication(context.Background(), snowflake.ID(123), tt.params)
			if err != nil {
				t.Fatalf("UpdateApplication error: %v", err)
			}
			if gotMethod != http.MethodPatch {
				t.Errorf("method = %s, want PATCH", gotMethod)
			}
			if gotPath != "/applications/123" {
				t.Errorf("path = %q, want /applications/123", gotPath)
			}
			if gotAuth != "Bot token" {
				t.Errorf("Authorization = %q, want Bot token", gotAuth)
			}
			if gotContentType != "application/json" {
				t.Errorf("Content-Type = %q, want application/json", gotContentType)
			}
			if gotBody != tt.wantBody {
				t.Errorf("body = %s, want %s", gotBody, tt.wantBody)
			}
			if app == nil {
				t.Fatal("application is nil")
			}
			if app.ID != 123 || app.Name != "Updated App" || app.Description != "new description" {
				t.Errorf("application = %+v", app)
			}
			if app.Type == nil || *app.Type != 4 {
				t.Errorf("Type = %v, want 4", app.Type)
			}
			if app.MaxParticipants == nil || *app.MaxParticipants != -1 {
				t.Errorf("MaxParticipants = %v, want -1", app.MaxParticipants)
			}
			if want := []string{"one", "two"}; !reflect.DeepEqual(app.Tags, want) {
				t.Errorf("Tags = %v, want %v", app.Tags, want)
			}
		})
	}
}

func TestUploadApplicationAttachment(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != "/applications/123/attachment" {
			t.Errorf("path = %q, want /applications/123/attachment", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bot token" {
			t.Errorf("Authorization = %q, want Bot token", got)
		}
		if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "multipart/form-data;") {
			t.Errorf("Content-Type = %q, want multipart/form-data", ct)
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("ParseMultipartForm: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if _, ok := r.MultipartForm.Value["payload_json"]; ok {
			t.Error("payload_json must not be sent")
		}
		if len(r.MultipartForm.File["files[0]"]) != 0 {
			t.Error("file must be sent as field \"file\", not files[0]")
		}
		files := r.MultipartForm.File["file"]
		if len(files) != 1 {
			t.Errorf("file field count = %d, want 1", len(files))
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if files[0].Filename != "embedded.png" {
			t.Errorf("filename = %q, want embedded.png", files[0].Filename)
		}
		if got := files[0].Header.Get("Content-Type"); got != "image/png" {
			t.Errorf("file Content-Type = %q, want image/png", got)
		}
		file, err := files[0].Open()
		if err != nil {
			t.Errorf("open uploaded file: %v", err)
		} else {
			defer file.Close()
			content, err := io.ReadAll(file)
			if err != nil || string(content) != "png-bytes" {
				t.Errorf("file content = %q, error = %v; want png-bytes", content, err)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{
			"attachment": {
				"id": "77",
				"filename": "embedded.png",
				"content_type": "image/png",
				"size": 9,
				"url": "https://cdn.example/embedded.png",
				"proxy_url": "https://proxy.example/embedded.png"
			}
		}`)
	}))
	defer server.Close()

	c := New("token", nil, &testHTTPClient{})
	c.BaseURL = server.URL

	file := FileFromBytes("embedded.png", []byte("png-bytes"))
	file.ContentType = "image/png"
	attachment, err := c.UploadApplicationAttachment(context.Background(), snowflake.ID(123), file)
	if err != nil {
		t.Fatalf("UploadApplicationAttachment error: %v", err)
	}
	if attachment == nil {
		t.Fatal("attachment is nil")
	}
	if attachment.ID != 77 || attachment.Filename != "embedded.png" || attachment.ContentType != "image/png" || attachment.Size != 9 {
		t.Errorf("attachment = %+v", attachment)
	}
	if attachment.URL != "https://cdn.example/embedded.png" || attachment.ProxyURL != "https://proxy.example/embedded.png" {
		t.Errorf("attachment URLs = %q, %q", attachment.URL, attachment.ProxyURL)
	}
}
