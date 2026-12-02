package client

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/tbdsux/minidis/discord"
)

var testOAuth2 = &OAuth2Config{
	ClientID:     "123",
	ClientSecret: "s3cr:et",
	RedirectURI:  "https://example.com/callback",
	Scopes:       []string{"identify", "guilds.join"},
}

func TestAuthorizeURL(t *testing.T) {
	tests := []struct {
		name string
		c    *OAuth2Config
		opts *AuthorizeOptions
		want url.Values
	}{
		{"code", testOAuth2, &AuthorizeOptions{Prompt: "consent", IntegrationType: discord.Some(discord.ApplicationIntegrationGuildInstall)}, url.Values{
			"client_id": {"123"}, "response_type": {"code"}, "scope": {"identify guilds.join"}, "state": {"xyz"},
			"redirect_uri": {"https://example.com/callback"}, "prompt": {"consent"}, "integration_type": {"0"},
		}},
		{"bot", &OAuth2Config{ClientID: "123", Scopes: []string{"bot", "applications.commands"}},
			&AuthorizeOptions{Permissions: discord.PermissionSendMessages, GuildID: "G", DisableGuildSelect: true}, url.Values{
				"client_id": {"123"}, "scope": {"bot applications.commands"}, "state": {"xyz"},
				"permissions": {"2048"}, "guild_id": {"G"}, "disable_guild_select": {"true"},
			}},
		{"bot with other scopes", &OAuth2Config{ClientID: "123", Scopes: []string{"bot", "identify"}}, nil, url.Values{
			"client_id": {"123"}, "scope": {"bot identify"}, "state": {"xyz"}, "response_type": {"code"},
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u, err := url.Parse(tt.c.AuthorizeURL("xyz", tt.opts))
			if err != nil {
				t.Fatal(err)
			}
			if base := u.Scheme + "://" + u.Host + u.Path; base != "https://discord.com/oauth2/authorize" {
				t.Errorf("base = %q", base)
			}
			if got := u.Query(); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("query = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestOAuth2TokenRequests(t *testing.T) {
	ctx := context.Background()
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("123:s3cr%3Aet"))

	tests := []struct {
		name string
		path string
		form url.Values
		call func(s *Session) (*discord.OAuth2Token, error)
	}{
		{"exchange", "/oauth2/token", url.Values{"grant_type": {"authorization_code"}, "code": {"CODE"}, "redirect_uri": {"https://example.com/callback"}},
			func(s *Session) (*discord.OAuth2Token, error) { return s.OAuth2Exchange(ctx, testOAuth2, "CODE") }},
		{"refresh", "/oauth2/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {"REFRESH"}},
			func(s *Session) (*discord.OAuth2Token, error) { return s.OAuth2Refresh(ctx, testOAuth2, "REFRESH") }},
		{"client credentials", "/oauth2/token", url.Values{"grant_type": {"client_credentials"}, "scope": {"identify guilds.join"}},
			func(s *Session) (*discord.OAuth2Token, error) { return s.OAuth2ClientCredentials(ctx, testOAuth2) }},
		{"revoke", "/oauth2/token/revoke", url.Values{"token": {"ACCESS"}},
			func(s *Session) (*discord.OAuth2Token, error) { return nil, s.OAuth2Revoke(ctx, testOAuth2, "ACCESS") }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newRESTSession(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" || r.URL.Path != tt.path {
					t.Errorf("request = %s %s", r.Method, r.URL.Path)
				}
				if got := r.Header.Get("Authorization"); got != wantAuth {
					t.Errorf("Authorization = %q, want %q", got, wantAuth)
				}
				if got := r.Header.Get("Content-Type"); got != "application/x-www-form-urlencoded" {
					t.Errorf("Content-Type = %q", got)
				}
				if err := r.ParseForm(); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(r.PostForm, tt.form) {
					t.Errorf("form = %v, want %v", r.PostForm, tt.form)
				}
				if tt.path == "/oauth2/token" {
					io.WriteString(w, `{"access_token":"A","token_type":"Bearer","expires_in":604800,"refresh_token":"R","scope":"identify"}`)
				}
			})

			before := time.Now()
			tok, err := tt.call(s)
			if err != nil {
				t.Fatal(err)
			}
			if tt.path != "/oauth2/token" {
				return
			}
			if tok.AccessToken != "A" || tok.TokenType != "Bearer" || tok.RefreshToken != "R" || tok.Scope != "identify" {
				t.Errorf("token = %+v", tok)
			}
			if exp := before.Add(604800 * time.Second); tok.Expiry.Before(exp.Add(-time.Second)) || tok.Expiry.After(time.Now().Add(604800*time.Second)) {
				t.Errorf("Expiry = %v, want about %v", tok.Expiry, exp)
			}
		})
	}
}

func TestOAuth2ErrorKeepsBotTokenAndSecrets(t *testing.T) {
	var botAuth string
	s := newRESTSession(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth2/token" {
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, `{"error":"invalid_client"}`)
			return
		}
		botAuth = r.Header.Get("Authorization")
		io.WriteString(w, `{"id":"1"}`)
	})

	_, err := s.OAuth2Exchange(context.Background(), testOAuth2, "CODE")
	var e *RESTError
	if !errors.As(err, &e) || e.StatusCode != http.StatusUnauthorized || e.Message != "invalid_client" {
		t.Fatalf("err = %v", err)
	}
	for _, secret := range []string{"s3cr", "CODE"} {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("error %q shows %q", err, secret)
		}
	}

	// A rejected client secret says nothing about the bot token.
	if _, err := s.CurrentUser(context.Background()); err != nil || botAuth != "Bot token" {
		t.Errorf("bot request after a rejected secret: %v, Authorization %q", err, botAuth)
	}
}

func TestOAuth2ErrorDescription(t *testing.T) {
	s := newRESTSession(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"error":"invalid_grant","error_description":"Invalid \"code\" in request."}`)
	})

	_, err := s.OAuth2Exchange(context.Background(), testOAuth2, "CODE")
	if want := `discord: POST /oauth2/token: 400 invalid_grant: Invalid "code" in request.`; err == nil || err.Error() != want {
		t.Errorf("err = %v, want %s", err, want)
	}
}
