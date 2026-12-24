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

func TestAuthorizeURLWithPKCE(t *testing.T) {
	// The example of RFC 7636, appendix B.
	u, err := url.Parse(testOAuth2.AuthorizeURL("xyz", &AuthorizeOptions{Verifier: "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"}))
	if err != nil {
		t.Fatal(err)
	}
	if q := u.Query(); q.Get("code_challenge") != "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM" || q.Get("code_challenge_method") != "S256" {
		t.Errorf("query = %v", q)
	}
	if strings.Contains(u.String(), "dBjft") {
		t.Error("the URL has the verifier")
	}

	a, b := OAuth2Verifier(), OAuth2Verifier()
	if len(a) < 43 || a == b || strings.Trim(a, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_") != "" {
		t.Errorf("verifiers %q and %q", a, b)
	}
}

func TestOAuth2WithoutSecret(t *testing.T) {
	public := &OAuth2Config{ClientID: "123", RedirectURI: "https://example.com/callback"}
	var form url.Values
	s := newRESTSession(t, func(w http.ResponseWriter, r *http.Request) {
		if auth, ok := r.Header["Authorization"]; ok {
			t.Errorf("Authorization = %q, want none", auth)
		}
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		form = r.PostForm
		io.WriteString(w, `{"access_token":"A"}`)
	})

	if _, err := s.OAuth2ExchangePKCE(context.Background(), public, "CODE", "VERIFIER"); err != nil {
		t.Fatal(err)
	}
	if want := (url.Values{"grant_type": {"authorization_code"}, "code": {"CODE"}, "redirect_uri": {"https://example.com/callback"},
		"code_verifier": {"VERIFIER"}, "client_id": {"123"}}); !reflect.DeepEqual(form, want) {
		t.Errorf("form = %v, want %v", form, want)
	}

	if _, err := s.OAuth2Refresh(context.Background(), public, "REFRESH"); err != nil {
		t.Fatal(err)
	}
	if want := (url.Values{"grant_type": {"refresh_token"}, "refresh_token": {"REFRESH"}, "client_id": {"123"}}); !reflect.DeepEqual(form, want) {
		t.Errorf("form = %v, want %v", form, want)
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
		{"exchange with PKCE", "/oauth2/token", url.Values{"grant_type": {"authorization_code"}, "code": {"CODE"}, "redirect_uri": {"https://example.com/callback"}, "code_verifier": {"V"}},
			func(s *Session) (*discord.OAuth2Token, error) {
				return s.OAuth2ExchangePKCE(ctx, testOAuth2, "CODE", "V")
			}},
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

func TestBearerEndpoints(t *testing.T) {
	ctx := context.Background()
	perms := []*discord.ApplicationCommandPermission{{ID: "R", Type: discord.ApplicationCommandPermissionRole, Permission: true}}

	tests := []struct {
		want, body string // the request, and its JSON body
		call       func(s *Session) error
	}{
		{"GET /oauth2/@me", "", func(s *Session) error { _, err := s.CurrentAuthorization(ctx); return err }},
		{"GET /users/@me/connections", "", func(s *Session) error { _, err := s.CurrentUserConnections(ctx); return err }},
		{"GET /users/@me/applications/A/role-connection", "", func(s *Session) error {
			_, err := s.CurrentUserRoleConnection(ctx, "A")
			return err
		}},
		{"DELETE /users/@me/applications/A/role-connection", "", func(s *Session) error { return s.CurrentUserRoleConnectionDelete(ctx, "A") }},
		{"GET /users/@me/guilds/G/member", "", func(s *Session) error { _, err := s.CurrentUserGuildMember(ctx, "G"); return err }},
		{"PUT /users/@me/applications/A/role-connection", `{"platform_name":"P","metadata":{"level":"3"}}`, func(s *Session) error {
			_, err := s.CurrentUserRoleConnectionSet(ctx, "A", &discord.ApplicationRoleConnection{PlatformName: "P", Metadata: map[string]string{"level": "3"}})
			return err
		}},
		{"PUT /applications/A/guilds/G/commands/C/permissions", `{"permissions":[{"id":"R","type":1,"permission":true}]}`, func(s *Session) error {
			_, err := s.ApplicationCommandPermissionsEdit(ctx, "A", "G", "C", perms)
			return err
		}},
		{"PUT /applications/A/guilds/G/commands/C/permissions", `{"permissions":[]}`, func(s *Session) error {
			_, err := s.ApplicationCommandPermissionsEdit(ctx, "A", "G", "C", nil)
			return err
		}},
	}

	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			var got, auth, body string
			s := newRESTSession(t, func(w http.ResponseWriter, r *http.Request) {
				got, auth = r.Method+" "+r.URL.RequestURI(), r.Header.Get("Authorization")
				b, _ := io.ReadAll(r.Body)
				body = string(b)
				w.WriteHeader(http.StatusNoContent)
			})
			s.Token = "Bearer user-token"

			if err := tt.call(s); err != nil {
				t.Fatal(err)
			}
			if got != tt.want || auth != "Bearer user-token" || body != tt.body {
				t.Errorf("got %s with %q and body %s, want %s with the Bearer token and body %s", got, auth, body, tt.want, tt.body)
			}
		})
	}

	if _, err := New("Bearer t").ApplicationCommandPermissionsEdit(ctx, "A", "", "C", perms); !errors.Is(err, errNoPermissionGuild) {
		t.Errorf("without a guild: %v", err)
	}
}

func TestCurrentAuthorizationDecodes(t *testing.T) {
	s := newRESTSession(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"application":{"id":"A"},"scopes":["guilds.join","identify"],"expires":"2021-01-23T02:33:17.017000+00:00","user":{"id":"U"}}`)
	})

	a, err := s.CurrentAuthorization(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2021, 1, 23, 2, 33, 17, 17000000, time.UTC)
	if a.Application.ID != "A" || len(a.Scopes) != 2 || !a.Expires.Equal(want) || a.User.ID != "U" {
		t.Errorf("authorization = %+v", a)
	}
}

func TestGuildMemberAdd(t *testing.T) {
	ctx := context.Background()
	params := &discord.GuildMemberAddParams{AccessToken: "user-token", Roles: []string{"R"}}

	body := captureBody(t, `{"user":{"id":"U"}}`, func(s *Session) error {
		m, err := s.GuildMemberAdd(ctx, "G", "U", params)
		if err == nil && (m == nil || m.User.ID != "U") {
			t.Errorf("member = %+v", m)
		}
		return err
	})
	if len(body) != 2 || body["access_token"] != "user-token" {
		t.Errorf("body = %v", body)
	}

	// 204 when the user is already a member.
	var got, auth string
	s := newRESTSession(t, func(w http.ResponseWriter, r *http.Request) {
		got, auth = r.Method+" "+r.URL.Path, r.Header.Get("Authorization")
		w.WriteHeader(http.StatusNoContent)
	})
	m, err := s.GuildMemberAdd(ctx, "G", "U", params)
	if err != nil || m != nil || got != "PUT /guilds/G/members/U" || auth != "Bot token" {
		t.Errorf("already a member: %+v, %v, %s with %q", m, err, got, auth)
	}
}
