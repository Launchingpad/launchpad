package platform

import (
	"bytes"
	"errors"
	"testing"
)

// LAUN-312: a webhook blob opens only for its own column and scope, and only
// with the webhook key (not the push, Slack, git or settings key).
func TestWebhookKeyringBindsColumnAndScope(t *testing.T) {
	master := bytes.Repeat([]byte{9}, 32)
	k, err := NewWebhookKeyring(master)
	if err != nil {
		t.Fatal(err)
	}
	blob := k.SealFor(WebhookColSecret, "owh.o.w", []byte("whsec_x"))
	if pt, err := k.OpenFor(WebhookColSecret, "owh.o.w", blob); err != nil || string(pt) != "whsec_x" {
		t.Fatalf("round trip = %q, %v", pt, err)
	}
	for name, c := range map[string][2]string{
		"other scope":  {WebhookColSecret, "owh.o.x"},
		"other column": {WebhookColSecretPrev, "owh.o.w"},
		"url column":   {WebhookColURL, "owh.o.w"},
	} {
		if _, err := k.OpenFor(c[0], c[1], blob); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s opened: %v", name, err)
		}
	}
	for name, other := range map[string]func() ([]byte, error){
		"push key": func() ([]byte, error) {
			p, _ := NewPushKeyring(master)
			return p.OpenFor(WebhookColSecret, "owh.o.w", blob)
		},
		"slack key": func() ([]byte, error) {
			p, _ := NewSlackKeyring(master)
			return p.OpenFor(WebhookColSecret, "owh.o.w", blob)
		},
		"git key": func() ([]byte, error) {
			p, _ := NewGitKeyring(master)
			return p.OpenFor(WebhookColSecret, "owh.o.w", blob)
		},
	} {
		if _, err := other(); !errors.Is(err, ErrUnreadable) {
			t.Errorf("the %s opened a webhook blob: %v", name, err)
		}
	}
	another, _ := NewWebhookKeyring(bytes.Repeat([]byte{8}, 32))
	if _, err := another.OpenFor(WebhookColSecret, "owh.o.w", blob); !errors.Is(err, ErrUnreadable) {
		t.Errorf("another master key opened it: %v", err)
	}
	if _, err := NewWebhookKeyring(master[:16]); err == nil {
		t.Error("a short key was accepted")
	}
}
