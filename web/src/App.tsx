import { Suspense } from "react";
import { lazyPart } from "@/lib/lazyPart";
import { Navigate, Route, Routes } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import AppShell from "@/features/shell/AppShell";
import { getToken, listWorkspaces } from "@/lib/api";
import { FeatureGate } from "@/lib/featureFlags";
import { localizedPage } from "@/lib/localizedPage";
import { EmptyState } from "@/components/ui/EmptyState";
import { Spinner } from "@/components/ui/Spinner";

const LoginPage = lazyPart(() => import("@/features/auth/LoginPage"));
const HierarchyPage = localizedPage(() => import("@/features/hierarchy/HierarchyPage"));
const HierarchyDesignerPage = localizedPage(() => import("@/features/admin/HierarchyDesignerPage"));
const WorkflowDesignerPage = localizedPage(() => import("@/features/admin/WorkflowDesignerPage"));
const EntityDesignerPage = localizedPage(() => import("@/features/admin/EntityDesignerPage"));
const BoardDesignerPage = localizedPage(() => import("@/features/admin/BoardDesignerPage"));
const AgentsAdminPage = localizedPage(() => import("@/features/admin/AgentsAdminPage"));
const AutomationsPage = localizedPage(() => import("@/features/admin/AutomationsPage"));
const FeatureFlagsPage = localizedPage(() => import("@/features/admin/FeatureFlagsPage"));
const SettingsPage = localizedPage(() => import("@/features/admin/SettingsPage"));
const AgentConsolePage = localizedPage(() => import("@/features/agent/AgentConsolePage"));
const AgentEventsPage = localizedPage(() => import("@/features/agent/AgentEventsPage"));
const MessagingPage = localizedPage(() => import("@/features/messaging/MessagingPage"));
const AgentDashboardPage = localizedPage(() => import("@/features/agents/AgentDashboardPage"));
const PresenceActivityPage = localizedPage(() => import("@/features/agents/PresenceActivityPage"));
const NotificationsPage = localizedPage(() => import("@/features/notifications/NotificationsPage"));
const NotificationSettingsPage = localizedPage(() => import("@/features/notifications/NotificationSettingsPage"));
const DashboardPage = localizedPage(() => import("@/features/board/DashboardPage"));
const BoardPage = localizedPage(() => import("@/features/board/BoardPage"));
const TaskListPage = localizedPage(() => import("@/features/board/TaskListPage"));
const TriagePage = localizedPage(() => import("@/features/triage/TriagePage"));
const MilestonesPage = localizedPage(() => import("@/features/milestones/MilestonesPage"));
const MilestoneDetailPage = localizedPage(() => import("@/features/milestones/MilestoneDetailPage"));

function WorkspaceRedirect() {
  const workspacesQuery = useQuery({ queryKey: ["workspaces"], queryFn: listWorkspaces });
  if (!getToken()) return <Navigate to="/login" replace />;
  if (workspacesQuery.isLoading) {
    return (
      <div className="flex h-full items-center justify-center">
        <Spinner />
      </div>
    );
  }
  const first = workspacesQuery.data?.[0];
  if (first) return <Navigate to={`/workspaces/${first.id}`} replace />;
  return (
    <div className="flex h-full items-center justify-center p-8">
      <EmptyState
        title="No workspaces available"
        description="Ask a tenant administrator to create a workspace and add you as a member."
      />
    </div>
  );
}

export default function App() {
  return (
    <Suspense
      fallback={
        <div className="flex h-full items-center justify-center p-8">
          <Spinner />
        </div>
      }
    >
      <Routes>
      <Route path="/login" element={<LoginPage />} />
      <Route path="/" element={<AppShell />}>
        <Route index element={<WorkspaceRedirect />} />
        <Route path="/workspaces/:workspaceId" element={<DashboardPage />} />
        <Route path="/workspaces/:workspaceId/hierarchy" element={<HierarchyPage />} />
        <Route path="/workspaces/:workspaceId/boards/:boardId" element={<BoardPage />} />
        <Route path="/workspaces/:workspaceId/tasks" element={<TaskListPage />} />
        <Route path="/workspaces/:workspaceId/triage" element={<TriagePage />} />
        <Route path="/workspaces/:workspaceId/milestones" element={<MilestonesPage />} />
        <Route path="/workspaces/:workspaceId/milestones/:milestoneId" element={<MilestoneDetailPage />} />
        <Route path="/workspaces/:workspaceId/hierarchy-designer" element={<HierarchyDesignerPage />} />
        <Route path="/workspaces/:workspaceId/workflow-designer" element={<WorkflowDesignerPage />} />
        <Route path="/workspaces/:workspaceId/entity-designer" element={<EntityDesignerPage />} />
        <Route path="/workspaces/:workspaceId/board-designer" element={<BoardDesignerPage />} />
        <Route path="/workspaces/:workspaceId/agents" element={<AgentsAdminPage />} />
        <Route path="/workspaces/:workspaceId/agents/presence" element={<PresenceActivityPage />} />
        <Route path="/workspaces/:workspaceId/agent-dashboard" element={<AgentDashboardPage />} />
        <Route path="/workspaces/:workspaceId/review-queue" element={<AgentDashboardPage />} />
        <Route path="/workspaces/:workspaceId/automations" element={<AutomationsPage />} />
        <Route
          path="/workspaces/:workspaceId/feature-flags"
          element={
            <FeatureGate
              flag="admin_feature_flags"
              fallback={<div className="p-4 text-sm text-slate-400">Feature flags are disabled for this tenant.</div>}
            >
              <FeatureFlagsPage />
            </FeatureGate>
          }
        />
        <Route path="/workspaces/:workspaceId/settings" element={<SettingsPage />} />
        <Route path="/agents" element={<AgentConsolePage />} />
        <Route path="/agents/messages" element={<MessagingPage />} />
        <Route path="/agents/events" element={<AgentEventsPage />} />
        <Route path="/notifications" element={<NotificationsPage />} />
        <Route path="/notifications/settings" element={<NotificationSettingsPage />} />
      </Route>
      <Route path="*" element={<Navigate to="/" replace />} />
      </Routes>
    </Suspense>
  );
}
