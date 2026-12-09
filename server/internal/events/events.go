// Package events writes the change feed and fans out "something changed"
// wake-ups to SSE subscribers.
//
// Write path: Emit runs inside the writing transaction. It allocates the next
// per-org seq (the counter row lock is held to COMMIT, so seq order is commit
// order), inserts the events row and queues pg_notify, which Postgres
// delivers only on COMMIT.
//
// Read path: one Listener goroutine holds a dedicated LISTEN connection and
// calls Broker.Publish(org) per notification. SSE handlers subscribe per org,
// and on each wake-up read `events WHERE seq > last`. The notification is
// only a hint; the table is the truth, so a lost notification costs latency
// (the handler also polls), never an event. SubscribeAll wakes on any org
// (the notification consumer uses it).
package events

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"devops/internal/dbq"
)

// Channel is the Postgres NOTIFY channel. The payload is the org id.
const Channel = "devops_events"

// Event types.
const (
	IssueCreated = "issue.created"
	IssueUpdated = "issue.updated"
	IssueDeleted = "issue.deleted" // LAUN-201
	// LAUN-256 (decisions-T93 #28): an issue moved to another team. Emitted
	// twice, once per team ("out" scoped to the old team, "in" to the new one),
	// so a viewer of one team never reads the other team's id. Ids and the
	// identifier only. Nothing notifies.
	IssueMoved      = "issue.moved"
	CommentCreated  = "comment.created"
	CommentUpdated  = "comment.updated"
	CommentDeleted  = "comment.deleted"
	RelationCreated = "relation.created"
	RelationDeleted = "relation.deleted"
	LabelCreated    = "label.created"
	LabelUpdated    = "label.updated" // LAUN-406 (decisions-T134)
	LabelDeleted    = "label.deleted" // LAUN-406 (decisions-T134)
	TeamCreated     = "team.created"

	// T3: planning objects. cycle.created and cycle.completed
	// are written by the cycle job, with no actor.
	TeamUpdated          = "team.updated"
	ProjectCreated       = "project.created"
	ProjectUpdated       = "project.updated"
	ProjectDeleted       = "project.deleted"        // LAUN-191
	TeamDeleted          = "team.deleted"           // LAUN-191
	ProjectUpdateCreated = "project_update.created" // LAUN-196
	ProjectUpdateDue     = "project.update_due"     // LAUN-196: the update job, no actor
	ProjectUpdateEdited  = "project_update.updated" // LAUN-280 (decisions-T71): ids and changed field names
	ProjectUpdateDeleted = "project_update.deleted" // LAUN-280: ids only
	MilestoneCreated     = "milestone.created"
	MilestoneUpdated     = "milestone.updated"
	MilestoneDeleted     = "milestone.deleted"   // LAUN-279
	MilestoneConverted   = "milestone.converted" // LAUN-279: a milestone became a project
	DocumentCreated      = "document.created"
	DocumentUpdated      = "document.updated"
	CycleCreated         = "cycle.created"
	CycleUpdated         = "cycle.updated"
	CycleCompleted       = "cycle.completed"
	CycleDeleted         = "cycle.deleted" // LAUN-172

	// attachments.
	AttachmentCreated = "attachment.created"
	AttachmentDeleted = "attachment.deleted" // LAUN-331 (decisions-T49): ids only

	// LAUN-260 (decisions-T48): an emoji reaction on an issue, a comment or a
	// project update. entityType reaction; the payload holds the reaction id,
	// the target type and id and the emoji, never text. Nothing notifies.
	ReactionAdded   = "reaction.added"
	ReactionRemoved = "reaction.removed"

	// LAUN-357 (decisions-T114): a person is added to or removed from a
	// project's members. entityType project_member; the payload holds the
	// project id and the user id, nothing else. Nothing notifies.
	ProjectMemberAdded   = "project.member_added"
	ProjectMemberRemoved = "project.member_removed"
	// LAUN-278 (decisions-T98): a project template. entityType project_template;
	// the payload holds the template id and its team ids only, never the name
	// or text.
	ProjectTemplateCreated = "project_template.created"
	ProjectTemplateUpdated = "project_template.updated"
	ProjectTemplateDeleted = "project_template.deleted"
	// LAUN-255 (decisions-T79): an issue template. entityType issue_template;
	// the payload holds the template id and its team id (null for an org
	// template) only, never the name or text.
	IssueTemplateCreated = "issue_template.created"
	IssueTemplateUpdated = "issue_template.updated"
	IssueTemplateDeleted = "issue_template.deleted"
	// LAUN-383 (decisions-T144): a document template. entityType document_template;
	// the payload holds the template id and its team id (null for an org
	// template) only, never the name or text.
	DocumentTemplateCreated = "document_template.created"
	DocumentTemplateUpdated = "document_template.updated"
	DocumentTemplateDeleted = "document_template.deleted"
	// LAUN-274 (decisions-T76): a dependency between two projects. entityType
	// project_dependency; the payload holds the edge id and the two project ids only.
	ProjectDependencyCreated = "project_dependency.created"
	ProjectDependencyDeleted = "project_dependency.deleted"
	// LAUN-287 (decisions-T110): customers are org-wide (entityType customer);
	// a customer request (entityType customer_request) follows its issue or
	// project. Payloads hold ids and the customer name only, never the text,
	// the requester or the source link.
	CustomerCreated        = "customer.created"
	CustomerUpdated        = "customer.updated"
	CustomerDeleted        = "customer.deleted"
	CustomerRequestCreated = "customer_request.created"
	CustomerRequestUpdated = "customer_request.updated"
	CustomerRequestDeleted = "customer_request.deleted"

	// LAUN-253 (decisions-T58): a workspace (org-wide) saved view. A personal
	// view emits nothing. entityType view; the payload holds the view id only.
	ViewCreated = "view.created"
	ViewUpdated = "view.updated"
	ViewDeleted = "view.deleted"

	// LAUN-308 (decisions-T119): a team's release. entityType release; the
	// payload holds ids and the changed field names only (never the name or
	// the version). A change of the stage list is team.updated with
	// "releasePipeline" in changes.
	ReleaseCreated = "release.created"
	ReleaseUpdated = "release.updated"
	ReleaseDeleted = "release.deleted"
	// LAUN-305 (decisions-T120): an org or team dashboard. A personal dashboard
	// emits nothing. entityType dashboard; the payload holds the dashboard id
	// only. An org dashboard reads like the org, a team dashboard like its team.
	DashboardCreated = "dashboard.created"
	DashboardUpdated = "dashboard.updated"
	DashboardDeleted = "dashboard.deleted"
	// LAUN-276 (decisions-T69): external links on a project. Ids only: never
	// the URL or the label text. entityType project_resource.
	ProjectResourceCreated   = "project_resource.created"
	ProjectResourceUpdated   = "project_resource.updated"
	ProjectResourceDeleted   = "project_resource.deleted"
	ProjectResourceReordered = "project_resource.reordered" // entity is the project

	// LAUN-62 (T18 #19): products. Archive and restore are product.updated;
	// product.teams_changed is a later change of the team set (a create with
	// teams emits product.created only).
	ProductCreated      = "product.created"
	ProductUpdated      = "product.updated"
	ProductDeleted      = "product.deleted"
	ProductTeamsChanged = "product.teams_changed"

	// LAUN-195 (decisions-T29): project statuses. Entity type project_status; a reorder uses the first id.
	ProjectStatusCreated     = "project_status.created"
	ProjectStatusUpdated     = "project_status.updated"
	ProjectStatusDeleted     = "project_status.deleted"
	ProjectStatusesReordered = "project_status.reordered"
	// LAUN-194 (T28): project labels. A change to the labels ON a project is
	// project.updated with "labels" in changes.
	ProjectLabelCreated = "project_label.created"
	ProjectLabelUpdated = "project_label.updated"
	ProjectLabelDeleted = "project_label.deleted"

	// LAUN-271 (decisions-T99): initiatives. Entity type initiative; the payload
	// holds ids and field names only (never a name, a project id or a URL). A
	// change of the labels, the projects or the resources ON an initiative is
	// initiative.updated with that word in changes.
	InitiativeCreated = "initiative.created"
	InitiativeUpdated = "initiative.updated"
	InitiativeDeleted = "initiative.deleted"

	// LAUN-272 (decisions-T136): initiative updates, as the project_update events: ids, the health
	// word and (on an edit) the changed field names, never the body. The scope is the initiative's.
	InitiativeUpdateCreated = "initiative_update.created"
	InitiativeUpdateEdited  = "initiative_update.updated"
	InitiativeUpdateDeleted = "initiative_update.deleted"

	// LAUN-56: org settings (PATCH /orgs/{org}) and a skipped checklist step.
	// Both use entityType org and the org id as the entity id.
	OrgUpdated            = "org.updated"
	OnboardingStepChanged = "onboarding.step_changed"

	// LAUN-296 (T87): the Pulse job says a summary period ended. entityType org,
	// the org id as the entity id, no actor; the payload holds times only.
	PulseDue = "pulse.due"

	// LAUN-200 (T31): agent guidance written or cleared. entityType org, the
	// org id as the entity id; the payload holds the team key (or null) only,
	// never the text.
	AgentGuidanceUpdated = "agent_guidance.updated"

	// LAUN-199 (T34): an org admin removed a member's git handle link. Own
	// link changes are user-private and emit nothing. entityType org, the org
	// id as the entity id; the payload holds the member id and the connection
	// id only, never the handle.
	GitIdentityRemoved = "git_identity.removed"

	// LAUN-198 (T33): the org's Slack channel was set, changed or removed.
	// Legacy since LAUN-204: nothing emits it now (chat_service.updated does),
	// but old feed rows keep the type.
	// entityType org, the org id as the entity id; the payload holds a
	// "configured" boolean and the event kinds only, never the webhook URL.
	SlackUpdated = "slack.updated"

	// LAUN-204 (T36): an org chat service was created, changed or removed.
	// entityType org, the org id as the entity id; the payload holds the
	// action, the service id, its kind (slack, discord, fluxer, teams or custom), an "enabled"
	// boolean and the event kinds only: never the name, host or webhook URL.
	// It replaces slack.updated (LAUN-198), which no route emits any more.
	ChatServiceUpdated = "chat_service.updated"

	// LAUN-197 (T35): the org's push relay was set, changed or removed.
	// entityType org, the org id as the entity id; the payload holds a
	// "configured" boolean only, never the relay URL or secret. A member's own
	// device registration is user-private and emits nothing.
	PushUpdated = "push.updated"

	// LAUN-225 (decisions-T20 #48): an org admin changed a member's team
	// access. entityType member, the member's user id as the entity id; the
	// payload holds ids and counts only (the member, the access kind, the
	// team ids, the lost and added team ids, the unassigned count). Org
	// admins only read it (scope admin).
	MemberAccessChanged = "member.access_changed"

	// LAUN-312 (decisions-T90 #23): an org admin created, changed, rotated the
	// secret of or removed an outbound webhook. entityType org, the org id as
	// the entity id; the payload holds the action and ids, the enabled switch
	// and the resource types only: never the name, host, URL or secret. Admin
	// scope: that a webhook exists is integration data. Never delivered.
	WebhookUpdated = "webhook.updated"
)

// Event is one change-feed entry before it has a seq.
type Event struct {
	Type       string
	EntityType string
	EntityID   uuid.UUID
	ActorID    *uuid.UUID
	Payload    any
}

// Scope says who may read an event (decisions-T20 #53). It is frozen at emit
// time; the viewer's side is evaluated when the feed is read (#55). The zero
// Scope is not valid: Emit refuses it, so an event can never be written
// without a decision.
type Scope struct {
	kind  string
	teams []uuid.UUID
}

// The stored values of events.scope. Legacy is never written by Emit: it is
// the column default for rows made before migration 0038 (and by an older
// image after a rollback); a restricted viewer never reads one.
const (
	ScopeKindAny    = "any"
	ScopeKindAll    = "all"
	ScopeKindOrg    = "org"
	ScopeKindAdmin  = "admin"
	ScopeKindLegacy = "legacy"
)

// ScopeTeams: a viewer who sees any one of the teams reads the event (an
// issue, a comment on it, a team, a cycle). Needs at least one team.
func ScopeTeams(ids ...uuid.UUID) Scope { return Scope{kind: ScopeKindAny, teams: teamSet(ids)} }

// ScopeAllTeams: only a viewer who sees every one of the teams reads the
// event (a relation between two issues, #54). Needs at least one team.
func ScopeAllTeams(ids ...uuid.UUID) Scope { return Scope{kind: ScopeKindAll, teams: teamSet(ids)} }

// ScopeProject is the scope of a project, milestone, project update or
// document event: the project's teams at emit time, or the whole org when the
// project has no team (a project with no team is org-level, #36, #54).
func ScopeProject(teamIDs []uuid.UUID) Scope {
	if len(teamSet(teamIDs)) == 0 {
		return ScopeOrg()
	}
	return ScopeTeams(teamIDs...)
}

// ScopeOrg: every member of the org reads the event (org-level things, #7).
func ScopeOrg() Scope { return Scope{kind: ScopeKindOrg} }

// ScopeAdmin: only org admins read the event (member.access_changed, #48).
func ScopeAdmin() Scope { return Scope{kind: ScopeKindAdmin} }

// Kind is the stored scope value; TeamIDs the stored team list (sorted, no
// duplicates, never nil).
func (s Scope) Kind() string { return s.kind }

// TeamIDs returns a copy of the scope's teams.
func (s Scope) TeamIDs() []uuid.UUID { return append([]uuid.UUID{}, s.teams...) }

// teamSet sorts the ids and drops duplicates and the nil id.
func teamSet(ids []uuid.UUID) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if id != uuid.Nil {
			out = append(out, id)
		}
	}
	slices.SortFunc(out, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	return slices.Compact(out)
}

// kindScopes is the scope rule of every event type (#54): the scope kinds an
// Emit of that type may use. Emit refuses a type that is not listed and a
// scope kind the type does not allow. TestEventsEmitScope (Test D) fails when
// an event type constant has no entry.
var kindScopes = map[string][]string{
	// The issue's team.
	IssueCreated:      {ScopeKindAny},
	IssueUpdated:      {ScopeKindAny},
	IssueDeleted:      {ScopeKindAny},
	IssueMoved:        {ScopeKindAny},
	AttachmentCreated: {ScopeKindAny},
	AttachmentDeleted: {ScopeKindAny},
	// The issue's team; a document comment follows the document's parent: the
	// resolved team of a team, issue or cycle parent, else its project's teams
	// (org when the document has no parent or the project no team).
	CommentCreated: {ScopeKindAny, ScopeKindOrg},
	CommentUpdated: {ScopeKindAny, ScopeKindOrg},
	CommentDeleted: {ScopeKindAny, ScopeKindOrg},
	// The target's scope: an issue's team, a comment's issue or document, a
	// project update's project (org when it has no team).
	ReactionAdded:   {ScopeKindAny, ScopeKindOrg},
	ReactionRemoved: {ScopeKindAny, ScopeKindOrg},
	// The project's teams (org when it has none), as project_update.created.
	ProjectMemberAdded:   {ScopeKindAny, ScopeKindOrg},
	ProjectMemberRemoved: {ScopeKindAny, ScopeKindOrg},
	// A customer is org-wide (T110 #5). A customer request follows its issue's
	// team or its project; org when it has neither.
	CustomerCreated:        {ScopeKindOrg},
	CustomerUpdated:        {ScopeKindOrg},
	CustomerDeleted:        {ScopeKindOrg},
	CustomerRequestCreated: {ScopeKindAny, ScopeKindOrg},
	CustomerRequestUpdated: {ScopeKindAny, ScopeKindOrg},
	CustomerRequestDeleted: {ScopeKindAny, ScopeKindOrg},

	// A project template: all-of the teams it names, org when it names none.
	ProjectTemplateCreated: {ScopeKindAll, ScopeKindOrg},
	ProjectTemplateUpdated: {ScopeKindAll, ScopeKindOrg},
	ProjectTemplateDeleted: {ScopeKindAll, ScopeKindOrg},
	// A team template follows its team; an org template is org-wide.
	IssueTemplateCreated: {ScopeKindAny, ScopeKindOrg},
	IssueTemplateUpdated: {ScopeKindAny, ScopeKindOrg},
	IssueTemplateDeleted: {ScopeKindAny, ScopeKindOrg},
	// A team template follows its team; an org template is org-wide.
	DocumentTemplateCreated: {ScopeKindAny, ScopeKindOrg},
	DocumentTemplateUpdated: {ScopeKindAny, ScopeKindOrg},
	DocumentTemplateDeleted: {ScopeKindAny, ScopeKindOrg},
	// Both projects' teams, all of them; org when neither has a team.
	ProjectDependencyCreated: {ScopeKindAll, ScopeKindOrg},
	ProjectDependencyDeleted: {ScopeKindAll, ScopeKindOrg},

	ViewCreated: {ScopeKindOrg},
	ViewUpdated: {ScopeKindOrg},
	ViewDeleted: {ScopeKindOrg},
	// The release's team.
	ReleaseCreated: {ScopeKindAny},
	ReleaseUpdated: {ScopeKindAny},
	ReleaseDeleted: {ScopeKindAny},
	// An org dashboard: the org; a team dashboard: its team.
	DashboardCreated: {ScopeKindAny, ScopeKindOrg},
	DashboardUpdated: {ScopeKindAny, ScopeKindOrg},
	DashboardDeleted: {ScopeKindAny, ScopeKindOrg},
	// Both issues' teams, all of them.
	RelationCreated: {ScopeKindAll},
	RelationDeleted: {ScopeKindAll},
	// An org label is org-wide; a team label (LAUN-54) follows its team.
	LabelCreated: {ScopeKindAny, ScopeKindOrg},
	LabelUpdated: {ScopeKindAny, ScopeKindOrg},
	LabelDeleted: {ScopeKindAny, ScopeKindOrg},
	// That team.
	TeamCreated: {ScopeKindAny},
	TeamUpdated: {ScopeKindAny},
	TeamDeleted: {ScopeKindAny},
	// The cycle's team.
	CycleCreated:   {ScopeKindAny},
	CycleUpdated:   {ScopeKindAny},
	CycleCompleted: {ScopeKindAny},
	CycleDeleted:   {ScopeKindAny},
	// The project's teams at emit time; org when it has none.
	ProjectCreated:       {ScopeKindAny, ScopeKindOrg},
	ProjectUpdated:       {ScopeKindAny, ScopeKindOrg},
	ProjectDeleted:       {ScopeKindAny, ScopeKindOrg},
	ProjectUpdateCreated: {ScopeKindAny, ScopeKindOrg},
	ProjectUpdateEdited:  {ScopeKindAny, ScopeKindOrg},
	ProjectUpdateDeleted: {ScopeKindAny, ScopeKindOrg},
	ProjectUpdateDue:     {ScopeKindAny, ScopeKindOrg},
	// LAUN-276: a project resource follows its project.
	ProjectResourceCreated:   {ScopeKindAny, ScopeKindOrg},
	ProjectResourceUpdated:   {ScopeKindAny, ScopeKindOrg},
	ProjectResourceDeleted:   {ScopeKindAny, ScopeKindOrg},
	ProjectResourceReordered: {ScopeKindAny, ScopeKindOrg},
	MilestoneCreated:         {ScopeKindAny, ScopeKindOrg},
	MilestoneUpdated:         {ScopeKindAny, ScopeKindOrg},
	MilestoneDeleted:         {ScopeKindAny, ScopeKindOrg},
	MilestoneConverted:       {ScopeKindAny, ScopeKindOrg},
	DocumentCreated:          {ScopeKindAny, ScopeKindOrg},
	DocumentUpdated:          {ScopeKindAny, ScopeKindOrg},
	// An initiative's lead team (decisions-T99 #15); org when it has none.
	InitiativeCreated: {ScopeKindAny, ScopeKindOrg},
	InitiativeUpdated: {ScopeKindAny, ScopeKindOrg},
	InitiativeDeleted: {ScopeKindAny, ScopeKindOrg},
	// An update follows its initiative (decisions-T136 #8).
	InitiativeUpdateCreated: {ScopeKindAny, ScopeKindOrg},
	InitiativeUpdateEdited:  {ScopeKindAny, ScopeKindOrg},
	InitiativeUpdateDeleted: {ScopeKindAny, ScopeKindOrg},
	// A product follows the project rule (#69): its teams; org when none. An
	// event whose payload lists the product's team ids is all-of, so it never
	// names a hidden team to a viewer (#9).
	ProductUpdated:      {ScopeKindAny, ScopeKindOrg},
	ProductCreated:      {ScopeKindAll, ScopeKindOrg},
	ProductDeleted:      {ScopeKindAll, ScopeKindOrg},
	ProductTeamsChanged: {ScopeKindAll, ScopeKindOrg},
	// Org-wide catalogues and settings (#7): every member reads them today.
	ProjectStatusCreated:     {ScopeKindOrg},
	ProjectStatusUpdated:     {ScopeKindOrg},
	ProjectStatusDeleted:     {ScopeKindOrg},
	ProjectStatusesReordered: {ScopeKindOrg},
	ProjectLabelCreated:      {ScopeKindOrg},
	ProjectLabelUpdated:      {ScopeKindOrg},
	ProjectLabelDeleted:      {ScopeKindOrg},
	OrgUpdated:               {ScopeKindOrg},
	OnboardingStepChanged:    {ScopeKindOrg},
	PulseDue:                 {ScopeKindOrg},
	GitIdentityRemoved:       {ScopeKindOrg},
	SlackUpdated:             {ScopeKindOrg},
	PushUpdated:              {ScopeKindOrg},
	// The org's guidance is org-wide; a team's names the team key.
	AgentGuidanceUpdated: {ScopeKindAny, ScopeKindOrg},
	// A chat service belongs to one team (T38); its event names the team id.
	ChatServiceUpdated: {ScopeKindAny},
	// Who sees which team is admin data (#33, #48).
	MemberAccessChanged: {ScopeKindAdmin},
	// An outbound webhook is integration data (T90 #23).
	WebhookUpdated: {ScopeKindAdmin},
}

// KindScopes returns a copy of the scope rule of every event type, for tests.
func KindScopes() map[string][]string {
	out := make(map[string][]string, len(kindScopes))
	for k, v := range kindScopes {
		out[k] = slices.Clone(v)
	}
	return out
}

// checkScope refuses an event whose scope is missing, empty where it needs a
// team, or not allowed for its type.
func checkScope(typ string, s Scope) error {
	allowed, ok := kindScopes[typ]
	switch {
	case !ok:
		return fmt.Errorf("event type %q has no scope rule (events.kindScopes)", typ)
	case s.kind == "":
		return fmt.Errorf("event %s has no scope", typ)
	case !slices.Contains(allowed, s.kind):
		return fmt.Errorf("event %s may not have scope %q (allowed %v)", typ, s.kind, allowed)
	case (s.kind == ScopeKindAny || s.kind == ScopeKindAll) && len(s.teams) == 0:
		return fmt.Errorf("event %s: scope %q needs a team", typ, s.kind)
	}
	return nil
}

// Emit appends ev to the org's feed inside the caller's transaction, with the
// scope that says who may read it (decisions-T20 #53). Call it as the last
// write of the transaction so the counter lock is short.
func Emit(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, ev Event, scope Scope) (int64, error) {
	if err := checkScope(ev.Type, scope); err != nil {
		return 0, err
	}
	payload, err := json.Marshal(ev.Payload)
	if err != nil {
		return 0, fmt.Errorf("marshal event payload: %w", err)
	}
	if ev.Payload == nil {
		payload = []byte("{}")
	}
	seq, err := q.NextEventSeq(ctx, orgID)
	if err != nil {
		return 0, fmt.Errorf("next event seq: %w", err)
	}
	if err := q.InsertEvent(ctx, dbq.InsertEventParams{
		OrgID: orgID, Seq: seq, Type: ev.Type, EntityType: ev.EntityType,
		EntityID: ev.EntityID, ActorID: ev.ActorID, Payload: payload,
		Scope: scope.kind, TeamIds: scope.TeamIDs(),
	}); err != nil {
		return 0, fmt.Errorf("insert event: %w", err)
	}
	if err := q.NotifyEvents(ctx, orgID.String()); err != nil {
		return 0, fmt.Errorf("notify events: %w", err)
	}
	return seq, nil
}

// Scoped is an event with its scope, for code that collects events and
// emits them at the end of the transaction (EmitAll).
type Scoped struct {
	Event Event
	Scope Scope
}

// In pairs an event with its scope.
func (ev Event) In(s Scope) Scoped { return Scoped{Event: ev, Scope: s} }

// EmitAll emits the events in order (each with its own scope).
func EmitAll(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, evs []Scoped) error {
	for _, ev := range evs {
		if _, err := Emit(ctx, q, orgID, ev.Event, ev.Scope); err != nil {
			return err
		}
	}
	return nil
}

// Broker fans wake-ups out to subscribers, per org. It is safe for
// concurrent use. A subscriber channel has a buffer of one, so a slow
// subscriber collapses many wake-ups into one and never blocks Publish.
type Broker struct {
	mu        sync.Mutex
	subs      map[uuid.UUID]map[chan struct{}]struct{}
	done      chan struct{}
	closeOnce sync.Once
}

// NewBroker returns an empty broker.
func NewBroker() *Broker {
	return &Broker{subs: make(map[uuid.UUID]map[chan struct{}]struct{}), done: make(chan struct{})}
}

// Subscribe returns a wake-up channel for org and a cancel func. The caller
// must call cancel exactly once (it is idempotent).
func (b *Broker) Subscribe(org uuid.UUID) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	b.mu.Lock()
	set, ok := b.subs[org]
	if !ok {
		set = make(map[chan struct{}]struct{})
		b.subs[org] = set
	}
	set[ch] = struct{}{}
	b.mu.Unlock()
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			b.mu.Lock()
			delete(b.subs[org], ch)
			if len(b.subs[org]) == 0 {
				delete(b.subs, org)
			}
			b.mu.Unlock()
		})
	}
}

// anyOrg is the key of the subscribers of every org (SubscribeAll). It is
// never a real org id.
var anyOrg = uuid.Nil

// SubscribeAll is Subscribe for every org at once: the channel is woken by
// the Publish of any org and by PublishAll. The notification consumer uses it.
func (b *Broker) SubscribeAll() (<-chan struct{}, func()) { return b.Subscribe(anyOrg) }

// Publish wakes every subscriber of org, and of every org, without blocking.
func (b *Broker) Publish(org uuid.UUID) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, key := range []uuid.UUID{org, anyOrg} {
		for ch := range b.subs[key] {
			select {
			case ch <- struct{}{}:
			default: // a wake-up is already pending
			}
		}
	}
}

// PublishAll wakes every subscriber. The listener calls it after a
// reconnect, because notifications sent while it was down are lost.
func (b *Broker) PublishAll() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, set := range b.subs {
		for ch := range set {
			select {
			case ch <- struct{}{}:
			default:
			}
		}
	}
}

// Subscribers returns the number of live subscriptions (for tests and logs).
func (b *Broker) Subscribers() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for _, set := range b.subs {
		n += len(set)
	}
	return n
}

// Close tells every stream to finish. http.Server.Shutdown does not cancel
// the context of a long-lived request, so main calls Close from
// RegisterOnShutdown and SSE handlers select on Done.
func (b *Broker) Close() { b.closeOnce.Do(func() { close(b.done) }) }

// Done is closed by Close.
func (b *Broker) Done() <-chan struct{} { return b.done }

// Backoff bounds for the listener's reconnect loop.
const (
	listenBackoffMin = time.Second
	listenBackoffMax = 30 * time.Second
)

// Listen holds a LISTEN connection and publishes each notification to b. It
// reconnects with capped exponential backoff and returns only when ctx is
// done. After a connection that worked, the backoff starts again from 1s,
// so one drop after a long healthy run is retried quickly.
func Listen(ctx context.Context, connect func(context.Context) (*pgx.Conn, error), b *Broker, log *slog.Logger) {
	listenLoop(ctx, func(ctx context.Context) (bool, error) { return listenOnce(ctx, connect, b) }, sleepCtx, log)
}

// listenLoop is Listen's retry policy, apart from the connection so it can
// be tested. once reports whether it got as far as listening.
func listenLoop(ctx context.Context, once func(context.Context) (connected bool, err error),
	wait func(context.Context, time.Duration) bool, log *slog.Logger) {
	backoff := listenBackoffMin
	for {
		connected, err := once(ctx)
		if ctx.Err() != nil {
			return
		}
		if connected {
			backoff = listenBackoffMin
		}
		log.WarnContext(ctx, "event listener disconnected; reconnecting", "err", err, "backoff", backoff)
		if !wait(ctx, backoff) {
			return
		}
		backoff = min(backoff*2, listenBackoffMax)
	}
}

// sleepCtx waits d, or reports false when ctx ends first.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func listenOnce(ctx context.Context, connect func(context.Context) (*pgx.Conn, error), b *Broker) (connected bool, err error) {
	conn, err := connect(ctx)
	if err != nil {
		return false, fmt.Errorf("connect: %w", err)
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = conn.Close(closeCtx)
	}()
	if _, err := conn.Exec(ctx, "LISTEN "+Channel); err != nil {
		return false, fmt.Errorf("listen: %w", err)
	}
	b.PublishAll() // anything sent while we were not listening
	for {
		n, err := conn.WaitForNotification(ctx)
		if err != nil {
			return true, fmt.Errorf("wait: %w", err)
		}
		if org, perr := uuid.Parse(n.Payload); perr == nil {
			b.Publish(org)
		}
	}
}
