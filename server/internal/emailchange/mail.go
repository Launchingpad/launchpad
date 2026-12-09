package emailchange

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

// Mailer is the transport of these emails: the login service's login.MailSwitch
// in production (the transport a platform admin chose). It is the one sender;
// there is no second path (decisions-T88 #7).
type Mailer interface {
	Ready() bool
	SendText(ctx context.Context, to, subject, text string) error
}

// mailJob is one queued email. Its text can hold a secret (a code, a link), so
// a job is never logged.
type mailJob struct{ to, subject, text string }

// queue sends on a goroutine that main owns (Run), so a route answers in the
// same time whether or not an email goes out. It is bounded: when full, an
// email is dropped and one line is logged (no address, no text).
type queue struct {
	m       Mailer
	log     *slog.Logger
	jobs    chan mailJob
	timeout time.Duration
}

func newQueue(m Mailer, log *slog.Logger, size int) *queue {
	return &queue{m: m, log: log, jobs: make(chan mailJob, size), timeout: 15 * time.Second}
}

func (q *queue) enqueue(j mailJob) {
	select {
	case q.jobs <- j:
	default:
		q.log.Error("email-change queue is full; an email was not sent")
	}
}

func (q *queue) run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case j := <-q.jobs:
			q.sendOne(ctx, j)
		}
	}
}

func (q *queue) sendOne(ctx context.Context, j mailJob) {
	sctx, cancel := context.WithTimeout(ctx, q.timeout)
	defer cancel()
	if err := q.m.SendText(sctx, j.to, j.subject, j.text); err != nil {
		// A *login.MailError's text is safe: the step and a reply code.
		q.log.ErrorContext(ctx, "email-change email failed", "subject", j.subject, "err", err)
	}
}

// The email texts (decisions-T88 #7). Plain text, fixed words. The subjects
// hold no secret: the dev log mailer writes the subject, never the body. No text
// names the other address.

func newAddressCodeMail(code string) mailJob {
	return mailJob{
		subject: "Your Launchpad email confirm code",
		text: fmt.Sprintf("Your confirm code is %s\n\n"+
			"Enter it in Launchpad (Settings, Profile) to confirm this address as your login email.\n"+
			"It works once and expires in 1 hour. The change also needs an approval from the old address.\n"+
			"If you did not ask for it, you can ignore this email.\n", code),
	}
}

// takenAddressMail goes to an address that has an account (or is the caller's
// own). Only the owner of the address can read it.
func takenAddressMail() mailJob {
	return mailJob{
		subject: "Your Launchpad email address",
		text: "Someone asked to use this email address as the login email of a Launchpad account.\n\n" +
			"This address has an account already, so nothing changed.\n" +
			"If you did not ask, you can ignore this email.\n",
	}
}

func oldAddressNoticeMail(base, token, maskedNew string) mailJob {
	return mailJob{
		subject: "Launchpad: a change of your login email was requested",
		text: fmt.Sprintf("Someone asked to change the login email of your Launchpad account to %s.\n\n"+
			"The change happens only if you approve it. Open this link, then choose Approve or Cancel:\n%s\n\n"+
			"It works for 1 hour. If this was not you, choose Cancel. That also logs out every web and app session of your account.\n",
			maskedNew, Link(base, token)),
	}
}

func appliedOldMail() mailJob {
	return mailJob{
		subject: "Your Launchpad login email changed",
		text: "The login email of your Launchpad account was changed. From now on you log in with the new address.\n\n" +
			"If this was not you, ask an org admin for help.\n",
	}
}

func appliedNewMail(base string) mailJob {
	where := "the Launchpad web app"
	if base != "" {
		where = strings.TrimRight(base, "/") + "/login"
	}
	return mailJob{
		subject: "Your Launchpad login email changed",
		text: fmt.Sprintf("This address is now the login email of a Launchpad account.\n\n"+
			"Log in at %s with this address. You will get a one-time login code by email.\n", where),
	}
}

// Link is the link in the old-address mail. The token is in the URL fragment:
// no server, proxy or access log sees it (the setup and invite design).
func Link(base, token string) string {
	return strings.TrimRight(base, "/") + "/email-change#" + token
}

func leftOrgMail(slug string) mailJob {
	return mailJob{
		subject: "You left a Launchpad organization",
		text: fmt.Sprintf("You left the Launchpad organization %s. Your work there stays, with no author.\n\n"+
			"If this was not you, log in and review your sessions, or ask an org admin for help.\n", slug),
	}
}
