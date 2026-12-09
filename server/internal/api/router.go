// Package api is the HTTP layer: the route tree, the cross-cutting
// middlewares and thin handlers over internal/tracker. The route tree here is
// the authority; api/openapi.yaml must describe exactly these routes
// (TestOpenAPIMatchesRoutes).
package api

import (
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"devops/api"
	"devops/internal/audit"
	"devops/internal/auth"
	"devops/internal/backupapi"
	"devops/internal/calfeed"
	"devops/internal/emailchange"
	"devops/internal/events"
	"devops/internal/httpx"
	"devops/internal/idempotency"
	"devops/internal/importjob"
	"devops/internal/login"
	"devops/internal/moveapi"
	"devops/internal/notify"
	"devops/internal/platform"
	"devops/internal/setup"
	"devops/internal/signup"
	"devops/internal/tracker"
)

// Server holds the handler dependencies.
type Server struct {
	// exports limits the org data export (LAUN-324, decisions-T56): at most
	// three at once and one for each user.
	exports exportLimiter
	// insights bounds the concurrent GET /insights reads (LAUN-304).
	insights insightsLimiter
	// searches caps concurrent GET /search calls for each user and org (LAUN-372).
	searches searchLimiter
	// ExportWriteTimeout is the rolling write deadline of an export stream
	// (0: 60 s); tests shorten it.
	ExportWriteTimeout time.Duration
	// exportBeforeStream is a test hook that runs after the snapshot is open and
	// before the first row is written.
	exportBeforeStream func() error
	svc                *tracker.Service
	// Audit is the audit log (LAUN-321, decisions-T89). NewServer makes it.
	Audit  *audit.Service
	authn  *auth.Authenticator
	broker *events.Broker
	idem   func(http.Handler) http.Handler
	pool   *pgxpool.Pool
	log    *slog.Logger
	// notify serves the preference, follow and subscription routes
	// (LAUN-32). NewServer makes it; main sets its mail check.
	notify *notify.Service
	// cal makes the cycle calendar feed (LAUN-269, decisions-T77). NewServer makes it.
	cal *calfeed.Service
	// mintLimit limits token creation by web sessions (decisions-T11 #6).
	mintLimit *mintLimiter
	// gitLimit limits the routes that call a git host (T17 #28).
	gitLimit *gitLimiter

	// SSE timing; tests shorten them.
	SSEHeartbeat time.Duration
	SSEPoll      time.Duration
	// eventStreamPage is the page size of an event stream drain (0: the
	// default); eventPageHook runs before each page with the cursor. Tests
	// only (T20 #56).
	eventStreamPage int
	eventPageHook   func(after int64)

	// Web login (T6a). Login nil answers 503 login_unavailable on every
	// /auth route. SecureCookies sets Secure on the session cookies (off
	// only on a local dev server). CORSOrigins are the exact web origins
	// that get CORS headers; empty means none. Set them before Routes.
	Login         *login.Service
	SecureCookies bool
	CORSOrigins   []string

	// First-run setup. Nil: GET /setup says setupRequired false
	// and POST /setup answers 409 setup_complete. main always sets it.
	Setup *setup.Service

	// Move an install (LAUN-249, decisions-T46): the export ticket and
	// stream under /platform/move and the public POST /setup/restore. Nil:
	// they answer 404. main sets it.
	Move *moveapi.Service

	// Platform settings: mail provider and sign-up mode. Nil:
	// the /platform routes answer 404. main always sets it.
	Platform *platform.Service

	// Scheduled backups (LAUN-69, decisions-T16 #43): the /platform/backups
	// routes. Nil: they answer 404. main sets it.
	Backups *backupapi.Service

	// The org's chat services (LAUN-204, decisions-T36): the /chat-services
	// routes (they replace the /slack routes of LAUN-198). Nil: they answer 404.
	// main sets it.
	Chat *notify.ChatAdmin

	// The org's outbound webhooks (LAUN-312, decisions-T90): the /webhooks
	// routes. Nil: they answer 404. main sets it.
	Webhooks *notify.WebhookAdmin

	// Mobile push (LAUN-197, decisions-T35): the org's relay routes and a
	// member's devices. Nil: they answer 404. main sets it.
	Push *notify.PushService

	// A member's own webhooks (LAUN-229, decisions-T40): the /me/webhooks
	// routes. Nil: they answer 404. main sets it.
	Personal *notify.PersonalWebhooks

	// The web Linear import (LAUN-8, decisions-T17 #36 to #45). Nil: the
	// /import routes answer 404. main sets it.
	Import *importjob.Manager

	// Sign-up requests and invites. Nil: the public routes
	// answer 403 signup_unavailable (accept: 401 invalid_invite) and the
	// org routes 404. main always sets it.
	Signup *signup.Service
	// EmailChange is the change of the login email (LAUN-298, decisions-T88).
	// Nil: its routes answer 503 login_unavailable (the public one 401).
	EmailChange *emailchange.Service
	// TrustedProxies (TRUSTED_PROXY_CIDRS) decide whose forwarding headers
	// pick the client address of the per-client sign-up limits
	// (clientip.go). Empty: none is trusted.
	TrustedProxies []netip.Prefix

	// UnsubscribeFloor is the least time POST /notifications/unsubscribe/{token}
	// takes (LAUN-34). NewServer sets DefaultUnsubscribeFloor; tests set 0.
	UnsubscribeFloor time.Duration
	unsub            *unsubLimiter

	// The signed-body git webhooks (GitHub, Bitbucket; LAUN-5, T17 #14): the budget of
	// in-flight unsigned body bytes and the body read deadline.
	// NewServer sets the defaults; SetGitWebhookLimits changes them.
	gitBudget       *byteBudget
	gitReadDeadline time.Duration
	// warnOnce state: one WARN per key per minute.
	gitWarnMu  sync.Mutex
	gitWarnAt  map[string]time.Time
	gitWarnNow func() time.Time
}

// NewServer wires a Server.
func NewServer(svc *tracker.Service, authn *auth.Authenticator, broker *events.Broker,
	idem func(http.Handler) http.Handler, pool *pgxpool.Pool, log *slog.Logger) *Server {
	return &Server{Audit: audit.New(pool, log, nil), svc: svc, authn: authn, broker: broker, idem: idem, pool: pool, log: log, notify: notify.New(pool), cal: calfeed.New(pool),
		mintLimit:        newMintLimiter(time.Now),
		gitLimit:         newGitLimiter(time.Now),
		unsub:            newUnsubLimiter(time.Now),
		gitBudget:        newByteBudget(DefaultGitWebhookBudget),
		gitReadDeadline:  DefaultGitWebhookReadDeadline,
		gitWarnAt:        map[string]time.Time{},
		gitWarnNow:       time.Now,
		UnsubscribeFloor: DefaultUnsubscribeFloor,
		SSEHeartbeat:     15 * time.Second, SSEPoll: 10 * time.Second, SecureCookies: true}
}

// Routes builds the route tree.
func (s *Server) Routes() chi.Router {
	r := chi.NewRouter()
	// The authenticator reads the same cookie names this server sets.
	// SecureCookies must be set BEFORE Routes() is called: the names are
	// chosen here, once, from its value.
	s.authn.UseCookieNames(s.cookieNames())
	r.Use(s.baseMiddleware()...)
	r.NotFound(func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteError(w, http.StatusNotFound, httpx.CodeNotFound, "route not found")
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteError(w, http.StatusMethodNotAllowed, httpx.CodeMethodNotAllowed, "method not allowed")
	})

	r.Get("/healthz", s.health) // public

	// Idempotency (s.idem) sits AFTER each route's scope check, so a stored
	// response is only ever replayed to a token allowed to make the request.
	read := auth.RequireScope(auth.ScopeRead)
	write := auth.RequireScope(auth.ScopeWrite)
	admin := auth.RequireScope(auth.ScopeAdmin)

	r.Route("/api/v1", func(r chi.Router) {
		r.Get("/openapi.yaml", func(w http.ResponseWriter, _ *http.Request) { // public
			w.Header().Set("Content-Type", "application/yaml")
			_, _ = w.Write(openapi.OpenAPI)
		})
		// Login (public). These routes never read a session cookie, so a
		// cookie cannot stand in for the code. Never idempotent: the verify
		// response carries the session.
		r.With(idempotency.Reject).Post("/auth/otp", s.requestLoginCode)
		r.With(idempotency.Reject).Post("/auth/otp/verify", s.verifyLoginCode)
		// First-run setup (public). The link token in the body is
		// the credential; the response carries a session and the first
		// admin token, so it is never idempotent. It reads no cookie.
		r.Get("/setup", s.getSetup)
		r.With(idempotency.Reject).Post("/setup", s.completeSetup)
		// Restore a bundle into the empty install (LAUN-249, public). The setup
		// link (X-Launchpad-Setup-Token) is the credential and is checked before
		// the body is read; no limiter and no Idempotency-Key middleware sit in
		// front of it (idempotency.Reject only refuses the header: the answer
		// holds a session and a token). It streams, so it reads no JSON.
		r.With(idempotency.Reject).Post("/setup/restore", s.restoreMove)
		// Sign-up requests and invite acceptance (public;
		// decisions-T12). The /auth/otp shape: JSON only, never
		// idempotent (accept returns a session), a floor and limits, an
		// answer that says nothing about who exists. They read no cookie.
		r.With(idempotency.Reject).Post("/signups", s.requestSignup)
		r.With(idempotency.Reject).Post("/signups/confirm", s.confirmSignup)
		r.With(idempotency.Reject).Post("/invites/accept", s.acceptInvite)
		// The link in the mail to the OLD address of an email change (LAUN-298,
		// decisions-T88 #3): approve or cancel. Public, the token in the body is the
		// credential. The /auth/otp shape: JSON only, never idempotent, a floor,
		// limits, one answer for every failure, no cookie.
		r.With(idempotency.Reject).Post("/email-change/old-address", s.decideEmailChange)
		// One-click unsubscribe of a notification email (LAUN-34, public;
		// decisions-T13 #25). The token in the path is the credential: never
		// logged (logPath), never idempotency-stored, 204 for any token.
		// GET is not registered: it answers 405 and does nothing.
		r.With(idempotency.Reject).Post("/notifications/unsubscribe/{token}", s.unsubscribeNotifications)
		// The cycle calendar feed (LAUN-269, decisions-T77, public). A calendar
		// app sends no login, so the token in the path is the credential: checked
		// first (its sha256 against the stored one), 404 for any token that is not
		// live, never logged (logPath), no Idempotency-Key, no limiter in front of
		// the check. GET and HEAD only (HEAD is the same check, no body); the rest answer 405.
		r.Get("/calendar/{file}", s.calendarFeed)
		r.Head("/calendar/{file}", s.calendarFeed)

		// GitLab webhook (T5). Public on purpose: GitLab sends no
		// bearer token or cookie, it proves itself with X-Gitlab-Token, which
		// the handler checks (constant time) before it reads the body. It is
		// outside Authenticate and RequireOrgMember, and no rate limiter sits
		// in front of it, so a burst of real events is never refused
		// (decisions-T5). No Idempotency-Key middleware: its idempotency is
		// gitlab.DeliveryKeys (GitLab's own Idempotency-Key when sent AND the
		// Event UUID, each plus the MR; both are recorded, either seen before
		// is a duplicate), and nothing may answer before the token check.
		r.Post("/orgs/{org}/integrations/gitlab/webhook", s.gitlabWebhook)

		// GitHub webhook (LAUN-5, T17 #14). Public like the GitLab one, but
		// GitHub signs the BODY, so the handler reads it before the check:
		// org and integration lookup, signature header shape, Content-Length
		// (411, 413), the in-flight byte budget (503), a read deadline, then
		// the HMAC. No rate limiter and no Idempotency-Key middleware in front
		// (its idempotency is the delivery GUID, github.DeliveryKeys).
		r.Post("/orgs/{org}/integrations/github/webhook", s.githubWebhook)

		// Bitbucket webhook (LAUN-84, T17 #14), Cloud and Data Center. Signed
		// body like GitHub's (X-Hub-Signature), the same handler and order.
		r.Post("/orgs/{org}/integrations/bitbucket/webhook", s.bitbucketWebhook)

		// The generic inbound webhook (LAUN-318, decisions-T109). Public: the
		// sender proves itself with X-Launchpad-Hook-Secret, which the handler
		// checks (constant time, one 401) before it reads the body. Outside
		// Authenticate; no rate limiter and no Idempotency-Key middleware in
		// front, and nothing answers before the secret check.
		r.Post("/hooks/{hook}", s.receiveInboundHook)

		r.Group(func(r chi.Router) {
			r.Use(s.authn.Authenticate)
			r.Post("/auth/logout", s.logout)
			r.With(read).Get("/auth/session", s.getSession)
			r.With(read).Get("/me", s.getMe)
			r.With(read).Get("/orgs", s.listOrgs)

			// The caller's own login sessions (LAUN-130, decisions-T6a "Sessions list"):
			// human only, user-private rows (no event, decisions-T13 #32). Revoke is
			// replay-safe by shape (a second DELETE is 204; "revoke-others" revokes
			// whatever is live), so no Idempotency-Key is mounted. Cookie writes need CSRF.
			r.With(read, refuseAgents).Get("/me/sessions", s.listSessions)
			r.With(write, refuseAgents).Post("/me/sessions/revoke-others", s.revokeOtherSessions)
			r.With(write, refuseAgents).Delete("/me/sessions/{id}", s.revokeSession)

			// Change my login email (LAUN-298, decisions-T88): human with a login
			// credential only (requireEmailLogin: an agent and a PAT are 403),
			// user-private rows (no event). The POSTs carry a code or a state change
			// that a replay must not store (idempotency.Reject); DELETE and GET are
			// replay-safe by shape.
			r.With(read, requireEmailLogin).Get("/me/email-change", s.getEmailChange)
			r.With(write, requireEmailLogin, idempotency.Reject).Post("/me/email-change", s.requestEmailChange)
			r.With(write, requireEmailLogin, idempotency.Reject).Post("/me/email-change/confirm", s.confirmEmailChange)
			r.With(write, requireEmailLogin, idempotency.Reject).Post("/me/email-change/resend", s.resendEmailChange)
			r.With(write, requireEmailLogin).Delete("/me/email-change", s.cancelEmailChange)

			// Display preferences (LAUN-235, decisions-T42-themes.md): the theme,
			// per user and install-wide, so it follows the person across devices
			// and orgs. Human only, own row, no event (decisions-T23 #4). The PUT
			// replaces the value, so a repeat is a no-op; s.idem is mounted after
			// the scope check (it acts on POST only today).
			r.With(read, refuseAgentsPrefs).Get("/me/preferences", s.getPreferences)
			r.With(write, refuseAgentsPrefs, s.idem).Put("/me/preferences", s.putPreferences)

			// Platform settings: the whole install, so outside
			// /orgs/{org}. Platform admin only (an unpinned admin token of a
			// platform admin, or their session). Never idempotent: the PUT
			// body holds secrets, and the test sends an email.
			r.Route("/platform", func(r chi.Router) {
				r.Use(auth.RequirePlatformAdmin)
				r.Get("/settings", s.getPlatformSettings)
				r.With(idempotency.Reject).Put("/settings", s.updatePlatformSettings)
				r.With(idempotency.Reject).Post("/mail/test", s.testPlatformMail)
				// LAUN-321 (decisions-T89 #10): the install-level audit log.
				r.With(refuseAgents).Get("/audit-log", s.listPlatformAuditLog)
				// Platform admins. The last active one cannot be
				// removed (an advisory lock serialises removals).
				r.Get("/admins", s.listPlatformAdmins)
				r.With(idempotency.Reject).Post("/admins", s.addPlatformAdmin)
				r.Delete("/admins/{user}", s.removePlatformAdmin)

				// Move the install (LAUN-249, decisions-T46): a human platform admin
				// only (an agent is refused even with the flag). The POST holds the
				// passphrase and the ticket, so it is never idempotent; the GET
				// streams the bundle once. No event.
				noAgents := refuseAgentsWith("moving an install is not available to agent users")
				r.With(noAgents, idempotency.Reject).Post("/move/export", s.startMoveExport)
				r.With(noAgents).Get("/move/export/{ticket}", s.downloadMoveExport)

				// Scheduled backups (LAUN-69, decisions-T16 #43). They dial nothing:
				// probe, test, exchange and run only queue rows for offsite. Every
				// write is JSON-only with idempotency.Reject, and emits no event
				// (the record is backup_change_log).
				r.Route("/backups", func(r chi.Router) {
					rej := idempotency.Reject
					r.Get("/settings", s.getBackupSettings)
					r.With(rej).Put("/settings", s.updateBackupSettings)
					r.Get("/status", s.getBackupStatus)
					r.Get("/recipients", s.listBackupRecipients)
					r.With(rej).Post("/recipients", s.addBackupRecipient)
					r.With(rej).Delete("/recipients/{fingerprint}", s.removeBackupRecipient)
					r.With(rej).Post("/recipients/{fingerprint}/cancel", s.cancelBackupRecipient)
					r.Get("/destinations", s.listBackupDestinations)
					r.With(rej).Post("/destinations", s.createBackupDestination)
					r.With(rej).Post("/destinations/probe", s.probeUnsavedBackupDestination)
					r.With(rej).Post("/destinations/test", s.testUnsavedBackupDestination)
					r.Get("/destinations/{id}", s.getBackupDestination)
					r.With(rej).Patch("/destinations/{id}", s.updateBackupDestination)
					r.With(rej).Delete("/destinations/{id}", s.deleteBackupDestination)
					r.With(rej).Post("/destinations/{id}/probe", s.probeBackupDestination)
					r.With(rej).Post("/destinations/{id}/test", s.testBackupDestination)
					r.With(rej).Post("/destinations/{id}/exchange", s.exchangeBackupDestination)
					r.With(rej).Post("/destinations/{id}/run", s.runBackupDestination)
					r.Get("/runs", s.listBackupRuns)
					r.Get("/runs/{id}", s.getBackupRun)
					r.Get("/changes", s.listBackupChanges)
				})
			})

			r.Route("/orgs/{org}", func(r chi.Router) {
				r.Use(s.authn.RequireOrgMember)

				r.With(read).Get("/", s.getOrg)
				// LAUN-56: org settings and the first-run checklist (org admin).
				r.With(admin, s.idem).Patch("/", s.updateOrg)
				// LAUN-22 avatars (decisions-T24): admin sets the org's, write sets a
				// project's; prepare holds a credential, so it is never idempotent.
				r.With(read).Get("/avatar", s.getOrgAvatar)
				r.With(admin, idempotency.Reject).Post("/avatar/prepare", s.prepareOrgAvatar)
				r.With(admin).Put("/avatar", s.setOrgAvatar)
				r.With(admin).Delete("/avatar", s.clearOrgAvatar)
				r.With(admin).Get("/onboarding", s.getOnboarding)
				r.With(admin, s.idem).Put("/onboarding/skip", s.setOnboardingSkip)

				// LAUN-200 (decisions-T31): guidance text for agents. Any token
				// reads it; an org admin writes it. PUT and DELETE are idempotent
				// by shape, so no Idempotency-Key.
				// LAUN-324 (decisions-T56): the org data export. A read, any human
				// member; it holds only what the caller's teams show. Agents get 403.
				// No event, no Idempotency-Key (a GET).
				r.With(read, refuseAgentsWith("the data export is not available to agent users")).Get("/export", s.exportOrg)

				r.With(read).Get("/agent-guidance", s.getAgentGuidance)
				r.With(admin).Put("/agent-guidance", s.putAgentGuidance)
				r.With(admin).Delete("/agent-guidance", s.deleteAgentGuidance)

				// LAUN-204 (decisions-T36): the org's chat services (Slack, Discord,
				// custom). Admin scope and no agent token. The POST and the PATCH can
				// hold a webhook URL, a secret, so they are never idempotent-stored;
				// the DELETE is idempotent by shape; the test posts a message, so a
				// replay must not be answered from a store.
				r.With(admin, refuseAgents).Get("/chat-services", s.listChat)
				r.With(admin, refuseAgents, idempotency.Reject).Post("/chat-services", s.createChat)
				r.With(admin, refuseAgents).Get("/chat-services/{service}", s.getChat)
				r.With(admin, refuseAgents, idempotency.Reject).Patch("/chat-services/{service}", s.patchChat)
				r.With(admin, refuseAgents).Delete("/chat-services/{service}", s.deleteChat)
				r.With(admin, refuseAgents, idempotency.Reject).Post("/chat-services/{service}/test", s.testChat)

				// LAUN-312 (decisions-T90): the org's outbound webhooks. Admin scope and
				// no agent token. The POST, the PATCH and the rotation hold or return a
				// secret, and the test posts, so none is idempotent-stored; the DELETE
				// is idempotent by shape; the log is a read.
				r.With(admin, refuseAgents).Get("/webhooks", s.listWebhooks)
				r.With(admin, refuseAgents, idempotency.Reject).Post("/webhooks", s.createWebhook)
				r.With(admin, refuseAgents).Get("/webhooks/{webhook}", s.getWebhook)
				r.With(admin, refuseAgents, idempotency.Reject).Patch("/webhooks/{webhook}", s.patchWebhook)
				r.With(admin, refuseAgents).Delete("/webhooks/{webhook}", s.deleteWebhook)
				r.With(admin, refuseAgents, idempotency.Reject).Post("/webhooks/{webhook}/rotate-secret", s.rotateWebhookSecret)
				r.With(admin, refuseAgents).Get("/webhooks/{webhook}/deliveries", s.listWebhookDeliveries)
				r.With(admin, refuseAgents, idempotency.Reject).Post("/webhooks/{webhook}/test", s.testWebhook)
				// LAUN-374 (T124 #1): a dead or skipped delivery is sent again.
				r.With(admin, refuseAgents).Post("/webhooks/{webhook}/deliveries/{delivery}/redeliver", s.redeliverWebhookDelivery)

				// LAUN-197 (decisions-T35): the org's push relay. Admin scope and no
				// agent token. The PUT holds the relay URL and secret, so it is never
				// idempotent-stored; the test sends a push, so a replay must not be
				// answered from a store.
				r.With(admin, refuseAgents).Get("/push", s.getPush)
				r.With(admin, refuseAgents, idempotency.Reject).Put("/push", s.putPush)
				r.With(admin, refuseAgents).Delete("/push", s.deletePush)
				r.With(admin, refuseAgents, idempotency.Reject).Post("/push/test", s.testPush)

				r.With(read).Get("/teams", s.listTeams)
				r.With(admin, s.idem).Post("/teams", s.createTeam)
				r.With(read).Get("/teams/{team}", s.getTeam)
				r.With(admin).Patch("/teams/{team}", s.updateTeam)
				r.With(admin).Delete("/teams/{team}", s.deleteTeam)
				r.With(read).Get("/teams/{team}/states", s.listStates)
				// Workflow state admin (LAUN-408, decisions-T134): admin scope, no agent route, no MCP tool.
				r.With(admin, s.idem).Post("/teams/{team}/states", s.createState)
				r.With(admin).Put("/teams/{team}/states/order", s.reorderStates)
				r.With(admin).Patch("/teams/{team}/states/{state}", s.updateState)
				r.With(admin).Delete("/teams/{team}/states/{state}", s.deleteState)
				r.With(read).Get("/teams/{team}/products", s.listTeamProducts)
				// Git workflow rules (LAUN-244, decisions-T44): members read, org
				// admins replace; agents get neither.
				r.With(read, refuseGitWorkflowAgents).Get("/teams/{team}/git-workflow", s.getGitWorkflow)
				r.With(admin, refuseGitWorkflowAgents, s.idem).Put("/teams/{team}/git-workflow", s.putGitWorkflow)
				// LAUN-283 (decisions-T106): Triage settings and who is on duty; agent tokens allowed.
				r.With(read).Get("/teams/{team}/triage", s.getTriageSettings)
				r.With(admin, s.idem).Put("/teams/{team}/triage", s.putTriageSettings)
				// Triage rules (LAUN-282, decisions-T105): members read and
				// preview (a dry run writes nothing), org admins replace the
				// ordered list; agents get none of them.
				r.With(read, refuseTriageRulesAgents).Get("/teams/{team}/triage-rules", s.getTriageRules)
				r.With(admin, refuseTriageRulesAgents, s.idem).Put("/teams/{team}/triage-rules", s.putTriageRules)
				r.With(read, refuseTriageRulesAgents).Post("/teams/{team}/triage-rules/preview", s.previewTriageRules)

				// Recurring issues (LAUN-263, decisions-T103): a team's schedules.
				// Members read and write (write scope); agents get none.
				r.With(read, refuseRecurringAgents).Get("/teams/{team}/recurring-issues", s.listRecurringIssues)
				r.With(write, refuseRecurringAgents, s.idem).Post("/teams/{team}/recurring-issues", s.createRecurringIssue)
				r.With(write, refuseRecurringAgents).Patch("/teams/{team}/recurring-issues/{recurring}", s.updateRecurringIssue)
				r.With(write, refuseRecurringAgents).Delete("/teams/{team}/recurring-issues/{recurring}", s.deleteRecurringIssue)

				// Inbound hooks of a team (LAUN-318, decisions-T109): org admins
				// only, agents refused. The POST and the PATCH can return the
				// secret (once), so they are never idempotent-stored.
				r.With(admin, refuseInboundHookAgents).Get("/teams/{team}/inbound-hooks", s.listInboundHooks)
				r.With(admin, refuseInboundHookAgents, idempotency.Reject).Post("/teams/{team}/inbound-hooks", s.createInboundHook)
				r.With(admin, refuseInboundHookAgents, idempotency.Reject).Patch("/teams/{team}/inbound-hooks/{hook}", s.patchInboundHook)
				r.With(admin, refuseInboundHookAgents).Delete("/teams/{team}/inbound-hooks/{hook}", s.deleteInboundHook)

				// Releases (LAUN-308, decisions-T119): a team's pipeline (ordered
				// stages) and its releases. Members and agents read; write scope
				// creates, links and moves a release (CI uses an ordinary token); org
				// admins replace the pipeline (no agents) and delete a release. The
				// /releases/sync path is a fixed segment, matched before {release}.
				r.With(read).Get("/teams/{team}/release-pipeline", s.getReleasePipeline)
				r.With(admin, refuseReleasePipelineAgents, s.idem).Put("/teams/{team}/release-pipeline", s.putReleasePipeline)
				r.With(read).Get("/teams/{team}/releases", s.listReleases)
				r.With(write, s.idem).Post("/teams/{team}/releases", s.createRelease)
				r.With(write, s.idem).Post("/teams/{team}/releases/sync", s.syncRelease)
				r.With(read).Get("/teams/{team}/releases/{release}", s.getRelease)
				r.With(write).Patch("/teams/{team}/releases/{release}", s.updateRelease)
				r.With(admin).Delete("/teams/{team}/releases/{release}", s.deleteRelease)
				r.With(write, s.idem).Post("/teams/{team}/releases/{release}/issues", s.linkReleaseIssues)
				r.With(write).Delete("/teams/{team}/releases/{release}/issues/{issue}", s.unlinkReleaseIssue)

				// Products (LAUN-62, decisions-T18 #16): a group of teams.
				// Admin scope writes, like teams; Idempotency-Key on the
				// create only (the PUTs and DELETEs are idempotent by shape).
				r.With(read).Get("/products", s.listProducts)
				r.With(admin, s.idem).Post("/products", s.createProduct)
				r.With(read).Get("/products/{product}", s.getProduct)
				r.With(admin).Patch("/products/{product}", s.updateProduct)
				r.With(admin).Delete("/products/{product}", s.deleteProduct)
				r.With(admin).Put("/products/{product}/teams", s.setProductTeams)
				r.With(admin).Put("/products/{product}/teams/{team}", s.addProductTeam)
				r.With(admin).Delete("/products/{product}/teams/{team}", s.removeProductTeam)

				// T3 planning objects. Cycles are created by the cycle job only (options: decisions-T27).
				r.With(read).Get("/projects", s.listProjects)
				r.With(write, s.idem).Post("/projects", s.createProject)
				r.With(read).Get("/projects/{project}", s.getProject)
				r.With(write).Patch("/projects/{project}", s.updateProject)
				r.With(admin).Delete("/projects/{project}", s.deleteProject)
				r.With(admin, s.idem).Post("/projects/{project}/save-as-template", s.saveProjectAsTemplate)
				// Project templates (LAUN-278, decisions-T98): members read (a template
				// that names a hidden team is 404), admin scope writes.
				r.With(read).Get("/project-templates", s.listProjectTemplates)
				r.With(admin, s.idem).Post("/project-templates", s.createProjectTemplate)
				r.With(read).Get("/project-templates/{template}", s.getProjectTemplate)
				r.With(admin).Patch("/project-templates/{template}", s.updateProjectTemplate)
				r.With(admin).Delete("/project-templates/{template}", s.deleteProjectTemplate)
				// Issue templates (LAUN-255, decisions-T79): members read (a hidden
				// team's template is 404), admin scope writes.
				r.With(read).Get("/issue-templates", s.listIssueTemplates)
				r.With(admin, s.idem).Post("/issue-templates", s.createIssueTemplate)
				r.With(read).Get("/issue-templates/{template}", s.getIssueTemplate)
				r.With(admin).Patch("/issue-templates/{template}", s.updateIssueTemplate)
				r.With(admin).Delete("/issue-templates/{template}", s.deleteIssueTemplate)
				// Document templates (LAUN-383, decisions-T144): members read (a hidden
				// team's template is 404), admin scope writes.
				r.With(read).Get("/document-templates", s.listDocumentTemplates)
				r.With(admin, s.idem).Post("/document-templates", s.createDocumentTemplate)
				r.With(read).Get("/document-templates/{template}", s.getDocumentTemplate)
				r.With(admin).Patch("/document-templates/{template}", s.updateDocumentTemplate)
				r.With(admin).Delete("/document-templates/{template}", s.deleteDocumentTemplate)
				// LAUN-194 (decisions-T28): project labels. Reading is read scope; the
				// label set itself is admin (a catalog, like teams and products).
				r.With(read).Get("/project-labels", s.listProjectLabels)
				r.With(admin, s.idem).Post("/project-labels", s.createProjectLabel)
				r.With(admin).Patch("/project-labels/{label}", s.updateProjectLabel)
				r.With(admin).Delete("/project-labels/{label}", s.deleteProjectLabel)
				r.With(read).Get("/projects/{project}/avatar", s.getProjectAvatar)
				r.With(write, idempotency.Reject).Post("/projects/{project}/avatar/prepare", s.prepareProjectAvatar)
				r.With(write).Put("/projects/{project}/avatar", s.setProjectAvatar)
				r.With(write).Delete("/projects/{project}/avatar", s.clearProjectAvatar)

				// LAUN-306 (decisions-T84): the project graph (a derived refresh behind a read, no event).
				r.With(read).Get("/projects/{project}/graph", s.getProjectGraph)
				// LAUN-196 (decisions-T30): project updates, create/list/read.
				r.With(read).Get("/projects/{project}/updates", s.listProjectUpdates)
				r.With(write, s.idem).Post("/projects/{project}/updates", s.createProjectUpdate)
				r.With(read).Get("/projects/{project}/updates/{update}", s.getProjectUpdate)
				// LAUN-357 (decisions-T114): optional project members. Membership grants no access.
				r.With(read).Get("/projects/{project}/members", s.listProjectMembers)
				r.With(write, s.idem).Post("/projects/{project}/members", s.addProjectMember)
				r.With(write).Delete("/projects/{project}/members/{user}", s.removeProjectMember)
				// LAUN-274 (decisions-T76): dependencies between projects. Both ends must be visible.
				r.With(read).Get("/projects/{project}/dependencies", s.listProjectDependencies)
				r.With(write, s.idem).Post("/projects/{project}/dependencies", s.createProjectDependency)
				r.With(write).Delete("/projects/{project}/dependencies/{dependency}", s.deleteProjectDependency)
				// LAUN-276 (decisions-T69): external links on a project. The PUT of the whole order is
				// idempotent by shape (no Idempotency-Key); the create takes one.
				r.With(read).Get("/projects/{project}/resources", s.listProjectResources)
				r.With(write, s.idem).Post("/projects/{project}/resources", s.createProjectResource)
				r.With(write).Put("/projects/{project}/resources/order", s.reorderProjectResources)
				r.With(write).Patch("/projects/{project}/resources/{resource}", s.updateProjectResource)
				r.With(write).Delete("/projects/{project}/resources/{resource}", s.deleteProjectResource)
				// LAUN-280 (decisions-T71): edit by the author; delete by the author or an org admin. No Idempotency-Key (a repeat is idempotent or 404).
				r.With(write).Patch("/projects/{project}/updates/{update}", s.editProjectUpdate)
				r.With(write).Delete("/projects/{project}/updates/{update}", s.deleteProjectUpdate)
				// LAUN-260 (decisions-T48): emoji reactions on an issue, a comment and a project update.
				// A POST is idempotent by shape (a repeat changes nothing) and takes the Idempotency-Key too.
				r.With(write, s.idem).Post("/projects/{project}/updates/{update}/reactions", s.projectUpdateReactions(true))
				r.With(write).Delete("/projects/{project}/updates/{update}/reactions", s.projectUpdateReactions(false))
				r.With(write, s.idem).Post("/issues/{issue}/reactions", s.issueReactions(true))
				r.With(write).Delete("/issues/{issue}/reactions", s.issueReactions(false))
				// LAUN-314 (decisions-T118): rule-based triage suggestions for an issue. The accept goes through the
				// normal issue write (idempotent by key); a dismissal is the caller's own row, a repeat changes nothing.
				r.With(read).Get("/issues/{issue}/suggestions", s.listSuggestions)
				r.With(write, s.idem).Post("/issues/{issue}/suggestions/accept", s.decideSuggestion(true))
				r.With(write).Post("/issues/{issue}/suggestions/dismiss", s.decideSuggestion(false))
				r.With(write, s.idem).Post("/comments/{comment}/reactions", s.commentReactions(true))
				r.With(write).Delete("/comments/{comment}/reactions", s.commentReactions(false))

				// LAUN-271 (decisions-T99): initiatives. Read scope reads (the T20 rule is in the service); every
				// write is admin scope, and the Idempotency-Key goes AFTER that scope check.
				r.With(read).Get("/initiatives", s.listInitiatives)
				r.With(admin, s.idem).Post("/initiatives", s.createInitiative)
				r.With(read).Get("/initiatives/{initiative}", s.getInitiative)
				r.With(admin).Patch("/initiatives/{initiative}", s.updateInitiative)
				r.With(admin).Delete("/initiatives/{initiative}", s.deleteInitiative)
				r.With(read).Get("/initiatives/{initiative}/projects", s.listInitiativeProjects)
				r.With(read).Get("/initiatives/{initiative}/resources", s.listInitiativeResources)
				r.With(admin, s.idem).Post("/initiatives/{initiative}/resources", s.createInitiativeResource)
				r.With(admin).Patch("/initiatives/{initiative}/resources/{resource}", s.updateInitiativeResource)
				r.With(admin).Delete("/initiatives/{initiative}/resources/{resource}", s.deleteInitiativeResource)
				// LAUN-272 (decisions-T136): initiative updates. Write scope posts (the author edits, the author or an
				// org admin deletes); a hidden initiative is 404 on every route.
				r.With(read).Get("/initiatives/{initiative}/updates", s.listInitiativeUpdates)
				r.With(write, s.idem).Post("/initiatives/{initiative}/updates", s.createInitiativeUpdate)
				r.With(read).Get("/initiatives/{initiative}/updates/{update}", s.getInitiativeUpdate)
				r.With(write).Patch("/initiatives/{initiative}/updates/{update}", s.editInitiativeUpdate)
				r.With(write).Delete("/initiatives/{initiative}/updates/{update}", s.deleteInitiativeUpdate)
				// LAUN-287 (decisions-T110): customers and customer requests. Members
				// read and write; delete, merge and the CSV export are admin scope.
				// A request on a hidden issue or project is the 404 of a missing one.
				r.With(read).Get("/customers", s.listCustomers)
				r.With(write, s.idem).Post("/customers", s.createCustomer)
				r.With(read).Get("/customers/{customer}", s.getCustomer)
				r.With(write).Patch("/customers/{customer}", s.updateCustomer)
				r.With(admin).Delete("/customers/{customer}", s.deleteCustomer)
				r.With(admin, s.idem).Post("/customers/{customer}/merge", s.mergeCustomers)
				r.With(read).Get("/customers/{customer}/requests", s.listCustomerRequests)
				r.With(write, s.idem).Post("/customers/{customer}/requests", s.createCustomerRequest)
				r.With(admin).Get("/customer-requests/export", s.exportCustomerRequests)
				r.With(read).Get("/customer-requests/{request}", s.getCustomerRequest)
				r.With(write).Patch("/customer-requests/{request}", s.updateCustomerRequest)
				r.With(write).Delete("/customer-requests/{request}", s.deleteCustomerRequest)
				r.With(read).Get("/issues/{issue}/customer-requests", s.listIssueCustomerRequests)
				r.With(read).Get("/projects/{project}/customer-requests", s.listProjectCustomerRequests)

				// LAUN-195 project statuses (decisions-T29): read to list, admin to change. The reorder is a PUT of
				// the whole order, so it is idempotent by shape (no Idempotency-Key); the create takes one.
				r.With(read).Get("/project-statuses", s.listProjectStatuses)
				r.With(admin, s.idem).Post("/project-statuses", s.createProjectStatus)
				r.With(admin).Put("/project-statuses/order", s.reorderProjectStatuses)
				r.With(admin).Patch("/project-statuses/{status}", s.updateProjectStatus)
				r.With(admin).Delete("/project-statuses/{status}", s.deleteProjectStatus)

				r.With(read).Get("/milestones", s.listMilestones)
				r.With(write, s.idem).Post("/milestones", s.createMilestone)
				r.With(read).Get("/milestones/{milestone}", s.getMilestone)
				r.With(write).Patch("/milestones/{milestone}", s.updateMilestone)
				// LAUN-279 (decisions-T66): delete detaches the issues; convert makes a project.
				r.With(write).Delete("/milestones/{milestone}", s.deleteMilestone)
				r.With(write, s.idem).Post("/milestones/{milestone}/convert", s.convertMilestone)

				r.With(read).Get("/cycles", s.listCycles)
				r.With(read).Get("/cycles/{cycle}", s.getCycle)
				r.With(write).Patch("/cycles/{cycle}", s.updateCycle)
				// LAUN-172 (decisions-T27): Mark complete and Delete.
				r.With(admin, s.idem).Post("/cycles/{cycle}/complete", s.completeCycle)
				r.With(admin).Delete("/cycles/{cycle}", s.deleteCycle)
				r.With(read).Get("/cycles/{cycle}/snapshots", s.listCycleSnapshots)
				r.With(read).Get("/cycles/{cycle}/capacity", s.getCycleCapacity)

				r.With(read).Get("/documents", s.listDocuments)
				r.With(write, s.idem).Post("/documents", s.createDocument)
				r.With(read).Get("/documents/{document}", s.getDocument)
				r.With(write).Patch("/documents/{document}", s.updateDocument)
				r.With(read).Get("/documents/{document}/comments", s.listDocumentComments)
				r.With(write, s.idem).Post("/documents/{document}/comments", s.createDocumentComment)
				// LAUN-303 (decisions-T117): document history and comment threads.
				r.With(read).Get("/documents/{document}/versions", s.listDocumentVersions)
				r.With(read).Get("/documents/{document}/versions/{version}", s.getDocumentVersion)
				r.With(admin).Delete("/documents/{document}/versions", s.clearDocumentVersions)
				r.With(write, s.idem).Post("/documents/{document}/versions/{version}/restore", s.restoreDocumentVersion)
				r.With(write).Post("/comments/{comment}/resolve", s.resolveComment(true))
				r.With(write).Post("/comments/{comment}/unresolve", s.resolveComment(false))

				r.With(read).Get("/labels", s.listLabels)
				r.With(write, s.idem).Post("/labels", s.createLabel)
				// LAUN-406 (decisions-T134): rename, recolour, delete; admin scope like project labels.
				r.With(admin).Patch("/labels/{label}", s.updateLabel)
				r.With(admin).Delete("/labels/{label}", s.deleteLabel)

				r.With(read).Get("/search", s.searchAll)
				r.With(read).Get("/issues", s.listIssues)
				// LAUN-304 (decisions-T101): a read-only aggregate over the issues the caller may see.
				r.With(read).Get("/insights", s.getInsights)
				r.With(read).Post("/issues/search", s.searchIssues)
				r.With(write, s.idem).Post("/issues", s.createIssue)
				r.With(write, s.idem).Post("/issues/bulk-update", s.batchUpdateIssues)
				// LAUN-256 (decisions-T93): move one issue, or many, to another team.
				r.With(write, s.idem).Post("/issues/bulk-move", s.bulkMoveIssues)
				// LAUN-267 (decisions-T72): several issues of one team in one transaction.
				r.With(write, s.idem).Post("/issues/bulk-create", s.bulkCreateIssues)
				r.With(read).Get("/issues/{issue}", s.getIssue)
				r.With(write).Patch("/issues/{issue}", s.updateIssue)
				r.With(write, s.idem).Post("/issues/{issue}/move", s.moveIssue)
				// LAUN-201 (decisions-T32): a hard delete, admin scope, no Idempotency-Key (a repeat is 404).
				r.With(admin).Delete("/issues/{issue}", s.deleteIssue)
				// LAUN-257 (decisions-T80 #12): manual archive and restore, member scope; a repeat is a no-op.
				r.With(write).Post("/issues/{issue}/archive", s.archiveIssue(true))
				r.With(write).Post("/issues/{issue}/unarchive", s.archiveIssue(false))
				// LAUN-281 (decisions-T94): the Triage inbox. The decision takes s.idem after the
				// scope check; the snooze is a private row of the caller (agents 403, no event) and
				// replay-safe by shape (PUT replaces, DELETE of nothing is 204).
				r.With(write, s.idem).Post("/issues/{issue}/triage", s.triageIssue)
				r.With(write, refuseAgentsTriageSnooze).Put("/issues/{issue}/triage/snooze", s.putTriageSnooze)
				r.With(write, refuseAgentsTriageSnooze).Delete("/issues/{issue}/triage/snooze", s.deleteTriageSnooze)
				r.With(read).Get("/triage/counts", s.triageCounts)

				r.With(read).Get("/issues/{issue}/activity", s.listActivity)
				// LAUN-262 (decisions-T75): description history; a restore is a normal issue update.
				r.With(read).Get("/issues/{issue}/description-versions", s.listDescriptionVersions)
				r.With(read).Get("/issues/{issue}/description-versions/{version}", s.getDescriptionVersion)
				r.With(admin).Delete("/issues/{issue}/description-versions", s.clearDescriptionVersions)
				r.With(write, s.idem).Post("/issues/{issue}/description-versions/{version}/restore", s.restoreDescriptionVersion)
				r.With(admin).Post("/description-history/purge", s.purgeDescriptionHistory) // LAUN-359 (decisions-T111)
				r.With(read).Get("/issues/{issue}/comments", s.listComments)
				r.With(write, s.idem).Post("/issues/{issue}/comments", s.createComment)
				r.With(write).Patch("/comments/{comment}", s.updateComment)
				r.With(write).Delete("/comments/{comment}", s.deleteComment)
				// LAUN-261 (decisions-T60): make an issue from a comment (a create: it takes an
				// Idempotency-Key, after the scope check). Resolving a thread is T117's route above.
				r.With(write, s.idem).Post("/comments/{comment}/issues", s.createIssueFromComment)

				// Attachments. prepare is never idempotent: its
				// response holds a presigned upload URL (a credential).
				r.With(write, idempotency.Reject).Post("/attachments/prepare", s.prepareAttachmentUpload)
				r.With(read).Get("/issues/{issue}/attachments", s.listAttachments)
				r.With(write, s.idem).Post("/issues/{issue}/attachments", s.createAttachment)
				r.With(read).Get("/attachments/{attachment}", s.getAttachment)
				r.With(read).Get("/attachments/{attachment}/download", s.downloadAttachment)
				// No Idempotency-Key (a repeat is 404; decisions-T49 #5).
				r.With(write).Delete("/attachments/{attachment}", s.deleteAttachment)

				r.With(read).Get("/issues/{issue}/relations", s.listRelations)
				// LAUN-333 (decisions-T55): the diff of a linked change request, read from the git host on demand.
				r.With(read).Get("/issues/{issue}/change-requests/{link}/diff", s.getChangeRequestDiff)
				r.With(write, s.idem).Post("/issues/{issue}/relations", s.createRelation)
				r.With(write).Delete("/issues/{issue}/relations/{relation}", s.deleteRelation)

				r.With(read).Get("/users", s.listUsers)
				// Team access of a member (decisions-T20 #48, LAUN-225): org
				// admins only. A PUT replaces the whole set, so a repeat is a
				// no-op; s.idem is mounted after the scope check (it acts on
				// POST only today). The body and the answer hold no secret.
				r.With(admin, s.idem).Put("/users/{user}/team-access", s.setTeamAccess)
				// Remove a member from this org (decisions-T54, LAUN-332):
				// admin scope, 204, no Idempotency-Key (a repeat is 404).
				r.With(admin).Delete("/users/{user}", s.removeMember)
				// Change a member's role (decisions-T54 #12, LAUN-405): admin
				// scope; a PUT of the whole role, so a repeat is a no-op and
				// there is no Idempotency-Key.
				r.With(admin).Put("/users/{user}/role", s.setMemberRole)
				// Leave this org (decisions-T88 #15): the caller's own membership,
				// a login credential only. No Idempotency-Key (a repeat is 404).
				r.With(write, requireEmailLogin).Post("/leave", s.leaveOrg)

				// Notification preferences, team follows and issue
				// subscriptions (LAUN-32, decisions-T13 #32): the caller's own
				// rows; agent tokens get 403. The PUT and DELETE routes are
				// replay-safe by themselves (the note, #32). s.idem is mounted
				// after the scope check as the AC asks, but today it acts on
				// POST only, so a key on these routes is ignored.
				// Cycle calendar feed (LAUN-269, decisions-T77): the caller's own secret
				// URL. Agents refused; make and revoke need a login credential (a web
				// session or a native login), not a token; the PUT answers the URL
				// once, so it is never idempotent-stored. The download is a read of
				// cycles, scoped like GET /cycles.
				r.With(read, refuseAgents).Get("/me/calendar-feed", s.getCalendarFeed)
				r.With(write, refuseAgents, requireLoginCredential, idempotency.Reject).Put("/me/calendar-feed", s.putCalendarFeed)
				r.With(write, refuseAgents, requireLoginCredential).Delete("/me/calendar-feed", s.deleteCalendarFeed)
				r.With(read).Get("/cycles.ics", s.downloadCycles)
				r.With(read, refuseAgents).Get("/me/notification-settings", s.getNotificationSettings)
				r.With(write, refuseAgents, s.idem).Put("/me/notification-settings", s.updateNotificationSettings)
				r.With(write, refuseAgents, s.idem).Put("/me/notification-settings/teams/{team}", s.updateTeamNotificationSettings)
				r.With(write, refuseAgents, s.idem).Put("/me/teams/{team}/follow", s.followTeam)
				r.With(write, refuseAgents, s.idem).Delete("/me/teams/{team}/follow", s.unfollowTeam)
				// Project follows (LAUN-277, decisions-T73): the caller's own rows, no event.
				r.With(read, refuseAgents).Get("/me/project-follows", s.listProjectFollows)
				r.With(write, refuseAgents, s.idem).Put("/me/projects/{project}/follow", s.followProject)
				r.With(write, refuseAgents, s.idem).Delete("/me/projects/{project}/follow", s.unfollowProject)
				// Pulse (LAUN-296, decisions-T87): the feed of project updates, the caller's own settings and
				// seen mark, the org default (admin). Agents refused on every route. PUTs are replay-safe by shape.
				r.With(read, refuseAgents).Get("/pulse", s.listPulse)
				r.With(read, refuseAgents).Get("/me/pulse", s.getPulseSettings)
				r.With(write, refuseAgents, s.idem).Put("/me/pulse", s.putPulseSettings)
				r.With(write, refuseAgents).Post("/me/pulse/seen", s.markPulseSeen)
				r.With(admin, refuseAgents, s.idem).Put("/pulse/default", s.putPulseDefault)
				// Remembered issue-page views (LAUN-141): the caller's own rows, no event.
				r.With(read, refuseAgents).Get("/me/views", s.listViews)
				r.With(write, refuseAgents, s.idem).Put("/me/views/{place}", s.putView)
				// Recent searches and recent issues for the Cmd+K palette (LAUN-371, decisions-T123):
				// the caller's own rows, agents refused, no event. The POST is an upsert (a repeat
				// only moves the row to the top), so it needs no Idempotency-Key; the DELETE clears.
				r.With(read, refuseAgents).Get("/me/search-recents", s.listSearchRecents)
				r.With(write, refuseAgents).Post("/me/search-recents", s.addSearchRecent)
				r.With(write, refuseAgents).Delete("/me/search-recents", s.clearSearchRecents)
				// Saved new-issue drafts (LAUN-266, decisions-T62): the caller's own
				// rows; agents refused, no event. The PUT is replay-safe by shape and
				// holds draft text, so it takes no Idempotency-Key.
				r.With(read, refuseAgents).Get("/me/drafts", s.listIssueDrafts)
				r.With(write, refuseAgents).Put("/me/drafts/{draft}", s.putIssueDraft)
				r.With(write, refuseAgents).Delete("/me/drafts/{draft}", s.deleteIssueDraft)
				// Saved comment drafts (LAUN-351, decisions-T113): one per issue, same rules.
				r.With(read, refuseAgents).Get("/me/comment-drafts", s.listCommentDrafts)
				r.With(write, refuseAgents).Put("/me/comment-drafts/{issue}", s.putCommentDraft)
				r.With(write, refuseAgents).Delete("/me/comment-drafts/{issue}", s.deleteCommentDraft)
				// Saved issue views (LAUN-253, decisions-T58): personal views are the
				// caller's own, workspace views are read by every member and
				// written by the owner and org admins; agents refused. Only a
				// workspace view emits an event. The POST takes s.idem after the
				// scope check; the PATCH and DELETE are replay-safe by shape.
				r.With(read, refuseAgentsSavedViews).Get("/views", s.listSavedViews)
				r.With(write, refuseAgentsSavedViews, s.idem).Post("/views", s.createSavedView)
				r.With(read, refuseAgentsSavedViews).Get("/views/{view}", s.getSavedView)
				r.With(write, refuseAgentsSavedViews).Patch("/views/{view}", s.updateSavedView)
				r.With(write, refuseAgentsSavedViews).Delete("/views/{view}", s.deleteSavedView)
				// Dashboards (LAUN-305, decisions-T120): saved insights on a page. Personal
				// ones are the owner's, org ones every member's, team ones the members who
				// see the team (a hidden team's is 404). Agents are refused. The POSTs take
				// s.idem AFTER the scope check; an org or team change emits an event.
				r.With(read, refuseAgentsDashboards).Get("/dashboards", s.listDashboards)
				r.With(write, refuseAgentsDashboards, s.idem).Post("/dashboards", s.createDashboard)
				r.With(read, refuseAgentsDashboards).Get("/dashboards/{dashboard}", s.getDashboard)
				r.With(write, refuseAgentsDashboards).Patch("/dashboards/{dashboard}", s.updateDashboard)
				r.With(write, refuseAgentsDashboards).Delete("/dashboards/{dashboard}", s.deleteDashboard)
				r.With(write, refuseAgentsDashboards, s.idem).Post("/dashboards/{dashboard}/widgets", s.addDashboardWidget)
				r.With(write, refuseAgentsDashboards).Patch("/dashboards/{dashboard}/widgets/{widget}", s.updateDashboardWidget)
				r.With(write, refuseAgentsDashboards).Delete("/dashboards/{dashboard}/widgets/{widget}", s.deleteDashboardWidget)
				// Connected accounts (LAUN-199, decisions-T34): the caller's own git
				// handle per connection; agents refused, no event. PUT and DELETE are
				// replay-safe by shape. The admin pair lists and removes links.
				r.With(read, refuseAgents).Get("/me/reviews", s.listMyReviews)
				r.With(read, refuseAgents).Get("/me/git-accounts", s.listMyGitAccounts)
				r.With(write, refuseAgents).Put("/me/git-accounts/{integration}", s.putMyGitAccount)
				r.With(write, refuseAgents).Delete("/me/git-accounts/{integration}", s.deleteMyGitAccount)
				// Push devices (LAUN-197, decisions-T35): the caller's own devices; agents
				// refused, no event. The PUT holds the device token, so it is never
				// idempotent-stored; the DELETE is replay-safe by shape.
				r.With(read, refuseAgents).Get("/me/push-devices", s.listPushDevices)
				r.With(write, refuseAgents, idempotency.Reject).Put("/me/push-devices/{device}", s.putPushDevice)
				r.With(write, refuseAgents).Delete("/me/push-devices/{device}", s.deletePushDevice)
				// Favourites (LAUN-252, decisions-T53): the caller's own rows; agents
				// refused, no event, no Idempotency-Key (a repeat is a no-op by shape).
				r.With(read, refuseAgents).Get("/me/favorites", s.listFavorites)
				r.With(write, refuseAgents).Post("/me/favorites", s.addFavorite)
				r.With(write, refuseAgents).Put("/me/favorites/order", s.orderFavorites)
				r.With(write, refuseAgents).Delete("/me/favorites/{favorite}", s.deleteFavorite)
				// Personal webhooks (LAUN-229, decisions-T40): the caller's own rows;
				// agents refused, no event. The POST, the PATCH and the test hold
				// or use the secret URL, so they are never idempotent-stored; the
				// DELETE is replay-safe by shape.
				r.With(read, refuseAgents).Get("/me/webhooks", s.listPersonalWebhooks)
				r.With(write, refuseAgents, idempotency.Reject).Post("/me/webhooks", s.createPersonalWebhook)
				r.With(write, refuseAgents, idempotency.Reject).Patch("/me/webhooks/{webhook}", s.patchPersonalWebhook)
				r.With(write, refuseAgents).Delete("/me/webhooks/{webhook}", s.deletePersonalWebhook)
				r.With(write, refuseAgents, idempotency.Reject).Post("/me/webhooks/{webhook}/test", s.testPersonalWebhook)
				r.With(admin).Get("/git-identities", s.listGitIdentities)
				r.With(admin).Delete("/git-identities/{identity}", s.deleteGitIdentity)
				r.With(read, refuseAgents).Get("/issues/{issue}/subscription", s.getIssueSubscription)
				r.With(write, refuseAgents, s.idem).Put("/issues/{issue}/subscription", s.putIssueSubscription)
				r.With(write, refuseAgents, s.idem).Delete("/issues/{issue}/subscription", s.deleteIssueSubscription)
				// LAUN-395 (decisions-T134): the subscribe bell on a document.
				r.With(read, refuseAgents).Get("/documents/{document}/subscription", s.getDocumentSubscription)
				r.With(write, refuseAgents, s.idem).Put("/documents/{document}/subscription", s.putDocumentSubscription)
				r.With(write, refuseAgents, s.idem).Delete("/documents/{document}/subscription", s.deleteDocumentSubscription)
				// The inbox (LAUN-35, decisions-T13 #27-#31): the caller's own
				// rows; agent tokens get 403. PATCH and read-all set a state, so
				// a replay is safe without an Idempotency-Key.
				r.With(read, refuseAgents).Get("/notifications", s.listInbox)
				r.With(read, refuseAgents).Get("/notifications/unread-count", s.inboxUnreadCount)
				r.With(read, refuseAgents).Get("/notifications/stream", s.streamInbox)
				r.With(write, refuseAgents).Post("/notifications/read-all", s.readAllInbox)
				r.With(write, refuseAgents).Post("/notifications/delete-read", s.deleteReadInbox)
				// Reminders (LAUN-293, decisions-T86): the caller's own rows, no
				// event, agents 403. PUT sets a state, so a replay is safe; the
				// Idempotency-Key follows the scope check.
				r.With(read, refuseAgents).Get("/reminders", s.listReminders)
				r.With(write, refuseAgents).Delete("/reminders/{reminder}", s.deleteReminder)
				r.With(write, refuseAgents, s.idem).Put("/issues/{issue}/reminder", s.putIssueReminder())
				r.With(write, refuseAgents, s.idem).Put("/projects/{project}/reminder", s.putProjectReminder())
				r.With(write, refuseAgents, s.idem).Put("/documents/{document}/reminder", s.putDocumentReminder())
				r.With(write, refuseAgents).Patch("/notifications/{id}", s.patchInbox)
				// Agent users (decisions-T10). JSON only; never
				// idempotent (a retried create is a plain 409, and nothing of
				// the body is stored in an idempotency row).
				r.With(admin, idempotency.Reject).Post("/agents", s.createAgent)
				// Delete an agent (decisions-T47): admin scope, 204, no Idempotency-Key
				// (a repeat is a 404); a human target is a 404.
				r.With(admin).Delete("/agents/{user}", s.deleteAgent)
				// Edit an agent (LAUN-417, decisions-T47 #11): name and active
				// state, admin scope, JSON only, no event, no Idempotency-Key (a
				// PATCH to a state is safe to repeat).
				r.With(admin).Patch("/agents/{user}", s.patchAgent)

				// Sign-up requests and invites (decisions-T12): org
				// admins only. Approve and reject are replay-safe by
				// themselves (a second approve makes no second user), and
				// their bodies hold no secret, so they take Idempotency-Key.
				// Creating an invite returns the token once: never idempotent.
				r.With(admin).Get("/signups", s.listSignups)
				r.With(admin).Delete("/signups/unconfirmed", s.purgeUnconfirmedSignups)
				r.With(admin, s.idem).Post("/signups/{signup}/approve", s.approveSignup)
				r.With(admin, s.idem).Post("/signups/{signup}/reject", s.rejectSignup)
				r.With(admin).Get("/invites", s.listInvites)
				r.With(admin, idempotency.Reject).Post("/invites", s.createInvite)
				r.With(admin).Delete("/invites/{invite}", s.revokeInvite)

				// LAUN-321 (decisions-T89): the audit log and its retention. Org admins
				// only; an agent is refused. The PUT replaces the value (a repeat is the
				// same value), so no Idempotency-Key.
				r.With(admin, refuseAgents).Get("/audit-log", s.listAuditLog)
				r.With(admin, refuseAgents).Get("/audit-log/export", s.exportAuditLog)
				r.With(admin, refuseAgents).Get("/audit-log/settings", s.getAuditSettings)
				r.With(admin, refuseAgents).Put("/audit-log/settings", s.putAuditSettings)
				r.With(admin).Get("/tokens", s.listTokens)
				// Never idempotent: the response carries a token secret, which must
				// not be stored or replayed.
				r.With(admin, idempotency.Reject).Post("/tokens", s.createToken)
				r.With(admin).Delete("/tokens/{token}", s.revokeToken)

				// Git integration config (T17, LAUN-7): admin scope AND the org
				// admin role, GETs included. Secrets and tokens are write-only;
				// create is never idempotent (the body holds them). check and the
				// create / PATCH that call the host are rate limited (#28).
				r.With(admin).Get("/integrations", s.listGitIntegrations)
				r.With(admin, idempotency.Reject).Post("/integrations", s.createGitIntegration)
				r.With(admin).Get("/integrations/{integration}", s.getGitIntegration)
				r.With(admin, idempotency.Reject).Post("/integrations/{integration}/check", s.checkGitIntegration)
				r.With(admin).Get("/integrations/{integration}/deliveries", s.listGitDeliveries) // the ring (LAUN-87)
				r.With(admin, idempotency.Reject).Patch("/integrations/{integration}", s.updateGitIntegration)
				r.With(admin).Delete("/integrations/{integration}", s.deleteGitIntegration) // LAUN-104

				// Secret rotation (T17 #11, LAUN-86). rotate-secret returns the new
				// secret once in webhook-only mode, so it is never idempotent; commit
				// and discard hold no secret and are safe to repeat.
				r.With(admin, idempotency.Reject).Post("/integrations/{integration}/rotate-secret", s.rotateGitSecret)
				r.With(admin).Delete("/integrations/{integration}/rotate-secret", s.discardGitSecret)
				r.With(admin).Post("/integrations/{integration}/rotate-secret/commit", s.commitGitSecret)

				// The repo map (T17 routes table, LAUN-86). {repo} is the map row id.
				r.With(admin).Get("/integrations/{integration}/available-repos", s.availableGitRepos)
				r.With(admin).Get("/integrations/{integration}/repos", s.listGitRepos)
				r.With(admin, s.idem).Post("/integrations/{integration}/repos", s.createGitRepo)
				r.With(admin).Patch("/integrations/{integration}/repos/{repo}", s.updateGitRepo)
				r.With(admin).Delete("/integrations/{integration}/repos/{repo}", s.deleteGitRepo)
				// MR state (LAUN-83): token mode, rate limited (#28). The refresh is
				// safe to repeat; the backfill takes an Idempotency-Key.
				r.With(admin).Post("/integrations/{integration}/repos/{repo}/hook/refresh", s.refreshGitHook)
				r.With(admin, s.idem).Post("/integrations/{integration}/repos/{repo}/backfill", s.backfillGitRepo)

				// The Linear import (LAUN-8, decisions-T17 #41): org admins
				// only, GETs included (the user list holds Linear emails).
				// The export carries the Linear API key: never idempotent.
				// The other starts are replay-safe by their state rules; a
				// stored job body holds no secret.
				r.With(admin, s.idem).Post("/import/sessions", s.startImportSession)
				r.With(admin).Get("/import/sessions/current", s.getCurrentImportSession)
				r.With(admin, idempotency.Reject).Post("/import/sessions/{session}/export", s.startImportExport)
				r.With(admin).Get("/import/sessions/{session}/users", s.listImportUsers)
				r.With(admin).Put("/import/sessions/{session}/usermap", s.putImportUserMap)
				r.With(admin, s.idem).Post("/import/sessions/{session}/dry-run", s.startImportDryRun)
				r.With(admin, s.idem).Post("/import/sessions/{session}/run", s.startImportRun)
				r.With(admin, s.idem).Post("/import/sessions/{session}/verify", s.startImportVerify)
				r.With(admin).Delete("/import/sessions/{session}", s.closeImportSession)
				r.With(admin).Get("/import/jobs/{job}", s.getImportJob)
				r.With(admin, s.idem).Post("/import/jobs/{job}/cancel", s.cancelImportJob)

				// The file import (LAUN-320, decisions-T102 #4, #5): admin scope,
				// never an agent, no Idempotency-Key (the external id makes a
				// re-run safe; the body is a file).
				r.With(admin, refuseAgentsWith("the file import is not available to agent users")).Post("/import/file", s.importFile)

				r.With(read).Get("/events", s.listEvents)
				r.With(read).Get("/events/stream", s.streamEvents)
			})
		})
	})
	return r
}

// fail writes err, logging it when it is an internal error.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	// A deadlock or serialization failure answers 503 (database.Retryable); it
	// is not an internal error, so log it here to let an operator see the rate.
	var api *httpx.Error
	if errors.As(err, &api) && api.Status == http.StatusServiceUnavailable && api.Code == httpx.CodeOverloaded {
		s.log.WarnContext(r.Context(), "request answered 503 overloaded (a write collision or a list timeout)", "method", r.Method, "path", logPath(r), "code", api.Code)
	}
	if httpx.WriteErr(w, err) {
		s.log.ErrorContext(r.Context(), "request failed", "method", r.Method, "path", logPath(r), "err", err)
	}
}

// ctxOrgPrincipal returns the values the middleware chain guarantees.
func ctxOrgPrincipal(r *http.Request) (*auth.Org, *auth.Principal) {
	o, _ := auth.OrgFrom(r.Context())
	p, _ := auth.PrincipalFrom(r.Context())
	return o, p
}
