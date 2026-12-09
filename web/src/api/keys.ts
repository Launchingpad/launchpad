import type { IssueFilters } from '../features/issues/filters';

export const keys = {
  session: ['session'] as const,
  platform: ['platform', 'settings'] as const,
  notificationSettings: (o: string) => ['org', o, 'notification-settings'] as const,
  /** The caller's project follows (LAUN-277). */
  projectFollows: (o: string) => ['org', o, 'project-follows'] as const,
  myProjects: (o: string) => ['org', o, 'my-projects'] as const,
  projectMembers: (o: string, project: string) => ['org', o, 'project-members', project] as const,
  /** Pulse (LAUN-296): ['org', o, 'pulse'] is every tab and the settings. */
  pulse: (o: string, tab: string) => ['org', o, 'pulse', 'feed', tab] as const,
  pulseSettings: (o: string) => ['org', o, 'pulse', 'settings'] as const,
  issueSubscriptions: (o: string) => ['org', o, 'issue-subscription'] as const,
  issueSubscription: (o: string, issue: string) => ['org', o, 'issue-subscription', issue] as const,
  platformAdmins: ['platform', 'admins'] as const,
  backupStatus: ['platform', 'backups', 'status'] as const,
  backupSettings: ['platform', 'backups', 'settings'] as const,
  backupRecipients: ['platform', 'backups', 'recipients'] as const,
  backupDestinations: ['platform', 'backups', 'destinations'] as const,
  backupRuns: (destination: string) => ['platform', 'backups', 'runs', destination] as const,
  backupRun: (id: string) => ['platform', 'backups', 'run', id] as const,
  backupChanges: ['platform', 'backups', 'changes'] as const,
  orgList: ['orgs', 'list'] as const,
  /** The diff of a linked change request (LAUN-333): source text, so the cache entry is short-lived. */
  crDiff: (o: string, issue: string, link: string) => ['org', o, 'cr-diff', issue, link] as const,
  org: (o: string) => ['org', o] as const,
  orgDetail: (o: string) => ['org', o, 'detail'] as const,
  onboarding: (o: string) => ['org', o, 'onboarding'] as const,
  /** The caller's own git handle per connection (LAUN-199). */
  gitAccounts: (o: string) => ['org', o, 'git-accounts'] as const,
  /** The caller's saved comment drafts (LAUN-351). */
  commentDrafts: (o: string) => ['org', o, 'comment-drafts'] as const,
  /** The caller's saved new-issue drafts (LAUN-266). */
  issueDrafts: (o: string) => ['org', o, 'issue-drafts'] as const,
  /** The Reviews page (LAUN-309); ['org', o, 'reviews'] is every role, state and team. */
  reviews: (o: string, role: string, state: string, team: string) =>
    ['org', o, 'reviews', role, state, team] as const,
  /** Every link of the org, for an org admin (LAUN-199). */
  gitIdentities: (o: string) => ['org', o, 'git-identities'] as const,
  /** The audit log and its setting (LAUN-321); ['org', o, 'audit'] is both. */
  audit: (o: string) => ['org', o, 'audit'] as const,
  agentGuidance: (o: string) => ['org', o, 'agent-guidance'] as const,
  /** LAUN-244: one team's git workflow rules; ['org', o, 'git-workflow'] is every team's. */
  gitWorkflow: (o: string, team: string) => ['org', o, 'git-workflow', team] as const,
  /** LAUN-318: one team's inbound hooks; ['org', o, 'inbound-hooks'] is every team's. */
  inboundHooks: (o: string, team: string) => ['org', o, 'inbound-hooks', team] as const,
  /** LAUN-263: one team's recurring issues; ['org', o, 'recurring-issues'] is every team's. */
  recurringIssues: (o: string, team: string) => ['org', o, 'recurring-issues', team] as const,
  triage: (o: string, team: string) => ['org', o, 'triage', team] as const,
  triageRules: (o: string, team: string) => ['org', o, 'triage-rules', team] as const,
  chat: (o: string) => ['org', o, 'chat-services'] as const,
  webhooks: (o: string) => ['org', o, 'webhooks'] as const, // LAUN-312
  webhookDeliveries: (o: string, id: string) => ['org', o, 'webhooks', id, 'deliveries'] as const,
  /** The org's push relay, for an org admin (LAUN-197). */
  push: (o: string) => ['org', o, 'push'] as const,
  /** The caller's own registered devices (LAUN-197). */
  pushDevices: (o: string) => ['org', o, 'push-devices'] as const,
  /** The caller's own personal webhooks (LAUN-229). */
  personalWebhooks: (o: string) => ['org', o, 'personal-webhooks'] as const,
  /** The caller's cycle calendar feed state (LAUN-269). */
  calendarFeed: (o: string) => ['org', o, 'calendar-feed'] as const,
  /** The caller's own favorites (LAUN-252). Under ['org', o], so a team access change refetches it. */
  favorites: (o: string) => ['org', o, 'favorites'] as const,
  /** LAUN-253: the saved views the caller can read (personal and workspace). */
  savedViews: (o: string) => ['org', o, 'saved-views'] as const,
  /** LAUN-305: the dashboards list and every dashboard (['org', o, 'dashboards', id]). */
  dashboards: (o: string) => ['org', o, 'dashboards'] as const,
  /** LAUN-304: one Insights answer; ['org', o, 'insights'] is every query. */
  insights: (o: string, q: string) => ['org', o, 'insights', q] as const,
  /** LAUN-278: the project templates the caller can read. */
  projectTemplates: (o: string) => ['org', o, 'project-templates'] as const,
  /** LAUN-383: the document templates the caller can read (org templates and the visible teams'). */
  documentTemplates: (o: string, team?: string) =>
    team ? (['org', o, 'document-templates', team] as const) : (['org', o, 'document-templates'] as const),
  /** LAUN-255: the issue templates the caller can read (org templates and the visible teams'). */
  issueTemplates: (o: string, team?: string) =>
    team ? (['org', o, 'issue-templates', team] as const) : (['org', o, 'issue-templates'] as const),
  releases: (o: string) => ['org', o, 'releases'] as const, // LAUN-308
  teams: (o: string) => ['org', o, 'teams'] as const,
  states: (o: string, team: string) => ['org', o, 'states', team] as const,
  products: (o: string) => ['org', o, 'products'] as const,
  labels: (o: string) => ['org', o, 'labels'] as const,
  /** LAUN-287: customers (the list and each customer); customerRequests is every request list (a customer, an issue or a project). */
  customers: (o: string) => ['org', o, 'customers'] as const,
  customerRequests: (o: string) => ['org', o, 'customer-requests'] as const,
  /** The project labels (LAUN-194), not the issue labels. */
  projectLabels: (o: string) => ['org', o, 'project-labels'] as const,
  cycles: (o: string, team: string) => ['org', o, 'cycles', team] as const,
  projects: (o: string, team: string) => ['org', o, 'projects', team] as const,
  /** LAUN-271: initiatives. ['org', o, 'initiatives'] is every list, detail, project list and resource list. */
  initiatives: (o: string) => ['org', o, 'initiatives'] as const,
  initiativeList: (o: string, includeArchived: boolean) =>
    ['org', o, 'initiatives', 'list', includeArchived] as const,
  initiativesOfProject: (o: string, project: string) =>
    ['org', o, 'initiatives', 'of-project', project] as const,
  initiative: (o: string, id: string) => ['org', o, 'initiatives', 'one', id] as const,
  initiativeProjects: (o: string, id: string, direct = false) =>
    ['org', o, 'initiatives', 'projects', id, direct] as const,
  initiativeResources: (o: string, id: string) => ['org', o, 'initiatives', 'resources', id] as const,
  /** LAUN-272: an initiative's updates. Under ['org', o, 'initiatives'], so every initiative event refreshes it. */
  initiativeUpdates: (o: string, id: string) => ['org', o, 'initiatives', 'updates', id] as const,
  projectStatuses: (o: string) => ['org', o, 'project-statuses'] as const,
  projectsAll: (o: string) => ['org', o, 'projects-all'] as const,
  /** Every project detail; prefix of `project`. Issue changes refresh it: it carries the issue counts (LAUN-170). */
  projectDetails: (o: string) => ['org', o, 'project'] as const,
  milestones: (o: string, id: string) => ['org', o, 'milestones', id] as const,
  projectGraph: (o: string, id: string) => ['org', o, 'project-graph', id] as const,
  milestonesAll: (o: string) => ['org', o, 'milestones', 'all'] as const, // LAUN-301: under the milestones prefix, so events and a team loss reach it
  projectUpdates: (o: string, id: string) => ['org', o, 'project-updates', id] as const,
  /** The dependency edges of one project (LAUN-274). */
  projectDependencies: (o: string, id: string) => ['org', o, 'project-dependencies', id] as const,
  projectResources: (o: string, id: string) => ['org', o, 'project-resources', id] as const,
  project: (o: string, id: string) => ['org', o, 'project', id] as const,
  members: (o: string) => ['org', o, 'members'] as const,
  mySessions: ['me', 'sessions'] as const,
  /** The caller's pending change of login email (LAUN-298). */
  myEmailChange: ['me', 'email-change'] as const,
  /** The caller's display preferences (LAUN-235): install-wide, not per org. */
  myPreferences: ['me', 'preferences'] as const,
  tokens: (o: string) => ['org', o, 'tokens'] as const,
  invites: (o: string) => ['org', o, 'invites'] as const,
  signups: (o: string) => ['org', o, 'signups'] as const,
  gitIntegrations: (o: string) => ['org', o, 'git-integrations'] as const,
  gitIntegration: (o: string, id: string) => ['org', o, 'git-integrations', id] as const,
  gitRepos: (o: string, id: string) => ['org', o, 'git-integrations', id, 'repos'] as const,
  gitDeliveries: (o: string, id: string) => ['org', o, 'git-integrations', id, 'deliveries'] as const,
  gitAvailable: (o: string, id: string, q: string) =>
    ['org', o, 'git-integrations', id, 'available', q] as const,
  issues: (o: string) => ['org', o, 'issues'] as const,
  issueList: (o: string, f: Partial<IssueFilters> & Record<string, unknown>) =>
    ['org', o, 'issues', 'list', f] as const,
  // Under issues, so every issue.* event that refreshes the lists refreshes the Triage badge too (LAUN-281).
  triageCounts: (o: string) => ['org', o, 'issues', 'triage-counts'] as const,
  // LAUN-371: GET /search (ranked, all types) and the caller's recents; kept out of `issues` so list events do not refetch them.
  search: (o: string, q: string, team = '') => ['org', o, 'search', q, team] as const,
  searchRecents: (o: string) => ['org', o, 'search-recents'] as const,
  issueSearch: (o: string, q: string, team = '') => ['org', o, 'issues', 'search', q, team] as const,
  issueDetails: (o: string) => ['org', o, 'issue'] as const,
  issue: (o: string, id: string) => ['org', o, 'issue', id.toUpperCase()] as const,
  // Under issueDetails, so every issue.* event that refreshes the details refreshes the activity too (LAUN-95).
  /** LAUN-314: the rule-based hints of one issue; under issueDetails, so an issue.* event refreshes them. */
  issueSuggestions: (o: string, id: string) => ['org', o, 'issue', id.toUpperCase(), 'suggestions'] as const,
  issueActivity: (o: string, id: string) => ['org', o, 'issue', id.toUpperCase(), 'activity'] as const,
  // Under the issue too, so an issue.updated event (an edit or a restore) refetches the history (LAUN-262).
  issueDescVersions: (o: string, id: string) =>
    ['org', o, 'issue', id.toUpperCase(), 'description-versions'] as const,
  issueDescVersion: (o: string, id: string, v: string) =>
    ['org', o, 'issue', id.toUpperCase(), 'description-versions', v] as const,
  // A document's history and comment threads (LAUN-303). No document page exists yet (LAUN-290).
  documentVersions: (o: string, ref: string) => ['org', o, 'document', ref, 'versions'] as const,
  documentVersion: (o: string, ref: string, v: string) => ['org', o, 'document', ref, 'versions', v] as const,
  inboxAll: (o: string) => ['org', o, 'inbox'] as const,
  inbox: (o: string, f: string) => ['org', o, 'inbox', f] as const,
  unread: (o: string) => ['org', o, 'unread'] as const,
  reminders: (o: string) => ['org', o, 'reminders'] as const, // LAUN-293
  commentsAll: (o: string) => ['org', o, 'comments'] as const,
  comments: (o: string, id: string) => ['org', o, 'comments', id.toUpperCase()] as const,
  /** LAUN-381: every document list and detail; a list is `documentList`, a detail `document`. */
  documentsAll: (o: string) => ['org', o, 'documents'] as const,
  documentList: (o: string, f: Record<string, unknown>) => ['org', o, 'documents', 'list', f] as const,
  document: (o: string, id: string) => ['org', o, 'documents', 'one', id] as const,
  /** Under `documentsAll` (a lost team empties it); a comment event refreshes `documentCommentsAll`. */
  documentCommentsAll: (o: string) => ['org', o, 'documents', 'comments'] as const,
  /** LAUN-395: the caller's bell on one document. Under `documentsAll`, so a lost team empties it. */
  documentSubscription: (o: string, id: string) => ['org', o, 'documents', 'subscription', id] as const,
  documentComments: (o: string, id: string) => ['org', o, 'documents', 'comments', id] as const,
  importSession: (o: string) => ['org', o, 'import', 'session'] as const,
  importUsers: (o: string, s: string) => ['org', o, 'import', 'users', s] as const,
};
