package interactions

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/tbdsux/minidis/discord"
)

// WebhookEventsHandler returns an http.Handler for the app's Webhook Events
// URL, which receives events such as APPLICATION_AUTHORIZED and
// ENTITLEMENT_CREATE over HTTP. publicKey is the same as for HTTPHandler, and
// the handler works alongside the gateway or HTTPHandler.
//
// Requests are verified with the public key, stale ones are rejected, and
// Discord's PING is answered. handle is called with each event, with e.Data
// decoded according to e.Type, and the request is answered with 204 when it
// returns. Discord waits 3 seconds for the answer, so ctx, the request's, is
// canceled after them: start longer work in its own goroutine. Discord retries
// events that are not answered in time, so an event may arrive more than once.
func (m *Minidis) WebhookEventsHandler(publicKey string, handle func(ctx context.Context, e *discord.WebhookEvent)) (http.Handler, error) {
	key, err := parsePublicKey(publicKey)
	if err != nil {
		return nil, err
	}
	if handle == nil {
		return nil, errors.New("interactions: WebhookEventsHandler needs a handle function")
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, timestamp, ok := verifiedBody(w, r, key)
		if !ok {
			return
		}

		p := &discord.WebhookEventPayload{}
		if err := json.Unmarshal(body, p); err != nil {
			http.Error(w, "invalid webhook event", http.StatusBadRequest)
			return
		}

		// As in HTTPHandler, PINGs are exempt from the clock check.
		if p.Type == discord.WebhookEventPayloadEvent && p.Event != nil {
			if !fresh(timestamp, time.Now()) {
				http.Error(w, "stale request signature; check the server's clock", http.StatusUnauthorized)
				return
			}

			ctx, cancel := context.WithTimeout(r.Context(), responseWindow)
			defer cancel()
			handle(ctx, p.Event)
		}

		w.WriteHeader(http.StatusNoContent)
	}), nil
}
