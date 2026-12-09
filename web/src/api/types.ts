import type { components } from './schema';

type S = components['schemas'];
export type Issue = S['Issue'];
export type IssueList = S['IssueList'];
export type Team = S['Team'];
export type Product = S['Product'];
export type WorkflowState = S['WorkflowState'];
export type StateRef = S['StateRef'];
export type StateType = S['StateType'];
export type Label = S['Label'];
export type LabelRef = S['LabelRef'];
export type Member = S['Member'];
export type TeamAccessInput = S['TeamAccessInput']; // LAUN-227 (decisions-T20 #48, #74)
export type TeamAccessResult = S['TeamAccessResult'];
export type ApiToken = S['Token'];
/** One of the caller's own login sessions (LAUN-160). Not `Session`, which is the login answer. */
export type LoginSession = S['Session'];
export type EmailChangeStatus = S['EmailChangeStatus']; // LAUN-298 (decisions-T88)
export type CreatedToken = S['CreatedToken'];
export type TokenInput = S['TokenInput'];
export type AgentInput = S['AgentInput'];
export type PlatformSettings = S['PlatformSettings'];
export type PlatformSettingsInput = S['PlatformSettingsInput'];
export type MailTestResult = S['MailTestResult'];
export type UserRef = S['UserRef'];
export type IssueRef = S['IssueRef'];
export type Comment = S['Comment'];
export type Favorite = S['Favorite']; // LAUN-252
export type FavoriteKind = Favorite['kind'];
export type SavedView = S['SavedView']; // LAUN-253
export type SavedViewConfig = S['SavedViewConfig'];
export type SavedViewInput = S['SavedViewInput'];
export type SavedViewPatch = S['SavedViewPatch'];
export type SavedViewScope = S['SavedViewScope'];
export type Dashboard = S['Dashboard']; // LAUN-305
export type DashboardWidget = S['DashboardWidget'];
export type DashboardInput = S['DashboardInput'];
export type DashboardPatch = S['DashboardPatch'];
export type DashboardScope = S['DashboardScope'];
export type DashboardWidgetInput = S['DashboardWidgetInput'];
export type DashboardWidgetPatch = S['DashboardWidgetPatch'];
export type ReactionGroup = S['ReactionGroup']; // LAUN-260
export type Customer = S['Customer']; // LAUN-287
export type CustomerInput = S['CustomerInput'];
export type UpdateCustomerInput = S['UpdateCustomerInput'];
export type CustomerRequest = S['CustomerRequest'];
export type CustomerRequestInput = S['CustomerRequestInput'];
export type UpdateCustomerRequestInput = S['UpdateCustomerRequestInput'];
export type CustomerStatus = S['CustomerStatus'];
export type Relations = S['Relations'];
export type Relation = S['Relation'];
export type RelationType = S['RelationType'];
export type StateChange = S['StateChange'];
export type Attachment = S['Attachment'];
export type IssueDraft = S['IssueDraft']; // LAUN-266: a saved new-issue draft
export type IssueDraftInput = S['IssueDraftInput'];
export type CommentDraft = S['CommentDraft']; // LAUN-351: a saved unsent comment
export type ChangeRequestDiff = S['ChangeRequestDiff']; // LAUN-333: the files of one linked request
export type DiffFile = S['DiffFile'];
export type Reviews = S['Reviews']; // LAUN-309: the Reviews page
export type ReviewItem = S['ReviewItem'];
export type ChangeRequest = S['ChangeRequest']; // LAUN-83: the Changes block of an issue
export type ActivityEntry = S['Activity']; // LAUN-49 / LAUN-83: GET /issues/{issue}/activity
export type DescriptionVersion = S['DescriptionVersion']; // LAUN-262: the description history of an issue
export type DocumentVersion = S['DocumentVersion']; // LAUN-303: the history of a document
export type ApiEvent = S['Event'];
export type UpdateIssueInput = S['UpdateIssueInput'];
export type MoveIssueInput = S['MoveIssueInput']; // LAUN-256
export type MoveIssueResult = S['MoveIssueResult'];
export type BulkMoveIssueResult = S['BulkMoveIssueResult'];
export type CreateIssueInput = S['CreateIssueInput'];
export type BulkCreateIssuesInput = S['BulkCreateIssuesInput'];
export type Org = S['Org'];
export type UpdateOrgInput = S['UpdateOrgInput'];
export type GitAccount = S['GitAccount']; // LAUN-199
export type GitIdentity = S['GitIdentity'];
export type AuditItem = S['AuditItem']; // LAUN-321
export type AuditPage = S['AuditPage'];
export type AgentGuidance = S['AgentGuidance'];
export type AgentGuidanceEntry = S['AgentGuidanceEntry'];
export type GitWorkflow = S['GitWorkflow']; // LAUN-244
export type GitWorkflowRule = S['GitWorkflowRule'];
export type GitWorkflowEvent = S['GitWorkflowEvent'];
export type GitWorkflowRuleInput = S['GitWorkflowRuleInput'];
export type RecurringIssue = S['RecurringIssue']; // LAUN-263
export type CreateRecurringIssueInput = S['CreateRecurringIssueInput'];
export type UpdateRecurringIssueInput = S['UpdateRecurringIssueInput'];
export type TriageSettings = S['TriageSettings'];
export type TriageSettingsInput = S['TriageSettingsInput'];
export type TriageRules = S['TriageRules']; // LAUN-282
export type TriageRule = S['TriageRule'];
export type TriageRuleInput = S['TriageRuleInput'];
export type TriagePreview = S['TriagePreview'];
export type ChatService = S['ChatService']; // LAUN-204
export type ChatServiceList = S['ChatServiceList'];
export type ChatServiceCreate = S['ChatServiceCreate'];
export type ChatServicePatch = S['ChatServicePatch'];
export type ChatTestResult = S['ChatTestResult'];
export type Webhook = S['Webhook']; // LAUN-312
export type WebhookCreated = S['WebhookCreated'];
export type WebhookList = S['WebhookList'];
export type WebhookCreate = S['WebhookCreate'];
export type WebhookPatch = S['WebhookPatch'];
export type WebhookDelivery = S['WebhookDelivery'];
export type WebhookDeliveryList = S['WebhookDeliveryList'];
export type PushRelay = S['PushRelay']; // LAUN-197
export type PushRelayInput = S['PushRelayInput'];
export type PushTestResult = S['PushTestResult'];
export type PushDevice = S['PushDevice'];
export type PushDevices = S['PushDevices'];
export type PersonalWebhook = S['PersonalWebhook']; // LAUN-229
export type PersonalWebhookList = S['PersonalWebhookList'];
export type CalendarFeed = S['CalendarFeed'];
export type PersonalWebhookCreate = S['PersonalWebhookCreate'];
export type PersonalWebhookPatch = S['PersonalWebhookPatch'];
export type Onboarding = S['Onboarding'];
export type OnboardingStep = S['OnboardingStep'];
export type OnboardingStepId = S['OnboardingStepId'];
export type Cycle = S['Cycle'];
export type UpdateCycleInput = S['UpdateCycleInput']; // LAUN-172
export type Project = S['Project'];
export type ProjectStatus = S['ProjectStatus']; // LAUN-195
export type ProjectStatusRef = S['ProjectStatusRef'];
export type ProjectLabel = S['ProjectLabel']; // LAUN-194
export type ProjectLabelRef = S['ProjectLabelRef'];
export type ProjectTemplate = S['ProjectTemplate']; // LAUN-278
export type ProjectTemplateInput = S['ProjectTemplateInput'];
export type UpdateProjectTemplateInput = S['UpdateProjectTemplateInput'];
export type ProjectTemplateIssue = S['ProjectTemplateIssue'];
export type ProjectTemplateMilestone = S['ProjectTemplateMilestone'];
export type DocumentTemplate = S['DocumentTemplate']; // LAUN-383
export type DocumentTemplateInput = S['DocumentTemplateInput'];
export type UpdateDocumentTemplateInput = S['UpdateDocumentTemplateInput'];
export type IssueTemplate = S['IssueTemplate']; // LAUN-255
export type IssueTemplateInput = S['IssueTemplateInput'];
export type UpdateIssueTemplateInput = S['UpdateIssueTemplateInput'];
export type CreateProjectInput = S['CreateProjectInput']; // LAUN-166
export type UpdateProjectInput = S['UpdateProjectInput'];
export type Document = S['Document']; // LAUN-381
export type PreparedUpload = S['PreparedUpload'];

export type Session = Pick<S['LoginResponse'], 'user' | 'orgs'>;
export type SessionUser = S['LoginUser'];
// First-run setup. The setup page is features/auth/SetupPage.tsx.
export type SetupStatus = S['SetupStatus'];
export type SetupRequest = S['SetupRequest'];
export type SetupResponse = S['SetupResponse'];
export type SessionOrg = S['LoginOrg'];

// Invites, sign-up requests and platform admins (server and web).
export type SignupMode = S['SignupMode'];
export type Invite = S['Invite'];
export type InviteInput = S['InviteInput'];
export type InviteRole = S['InviteRole'];
export type CreatedInvite = S['CreatedInvite'];
export type InviteAcceptInput = S['InviteAcceptInput'];
export type InviteAcceptResponse = S['InviteAcceptResponse'];
export type SignupRequest = S['SignupRequest'];
export type SignupApproveInput = S['SignupApproveInput'];
export type SignupCreateRequest = S['SignupCreateRequest'];
export type SignupRejectInput = S['SignupRejectInput'];
export type PlatformAdmin = S['PlatformAdmin'];

// Notifications (LAUN-23 design, LAUN-35 API, LAUN-37 web inbox).
export type InboxNotification = S['InboxNotification'];
export type InboxNotificationList = S['InboxNotificationList'];
export type Reminder = S['Reminder']; // LAUN-293

// Notification settings (LAUN-32 server, LAUN-36 web).
export type NotificationSettings = S['NotificationSettings'];
export type NotificationSettingsInput = S['NotificationSettingsInput'];
export type NotificationTeamSettingsInput = S['NotificationTeamSettingsInput'];
// Project follows (LAUN-277).
export type ProjectMember = S['ProjectMember'];
export type PulseCadence = S['PulseCadence'];
export type PulseItem = S['PulseItem'];
export type PulseSettings = S['PulseSettings'];
export type ProjectFollow = S['ProjectFollow'];
export type ProjectFollowInput = S['ProjectFollowInput'];
// Issue subscription (LAUN-38).
export type IssueSubscription = S['IssueSubscription'];
export type NotificationEvent = S['NotificationEvent'];
export type NotificationEventSettings = S['NotificationEventSettings'];
export type NotificationValue = S['NotificationValue'];
export type NotificationSource = S['NotificationSource'];
export type NotificationEventInput = S['NotificationEventInput'];
export type NotificationDelivery = S['NotificationDelivery']; // LAUN-295
export type NotificationQuietHours = S['NotificationQuietHours']; // LAUN-295

// LAUN-9: git connections
export type GitIntegration = S['GitIntegration'];
export type GitIntegrationCreated = S['GitIntegrationCreated'];
export type GitIntegrationCheck = S['GitIntegrationCheck'];
export type CreateGitIntegrationInput = S['CreateGitIntegrationInput'];
export type UpdateGitIntegrationInput = S['UpdateGitIntegrationInput'];
export type GitRepo = S['GitRepo'];
export type CreateGitRepoInput = S['CreateGitRepoInput'];
export type HookRefreshResult = S['HookRefreshResult']; // LAUN-83
export type BackfillResult = S['BackfillResult']; // LAUN-83
export type AvailableRepo = S['AvailableRepo'];
export type GitRotateResult = S['GitRotateResult'];
export type GitDelivery = S['GitDelivery']; // LAUN-87
export type GitDeliverySummary = S['GitDeliverySummary'];

// LAUN-66: products (decisions-T18). `Product` is above (LAUN-64).
export type ProductDetail = S['ProductDetail'];
export type CreateProductInput = S['CreateProductInput'];
export type UpdateProductInput = S['UpdateProductInput'];

// LAUN-10: the Linear import (decisions-T17 #36 to #52).
export type ImportSession = S['ImportSession'];
export type ImportJob = S['ImportJob'];
export type ImportUsers = S['ImportUsers'];
export type ImportExportUser = S['ImportExportUser'];
export type ImportUserMap = S['ImportUserMap'];
export type ImportReport = S['ImportReport'];

// Scheduled off-site backups (LAUN-78; server LAUN-69, LAUN-75).
export type BackupStatus = S['BackupStatus'];
export type BackupSettings = S['BackupSettings'];
export type BackupSettingsInput = S['BackupSettingsInput'];
export type BackupRecipient = S['BackupRecipient'];
export type BackupRecipientList = S['BackupRecipientList'];
export type BackupDestination = S['BackupDestination'];
export type BackupDestinationType = S['BackupDestinationType'];
export type CreateBackupDestinationInput = S['CreateBackupDestinationInput'];
export type UpdateBackupDestinationInput = S['UpdateBackupDestinationInput'];
export type BackupRun = S['BackupRun'];
export type BackupChange = S['BackupChange'];
export type BackupProbeInput = S['BackupProbeInput'];
export type BackupUnsavedTestInput = S['BackupUnsavedTestInput'];

/** LAUN-235: the caller's display preferences (the theme). */
export type UserPreferences = S['UserPreferences'];
export type UiTheme = S['UiTheme'];
/** LAUN-297: the account preferences. */
export type UserPreferencesPatch = Omit<S['UserPreferencesInput'], 'theme' | 'whatsNewSeen'>;
export type HomeView = S['HomeView'];
export type NameDisplay = S['NameDisplay'];
export type SubmitKey = S['SubmitKey'];
export type FontSize = S['FontSize'];
export type DateFormat = S['DateFormat']; // LAUN-376
export type FirstDayOfWeek = S['FirstDayOfWeek'];
export type Density = S['Density'];
export type TimeFormat = S['TimeFormat'];

// LAUN-318 (decisions-T109): a team's inbound webhooks. The secret is in the create and rotate answers only.
export type InboundHook = S['InboundHook'];
export type InboundHookSecret = S['InboundHookSecret'];
// LAUN-371 (decisions-T123): the Cmd+K palette's search and recents.
export type SearchHit = S['SearchHit'];
export type SearchSegment = S['SearchSegment'];
export type Recents = S['Recents'];
export type RecentIssue = S['RecentIssue'];
export type RecentInput = S['RecentInput'];
/** LAUN-314: rule-based triage suggestions (duplicates, labels, an assignee). */
export type TriageSuggestions = S['TriageSuggestions'];
export type SuggestedDuplicate = S['SuggestedDuplicate'];
export type SuggestedLabel = S['SuggestedLabel'];
export type SuggestedAssignee = S['SuggestedAssignee'];
export type SuggestionKind = S['SuggestionDecisionInput']['kind'];
