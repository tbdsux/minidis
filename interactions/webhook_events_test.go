package interactions

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tbdsux/minidis/discord"
)

// newWebhookEventsHandler returns a handler that records the events it gets.
func newWebhookEventsHandler(t *testing.T) (http.Handler, ed25519.PrivateKey, func() []*discord.WebhookEvent) {
	t.Helper()

	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}

	var events []*discord.WebhookEvent
	h, err := New("token").WebhookEventsHandler(hex.EncodeToString(public), func(ctx context.Context, e *discord.WebhookEvent) {
		if _, ok := ctx.Deadline(); !ok {
			t.Error("the context has no deadline")
		}
		events = append(events, e)
	})
	if err != nil {
		t.Fatal(err)
	}
	return h, private, func() []*discord.WebhookEvent { return events }
}

func webhookEvent(eventType, data string) string {
	return fmt.Sprintf(`{"version":1,"application_id":"app","type":1,"event":{"type":%q,"timestamp":"2024-10-18T14:42:53.064834","data":%s}}`, eventType, data)
}

func TestWebhookEventsHandlerRejectsBadArguments(t *testing.T) {
	for _, key := range []string{"", "zz", strings.Repeat("ab", 31)} {
		if _, err := New("token").WebhookEventsHandler(key, func(context.Context, *discord.WebhookEvent) {}); err == nil {
			t.Errorf("key %q was accepted", key)
		}
	}

	public, _, _ := ed25519.GenerateKey(nil)
	if _, err := New("token").WebhookEventsHandler(hex.EncodeToString(public), nil); err == nil {
		t.Error("a nil handle was accepted")
	}
}

func TestWebhookEventsHandlerVerifiesRequests(t *testing.T) {
	h, key, events := newWebhookEventsHandler(t)
	_, otherKey, _ := ed25519.GenerateKey(nil)

	ping := `{"version":1,"application_id":"app","type":0}`
	event := webhookEvent("APPLICATION_DEAUTHORIZED", `{"user":{"id":"u1"}}`)

	unsigned := signedRequest(t, key, ping)
	unsigned.Header.Del("X-Signature-Ed25519")

	get := signedRequest(t, key, ping)
	get.Method = http.MethodGet

	stale := httptest.NewRequest(http.MethodPost, "/events", strings.NewReader(event))
	old := fmt.Sprint(time.Now().Add(-time.Hour).Unix())
	stale.Header.Set("X-Signature-Timestamp", old)
	stale.Header.Set("X-Signature-Ed25519", hex.EncodeToString(ed25519.Sign(key, []byte(old+event))))

	tests := []struct {
		name string
		req  *http.Request
		want int
	}{
		{"valid ping", signedRequest(t, key, ping), http.StatusNoContent},
		{"wrong key", signedRequest(t, otherKey, event), http.StatusUnauthorized},
		{"no signature", unsigned, http.StatusUnauthorized},
		{"stale event", stale, http.StatusUnauthorized},
		{"not a POST", get, http.StatusMethodNotAllowed},
		{"invalid JSON", signedRequest(t, key, "{"), http.StatusBadRequest},
		{"undecodable data", signedRequest(t, key, webhookEvent("APPLICATION_DEAUTHORIZED", `{"user":1}`)), http.StatusBadRequest},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, tt.req)

			if w.Code != tt.want {
				t.Fatalf("status = %d, want %d: %s", w.Code, tt.want, w.Body)
			}
			if tt.want == http.StatusNoContent && w.Body.Len() != 0 {
				t.Errorf("body = %q", w.Body)
			}
		})
	}

	if got := events(); len(got) != 0 {
		t.Errorf("rejected requests and pings reached the handler: %+v", got)
	}
}

func TestWebhookEventsHandlerDecodesEvents(t *testing.T) {
	tests := []struct {
		eventType string
		data      string
		check     func(d any) bool
	}{
		{"APPLICATION_AUTHORIZED", `{"integration_type":0,"scopes":["applications.commands"],"user":{"id":"u1"},"guild":{"id":"g1"}}`, func(d any) bool {
			e, ok := d.(*discord.ApplicationAuthorized)
			return ok && *e.IntegrationType == discord.ApplicationIntegrationGuildInstall && e.Scopes[0] == "applications.commands" && e.User.ID == "u1" && e.Guild.ID == "g1"
		}},
		{"APPLICATION_DEAUTHORIZED", `{"user":{"id":"u1"}}`, func(d any) bool {
			e, ok := d.(*discord.ApplicationDeauthorized)
			return ok && e.User.ID == "u1"
		}},
		{"ENTITLEMENT_CREATE", `{"id":"e1","sku_id":"s1","application_id":"app","user_id":"u1","type":4,"deleted":false,"consumed":false,"gift_code_flags":0,"promotion_id":null}`, func(d any) bool {
			e, ok := d.(*discord.EntitlementCreate)
			return ok && e.ID == "e1" && e.SKUID == "s1" && e.Type == discord.EntitlementTestModePurchase
		}},
		{"ENTITLEMENT_UPDATE", `{"id":"e1","sku_id":"s1","user_id":"u1","type":4}`, func(d any) bool {
			e, ok := d.(*discord.EntitlementUpdate)
			return ok && e.ID == "e1"
		}},
		{"ENTITLEMENT_DELETE", `{"id":"e1","sku_id":"s1","user_id":"u1","type":4,"deleted":true}`, func(d any) bool {
			e, ok := d.(*discord.EntitlementDelete)
			return ok && e.ID == "e1" && e.Deleted
		}},
		{"LOBBY_MESSAGE_CREATE", `{"id":"m1","type":0,"content":"hi","lobby_id":"l1","channel_id":"c1","author":{"id":"u1"},"metadata":{"k":"v"},"flags":65536,"application_id":"app"}`, func(d any) bool {
			e, ok := d.(*discord.LobbyMessageCreate)
			return ok && e.ID == "m1" && e.LobbyID == "l1" && e.Author.ID == "u1" && e.Metadata["k"] == "v" && e.Flags == 65536
		}},
		{"LOBBY_MESSAGE_UPDATE", `{"id":"m1","type":0,"content":"edited","lobby_id":"l1","channel_id":"c1","author":{"id":"u1"},"edited_timestamp":"2025-08-05T20:39:19.557970+00:00","flags":0,"timestamp":"2025-08-05T20:38:43.660000+00:00"}`, func(d any) bool {
			e, ok := d.(*discord.LobbyMessageUpdate)
			return ok && e.Content == "edited" && e.Timestamp.Minute() == 38 && e.EditedTimestamp.Minute() == 39
		}},
		{"LOBBY_MESSAGE_DELETE", `{"id":"m1","lobby_id":"l1"}`, func(d any) bool {
			e, ok := d.(*discord.LobbyMessageDelete)
			return ok && e.ID == "m1" && e.LobbyID == "l1"
		}},
		{"GAME_DIRECT_MESSAGE_CREATE", `{"id":"m1","type":0,"content":"hi","channel_id":"c1","author":{"id":"u1"},"timestamp":"2025-08-14T18:09:37.947000+00:00","application_id":"app","attachments":[],"channel":{"id":"c1","type":1,"recipients":[{"id":"u2"}]}}`, func(d any) bool {
			e, ok := d.(*discord.GameDirectMessageCreate)
			return ok && e.ID == "m1" && e.ApplicationID == "app" && e.Channel.Recipients[0].ID == "u2" && !e.Timestamp.IsZero()
		}},
		{"GAME_DIRECT_MESSAGE_UPDATE", `{"id":"m1","content":"edited","channel_id":"c1","author":{"id":"u1"},"recipient_id":"u2"}`, func(d any) bool {
			e, ok := d.(*discord.GameDirectMessageUpdate)
			return ok && e.Content == "edited" && e.RecipientID == "u2"
		}},
		{"GAME_DIRECT_MESSAGE_DELETE", `{"id":"m1","type":0,"content":"hi","channel_id":"c1","author":{"id":"u1"},"timestamp":"2025-08-20T17:01:44.725000+00:00","flags":0,"attachments":[],"components":[]}`, func(d any) bool {
			e, ok := d.(*discord.GameDirectMessageDelete)
			return ok && e.ID == "m1" && e.Author.ID == "u1"
		}},
		// Unknown events are passed on undecoded, and answered like the rest.
		{"QUEST_USER_ENROLLMENT", `{"quest_id":"q1"}`, func(d any) bool {
			raw, ok := d.(json.RawMessage)
			return ok && string(raw) == `{"quest_id":"q1"}`
		}},
	}

	for _, tt := range tests {
		t.Run(tt.eventType, func(t *testing.T) {
			h, key, events := newWebhookEventsHandler(t)

			w := httptest.NewRecorder()
			h.ServeHTTP(w, signedRequest(t, key, webhookEvent(tt.eventType, tt.data)))

			if w.Code != http.StatusNoContent || w.Body.Len() != 0 {
				t.Fatalf("status = %d body = %q", w.Code, w.Body)
			}
			got := events()
			if len(got) != 1 {
				t.Fatalf("handler called %d times", len(got))
			}
			if e := got[0]; e.Type != tt.eventType || e.Timestamp != "2024-10-18T14:42:53.064834" || !tt.check(e.Data) {
				t.Errorf("event = %+v, data = %+v", e, e.Data)
			}
		})
	}
}
