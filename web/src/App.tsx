import { Link, Navigate, Route, Routes, useParams } from 'react-router-dom';
import { OrgProvider } from './api/org';
import { LoginPage } from './features/auth/LoginPage';
import { InvitePage } from './features/auth/InvitePage';
import { SetupPage } from './features/auth/SetupPage';
import { SignupPage } from './features/auth/SignupPage';
import { RequireAuth, useAuthedSession } from './features/auth/session';
import { CycleListPage } from './features/cycles/CycleListPage';
import { CyclePage } from './features/cycles/CyclePage';
import { CycleJump } from './features/cycles/CycleJump';
import { DocumentsPage, TeamDocumentsPage, CycleDocumentsPage } from './features/documents/DocumentsPage';
import { DocumentPage } from './features/documents/DocumentPage';
import { ArchivePage } from './features/archive/ArchivePage';
import { TeamTimelinePage } from './features/projects/TeamTimelinePage';
import { ReleasesPage } from './features/releases/ReleasesPage';
import { TriagePage } from './features/triage/TriagePage';
import { ProjectListPage } from './features/projects/ProjectListPage';
import { InitiativeListPage } from './features/initiatives/InitiativeListPage';
import { InitiativePage } from './features/initiatives/InitiativePage';
import { ProjectPage } from './features/projects/ProjectPage';
import { InboxPage } from './features/inbox/InboxPage';
import { PulsePage } from './features/pulse/PulsePage';
import { ReviewsPage } from './features/reviews/ReviewsPage';
import { DraftsPage } from './features/drafts/DraftsPage';
import { IssueDetailPage } from './features/issues/IssueDetailPage';
import { CustomersPage } from './features/customers/CustomersPage';
import { CustomerPage } from './features/customers/CustomerPage';
import { ViewsPage } from './features/views/ViewsPage';
import { ViewPage } from './features/views/ViewPage';
import { IssuesPage } from './features/issues/IssuesPage';
import { RemindersPage } from './features/reminders/RemindersPage';
import { NewIssueRoute } from './features/issues/NewIssueRoute';
import { InsightsPage } from './features/insights/InsightsPage';
import { DashboardsPage } from './features/dashboards/DashboardsPage';
import { DashboardPage } from './features/dashboards/DashboardPage';
import { ProductPage } from './features/issues/ProductPage';
import { AgentsPage } from './features/settings/AgentsPage';
import { IntegrationPage } from './features/settings/git/IntegrationPage';
import { IntegrationsPage } from './features/settings/git/IntegrationsPage';
import { GitWorkflowPage } from './features/settings/git/GitWorkflowPage';
import { TriageRulesPage } from './features/settings/triage/TriageRulesPage';
import { ImportPage } from './features/settings/ImportPage';
import { ImportFilePage } from './features/settings/ImportFilePage';
import { McpPage } from './features/settings/McpPage';
import { MembersPage } from './features/settings/MembersPage';
import { NotificationsPage } from './features/settings/NotificationsPage';
import { OrganisationPage } from './features/settings/OrganisationPage';
import { ConnectedAccountsPage } from './features/settings/ConnectedAccountsPage';
import { AgentGuidancePage } from './features/settings/AgentGuidancePage';
import { AuditLogPage } from './features/settings/AuditLogPage';
import { PlatformAuditLogPage } from './features/settings/PlatformAuditLogPage';
import { ChatServicesPage } from './features/settings/ChatServicesPage';
import { WebhooksPage } from './features/settings/WebhooksPage';
import { PushPage } from './features/settings/PushPage';
import { MobileDevicesPage } from './features/settings/MobileDevicesPage';
import { CalendarPage } from './features/settings/CalendarPage';
import { PersonalWebhooksPage } from './features/settings/PersonalWebhooksPage';
import { AppearancePage } from './features/settings/AppearancePage';
import { PreferencesPage } from './features/settings/PreferencesPage';
import { ProductsPage } from './features/settings/ProductsPage';
import { ProjectStatusesPage } from './features/settings/ProjectStatusesPage';
import { ProjectLabelsPage } from './features/settings/ProjectLabelsPage';
import { ProjectTemplatesPage } from './features/settings/ProjectTemplatesPage';
import { DocumentTemplatesPage } from './features/settings/DocumentTemplatesPage';
import { IssueTemplatesPage } from './features/settings/IssueTemplatesPage';
import { MoveServerPage } from './features/settings/MoveServerPage';
import { PlatformPage } from './features/settings/PlatformPage';
import { BackupsPage } from './features/settings/backups/BackupsPage';
import { SettingsIndex, SettingsLayout } from './features/settings/SettingsLayout';
import { SetupChecklistPage } from './features/settings/SetupChecklistPage';
import { SignupsPage } from './features/settings/SignupsPage';
import { TeamsPage } from './features/settings/TeamsPage';
import { SessionsPage } from './features/settings/SessionsPage';
import { ProfilePage } from './features/settings/ProfilePage';
import { TokensPage } from './features/settings/TokensPage';
import { UnsubscribePage } from './features/auth/UnsubscribePage';
import { EmailChangePage } from './features/auth/EmailChangePage';
import { Shell } from './features/shell/Shell';
import { UiProvider } from './features/shell/ui-context';
import { useAppTitle, useDocumentTitle, usePageTitle } from './lib/documentTitle';
import { EmptyState, Spinner } from './ui/States';
import { useMyPreferences, useTeams } from './api/queries';
import { homePath } from './lib/prefs';

function lastOrg(): string | null {
  try {
    return localStorage.getItem('devops-last-org');
  } catch {
    return null;
  }
}

/** An unknown address inside an org. */
function NotFound() {
  usePageTitle('Not found');
  return <EmptyState title="Page not found" />;
}

function NoOrgs() {
  useAppTitle('No organisation');
  return (
    <EmptyState title="You are not in any organisation yet">
      <p>Ask an admin to add you, then reload.</p>
    </EmptyState>
  );
}

function RootRedirect() {
  const { orgs } = useAuthedSession();
  if (orgs.length === 0) {
    return <NoOrgs />;
  }
  const slug = orgs.find((o) => o.slug === lastOrg())?.slug ?? orgs[0]!.slug;
  return <Navigate to={`/${slug}`} replace />; // the org index picks the person's home view
}

/**
 * LAUN-297 (decisions-T65 #3): opening an org (the bare address) goes to the person's home view. A pending read
 * shows a spinner for that moment; a failed read (an agent token) or an unknown team key is the old default.
 */
function HomeRedirect() {
  const prefs = useMyPreferences();
  const home = prefs.data?.homeView ?? 'issues';
  const needTeams = home.startsWith('team:');
  const teams = useTeams();
  if (prefs.isPending || (needTeams && teams.isPending)) return <Spinner />;
  const keys = (teams.data ?? []).map((t) => t.key);
  return <Navigate to={homePath(home, keys)} replace />;
}

function OrgLayout() {
  const { org = '' } = useParams();
  const { orgs } = useAuthedSession();
  const member = orgs.some((o) => o.slug === org);
  useDocumentTitle(member ? [] : ['Not found']);
  if (!member) {
    return (
      <EmptyState title="Organisation not found">
        <p>
          You are not a member of “{org.slice(0, 60)}”. <Link to="/">Go to your organisations</Link>
        </p>
      </EmptyState>
    );
  }
  return (
    <OrgProvider slug={org}>
      <UiProvider>
        <Shell />
      </UiProvider>
    </OrgProvider>
  );
}

export function App() {
  return (
    <Routes>
      <Route path="/login" element={<LoginPage />} />
      <Route path="/setup" element={<SetupPage />} />
      <Route path="/signup" element={<SignupPage />} />
      <Route path="/invite" element={<InvitePage />} />
      <Route path="/unsubscribe/:token" element={<UnsubscribePage />} />
      <Route path="/email-change" element={<EmailChangePage />} />
      <Route element={<RequireAuth />}>
        <Route path="/" element={<RootRedirect />} />
        <Route path="/:org" element={<OrgLayout />}>
          <Route index element={<HomeRedirect />} />
          <Route path="issues" element={<IssuesPage scope="all" />} />
          <Route path="new" element={<NewIssueRoute />} />
          <Route path="inbox" element={<InboxPage />} />
          <Route path="pulse" element={<PulsePage />} />
          <Route path="reviews" element={<ReviewsPage />} />
          <Route path="drafts" element={<DraftsPage />} />
          <Route path="reminders" element={<RemindersPage />} />
          <Route path="my-issues" element={<IssuesPage scope="mine" />} />
          <Route path="my-issues/:tab" element={<IssuesPage scope="mine" />} />
          <Route path="team/:team" element={<IssuesPage scope="team" />} />
          <Route path="team/:team/archive" element={<ArchivePage />} />
          <Route path="team/:team/timeline" element={<TeamTimelinePage />} />
          <Route path="team/:team/releases" element={<ReleasesPage />} />
          <Route path="team/:team/triage" element={<TriagePage />} />
          <Route path="team/:team/cycles" element={<CycleListPage />} />
          <Route path="team/:team/cycles/current" element={<CycleJump which="current" />} />
          <Route path="team/:team/cycles/upcoming" element={<CycleJump which="upcoming" />} />
          <Route path="team/:team/cycle/:number" element={<CyclePage />} />
          <Route path="insights" element={<InsightsPage />} />
          <Route path="dashboards" element={<DashboardsPage />} />
          <Route path="dashboards/:dashboard" element={<DashboardPage />} />
          <Route path="team/:team/cycle/:number/documents" element={<CycleDocumentsPage />} />
          <Route path="team/:team/documents" element={<TeamDocumentsPage />} />
          <Route path="documents" element={<DocumentsPage />} />
          <Route path="documents/:document" element={<DocumentPage />} />
          <Route path="customers" element={<CustomersPage />} />
          <Route path="customers/:customer" element={<CustomerPage />} />
          <Route path="views" element={<ViewsPage />} />
          <Route path="views/:view" element={<ViewPage />} />
          <Route path="projects" element={<ProjectListPage />} />
          <Route path="projects/:project" element={<ProjectPage />} />
          <Route path="initiatives" element={<InitiativeListPage />} />
          <Route path="initiatives/:initiative" element={<InitiativePage />} />
          <Route path="product/:slug" element={<ProductPage />} />
          <Route path="issue/:identifier" element={<IssueDetailPage />} />
          <Route path="settings" element={<SettingsLayout />}>
            <Route index element={<SettingsIndex />} />
            <Route path="profile" element={<ProfilePage />} />
            <Route path="notifications" element={<NotificationsPage />} />
            <Route path="sessions" element={<SessionsPage />} />
            <Route path="connected-accounts" element={<ConnectedAccountsPage />} />
            <Route path="setup" element={<SetupChecklistPage />} />
            <Route path="organisation" element={<OrganisationPage />} />
            <Route path="teams" element={<TeamsPage />} />
            <Route path="products" element={<ProductsPage />} />
            <Route path="agent-guidance" element={<AgentGuidancePage />} />
            <Route path="audit-log" element={<AuditLogPage />} />
            <Route path="chat-services" element={<ChatServicesPage />} />
            {/* The Slack page of LAUN-198 became Chat services (LAUN-204): old links and bookmarks still work. */}
            <Route path="slack" element={<Navigate to="../chat-services" replace />} />
            <Route path="webhooks" element={<WebhooksPage />} />
            <Route path="push" element={<PushPage />} />
            <Route path="mobile-devices" element={<MobileDevicesPage />} />
            <Route path="personal-webhooks" element={<PersonalWebhooksPage />} />
            <Route path="calendar" element={<CalendarPage />} />
            <Route path="appearance" element={<AppearancePage />} />
            <Route path="preferences" element={<PreferencesPage />} />
            <Route path="project-statuses" element={<ProjectStatusesPage />} />
            <Route path="project-labels" element={<ProjectLabelsPage />} />
            <Route path="project-templates" element={<ProjectTemplatesPage />} />
            <Route path="document-templates" element={<DocumentTemplatesPage />} />
            <Route path="issue-templates" element={<IssueTemplatesPage />} />
            <Route path="members" element={<MembersPage />} />
            <Route path="signups" element={<SignupsPage />} />
            <Route path="agents" element={<AgentsPage />} />
            <Route path="tokens" element={<TokensPage />} />
            <Route path="integrations" element={<IntegrationsPage />} />
            <Route path="integrations/:integration" element={<IntegrationPage />} />
            <Route path="git-workflow" element={<GitWorkflowPage />} />
            <Route path="triage-rules" element={<TriageRulesPage />} />
            <Route path="mcp" element={<McpPage />} />
            <Route path="import" element={<ImportPage />} />
            <Route path="import-file" element={<ImportFilePage />} />
            <Route path="platform" element={<PlatformPage />} />
            <Route path="move" element={<MoveServerPage />} />
            <Route path="backups" element={<BackupsPage />} />
            <Route path="platform-audit-log" element={<PlatformAuditLogPage />} />
            <Route path="*" element={<NotFound />} />
          </Route>
          <Route path="*" element={<NotFound />} />
        </Route>
      </Route>
      <Route path="*" element={<Navigate to="/" replace />} />
    </Routes>
  );
}
