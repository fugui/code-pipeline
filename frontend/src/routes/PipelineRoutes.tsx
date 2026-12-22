import React, { useEffect } from 'react';
import { Navigate, Route, Routes } from 'react-router-dom';
import { usePipelineScheme } from '../contexts/PipelineSchemeContext';
import { Dashboard } from '../pages/Dashboard';
import { Repos } from '../pages/Repos';
import { ManagedDashboard } from '../pages/ManagedDashboard';
import { ManagedRepos } from '../pages/ManagedRepos';
import { ManagedCompliance } from '../pages/ManagedCompliance';
import { ManagedApprovals } from '../pages/ManagedApprovals';
import { ManagedCommitters } from '../pages/ManagedCommitters';
import { ManagedBranchHealth } from '../pages/ManagedBranchHealth';
import { ManagedGovernance } from '../pages/ManagedGovernance';
import { ManagedNotifications } from '../pages/ManagedNotifications';
import { PipelineConfig } from '../pages/PipelineConfig';
import RealtimeMr from '../pages/RealtimeMr';
import { MergeGateLogs } from '../pages/MergeGateLogs';

export interface RouteContextProps {
  isEmbedded: boolean;
  isAdmin: boolean;
  isSuperAdmin: boolean;
  canManageArch: boolean;
  apiBase: string;
  token: string;
}

const DashboardRoute: React.FC = () => {
  const { stats, setActiveExec, handleCancelExecution, fetchStats } = usePipelineScheme();

  useEffect(() => {
    fetchStats();
    const interval = setInterval(fetchStats, 5000);
    return () => clearInterval(interval);
  }, [fetchStats]);

  return (
    <Dashboard
      stats={stats}
      onViewExecDetails={setActiveExec}
      onCancelExecution={handleCancelExecution}
      onRefresh={fetchStats}
    />
  );
};

const ReposRoute: React.FC<{ isAdmin: boolean; token: string; apiBase: string }> = ({
  isAdmin,
  token,
  apiBase,
}) => {
  const {
    pipelines,
    schemeUpdateKey,
    fetchPipelines,
    fetchPipelineGroups,
    fetchRepos,
    handleOpenAddScheme,
    handleOpenEditScheme,
    handleDeleteScheme,
  } = usePipelineScheme();

  useEffect(() => {
    if (pipelines.length === 0) fetchPipelines();
    fetchPipelineGroups();
    fetchRepos('');
  }, [fetchPipelines, fetchPipelineGroups, fetchRepos]);

  return (
    <Repos
      isAdmin={isAdmin}
      onAddScheme={handleOpenAddScheme}
      onEditScheme={handleOpenEditScheme}
      onDeleteScheme={handleDeleteScheme}
      token={token}
      apiBase={apiBase}
      schemeUpdateKey={schemeUpdateKey}
    />
  );
};

const PipelineConfigRoute: React.FC<{ isAdmin: boolean; token: string; apiBase: string }> = ({
  isAdmin,
  token,
  apiBase,
}) => {
  const {
    pipelines,
    pipelineGroups,
    selectedPipeline,
    schemes,
    loading,
    searchQuery,
    setSearchQuery,
    fetchPipelineGroups,
    fetchPipelines,
    fetchRepos,
    handleSelectPipeline,
    handleOpenAddPipeline,
    handleOpenEditPipeline,
    handleDeletePipeline,
    handleOpenEditScheme,
    handleDeleteScheme,
    handleSyncPipeline,
  } = usePipelineScheme();

  useEffect(() => {
    fetchPipelineGroups();
    fetchRepos('');
  }, [fetchPipelineGroups, fetchRepos]);

  useEffect(() => {
    fetchPipelines();
  }, [fetchPipelines]);

  return (
    <PipelineConfig
      isAdmin={isAdmin}
      apiBase={apiBase}
      token={token}
      pipelines={pipelines}
      pipelineGroups={pipelineGroups}
      onRefreshGroups={fetchPipelineGroups}
      onRefreshPipelines={fetchPipelines}
      selectedPipeline={selectedPipeline}
      schemes={schemes}
      loading={loading}
      searchQuery={searchQuery}
      setSearchQuery={setSearchQuery}
      onSelectPipeline={handleSelectPipeline}
      onAddPipeline={handleOpenAddPipeline}
      onEditPipeline={handleOpenEditPipeline}
      onDeletePipeline={handleDeletePipeline}
      onEditScheme={handleOpenEditScheme}
      onDeleteScheme={handleDeleteScheme}
      onSyncPipeline={handleSyncPipeline}
    />
  );
};

export const PipelineRoutes: React.FC<RouteContextProps & { allowPrefixFallback?: boolean }> = ({
  isEmbedded,
  isAdmin,
  isSuperAdmin,
  canManageArch,
  apiBase,
  token,
  allowPrefixFallback = false,
}) => (
  <Routes>
    <Route path="dashboard" element={<DashboardRoute />} />
    <Route path="repos" element={<ReposRoute isAdmin={isAdmin} token={token} apiBase={apiBase} />} />
    <Route path="managed-repos/dashboard" element={<ManagedDashboard isAdmin={isAdmin} apiBase={apiBase} token={token} />} />
    <Route path="managed-repos/governance" element={<ManagedGovernance isAdmin={isAdmin} apiBase={apiBase} token={token} />} />
    <Route path="managed-repos/notifications" element={<ManagedNotifications apiBase={apiBase} token={token} />} />
    <Route path="managed-repos/compliance" element={<ManagedCompliance isAdmin={isAdmin} apiBase={apiBase} token={token} />} />
    <Route path="managed-repos/approvals" element={<ManagedApprovals isAdmin={isAdmin} apiBase={apiBase} token={token} />} />
    <Route path="managed-repos/committers" element={<ManagedCommitters isSuperAdmin={isSuperAdmin} apiBase={apiBase} token={token} />} />
    <Route path="managed-repos/branch-health" element={<ManagedBranchHealth isAdmin={isAdmin} isEmbedded={isEmbedded} apiBase={apiBase} token={token} />} />
    <Route path="managed-repos/hub" element={<ManagedRepos isAdmin={isAdmin} isEmbedded={isEmbedded} canManageArch={canManageArch} apiBase={apiBase} token={token} />} />
    <Route path="managed-repos/*" element={<ManagedRepos isAdmin={isAdmin} isEmbedded={isEmbedded} canManageArch={canManageArch} apiBase={apiBase} token={token} />} />
    <Route path="pipeline-config" element={<PipelineConfigRoute isAdmin={isAdmin} token={token} apiBase={apiBase} />} />
    <Route path="mr/hook" element={<RealtimeMr apiBase={apiBase} token={token} isSuperAdmin={isSuperAdmin} />} />
    <Route path="mr/gate-logs" element={<MergeGateLogs apiBase={apiBase} token={token} isSuperAdmin={isSuperAdmin} />} />
    <Route path="mr/list" element={<Navigate to="../mr/hook" replace />} />
    {allowPrefixFallback && (
      <Route
        path="pipeline/*"
        element={
          <PipelineRoutes
            isEmbedded={isEmbedded}
            isAdmin={isAdmin}
            isSuperAdmin={isSuperAdmin}
            canManageArch={canManageArch}
            apiBase={apiBase}
            token={token}
          />
        }
      />
    )}
    <Route path="*" element={<DashboardRoute />} />
  </Routes>
);
