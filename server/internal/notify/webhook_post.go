package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"devops/internal/events"
	"devops/internal/netguard"
)

// The outbound webhooks (LAUN-312, docs/internal/decisions-T90-outbound-webhooks.md).
// This file is the one place that signs and posts a webhook delivery. The POST
// goes through the SAME guarded client as the chat services (built by
// netguard.NewClient: public addresses only at dial, no redirect, no proxy).
// Nothing here logs or returns the URL, the secret, the signature or a reply:
// an error is a fixed word (ChatError) and the status code.

// The deliverable resource types, the part of an event type before the dot
// (T90 #11), in the order the page shows them.
var WebhookResources = []string{"issue", "comment", "relation", "attachment", "reaction",
	"project", "project_update", "milestone", "document", "cycle"}

// WebhookEventTypes are the event types a webhook can be narrowed to (T124 #3):
// every type of the ten resources the feed emits. WebhookResourceOf maps each
// to its resource.
var WebhookEventTypes = []string{
	events.IssueCreated, events.IssueUpdated, events.IssueDeleted, events.IssueMoved,
	events.CommentCreated, events.CommentUpdated, events.CommentDeleted,
	events.RelationCreated, events.RelationDeleted,
	events.AttachmentCreated, events.AttachmentDeleted,
	events.ReactionAdded, events.ReactionRemoved,
	events.ProjectCreated, events.ProjectUpdated, events.ProjectDeleted, events.ProjectUpdateDue, events.ProjectMemberAdded, events.ProjectMemberRemoved,
	events.ProjectUpdateCreated, events.ProjectUpdateEdited, events.ProjectUpdateDeleted,
	events.MilestoneCreated, events.MilestoneUpdated, events.MilestoneDeleted, events.MilestoneConverted,
	events.DocumentCreated, events.DocumentUpdated,
	events.CycleCreated, events.CycleUpdated, events.CycleCompleted, events.CycleDeleted,
}

// WebhookAutoDisableAfter is how many dead deliveries in a row switch a webhook
// off (T124 #5). A fixed constant, no setting.
const WebhookAutoDisableAfter = 10

// Limits of the outbound webhooks (T90 #2, #18, #8).
const (
	WebhookMaxPerOrg      = 10
	WebhookMaxName        = 40
	WebhookRateCap        = 1000
	WebhookSecretOverlap  = 24 * time.Hour
	WebhookSecretPrefix   = "whsec_"
	WebhookSignatureLabel = "Launchpad-Signature"
	WebhookUserAgent      = "Launchpad-Webhooks/1"
	// WebhookMaxBody bounds one delivery body (the payload is ids; this is a guard).
	WebhookMaxBody = 64 << 10
)

// WebhookResourceOf maps an event type to its resource type, or "" when the
// type is never delivered (org settings, admin data, team events, T90 #11).
func WebhookResourceOf(eventType string) string {
	res, _, ok := strings.Cut(eventType, ".")
	if !ok {
		return ""
	}
	for _, r := range WebhookResources {
		if r == res {
			return res
		}
	}
	return ""
}

// NewWebhookSecret makes a signing secret: 32 random bytes, "whsec_" and
// base64url without padding.
func NewWebhookSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return WebhookSecretPrefix + base64.RawURLEncoding.EncodeToString(b), nil
}

// WebhookSignature is the value of the Launchpad-Signature header: the
// timestamp and one lowercase hex HMAC-SHA256 per secret over "<t>.<body>"
// (T90 #9). The current secret comes first.
func WebhookSignature(secrets []string, t time.Time, body []byte) string {
	ts := strconv.FormatInt(t.Unix(), 10)
	var b strings.Builder
	b.WriteString("t=" + ts)
	for _, s := range secrets {
		m := hmac.New(sha256.New, []byte(s))
		m.Write([]byte(ts))
		m.Write([]byte{'.'})
		m.Write(body)
		b.WriteString(",v1=" + hex.EncodeToString(m.Sum(nil)))
	}
	return b.String()
}

var (
	webhookIdent  = regexp.MustCompile(`^[A-Za-z0-9]{1,16}-[0-9]{1,10}$`)
	webhookWord   = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
	webhookChange = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.]{0,63}$`)
)

// webhookData filters a stored feed payload through the ALLOWLIST of T90 #10:
// a key is kept only when it is an id (`id`, or a key ending in Id or Ids
// whose value is a uuid, null or a list of uuids), or one of the fixed-shape
// keys below. Every other key (names, titles, text, counts) is dropped, so a
// key added to a payload later is not sent until this function names it.
func webhookData(raw json.RawMessage) map[string]any {
	out := map[string]any{}
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return out
	}
	for k, v := range m {
		switch {
		case k == "id" || strings.HasSuffix(k, "Id"):
			if id, ok := webhookUUIDOrNull(v); ok {
				out[k] = id
			}
		case strings.HasSuffix(k, "Ids"):
			var ss []string
			if json.Unmarshal(v, &ss) != nil || len(ss) > 100 {
				continue
			}
			ok := true
			for _, s := range ss {
				if _, err := uuid.Parse(s); err != nil {
					ok = false
				}
			}
			if ok {
				out[k] = ss
			}
		case k == "identifier":
			var s string
			if json.Unmarshal(v, &s) == nil && webhookIdent.MatchString(s) {
				out[k] = s
			}
		case k == "reason" || k == "kind" || k == "action" || k == "source" || k == "targetType":
			var s string
			if json.Unmarshal(v, &s) == nil && webhookWord.MatchString(s) {
				out[k] = s
			}
		case k == "changes":
			var ss []string
			if json.Unmarshal(v, &ss) != nil || len(ss) > 64 {
				continue
			}
			ok := true
			for _, s := range ss {
				if !webhookChange.MatchString(s) {
					ok = false
				}
			}
			if ok {
				out[k] = ss
			}
		case k == "emoji":
			var s string
			if json.Unmarshal(v, &s) == nil && webhookEmojiOK(s) {
				out[k] = s
			}
		}
	}
	return out
}

func webhookUUIDOrNull(v json.RawMessage) (any, bool) {
	if bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
		return nil, true
	}
	var s string
	if json.Unmarshal(v, &s) != nil {
		return nil, false
	}
	if _, err := uuid.Parse(s); err != nil {
		return nil, false
	}
	return s, true
}

// webhookEmojiOK is a guard, not the emoji rule (T41, checked at write): at
// most 32 bytes, valid UTF-8, no letter, space or control character.
func webhookEmojiOK(s string) bool {
	if s == "" || len(s) > 32 || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// WebhookEnvelope is the body of one delivery (T90 #10).
type WebhookEnvelope struct {
	ID        uuid.UUID      `json:"id"`
	Type      string         `json:"type"`
	CreatedAt time.Time      `json:"createdAt"`
	OrgID     uuid.UUID      `json:"orgId"`
	TeamID    uuid.UUID      `json:"teamId"`
	Seq       int64          `json:"seq"`
	Entity    WebhookEntity  `json:"entity"`
	ActorID   *uuid.UUID     `json:"actorId"`
	Data      map[string]any `json:"data"`
}

// WebhookEntity names the thing the event is about.
type WebhookEntity struct {
	Type string    `json:"type"`
	ID   uuid.UUID `json:"id"`
}

// WebhookPoster signs and posts deliveries. Build it with NewWebhookPoster.
type WebhookPoster struct {
	client *http.Client
}

// NewWebhookPoster returns a poster on the guarded client. client must come
// from netguard.NewClient (NewChatClient): the one dial guard. A nil client
// posts nothing and returns chat_blocked.
func NewWebhookPoster(client *http.Client) *WebhookPoster { return &WebhookPoster{client: client} }

// Post sends one signed delivery. rawURL is the opened URL, checked again here
// by the custom-webhook rules, so a row written another way still cannot reach
// another kind of host. secrets are the active signing secrets, current first.
// It returns the HTTP status (0 when none) and nil or a *ChatError.
func (p *WebhookPoster) Post(ctx context.Context, rawURL string, secrets []string, eventType string,
	deliveryID uuid.UUID, body []byte, now time.Time) (int, error) {
	if p == nil || p.client == nil || len(secrets) == 0 {
		return 0, &ChatError{Word: ChatBlocked}
	}
	u, err := ParseCustomWebhook(rawURL)
	if err != nil {
		return 0, &ChatError{Word: ChatBlocked}
	}
	ctx, cancel := context.WithTimeout(ctx, ChatPostTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return 0, &ChatError{Word: ChatBlocked}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", WebhookUserAgent)
	req.Header.Set("Launchpad-Event", eventType)
	req.Header.Set("Launchpad-Delivery", deliveryID.String())
	req.Header.Set(WebhookSignatureLabel, WebhookSignature(secrets, now, body))
	resp, err := p.client.Do(req)
	if err != nil {
		// err is a *url.Error that holds the URL: map it to a word, drop it.
		if errors.Is(err, netguard.ErrRefused) {
			return 0, &ChatError{Word: ChatBlocked}
		}
		return 0, &ChatError{Word: ChatUnreachable}
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	c := resp.StatusCode
	switch {
	case c >= 200 && c < 300:
		return c, nil
	case c >= 300 && c < 400:
		return c, &ChatError{Word: ChatRedirect}
	case c == http.StatusTooManyRequests:
		return c, &ChatError{Word: ChatRateLimited, RetryAfter: retryAfter(resp.Header.Get("Retry-After"))}
	case c == http.StatusGone:
		return c, &ChatError{Word: ChatGone}
	case c == http.StatusNotFound || c == http.StatusRequestTimeout || c == http.StatusTooEarly:
		return c, &ChatError{Word: ChatUnavailable} // retried (T90 #16)
	case c >= 400 && c < 500:
		return c, &ChatError{Word: ChatRejected}
	default:
		return c, &ChatError{Word: ChatUnavailable}
	}
}
