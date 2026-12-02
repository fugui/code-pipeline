import React, { createContext, useCallback, useContext, useEffect, useRef, useState } from 'react';
import { useConfirm, useToast } from '@code/common';
import type {
  DashboardStats,
  ExecutionLog,
  ExecutionScheme,
  Pipeline,
  PipelineGroup,
} from '../types';
import {
  ApiError,
  cancelExecution,
  deleteExecutionScheme,
  deletePipeline,
  fetchRemotePipelineInfo,
  getDashboardStats,
  getErrorMessage,
  getExecutionDetail,
  listExecutionSchemes,
  listPipelineGroups,
  listPipelines,
  listRepos,
  saveExecutionScheme,
  savePipeline,
  syncExecutionSchemes,
} from '../api';
import { PipelineModal } from '../components/PipelineModal';
import { ExecutionSchemeModal, type SchemeRepoCandidate } from '../components/ExecutionSchemeModal';
import { ExecutionLogModal } from '../components/ExecutionLogModal';

export interface AddSchemeRepoInput {
  id: number;
  name: string;
  http_url?: string;
  url?: string;
  owner_id?: number;
  is_active: boolean;
  created_at?: string;
  schemes?: ExecutionScheme[];
  code_checker_task_id?: string;
  service_group?: string;
  owner_name?: string;
}

interface PipelineSchemeContextValue {
  stats: DashboardStats | null;
  repos: SchemeRepoCandidate[];
  pipelines: Pipeline[];
  pipelineGroups: PipelineGroup[];
  selectedPipeline: Pipeline | null;
  schemes: ExecutionScheme[];
  loading: boolean;
  searchQuery: string;
  setSearchQuery: (query: string) => void;
  schemeUpdateKey: number;
  activeExec: ExecutionLog | null;
  setActiveExec: (exec: ExecutionLog | null) => void;
  fetchStats: () => void;
  fetchRepos: (search?: string) => void;
  fetchPipelines: () => void;
  fetchPipelineGroups: () => void;
  handleSelectPipeline: (pipeline: Pipeline) => void;
  handleOpenAddPipeline: () => void;
  handleOpenEditPipeline: (pipeline: Pipeline) => void;
  handleDeletePipeline: (id: number) => Promise<void>;
  handleOpenAddScheme: (repo: AddSchemeRepoInput) => void;
  handleOpenEditScheme: (scheme: ExecutionScheme) => void;
  handleDeleteScheme: (id: number) => Promise<void>;
  handleSyncPipeline: (pipeline: Pipeline) => void;
  handleCancelExecution: (id: number) => Promise<void>;
}

const PipelineSchemeContext = createContext<PipelineSchemeContextValue | null>(null);

export function usePipelineScheme(): PipelineSchemeContextValue {
  const ctx = useContext(PipelineSchemeContext);
  if (!ctx) {
    throw new Error('usePipelineScheme must be used within PipelineSchemeProvider');
  }
  return ctx;
}

interface PipelineSchemeProviderProps {
  apiBase: string;
  token: string;
  isAdmin: boolean;
  children: React.ReactNode;
}

export const PipelineSchemeProvider: React.FC<PipelineSchemeProviderProps> = ({
  apiBase,
  token,
  isAdmin,
  children,
}) => {
  const { showToast } = useToast();
  const confirmDialog = useConfirm();

  const [repos, setRepos] = useState<SchemeRepoCandidate[]>([]);
  const [pipelines, setPipelines] = useState<Pipeline[]>([]);
  const [pipelineGroups, setPipelineGroups] = useState<PipelineGroup[]>([]);
  const [showPipelineModal, setShowPipelineModal] = useState(false);
  const [activePipeline, setActivePipeline] = useState<Pipeline | null>(null);
  const [pipelineFetchError, setPipelineFetchError] = useState('');
  const [isFetchingPipeline, setIsFetchingPipeline] = useState(false);
  const [selectedPipeline, setSelectedPipeline] = useState<Pipeline | null>(null);
  const [schemes, setSchemes] = useState<ExecutionScheme[]>([]);
  const [showSchemeModal, setShowSchemeModal] = useState(false);
  const [activeScheme, setActiveScheme] = useState<ExecutionScheme | null>(null);
  const [isSavingScheme, setIsSavingScheme] = useState(false);
  const [schemeError, setSchemeError] = useState<string | null>(null);
  const [schemeSaveSuccess, setSchemeSaveSuccess] = useState(false);
  const [schemeUpdateKey, setSchemeUpdateKey] = useState(0);
  const [stats, setStats] = useState<DashboardStats | null>(null);
  const [searchQuery, setSearchQuery] = useState('');
  const [loading, setLoading] = useState(false);
  const [activeExec, setActiveExec] = useState<ExecutionLog | null>(null);

  const activeExecInterval = useRef<ReturnType<typeof setInterval> | null>(null);
  const selectedPipelineRef = useRef<Pipeline | null>(null);
  selectedPipelineRef.current = selectedPipeline;

  const fetchStats = useCallback(() => {
    getDashboardStats({ apiBase, token })
      .then(data => setStats(data))
      .catch(err => console.error('Failed to fetch stats', err));
  }, [apiBase, token]);

  const fetchRepos = useCallback(
    (search?: string) => {
      const q = search !== undefined ? search : '';
      listRepos<SchemeRepoCandidate>({ search: q, page_size: 500 }, { apiBase, token })
        .then(data => setRepos(data?.items || []))
        .catch(err => console.error('Failed to fetch repos', err));
    },
    [apiBase, token],
  );

  const fetchPipelines = useCallback(() => {
    listPipelines(searchQuery, { apiBase, token })
      .then(data => {
        const list = Array.isArray(data) ? data : [];
        setPipelines(list);
        const currentSelected = selectedPipelineRef.current;
        if (currentSelected) {
          const updated = list.find(p => p.id === currentSelected.id);
          if (updated) {
            setSelectedPipeline(updated);
          } else {
            setSelectedPipeline(null);
            setSchemes([]);
          }
        }
      })
      .catch(err => console.error('Failed to fetch pipelines', err));
  }, [apiBase, token, searchQuery]);

  const fetchPipelineGroups = useCallback(() => {
    listPipelineGroups({ apiBase, token })
      .then(data => setPipelineGroups(Array.isArray(data) ? data : []))
      .catch(err => console.error('Failed to fetch pipeline groups', err));
  }, [apiBase, token]);

  const fetchSchemes = useCallback(
    (pipelineId: number) => {
      listExecutionSchemes({ pipeline_id: pipelineId }, { apiBase, token })
        .then(data => setSchemes(Array.isArray(data) ? data : []))
        .catch(err => console.error('Failed to fetch execution schemes', err));
    },
    [apiBase, token],
  );

  useEffect(() => {
    if (!token || !activeExec || (activeExec.status !== 'running' && activeExec.status !== 'pending')) {
      if (activeExecInterval.current) {
        clearInterval(activeExecInterval.current);
        activeExecInterval.current = null;
      }
      return;
    }

    activeExecInterval.current = setInterval(() => {
      getExecutionDetail(activeExec.id, { apiBase, token })
        .then(data => {
          setActiveExec(data);
          if (data.status !== 'running' && data.status !== 'pending') {
            if (activeExecInterval.current) {
              clearInterval(activeExecInterval.current);
              activeExecInterval.current = null;
            }
            fetchStats();
          }
        })
        .catch(err => console.error('Failed to poll execution details', err));
    }, 2000);

    return () => {
      if (activeExecInterval.current) {
        clearInterval(activeExecInterval.current);
        activeExecInterval.current = null;
      }
    };
  }, [token, apiBase, activeExec, fetchStats]);

  const handleSavePipeline = (e: React.FormEvent) => {
    e.preventDefault();
    if (!activePipeline || !activePipeline.pipeline_id || !activePipeline.name || !activePipeline.type) return;

    savePipeline(activePipeline, { apiBase, token })
      .then(() => {
        setShowPipelineModal(false);
        setActivePipeline(null);
        fetchPipelines();
        showToast('流水线保存成功', 'success');
      })
      .catch(err => {
        const fallback =
          err instanceof ApiError && err.status === 403
            ? '操作失败：需要管理员权限'
            : '保存流水线失败，该流水线 ID 可能已存在';
        showToast(getErrorMessage(err, fallback), 'error');
      });
  };

  const handleDeletePipeline = async (id: number) => {
    const ok = await confirmDialog({
      title: '确定要删除此流水线吗？',
      content: '其关联的所有执行方案在本地及三方系统上均将被同步物理删除，此操作不可恢复。',
      type: 'danger',
      confirmText: '确认删除',
    });
    if (!ok) return;

    try {
      await deletePipeline(id, { apiBase, token });
      fetchPipelines();
      showToast('流水线已删除', 'success');
    } catch (err) {
      const fallback =
        err instanceof ApiError && err.status === 403 ? '操作失败：需要管理员权限' : '删除流水线失败';
      showToast(getErrorMessage(err, fallback), 'error');
    }
  };

  const handleSaveScheme = (e: React.FormEvent) => {
    e.preventDefault();
    if (!activeScheme || !activeScheme.repository_id) {
      setSchemeError('保存失败：缺少必要的执行方案或代码仓信息');
      return;
    }
    if (activeScheme.mr_trigger && (!activeScheme.branchs || !activeScheme.branchs.trim())) {
      setSchemeError('保存失败：已开启“MR触发”，请至少选择或输入一个生效触发分支');
      return;
    }

    setIsSavingScheme(true);
    setSchemeError(null);
    const isEdit = Boolean(activeScheme.id);

    saveExecutionScheme(activeScheme, { apiBase, token })
      .then(() => {
        setIsSavingScheme(false);
        setSchemeSaveSuccess(true);
        setSchemeUpdateKey(k => k + 1);
        if (selectedPipeline && selectedPipeline.id) {
          fetchSchemes(selectedPipeline.id);
        }
      })
      .catch(err => {
        setIsSavingScheme(false);
        const fallback =
          err instanceof ApiError && err.status === 403
            ? '操作失败：需要管理员权限'
            : isEdit
              ? '更新执行方案失败，请检查配置后重试'
              : '保存执行方案失败，请检查配置后重试';
        setSchemeError(getErrorMessage(err, fallback));
      });
  };

  const handleDeleteScheme = async (id: number) => {
    const ok = await confirmDialog({
      title: '确定要删除此执行方案吗？',
      content: '删除后将同步通知外部系统进行删除，此操作不可撤销。',
      type: 'danger',
      confirmText: '确认删除',
    });
    if (!ok) return;

    try {
      await deleteExecutionScheme(id, { apiBase, token });
      setSchemeUpdateKey(k => k + 1);
      if (selectedPipeline && selectedPipeline.id) {
        fetchSchemes(selectedPipeline.id);
      }
      showToast('执行方案已删除', 'success');
    } catch (err) {
      const fallback =
        err instanceof ApiError && err.status === 403 ? '操作失败：需要管理员权限' : '删除执行方案失败';
      showToast(getErrorMessage(err, fallback), 'error');
    }
  };

  const handleSelectPipeline = (pipeline: Pipeline) => {
    setSelectedPipeline(pipeline);
    if (pipeline.id) {
      fetchSchemes(pipeline.id);
    }
  };

  const handleFetchRemotePipelineInfo = (pipelineID: string) => {
    if (!pipelineID) return;
    setIsFetchingPipeline(true);
    setPipelineFetchError('');

    fetchRemotePipelineInfo(pipelineID, { apiBase, token })
      .then(data => {
        if (data.is_mock) {
          setPipelineFetchError('提示：未连接 to 真实外部流水线系统，已自动填充 Mock 数据进行兜底。');
        } else {
          setPipelineFetchError('');
        }
        setActivePipeline(prev => ({
          ...(prev || { pipeline_id: pipelineID, name: '', type: '每日构建' }),
          name: data.name || '',
          type: data.type || '每日构建',
          group_name: data.group_name || '',
          description: data.description || '',
          service_id: data.service_id || '',
          workspace_id: data.workspace_id || '',
          owner_id: data.owner_id || '',
          owner_name: data.owner_name || '',
          service_name: data.service_name || '',
        }));
      })
      .catch(err => {
        setPipelineFetchError(
          `同步外部数据失败: ${getErrorMessage(err, '网络请求错误')}。请确保您已正常登录并具备相关权限，可能需要重新登录 SSO 获取凭证。`,
        );
      })
      .finally(() => {
        setIsFetchingPipeline(false);
      });
  };

  const handleSyncPipeline = (pipeline: Pipeline) => {
    if (!pipeline || !pipeline.pipeline_id) return;
    setLoading(true);
    syncExecutionSchemes(pipeline.pipeline_id, { apiBase, token })
      .then(() => {
        if (pipeline.id) {
          fetchSchemes(pipeline.id);
        }
        showToast('执行方案同步成功！', 'success');
      })
      .catch(err => {
        showToast(`同步失败: ${getErrorMessage(err)}`, 'error');
      })
      .finally(() => {
        setLoading(false);
      });
  };

  const handleCancelExecution = async (id: number) => {
    const ok = await confirmDialog({
      title: '确定要取消此流水线的执行任务吗？',
      content: '取消后进行中的构建和测试流程将立即中止。',
      type: 'warning',
      confirmText: '确认取消任务',
    });
    if (!ok) return;

    try {
      await cancelExecution(id, { apiBase, token });
      if (activeExec && activeExec.id === id) {
        const detail = await getExecutionDetail(id, { apiBase, token });
        setActiveExec(detail);
      }
      fetchStats();
      showToast('已取消执行任务', 'success');
    } catch (err) {
      showToast(getErrorMessage(err, '取消失败'), 'error');
    }
  };

  const handleOpenAddPipeline = () => {
    setActivePipeline({ pipeline_id: '', name: '', type: '每日构建' });
    setShowPipelineModal(true);
    setPipelineFetchError('');
  };

  const handleOpenEditPipeline = (pipeline: Pipeline) => {
    setActivePipeline(pipeline);
    setShowPipelineModal(true);
    setPipelineFetchError('');
  };

  const handleOpenAddScheme = (repo: AddSchemeRepoInput) => {
    const lastPart = (repo.name || 'scheme').split('/').pop() || repo.name || 'scheme';
    const cleanRepo = lastPart
      .toLowerCase()
      .replace(/[^a-z0-9_]/g, '_')
      .replace(/_+/g, '_')
      .replace(/^_+|_+$/g, '');
    const randomSuffix = Math.random().toString(16).substring(2, 6);
    let defaultName = `${cleanRepo || 'scheme'}_${randomSuffix}`;
    if (!/^[a-zA-Z]/.test(defaultName)) {
      defaultName = `s_${defaultName}`;
    }

    const knownSchemes = (repo.schemes || []).filter(s => Boolean(s.id));
    const existingWithLangs = knownSchemes.find(s => (s.languages || '').trim());
    const inheritLangs = existingWithLangs?.languages || knownSchemes[0]?.languages || '';

    const defaultMrGroup = pipelineGroups.find(
      g =>
        (g.group_key === 'mr-gate-default' || String(g.id) === 'mr-gate-default') &&
        (typeof g.pipeline_count === 'number'
          ? g.pipeline_count > 0
          : pipelines.some(p => p.group_id === g.id)),
    );

    setActiveScheme({
      pipeline_id: undefined,
      group_id: defaultMrGroup ? defaultMrGroup.id : undefined,
      repository_id: repo.id,
      name: defaultName,
      repository: {
        id: repo.id,
        name: repo.name,
        http_url: repo.http_url,
        url: repo.http_url || repo.url || '',
        owner_id: repo.owner_id || 0,
        is_active: repo.is_active,
        service_group: repo.service_group,
        owner_name: repo.owner_name,
        code_checker_task_id: repo.code_checker_task_id,
        schemes: knownSchemes,
        created_at: repo.created_at || new Date().toISOString(),
      },
      branchs: 'master',
      languages: inheritLangs,
    });
    setShowSchemeModal(true);
  };

  const handleOpenEditScheme = (scheme: ExecutionScheme) => {
    setActiveScheme(scheme);
    setShowSchemeModal(true);
  };

  return (
    <PipelineSchemeContext.Provider
      value={{
        stats,
        repos,
        pipelines,
        pipelineGroups,
        selectedPipeline,
        schemes,
        loading,
        searchQuery,
        setSearchQuery,
        schemeUpdateKey,
        activeExec,
        setActiveExec,
        fetchStats,
        fetchRepos,
        fetchPipelines,
        fetchPipelineGroups,
        handleSelectPipeline,
        handleOpenAddPipeline,
        handleOpenEditPipeline,
        handleDeletePipeline,
        handleOpenAddScheme,
        handleOpenEditScheme,
        handleDeleteScheme,
        handleSyncPipeline,
        handleCancelExecution,
      }}
    >
      {children}

      <PipelineModal
        isAdmin={isAdmin}
        visible={showPipelineModal}
        activePipeline={activePipeline}
        pipelineGroups={pipelineGroups}
        onChange={setActivePipeline}
        onSave={handleSavePipeline}
        onClose={() => {
          setShowPipelineModal(false);
          setActivePipeline(null);
          setPipelineFetchError('');
        }}
        isFetchingPipeline={isFetchingPipeline}
        pipelineFetchError={pipelineFetchError}
        onFetchRemoteInfo={handleFetchRemotePipelineInfo}
      />

      <ExecutionSchemeModal
        isAdmin={isAdmin}
        visible={showSchemeModal}
        activeScheme={activeScheme}
        onChange={setActiveScheme}
        onSave={handleSaveScheme}
        onClose={() => {
          setShowSchemeModal(false);
          setActiveScheme(null);
          setSchemeError(null);
          setSchemeSaveSuccess(false);
        }}
        apiBase={apiBase}
        repos={repos}
        pipelines={pipelines}
        pipelineGroups={pipelineGroups}
        saving={isSavingScheme}
        saveError={schemeError}
        saveSuccess={schemeSaveSuccess}
        onSuccessClose={() => {
          setShowSchemeModal(false);
          setActiveScheme(null);
          setSchemeSaveSuccess(false);
        }}
      />

      <ExecutionLogModal
        activeExec={activeExec}
        onClose={() => setActiveExec(null)}
        onCancel={handleCancelExecution}
      />
    </PipelineSchemeContext.Provider>
  );
};
