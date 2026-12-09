package platform

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"fmt"
)

// infoWebhookSeal is the HKDF info string of the outbound webhook scope
// (LAUN-312, decisions-T90 #7). A key independent of the settings, git, Slack,
// push and backup keys, from the same SETTINGS_ENCRYPTION_KEY: a blob of
// another scope never opens as a webhook blob. Never change it.
const infoWebhookSeal = "launchpad outbound_webhooks sealing v1"

// The sealed outbound webhook columns. Each blob is bound to its column and to
// the webhook ("owh.<org id>.<webhook id>").
const (
	WebhookColURL        = "outbound_webhooks.url_enc"
	WebhookColSecret     = "outbound_webhooks.secret_enc"
	WebhookColSecretPrev = "outbound_webhooks.secret_prev_enc"
)

// WebhookKeyring seals and opens the URL and the signing secrets of the org's
// outbound webhooks. The additional data is "webhook." + column + "." + scope,
// so a blob cannot be moved to another webhook, org or column.
type WebhookKeyring struct {
	aead cipher.AEAD
}

// NewWebhookKeyring derives the webhook sealing key from the 32-byte master key.
func NewWebhookKeyring(master []byte) (*WebhookKeyring, error) {
	if len(master) != 32 {
		return nil, fmt.Errorf("the settings key must be 32 bytes, got %d", len(master))
	}
	seal, err := hkdf.Key(sha256.New, master, nil, infoWebhookSeal, 32)
	if err != nil {
		return nil, fmt.Errorf("derive webhook sealing key: %w", err)
	}
	block, err := aes.NewCipher(seal)
	if err != nil {
		return nil, fmt.Errorf("aes: %w", err)
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, fmt.Errorf("gcm: %w", err)
	}
	return &WebhookKeyring{aead: aead}, nil
}

func webhookAAD(column, scope string) []byte { return []byte("webhook." + column + "." + scope) }

// SealFor encrypts plaintext for column of the row named by scope: nonce || ciphertext || tag.
func (k *WebhookKeyring) SealFor(column, scope string, plaintext []byte) []byte {
	return k.aead.Seal(nil, nil, plaintext, webhookAAD(column, scope))
}

// OpenFor decrypts a blob of column of the row named by scope. Any failure is ErrUnreadable.
func (k *WebhookKeyring) OpenFor(column, scope string, blob []byte) ([]byte, error) {
	pt, err := k.aead.Open(nil, nil, blob, webhookAAD(column, scope))
	if err != nil {
		return nil, ErrUnreadable
	}
	return pt, nil
}
