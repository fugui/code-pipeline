import React, { useCallback, useEffect, useMemo, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import {
  Archive,
  BarChart3,
  Download,
  FileText,
  GitMerge,
  Layers,
  Play,
  Printer,
  RefreshCw,
  ShieldCheck,
} from 'lucide-react';
import { Drawer, Modal, useConfirm, useToast } from '@code/common';
import { ExternalRepoLink, RepoAndGroupCell } from '../components/RepoExternalLink';
import { deriveGroupWebUrl } from '../utils/repoLinks';
import type {
  Department,
  GovernanceProgressResult,
  GovernanceTrendsResult,
  LeaderboardResult,
  LeaderboardRow,
  ManagedGroup,
  QuadrantEvaluationResponse,
  QuadrantRepoItem,
  WeeklyReportResult,
} from '../types';
import {
  createManagedApproval,
  downloadQuadrantsCsv,
  downloadWeeklyReport,
  getErrorMessage,
  getGovernanceLeaderboard,
  getGovernanceProgress,
  getGovernanceQuadrants,
  getGovernanceTrends,
  getGovernanceWeeklyReport,
  getSystemOptions,
  listManagedGroups,
  triggerGovernanceHousekeeping,
} from '../api';
import {
  buildTrendPolylinePoints,
  formatDateTime,
  formatDeltaPercent,
  formatDeltaScore,
  formatShortDate,
  getQuadrantMeta,
} from '../utils/governanceHelpers';
import { usePipelineNavigate } from '../utils/routing';
import './ManagedGovernance.css';

interface ManagedGovernanceProps {
  isAdmin: boolean;
  apiBase: string;
  token: string;
}

type GovernanceTab = 'quadrants' | 'leaderboard';

export const ManagedGovernance: React.FC<ManagedGovernanceProps> = ({
  isAdmin,
  apiBase,
  token,
}) => {
  const { showToast } = useToast();
  const confirmDialog = useConfirm();
  const { navigateModule } = usePipelineNavigate();
  const [searchParams, setSearchParams] = useSearchParams();

  const initialTab: GovernanceTab =
    searchParams.get('tab') === 'leaderboard' ? 'leaderboard' : 'quadrants';
  const [activeTab, setActiveTab] = useState<GovernanceTab>(initialTab);

  // 基础字典
  const [departments, setDepartments] = useState<Department[]>([]);
  const [groups, setGroups] = useState<ManagedGroup[]>([]);

  // R1 四象限状态
  const [quadrantData, setQuadrantData] = useState<QuadrantEvaluationResponse | null>(null);
  const [quadrantLoading, setQuadrantLoading] = useState(false);
  const [filterQuadrant, setFilterQuadrant] = useState('all');
  const [filterDepartmentId, setFilterDepartmentId] = useState<string>('');
  const [filterGroupId, setFilterGroupId] = useState<string>('');
  const [filterActivityTier, setFilterActivityTier] = useState('all');
  const [filterCI, setFilterCI] = useState('all');
  const [filterArch, setFilterArch] = useState('all');
  const [filterSearch, setFilterSearch] = useState('');

  // R2 发起归档审批弹窗
  const [archiveTarget, setArchiveTarget] = useState<QuadrantRepoItem | null>(null);
  const [archiveReason, setArchiveReason] = useState('');
  const [archiveConfirmMode, setArchiveConfirmMode] = useState<'owner_confirmed' | 'timeout_30d'>('owner_confirmed');
  const [archiveConfirmNote, setArchiveConfirmNote] = useState('');
  const [archiveSubmitting, setArchiveSubmitting] = useState(false);

  // R6 排行榜、趋势与周报状态
  const [groupBy, setGroupBy] = useState<'department' | 'managed_group'>('department');
  const [sortBy, setSortBy] = useState('compliance_avg_score');
  const [order, setOrder] = useState<'desc' | 'asc'>('desc');
  const [trendDays, setTrendDays] = useState(30);
  const [leaderboard, setLeaderboard] = useState<LeaderboardResult | null>(null);
  const [trends, setTrends] = useState<GovernanceTrendsResult | null>(null);
  const [progress, setProgress] = useState<GovernanceProgressResult | null>(null);
  const [r6Loading, setR6Loading] = useState(false);
  const [housekeepingRunning, setHousekeepingRunning] = useState(false);

  // 排行榜下钻 Drawer
  const [drillRow, setDrillRow] = useState<LeaderboardRow | null>(null);
  const [drillRepos, setDrillRepos] = useState<QuadrantRepoItem[]>([]);
  const [drillLoading, setDrillLoading] = useState(false);

  // 周报预览 Modal
  const [weeklyModalOpen, setWeeklyModalOpen] = useState(false);
  const [weeklyReport, setWeeklyReport] = useState<WeeklyReportResult | null>(null);
  const [weeklyLoading, setWeeklyLoading] = useState(false);

  useEffect(() => {
    Promise.all([
      getSystemOptions({ apiBase, token }),
      listManagedGroups({ apiBase, token }),
    ])
      .then(([opts, grpList]) => {
        setDepartments(Array.isArray(opts.departments) ? opts.departments : []);
        setGroups(Array.isArray(grpList) ? grpList : []);
      })
      .catch(() => {
        // 字典拉取失败不阻塞页面渲染
      });
  }, [apiBase, token]);

  const buildQuadrantParams = useCallback(() => ({
    quadrant: filterQuadrant !== 'all' ? filterQuadrant : undefined,
    department_id: filterDepartmentId !== '' ? Number(filterDepartmentId) : undefined,
    group_id: filterGroupId !== '' ? Number(filterGroupId) : undefined,
    activity_tier: filterActivityTier !== 'all' ? filterActivityTier : undefined,
    ci_connected: filterCI === 'true' ? true : filterCI === 'false' ? false : undefined,
    arch_bound: filterArch === 'true' ? true : filterArch === 'false' ? false : undefined,
    search: filterSearch.trim() || undefined,
  }), [
    filterQuadrant,
    filterDepartmentId,
    filterGroupId,
    filterActivityTier,
    filterCI,
    filterArch,
    filterSearch,
  ]);

  const loadQuadrants = useCallback(async () => {
    setQuadrantLoading(true);
    try {
      const res = await getGovernanceQuadrants(buildQuadrantParams(), { apiBase, token });
      setQuadrantData(res);
    } catch (err) {
      showToast(getErrorMessage(err, '加载四象限评估数据失败'), 'error');
    } finally {
      setQuadrantLoading(false);
    }
  }, [apiBase, token, buildQuadrantParams, showToast]);

  const loadR6Dashboard = useCallback(async () => {
    setR6Loading(true);
    try {
      const [lb, tr, pr] = await Promise.all([
        getGovernanceLeaderboard({ group_by: groupBy, sort_by: sortBy, order }, { apiBase, token }),
        getGovernanceTrends({ scope_type: 'global', days: trendDays }, { apiBase, token }),
        getGovernanceProgress({ apiBase, token }),
      ]);
      setLeaderboard(lb);
      setTrends(tr);
      setProgress(pr);
    } catch (err) {
      showToast(getErrorMessage(err, '加载治理看板失败'), 'error');
    } finally {
      setR6Loading(false);
    }
  }, [apiBase, token, groupBy, sortBy, order, trendDays, showToast]);

  useEffect(() => {
    if (activeTab === 'quadrants') {
      loadQuadrants();
    } else {
      loadR6Dashboard();
    }
  }, [activeTab, loadQuadrants, loadR6Dashboard]);

  const switchTab = (tab: GovernanceTab) => {
    setActiveTab(tab);
    const next = new URLSearchParams(searchParams);
    next.set('tab', tab);
    setSearchParams(next, { replace: true });
  };

  const handleExportQuadrants = async () => {
    try {
      await downloadQuadrantsCsv(buildQuadrantParams(), { apiBase, token });
      showToast('四象限清单 CSV 导出成功', 'success');
    } catch (err) {
      showToast(getErrorMessage(err, '导出 CSV 失败'), 'error');
    }
  };

  const openArchiveModal = (item: QuadrantRepoItem) => {
    setArchiveTarget(item);
    setArchiveReason(`四象限评估结论为「${item.quadrant_label}」（${item.activity_label}），确认发起归档`);
    setArchiveConfirmMode('owner_confirmed');
    setArchiveConfirmNote('');
  };

  const handleSubmitArchiveApproval = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!archiveTarget) return;
    if (!archiveReason.trim()) {
      showToast('请填写归档申请理由', 'warning');
      return;
    }
    setArchiveSubmitting(true);
    try {
      await createManagedApproval(
        {
          type: 'archive',
          repo_id: archiveTarget.repo_id,
          reason: archiveReason.trim(),
          archive_owner_confirm_mode: archiveConfirmMode,
          archive_owner_confirm_note: archiveConfirmNote.trim(),
        },
        { apiBase, token },
      );
      showToast(`已为 ${archiveTarget.repo_name} 提交归档审批单`, 'success');
      window.dispatchEvent(new Event('pipeline:approval-updated'));
      setArchiveTarget(null);
      await loadQuadrants();
    } catch (err) {
      showToast(getErrorMessage(err, '提交归档审批失败'), 'error');
    } finally {
      setArchiveSubmitting(false);
    }
  };

  const handleOpenDrilldown = async (row: LeaderboardRow) => {
    setDrillRow(row);
    setDrillLoading(true);
    try {
      const params =
        row.scope_type === 'managed_group'
          ? { group_id: row.scope_id }
          : { department_id: row.scope_id };
      const res = await getGovernanceQuadrants(params, { apiBase, token });
      setDrillRepos(Array.isArray(res.items) ? res.items : []);
    } catch (err) {
      showToast(getErrorMessage(err, '加载下钻仓库明细失败'), 'error');
      setDrillRepos([]);
    } finally {
      setDrillLoading(false);
    }
  };

  const handleTriggerHousekeeping = async () => {
    const confirmed = await confirmDialog({
      title: '确认执行日常治理巡检',
      content: '将采集今日全局与各部门/代码组治理快照，并检查豁免到期与分支认领超期状态。',
      confirmText: '立即执行',
      cancelText: '取消',
    });
    if (!confirmed) return;

    setHousekeepingRunning(true);
    try {
      const res = await triggerGovernanceHousekeeping({ apiBase, token });
      showToast(
        `巡检完成：写入快照 ${res.snapshots_written} 条，豁免提醒 ${res.exemptions_reminded} 条，分支升级 ${res.claims_escalated} 条`,
        'success',
      );
      await loadR6Dashboard();
    } catch (err) {
      showToast(getErrorMessage(err, '执行日常巡检失败'), 'error');
    } finally {
      setHousekeepingRunning(false);
    }
  };

  const handleOpenWeeklyReport = async () => {
    setWeeklyModalOpen(true);
    setWeeklyLoading(true);
    try {
      const rep = await getGovernanceWeeklyReport({ apiBase, token });
      setWeeklyReport(rep);
    } catch (err) {
      showToast(getErrorMessage(err, '生成治理周报失败'), 'error');
    } finally {
      setWeeklyLoading(false);
    }
  };

  const handleDownloadWeekly = async (format: 'markdown' | 'csv') => {
    try {
      await downloadWeeklyReport(format, { apiBase, token });
      showToast(`已导出 ${format.toUpperCase()} 周报`, 'success');
    } catch (err) {
      showToast(getErrorMessage(err, '导出周报失败'), 'error');
    }
  };

  const summary = quadrantData?.summary;
  const items = quadrantData?.items || [];

  const trendSeries = useMemo(() => {
    const pts = trends?.points || [];
    return {
      points: pts,
      archPoints: buildTrendPolylinePoints(pts.map((p) => p.arch_bind_rate_pct), 640, 200, 18, [0, 100]),
      scorePoints: buildTrendPolylinePoints(pts.map((p) => p.compliance_avg_score), 640, 200, 18, [0, 100]),
      abPoints: buildTrendPolylinePoints(pts.map((p) => p.grade_ab_rate_pct), 640, 200, 18, [0, 100]),
      stalePoints: buildTrendPolylinePoints(pts.map((p) => p.stale_branch_rate_pct), 640, 200, 18, [0, 100]),
    };
  }, [trends]);

  return (
    <div className="code-gov-page">
      <div className="glass-card">
        <div className="code-gov-header">
          <div className="code-gov-title-group">
            <div className="code-gov-title-icon">
              <Layers size={22} />
            </div>
            <div>
              <h2 className="code-gov-title">代码仓治理中心</h2>
              <p className="code-gov-subtitle">
                四象限资产价值分类、架构补绑/归档流转闭环，以及部门与代码组维度的治理排行榜与周报自动化
              </p>
            </div>
          </div>

          <div className="code-gov-header-actions">
            <div className="code-gov-tabs">
              <button
                type="button"
                onClick={() => switchTab('quadrants')}
                className={`btn btn-small ${activeTab === 'quadrants' ? 'btn-primary' : 'btn-secondary'}`}
              >
                <ShieldCheck size={14} /> 四象限价值评估 (R1)
              </button>
              <button
                type="button"
                onClick={() => switchTab('leaderboard')}
                className={`btn btn-small ${activeTab === 'leaderboard' ? 'btn-primary' : 'btn-secondary'}`}
              >
                <BarChart3 size={14} /> 排行榜与周报 (R6)
              </button>
            </div>
          </div>
        </div>
      </div>

      {activeTab === 'quadrants' ? (
        <>
          <div className="code-gov-summary-grid">
            {(
              [
                { key: 'retain', label: '保留纳管', count: summary?.retain ?? 0, tone: 'success', hint: '活跃且核心指标完备' },
                { key: 'bind_required', label: '补绑架构', count: summary?.bind_required ?? 0, tone: 'warning', hint: '活跃/有CI但缺架构绑定' },
                { key: 'archive_candidate', label: '归档候选', count: summary?.archive_candidate ?? 0, tone: 'danger', hint: '沉睡且无CI，待发起R2审批' },
                { key: 'exempt', label: '豁免打标', count: summary?.exempt ?? 0, tone: 'info', hint: '工具/验证仓免除架构强绑定' },
                { key: 'pending_refresh', label: '待复采', count: summary?.pending_refresh ?? 0, tone: 'neutral', hint: '待每日巡检补齐提交时间' },
              ] as const
            ).map((card) => {
              const isSelected = filterQuadrant === card.key;
              return (
                <button
                  key={card.key}
                  type="button"
                  onClick={() => setFilterQuadrant(isSelected ? 'all' : card.key)}
                  className={`code-gov-summary-card code-gov-summary-card--${card.tone}${
                    isSelected ? ' code-gov-summary-card--active' : ''
                  }`}
                >
                  <span className="code-gov-summary-label">{card.label}</span>
                  <span className="code-gov-summary-value">{card.count}</span>
                  <span className="code-gov-summary-hint">{card.hint}</span>
                </button>
              );
            })}
          </div>

          <div className="glass-card">
            {quadrantData && (
              <div className="code-gov-banner">
                <span>
                  共评估 <strong>{summary?.total ?? items.length}</strong> 个活跃可见代码仓 · 评估时间：{formatDateTime(quadrantData.generated_at)}
                </span>
                <span>
                  分支巡检最新水印：{quadrantData.data_cutoff_at ? formatDateTime(quadrantData.data_cutoff_at) : '暂无采集快照（请等待 R0 巡检）'}
                </span>
              </div>
            )}

            <div className="code-gov-filter-bar" style={{ marginTop: 14 }}>
              <select
                className="form-control code-gov-filter-select"
                value={filterQuadrant}
                onChange={(e) => setFilterQuadrant(e.target.value)}
                aria-label="筛选四象限"
              >
                <option value="all">全部象限</option>
                <option value="retain">保留纳管</option>
                <option value="bind_required">补绑架构</option>
                <option value="archive_candidate">归档候选</option>
                <option value="exempt">豁免打标</option>
                <option value="pending_refresh">待复采</option>
              </select>

              <select
                className="form-control code-gov-filter-select"
                value={filterDepartmentId}
                onChange={(e) => setFilterDepartmentId(e.target.value)}
                aria-label="筛选部门"
              >
                <option value="">全部部门</option>
                <option value="0">未归属部门</option>
                {departments.map((d) => (
                  <option key={d.id} value={String(d.id)}>
                    {d.name}
                  </option>
                ))}
              </select>

              <select
                className="form-control code-gov-filter-select"
                value={filterGroupId}
                onChange={(e) => setFilterGroupId(e.target.value)}
                aria-label="筛选代码组"
              >
                <option value="">全部代码组</option>
                {groups.map((g) => (
                  <option key={g.id} value={String(g.id)}>
                    {g.full_path || g.name}
                  </option>
                ))}
              </select>

              <select
                className="form-control code-gov-filter-select"
                value={filterActivityTier}
                onChange={(e) => setFilterActivityTier(e.target.value)}
                aria-label="筛选活跃分层"
              >
                <option value="all">全部活跃度</option>
                <option value="active">活跃（≤3个月）</option>
                <option value="semi_active">半活跃（3-12个月）</option>
                <option value="dormant">沉睡（&gt;12个月）</option>
                <option value="empty">空仓</option>
                <option value="unknown">待复采</option>
              </select>

              <select
                className="form-control code-gov-filter-select"
                value={filterCI}
                onChange={(e) => setFilterCI(e.target.value)}
                aria-label="筛选CI状态"
              >
                <option value="all">CI 接入：全部</option>
                <option value="true">已接 CI</option>
                <option value="false">未接 CI</option>
              </select>

              <select
                className="form-control code-gov-filter-select"
                value={filterArch}
                onChange={(e) => setFilterArch(e.target.value)}
                aria-label="筛选架构绑定"
              >
                <option value="all">架构绑定：全部</option>
                <option value="true">已绑定</option>
                <option value="false">未绑定</option>
              </select>

              <input
                type="text"
                className="form-control code-gov-filter-search"
                placeholder="搜索仓库名 / 代码组 / 负责人 / 标签..."
                value={filterSearch}
                onChange={(e) => setFilterSearch(e.target.value)}
              />

              <button
                type="button"
                onClick={loadQuadrants}
                className="btn btn-secondary btn-small"
                disabled={quadrantLoading}
              >
                <RefreshCw size={14} className={quadrantLoading ? 'animate-spin' : ''} /> 刷新
              </button>
              <button
                type="button"
                onClick={handleExportQuadrants}
                className="btn btn-primary btn-small"
              >
                <Download size={14} /> 导出 CSV
              </button>
            </div>

            <div className="code-gov-table-wrap">
              <table className="table code-gov-table">
                <thead>
                  <tr>
                    <th>代码仓 / 归属组</th>
                    <th>部门 / Owner</th>
                    <th>最近提交与分支状态</th>
                    <th>架构绑定</th>
                    <th>CI 方案</th>
                    <th>四象限判定</th>
                    <th>建议操作</th>
                    <th>操作</th>
                  </tr>
                </thead>
                <tbody>
                  {items.length === 0 ? (
                    <tr>
                      <td colSpan={8} style={{ textAlign: 'center', padding: 36 }}>
                        {quadrantLoading ? '正在加载四象限评估结果...' : '暂无符合筛选条件的代码仓'}
                      </td>
                    </tr>
                  ) : (
                    items.map((item) => {
                      const meta = getQuadrantMeta(item.quadrant);
                      return (
                        <tr key={item.repo_id}>
                          <td>
                            <RepoAndGroupCell
                              repoName={item.repo_name}
                              groupPath={item.group_path}
                              httpUrl={item.http_url}
                              sshUrl={item.ssh_url}
                            />
                          </td>
                          <td>
                            <span>{item.department_name}</span>
                            <span className="code-gov-subtext">{item.owner_name}</span>
                          </td>
                          <td>
                            <span>{item.activity_label}</span>
                            <span className="code-gov-subtext">
                              提交：{formatShortDate(item.last_commit_time)} · 分支 {item.branch_count}（未合僵 {item.stale_unmerged_count} / 已合僵 {item.stale_merged_count}）
                            </span>
                          </td>
                          <td>
                            <span
                              className={`code-gov-badge ${
                                item.arch_bound ? 'code-gov-badge--success' : 'code-gov-badge--warning'
                              }`}
                            >
                              {item.arch_bound ? `已绑 (${item.arch_module_count})` : '未绑定'}
                            </span>
                          </td>
                          <td>
                            <span
                              className={`code-gov-badge ${
                                item.ci_connected ? 'code-gov-badge--success' : 'code-gov-badge--neutral'
                              }`}
                            >
                              {item.ci_connected ? `已接 (${item.ci_scheme_count})` : '未接入'}
                            </span>
                          </td>
                          <td>
                            <span className={`code-gov-badge code-gov-badge--${meta.tone}`}>
                              {item.quadrant_label || meta.label}
                            </span>
                            {item.matched_exempt_tag && (
                              <span className="code-gov-subtext">命中标签：{item.matched_exempt_tag}</span>
                            )}
                          </td>
                          <td>{item.suggested_action}</td>
                          <td>
                            {item.quadrant === 'archive_candidate' ? (
                              <button
                                type="button"
                                onClick={() => openArchiveModal(item)}
                                className="btn btn-danger btn-small"
                              >
                                <Archive size={13} /> 发起归档审批
                              </button>
                            ) : item.quadrant === 'bind_required' ? (
                              <button
                                type="button"
                                onClick={() =>
                                  navigateModule(`/managed-repos/hub?repo_id=${item.repo_id}&tab=links`)
                                }
                                className="btn btn-primary btn-small"
                              >
                                <GitMerge size={13} /> 去绑定 / 豁免
                              </button>
                            ) : (
                              <button
                                type="button"
                                onClick={() => navigateModule(`/managed-repos/hub?repo_id=${item.repo_id}&tab=links`)}
                                className="btn btn-secondary btn-small"
                              >
                                查看台账
                              </button>
                            )}
                          </td>
                        </tr>
                      );
                    })
                  )}
                </tbody>
              </table>
            </div>
          </div>
        </>
      ) : (
        <>
          <div className="glass-card">
            <div className="code-gov-header">
              <div>
                <strong>全平台治理专项进展与趋势</strong>
                <span className="code-gov-subtext">
                  数据基准：R1 四象限实时评估 + 合规报告最新快照 + 7 日每日治理快照（周环比）
                </span>
              </div>
              <div className="code-gov-header-actions">
                {isAdmin && (
                  <button
                    type="button"
                    onClick={handleTriggerHousekeeping}
                    className="btn btn-secondary btn-small"
                    disabled={housekeepingRunning}
                  >
                    <Play size={14} /> {housekeepingRunning ? '执行中...' : '立即执行日常巡检'}
                  </button>
                )}
                <button
                  type="button"
                  onClick={handleOpenWeeklyReport}
                  className="btn btn-primary btn-small"
                >
                  <FileText size={14} /> 预览与导出周报
                </button>
              </div>
            </div>

            {progress && (
              <div className="code-gov-progress-grid" style={{ marginTop: 16 }}>
                <div className="code-gov-progress-card">
                  <span className="code-gov-progress-title">活跃纳管仓 / 已归档</span>
                  <span className="code-gov-progress-main">
                    {progress.total_active_repos} / {progress.archived_repos}
                  </span>
                  <span className="code-gov-progress-detail">
                    归档候选 {progress.archive_candidate_repos}（在途审批 {progress.pending_archive_approvals}）
                  </span>
                </div>
                <div className="code-gov-progress-card">
                  <span className="code-gov-progress-title">补绑架构待办 / 工具豁免</span>
                  <span className="code-gov-progress-main">
                    {progress.bind_required_repos} / {progress.exempt_repos}
                  </span>
                  <span className="code-gov-progress-detail">
                    在途架构绑定审批 {progress.pending_arch_bind_approvals} · 待复采 {progress.pending_refresh_repos}
                  </span>
                </div>
                <div className="code-gov-progress-card">
                  <span className="code-gov-progress-title">合规近7天修复 / 近30天修复</span>
                  <span className="code-gov-progress-main">
                    {progress.total_remediations_7d} / {progress.total_remediations_30d}
                  </span>
                  <span className="code-gov-progress-detail">
                    生效豁免 {progress.active_exemptions}（7天内到期 {progress.expiring_exemptions_7d}）
                  </span>
                </div>
                <div className="code-gov-progress-card">
                  <span className="code-gov-progress-title">累计清理分支 / 僵尸待处理</span>
                  <span className="code-gov-progress-main">
                    {progress.total_cleaned_branches} / {progress.total_stale_merged + progress.total_stale_unmerged}
                  </span>
                  <span className="code-gov-progress-detail">
                    认领待办：待认领 {progress.claims_unclaimed} · 超期 {progress.claims_overdue} · 候选 {progress.claims_cleanup_candidate}
                  </span>
                </div>
              </div>
            )}
          </div>

          <div className="glass-card code-gov-chart-card">
            <div className="code-gov-chart-header">
              <div>
                <strong>全平台治理趋势曲线</strong>
                <span className="code-gov-subtext">百分比与分数均按 0–100 标度展示</span>
              </div>
              <div className="code-gov-header-actions">
                <div className="code-gov-chart-legend">
                  <span className="code-gov-legend-item">
                    <span className="code-gov-legend-dot code-gov-legend-dot--primary" /> 架构绑定率 (%)
                  </span>
                  <span className="code-gov-legend-item">
                    <span className="code-gov-legend-dot code-gov-legend-dot--success" /> 合规均分
                  </span>
                  <span className="code-gov-legend-item">
                    <span className="code-gov-legend-dot code-gov-legend-dot--warning" /> A+B 占比 (%)
                  </span>
                  <span className="code-gov-legend-item">
                    <span className="code-gov-legend-dot code-gov-legend-dot--danger" /> 僵尸分支占比 (%)
                  </span>
                </div>
                <select
                  className="form-control code-gov-filter-select"
                  value={String(trendDays)}
                  onChange={(e) => setTrendDays(Number(e.target.value))}
                  aria-label="趋势窗口天数"
                >
                  <option value="30">近 30 天</option>
                  <option value="60">近 60 天</option>
                  <option value="90">近 90 天</option>
                </select>
              </div>
            </div>

            {trendSeries.points.length === 0 ? (
              <div className="code-gov-banner">
                暂无历史每日快照数据。管理员可点击上方「立即执行日常巡检」采集今日快照。
              </div>
            ) : (
              <>
                <svg viewBox="0 0 640 200" className="code-gov-svg" role="img" aria-label="治理指标趋势折线图">
                  <line x1="18" y1="18" x2="622" y2="18" stroke="var(--color-border-primary)" strokeDasharray="3 3" />
                  <line x1="18" y1="100" x2="622" y2="100" stroke="var(--color-border-primary)" strokeDasharray="3 3" />
                  <line x1="18" y1="182" x2="622" y2="182" stroke="var(--color-border-primary)" />
                  {trendSeries.archPoints && (
                    <polyline fill="none" stroke="var(--color-primary)" strokeWidth="2.5" points={trendSeries.archPoints} />
                  )}
                  {trendSeries.scorePoints && (
                    <polyline fill="none" stroke="var(--color-success)" strokeWidth="2.5" points={trendSeries.scorePoints} />
                  )}
                  {trendSeries.abPoints && (
                    <polyline fill="none" stroke="var(--color-warning)" strokeWidth="2" points={trendSeries.abPoints} />
                  )}
                  {trendSeries.stalePoints && (
                    <polyline fill="none" stroke="var(--color-danger)" strokeWidth="2" points={trendSeries.stalePoints} />
                  )}
                </svg>
                <div className="code-gov-chart-axis">
                  <span>{trendSeries.points[0]?.snapshot_date}</span>
                  <span>
                    共 {trendSeries.points.length} 天快照（最新均分 {trendSeries.points[trendSeries.points.length - 1]?.compliance_avg_score.toFixed(1)}）
                  </span>
                  <span>{trendSeries.points[trendSeries.points.length - 1]?.snapshot_date}</span>
                </div>
              </>
            )}
          </div>

          <div className="glass-card">
            {leaderboard && leaderboard.unassigned_dept_repos > 0 && (
              <div className="code-gov-banner" style={{ marginBottom: 14 }}>
                <span>
                  提示：当前有 <strong>{leaderboard.unassigned_dept_repos}</strong> 个活跃代码仓尚未归属部门，已暂归入「未归属部门」，建议在代码仓大盘中批量补齐部门信息。
                </span>
              </div>
            )}

            <div className="code-gov-filter-bar">
              <div className="code-gov-tabs">
                <button
                  type="button"
                  onClick={() => setGroupBy('department')}
                  className={`btn btn-small ${groupBy === 'department' ? 'btn-primary' : 'btn-secondary'}`}
                >
                  按部门排行
                </button>
                <button
                  type="button"
                  onClick={() => setGroupBy('managed_group')}
                  className={`btn btn-small ${groupBy === 'managed_group' ? 'btn-primary' : 'btn-secondary'}`}
                >
                  按被管代码组排行
                </button>
              </div>

              <select
                className="form-control code-gov-filter-select"
                value={sortBy}
                onChange={(e) => setSortBy(e.target.value)}
                aria-label="排行榜排序指标"
              >
                <option value="compliance_avg_score">按合规均分排序</option>
                <option value="arch_bind_rate">按架构绑定率排序</option>
                <option value="grade_ab_rate">按 A+B 等级占比排序</option>
                <option value="stale_rate">按僵尸分支占比排序</option>
                <option value="total_repos">按纳管仓数排序</option>
              </select>

              <select
                className="form-control code-gov-filter-select"
                value={order}
                onChange={(e) => setOrder(e.target.value === 'asc' ? 'asc' : 'desc')}
                aria-label="排序方向"
              >
                <option value="desc">降序</option>
                <option value="asc">升序</option>
              </select>

              <button
                type="button"
                onClick={loadR6Dashboard}
                className="btn btn-secondary btn-small"
                disabled={r6Loading}
              >
                <RefreshCw size={14} className={r6Loading ? 'animate-spin' : ''} /> 刷新看板
              </button>
            </div>

            <div className="code-gov-table-wrap">
              <table className="table code-gov-table">
                <thead>
                  <tr>
                    <th>#</th>
                    <th>{groupBy === 'managed_group' ? '被管代码组' : '部门名称'}</th>
                    <th>纳管仓数</th>
                    <th>架构绑定率 (WoW)</th>
                    <th>僵尸分支占比 (WoW)</th>
                    <th>合规均分 (WoW)</th>
                    <th>A+B 等级占比 (WoW)</th>
                    <th>下钻</th>
                  </tr>
                </thead>
                <tbody>
                  {!leaderboard || leaderboard.items.length === 0 ? (
                    <tr>
                      <td colSpan={8} style={{ textAlign: 'center', padding: 36 }}>
                        {r6Loading ? '正在计算排行榜...' : '暂无排行数据'}
                      </td>
                    </tr>
                  ) : (
                    leaderboard.items.map((row, idx) => {
                      const bindDelta = formatDeltaPercent(row.arch_bind_rate_delta, false);
                      const staleDelta = formatDeltaPercent(row.stale_rate_delta, true);
                      const scoreDelta = formatDeltaScore(row.compliance_score_delta);
                      const abDelta = formatDeltaPercent(row.grade_ab_rate_delta, false);
                      return (
                        <tr
                          key={`${row.scope_type}-${row.scope_id}`}
                          className="code-gov-row--clickable"
                          onClick={() => handleOpenDrilldown(row)}
                        >
                          <td>{idx + 1}</td>
                          <td>
                            {row.scope_type === 'managed_group' ? (
                              <ExternalRepoLink
                                href={deriveGroupWebUrl(row.sample_repo_url)}
                                label={row.scope_name}
                                variant="primary"
                                iconSize={12}
                                stopPropagation
                                title={
                                  deriveGroupWebUrl(row.sample_repo_url)
                                    ? `打开代码组: ${deriveGroupWebUrl(row.sample_repo_url)}`
                                    : row.scope_name
                                }
                              />
                            ) : (
                              <strong>{row.scope_name}</strong>
                            )}
                            {row.baseline_snapshot_date && (
                              <span className="code-gov-subtext">对比基准：{row.baseline_snapshot_date}</span>
                            )}
                          </td>
                          <td>{row.total_repos}</td>
                          <td>
                            {(() => {
                              const exemptCount = row.exempt_repos ?? 0;
                              const effectiveDen = Math.max(0, row.total_repos - exemptCount);
                              if (effectiveDen === 0 && exemptCount > 0) {
                                return <strong>免绑定 (全豁免 {exemptCount})</strong>;
                              }
                              const displayBound = Math.min(row.arch_bound_repos, effectiveDen);
                              return (
                                <>
                                  <strong>{row.arch_bind_rate_pct.toFixed(1)}%</strong> ({displayBound}/{effectiveDen})
                                  {exemptCount > 0 ? ` · 豁免 ${exemptCount}` : ''}
                                </>
                              );
                            })()}
                            <span className={`code-gov-subtext code-gov-delta--${bindDelta.tone}`}>
                              WoW {bindDelta.text}
                            </span>
                          </td>
                          <td>
                            <strong>{row.stale_branch_rate_pct.toFixed(1)}%</strong> ({row.stale_branches}/{row.total_branches})
                            <span className={`code-gov-subtext code-gov-delta--${staleDelta.tone}`}>
                              WoW {staleDelta.text}
                            </span>
                          </td>
                          <td>
                            <strong>{row.compliance_avg_score.toFixed(1)}</strong> ({row.compliance_report_count} 份)
                            <span className={`code-gov-subtext code-gov-delta--${scoreDelta.tone}`}>
                              WoW {scoreDelta.text}
                            </span>
                          </td>
                          <td>
                            <strong>{row.grade_ab_rate_pct.toFixed(1)}%</strong> ({row.compliance_ab_count}/{row.compliance_report_count})
                            <span className={`code-gov-subtext code-gov-delta--${abDelta.tone}`}>
                              WoW {abDelta.text}
                            </span>
                          </td>
                          <td>
                            <button
                              type="button"
                              onClick={(e) => {
                                e.stopPropagation();
                                handleOpenDrilldown(row);
                              }}
                              className="btn btn-secondary btn-small"
                            >
                              查看明细
                            </button>
                          </td>
                        </tr>
                      );
                    })
                  )}
                </tbody>
              </table>
            </div>
          </div>
        </>
      )}

      {/* R2 发起归档审批 Modal */}
      <Modal
        open={archiveTarget !== null}
        onClose={() => setArchiveTarget(null)}
        title={`发起代码仓归档审批${archiveTarget ? ` — ${archiveTarget.repo_name}` : ''}`}
        footer={null}
      >
        <form onSubmit={handleSubmitArchiveApproval} className="code-gov-modal-form">
          {archiveTarget && (
            <div className="code-gov-banner">
              <span>
                四象限判定：<strong>{archiveTarget.quadrant_label}</strong> · 活跃度：{archiveTarget.activity_label} ·
                未合僵分支：{archiveTarget.stale_unmerged_count}
              </span>
            </div>
          )}

          <div className="code-gov-form-field">
            <label className="code-gov-form-label" htmlFor="gov-archive-reason">
              归档申请理由（必填）
            </label>
            <textarea
              id="gov-archive-reason"
              className="form-control"
              rows={3}
              value={archiveReason}
              onChange={(e) => setArchiveReason(e.target.value)}
              placeholder="请说明确认不再维护的依据、替代仓库或下线通知结果"
              required
            />
          </div>

          <div className="code-gov-form-field">
            <label className="code-gov-form-label" htmlFor="gov-archive-confirm-mode">
              Owner 确认模式
            </label>
            <select
              id="gov-archive-confirm-mode"
              className="form-control"
              value={archiveConfirmMode}
              onChange={(e) =>
                setArchiveConfirmMode(
                  e.target.value === 'timeout_30d' ? 'timeout_30d' : 'owner_confirmed',
                )
              }
            >
              <option value="owner_confirmed">已获仓库 Owner 书面/会议确认</option>
              <option value="timeout_30d">静默公告满 30 天无异议兜底确认</option>
            </select>
          </div>

          <div className="code-gov-form-field">
            <label className="code-gov-form-label" htmlFor="gov-archive-confirm-note">
              确认备注（选填）
            </label>
            <input
              id="gov-archive-confirm-note"
              type="text"
              className="form-control"
              value={archiveConfirmNote}
              onChange={(e) => setArchiveConfirmNote(e.target.value)}
              placeholder="例如：2026-12 周例会确认已迁移至新仓"
            />
          </div>

          <div className="code-gov-modal-footer">
            <button
              type="button"
              onClick={() => setArchiveTarget(null)}
              className="btn btn-secondary"
            >
              取消
            </button>
            <button type="submit" className="btn btn-danger" disabled={archiveSubmitting}>
              {archiveSubmitting ? '提交中...' : '提交归档审批'}
            </button>
          </div>
        </form>
      </Modal>

      {/* R6 排行榜下钻 Drawer */}
      <Drawer
        open={drillRow !== null}
        onClose={() => setDrillRow(null)}
        title={drillRow ? `${drillRow.scope_name} — 下钻仓库明细` : '下钻明细'}
        width="760px"
      >
        {drillLoading ? (
          <p>正在加载仓库明细...</p>
        ) : drillRepos.length === 0 ? (
          <p>该维度下暂无活跃可见代码仓。</p>
        ) : (
          <div className="code-gov-table-wrap">
            <table className="table code-gov-table">
              <thead>
                <tr>
                  <th>代码仓</th>
                  <th>Owner</th>
                  <th>活跃度</th>
                  <th>架构</th>
                  <th>CI</th>
                  <th>象限</th>
                </tr>
              </thead>
              <tbody>
                {drillRepos.map((repo) => {
                  const meta = getQuadrantMeta(repo.quadrant);
                  return (
                    <tr key={repo.repo_id}>
                      <td>
                        <RepoAndGroupCell
                          repoName={repo.repo_name}
                          groupPath={repo.group_path}
                          httpUrl={repo.http_url}
                          sshUrl={repo.ssh_url}
                        />
                      </td>
                      <td>{repo.owner_name}</td>
                      <td>{repo.activity_label}</td>
                      <td>{repo.arch_bound ? '已绑' : '未绑'}</td>
                      <td>{repo.ci_connected ? '已接' : '未接'}</td>
                      <td>
                        <span className={`code-gov-badge code-gov-badge--${meta.tone}`}>
                          {repo.quadrant_label || meta.label}
                        </span>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </Drawer>

      {/* R6 治理周报预览与导出 Modal */}
      <Modal
        open={weeklyModalOpen}
        onClose={() => setWeeklyModalOpen(false)}
        title={`代码仓治理周报${weeklyReport ? ` (${weeklyReport.report_date})` : ''}`}
        width="lg"
        footer={null}
      >
        {weeklyLoading ? (
          <p>正在汇总最新治理指标与周报内容...</p>
        ) : weeklyReport ? (
          <div className="code-gov-modal-form">
            <pre className="code-gov-markdown-pre">{weeklyReport.markdown}</pre>
            <div className="code-gov-modal-footer">
              <button
                type="button"
                onClick={() => handleDownloadWeekly('markdown')}
                className="btn btn-secondary btn-small"
              >
                <Download size={14} /> 下载 Markdown
              </button>
              <button
                type="button"
                onClick={() => handleDownloadWeekly('csv')}
                className="btn btn-secondary btn-small"
              >
                <Download size={14} /> 导出 CSV
              </button>
              <button
                type="button"
                onClick={() => window.print()}
                className="btn btn-primary btn-small"
              >
                <Printer size={14} /> 打印 / 导出 PDF
              </button>
            </div>
          </div>
        ) : (
          <p>暂无周报数据</p>
        )}
      </Modal>
    </div>
  );
};
