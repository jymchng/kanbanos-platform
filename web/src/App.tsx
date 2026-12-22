import { Navigate, Route, Routes } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import LoginPage from "@/features/auth/LoginPage";
import AppShell from "@/features/shell/AppShell";
import HierarchyPage from "@/features/hierarchy/HierarchyPage";
import HierarchyDesignerPage from "@/features/admin/HierarchyDesignerPage";
import WorkflowDesignerPage from "@/features/admin/WorkflowDesignerPage";
import EntityDesignerPage from "@/features/admin/EntityDesignerPage";
import BoardDesignerPage from "@/features/admin/BoardDesignerPage";
import AgentsAdminPage from "@/features/admin/AgentsAdminPage";
import AutomationsPage from "@/features/admin/AutomationsPage";
import FeatureFlagsPage from "@/features/admin/FeatureFlagsPage";
import SettingsPage from "@/features/admin/SettingsPage";
import AgentConsolePage from "@/features/agent/AgentConsolePage";
import AgentEventsPage from "@/features/agent/AgentEventsPage";
import MessagingPage from "@/features/messaging/MessagingPage";
import AgentDashboardPage from "@/features/agents/AgentDashboardPage";
import PresenceActivityPage from "@/features/agents/PresenceActivityPage";
import NotificationsPage from "@/features/notifications/NotificationsPage";
import NotificationSettingsPage from "@/features/notifications/NotificationSettingsPage";
import DashboardPage from "@/features/board/DashboardPage";
import BoardPage from "@/features/board/BoardPage";
import TaskListPage from "@/features/board/TaskListPage";
import TriagePage from "@/features/triage/TriagePage";
import { getToken, listWorkspaces } from "@/lib/api";
import { FeatureGate } from "@/lib/featureFlags";
import { EmptyState } from "@/components/ui/EmptyState";
import { Spinner } from "@/components/ui/Spinner";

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
    <Routes>
      <Route path="/login" element={<LoginPage />} />
      <Route path="/" element={<AppShell />}>
        <Route index element={<WorkspaceRedirect />} />
        <Route path="/workspaces/:workspaceId" element={<DashboardPage />} />
        <Route path="/workspaces/:workspaceId/hierarchy" element={<HierarchyPage />} />
        <Route path="/workspaces/:workspaceId/boards/:boardId" element={<BoardPage />} />
        <Route path="/workspaces/:workspaceId/tasks" element={<TaskListPage />} />
        <Route path="/workspaces/:workspaceId/triage" element={<TriagePage />} />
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
  );
}
