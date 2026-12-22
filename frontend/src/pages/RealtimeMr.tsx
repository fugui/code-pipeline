import { useEffect, useState, useCallback } from 'react';
import { useSearchParams } from 'react-router-dom';
import { Modal, Pagination, usePagination, useToast } from '@code/common';
import { Activity, Code2, ExternalLink, RefreshCw, ShieldAlert, Trash2, X } from 'lucide-react';
import {
  cleanupRealtimeMrHooks,
  getErrorMessage,
  listMergeGateLogs,
  listRealtimeMrHooks,
} from '../api';
import type { MrEvent } from '../types';
import { MergeGateLogsTab } from './realtime-mr/MergeGateLogsTab';
import { RetentionCleanupModal } from './realtime-mr/RetentionCleanupModal';
import {
  buildRealtimeMrTabSearchParams,
  computeRowSequence,
  parseInterfaceFiles,
  resolveRealtimeMrTab,
  type RealtimeMrTab,
} from './realtime-mr/realtimeMrHelpers';
import './RealtimeMr.css';

interface RealtimeMrProps {
  apiBase: string;
  token: string | null;
  isSuperAdmin?: boolean;
}

export default function RealtimeMr({
  apiBase,
  token,
  isSuperAdmin = false,
}: RealtimeMrProps) {
  const { showToast } = useToast();
  const [searchParams, setSearchParams] = useSearchParams();
  const { page, pageSize } = usePagination({ defaultPageSize: 25 });

  const activeTab: RealtimeMrTab = resolveRealtimeMrTab(searchParams.get('tab'));
  const repoFilter = searchParams.get('repo') || '';
  const authorFilter = searchParams.get('author') || '';

  const [repoInput, setRepoInput] = useState(repoFilter);
  const [authorInput, setAuthorInput] = useState(authorFilter);

  const [items, setItems] = useState<MrEvent[]>([]);
  const [eventsTotal, setEventsTotal] = useState<number | null>(null);
  const [gateLogsTotal, setGateLogsTotal] = useState<number | null>(null);
  const [loading, setLoading] = useState(false);

  // Modal detail & cleanup state
  const [viewingEvent, setViewingEvent] = useState<MrEvent | null>(null);
  const [cleanModalOpen, setCleanModalOpen] = useState(false);
  const [cleaning, setCleaning] = useState(false);

  useEffect(() => {
    setRepoInput(repoFilter);
  }, [repoFilter]);

  useEffect(() => {
    setAuthorInput(authorFilter);
  }, [authorFilter]);

  // 防抖同步筛选输入至 URL，避免初次挂载时误重置 page
  useEffect(() => {
    if (activeTab !== 'events') return;
    const trimmedRepo = repoInput.trim();
    const trimmedAuthor = authorInput.trim();
    if (trimmedRepo === repoFilter && trimmedAuthor === authorFilter) {
      return;
    }
    const timer = window.setTimeout(() => {
      setSearchParams(
        prev => {
          const next = new URLSearchParams(prev);
          if (trimmedRepo) {
            next.set('repo', trimmedRepo);
          } else {
            next.delete('repo');
          }
          if (trimmedAuthor) {
            next.set('author', trimmedAuthor);
          } else {
            next.delete('author');
          }
          next.delete('page');
          return next;
        },
        { replace: true },
      );
    }, 300);
    return () => window.clearTimeout(timer);
  }, [activeTab, repoInput, authorInput, repoFilter, authorFilter, setSearchParams]);

  const fetchEvents = useCallback(() => {
    setLoading(true);
    listRealtimeMrHooks(
      {
        page,
        pageSize,
        repo: repoFilter || undefined,
        author: authorFilter || undefined,
      },
      { apiBase, token },
    )
      .then(data => {
        setItems(data.items || []);
        setEventsTotal(data.total || 0);
      })
      .catch(err => {
        console.error('Failed to fetch MR events:', err);
        showToast(getErrorMessage(err, '获取看护数据失败'), 'error');
      })
      .finally(() => {
        setLoading(false);
      });
  }, [page, pageSize, repoFilter, authorFilter, apiBase, token, showToast]);

  useEffect(() => {
    if (activeTab === 'events') {
      fetchEvents();
    }
  }, [activeTab, fetchEvents]);

  // 轻量预取非激活 Tab 的总条数以展示徽标
  useEffect(() => {
    let cancelled = false;
    if (activeTab === 'events' && gateLogsTotal === null) {
      listMergeGateLogs({ page: 1, page_size: 1 }, { apiBase, token })
        .then(data => {
          if (!cancelled) setGateLogsTotal(data.total || 0);
        })
        .catch(() => {
          // 徽标预取失败静默忽略，切换到对应 Tab 后会正式请求并提示错误
        });
    } else if (activeTab === 'gate-logs' && eventsTotal === null) {
      listRealtimeMrHooks({ page: 1, pageSize: 1 }, { apiBase, token })
        .then(data => {
          if (!cancelled) setEventsTotal(data.total || 0);
        })
        .catch(() => {
          // 徽标预取失败静默忽略
        });
    }
    return () => {
      cancelled = true;
    };
  }, [activeTab, eventsTotal, gateLogsTotal, apiBase, token]);

  const handleTabChange = (nextTab: RealtimeMrTab) => {
    if (nextTab === activeTab) return;
    setSearchParams(buildRealtimeMrTabSearchParams(searchParams, nextTab), { replace: true });
  };

  const handleClearFilters = () => {
    setRepoInput('');
    setAuthorInput('');
    setSearchParams(
      prev => {
        const next = new URLSearchParams();
        const currentPageSize = prev.get('pageSize');
        if (currentPageSize) {
          next.set('pageSize', currentPageSize);
        }
        return next;
      },
      { replace: true },
    );
  };

  const handleExecuteCleanEvents = async (days: number) => {
    setCleaning(true);
    try {
      const data = await cleanupRealtimeMrHooks(days, { apiBase, token });
      showToast(data.message || '历史 MR 事件已成功清理', 'success');
      setCleanModalOpen(false);
      if (page !== 1) {
        setSearchParams(
          prev => {
            const next = new URLSearchParams(prev);
            next.delete('page');
            return next;
          },
          { replace: true },
        );
      } else {
        fetchEvents();
      }
    } catch (err) {
      showToast(getErrorMessage(err, '清理历史 MR 事件失败'), 'error');
    } finally {
      setCleaning(false);
    }
  };

  const getActionBadgeClass = (action: string) => {
    const act = action.toLowerCase();
    if (act === 'open' || act === 'create') {
      return 'code-mr-hook-action-badge code-mr-hook-action-badge--open';
    }
    if (act === 'merge' || act === 'merged') {
      return 'code-mr-hook-action-badge code-mr-hook-action-badge--merge';
    }
    if (act === 'close' || act === 'closed') {
      return 'code-mr-hook-action-badge code-mr-hook-action-badge--close';
    }
    if (act === 'update' || act === 'updated') {
      return 'code-mr-hook-action-badge code-mr-hook-action-badge--update';
    }
    return 'code-mr-hook-action-badge';
  };

  const formatPayload = (payload: string) => {
    try {
      const obj: unknown = JSON.parse(payload);
      return JSON.stringify(obj, null, 2);
    } catch {
      return payload;
    }
  };

  const viewingInterfaceFiles =
    viewingEvent && viewingEvent.is_proto_change
      ? parseInterfaceFiles(viewingEvent.interface_files)
      : [];

  const totalEventsDisplay = eventsTotal ?? 0;
  const hasEventFilters = Boolean(repoInput.trim() || authorInput.trim());

  return (
    <div className="code-page code-mr-hook-page">
      {/* Header Info Panel */}
      <div className="code-page-header code-mr-hook-header">
        <div className="code-mr-hook-header-main">
          <div className="code-mr-hook-header-title-row">
            <h2 className="code-mr-hook-title">代码实时看护</h2>
            <span className="code-mr-hook-live-badge">
              <span className="code-mr-hook-live-dot" />
              LIVE 实时监听中
            </span>
          </div>
          <p className="code-mr-hook-subtitle">
            实时捕获研发托管平台 MR Webhook 事件，并审计合入门禁拦截与放行流水。
          </p>
        </div>
      </div>

      {/* Tabs */}
      <div className="code-mr-hook-tabs" role="tablist" aria-label="代码实时看护视图">
        <button
          type="button"
          role="tab"
          aria-selected={activeTab === 'events'}
          className={`code-mr-hook-tab ${
            activeTab === 'events' ? 'code-mr-hook-tab--active' : ''
          }`}
          onClick={() => handleTabChange('events')}
        >
          <Activity size={15} />
          <span>MR 实时事件流</span>
          {eventsTotal !== null && (
            <span className="code-mr-hook-tab-badge">{eventsTotal}</span>
          )}
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={activeTab === 'gate-logs'}
          className={`code-mr-hook-tab ${
            activeTab === 'gate-logs' ? 'code-mr-hook-tab--active' : ''
          }`}
          onClick={() => handleTabChange('gate-logs')}
        >
          <ShieldAlert size={15} />
          <span>合入门禁拦截日志</span>
          {gateLogsTotal !== null && (
            <span className="code-mr-hook-tab-badge">{gateLogsTotal}</span>
          )}
        </button>
      </div>

      {activeTab === 'events' ? (
        <>
          {/* Stats & Filters Card */}
          <div className="code-page-toolbar code-mr-hook-toolbar">
            <div className="code-mr-hook-filters">
              <div className="code-mr-hook-filter-field">
                <label className="code-mr-hook-filter-label">代码仓名称</label>
                <input
                  type="text"
                  className="code-mr-hook-input"
                  placeholder="搜索代码仓..."
                  value={repoInput}
                  onChange={e => setRepoInput(e.target.value)}
                />
              </div>
              <div className="code-mr-hook-filter-field">
                <label className="code-mr-hook-filter-label">提交人 / 责任人</label>
                <input
                  type="text"
                  className="code-mr-hook-input"
                  placeholder="搜索推送作者..."
                  value={authorInput}
                  onChange={e => setAuthorInput(e.target.value)}
                />
              </div>
              {hasEventFilters && (
                <button
                  type="button"
                  className="code-mr-hook-clear-btn"
                  onClick={handleClearFilters}
                >
                  <X size={14} />
                  清除筛选
                </button>
              )}
            </div>

            <div className="code-mr-hook-actions">
              <span className="code-mr-hook-count">
                已接收 <strong>{totalEventsDisplay}</strong> 个实时推送事件
              </span>
              <button
                type="button"
                className="code-mr-hook-refresh-btn"
                onClick={fetchEvents}
                disabled={loading}
              >
                <RefreshCw size={15} className={loading ? 'code-mr-hook-spin' : ''} />
                手动刷新
              </button>
              {isSuperAdmin && (
                <button
                  type="button"
                  className="btn btn-danger btn-small code-mr-hook-clean-btn"
                  onClick={() => setCleanModalOpen(true)}
                >
                  <Trash2 size={14} />
                  清理历史事件
                </button>
              )}
            </div>
          </div>

          {/* Table Card */}
          <div className="code-card code-page-main-card code-mr-hook-table-card">
            {loading && items.length === 0 ? (
              <div className="code-page-state code-mr-hook-loading">
                <div className="code-mr-hook-spinner" />
                数据加载中，请稍候...
              </div>
            ) : (
              <div className="code-table-wrap code-table-wrap--borderless">
                <table className="table">
                  <thead>
                    <tr>
                      <th className="code-mr-hook-col-id">ID</th>
                      <th className="code-mr-hook-col-repo">代码仓</th>
                      <th>Merge Request 标题</th>
                      <th className="code-mr-hook-col-change">变更类型</th>
                      <th className="code-mr-hook-col-branch">源分支</th>
                      <th className="code-mr-hook-col-branch">目标分支</th>
                      <th className="code-mr-hook-col-author">提交人</th>
                      <th className="code-mr-hook-col-action">状态/动作</th>
                      <th className="code-mr-hook-col-time">接收时间</th>
                      <th className="code-mr-hook-col-payload">Payload</th>
                    </tr>
                  </thead>
                  <tbody>
                    {items.length === 0 ? (
                      <tr>
                        <td colSpan={10} className="code-mr-hook-empty-cell">
                          暂无 Merge Request 推送事件记录。
                        </td>
                      </tr>
                    ) : (
                      items.map((item, idx) => {
                        const files = item.is_proto_change
                          ? parseInterfaceFiles(item.interface_files)
                          : [];
                        return (
                          <tr key={item.id} className="code-mr-hook-row">
                            <td className="code-mr-hook-cell-id">
                              #{computeRowSequence(page, pageSize, idx)}
                            </td>
                            <td className="code-mr-hook-cell-repo">
                              {item.repo_url ? (
                                <a
                                  href={item.repo_url}
                                  target="_blank"
                                  rel="noreferrer"
                                  className="code-mr-hook-repo-link"
                                  title={item.repo_url}
                                >
                                  <span className="code-mr-hook-repo-name">{item.repo_name}</span>
                                  <ExternalLink size={13} />
                                </a>
                              ) : (
                                item.repo_name
                              )}
                            </td>
                            <td>
                              {item.mr_url ? (
                                <a
                                  href={item.mr_url}
                                  target="_blank"
                                  rel="noreferrer"
                                  className="code-mr-hook-mr-link"
                                  title="在托管平台查看合并请求"
                                >
                                  <span className="code-mr-hook-mr-title">
                                    {item.title || `合并请求 #${item.mr_num}`}
                                  </span>
                                  <ExternalLink size={13} />
                                </a>
                              ) : (
                                <span className="code-mr-hook-mr-title-text">
                                  {item.title || `合并请求 #${item.mr_num}`}
                                </span>
                              )}
                            </td>
                            <td>
                              <div className="code-mr-hook-change-cell">
                                {item.is_proto_change ? (
                                  <span className="code-mr-hook-proto-badge">
                                    ⚡ 接口变更
                                  </span>
                                ) : (
                                  <span className="code-mr-hook-normal-badge">
                                    普通代码
                                  </span>
                                )}
                                {files.length > 0 && (
                                  <span
                                    className="code-mr-hook-proto-files"
                                    title={`变更文件列表：\n${files.join('\n')}`}
                                  >
                                    {files.length === 1
                                      ? files[0]
                                      : `${files[0]} 等 ${files.length} 个文件`}
                                  </span>
                                )}
                              </div>
                            </td>
                            <td>
                              <span className="code-mr-hook-branch-tag">{item.source_branch}</span>
                            </td>
                            <td>
                              <span className="code-mr-hook-branch-tag">{item.target_branch}</span>
                            </td>
                            <td className="code-mr-hook-cell-author">{item.author}</td>
                            <td>
                              <span className={getActionBadgeClass(item.action)}>
                                {item.action.toUpperCase()}
                              </span>
                            </td>
                            <td className="code-mr-hook-cell-time">
                              {item.created_at
                                ? item.created_at.replace('T', ' ').substring(0, 19)
                                : '-'}
                            </td>
                            <td className="code-mr-hook-cell-payload">
                              <button
                                type="button"
                                onClick={() => setViewingEvent(item)}
                                className="code-mr-hook-payload-btn"
                                title="查看原始 JSON"
                              >
                                <Code2 size={15} />
                              </button>
                            </td>
                          </tr>
                        );
                      })
                    )}
                  </tbody>
                </table>
              </div>
            )}

            {/* Pagination Footer */}
            {totalEventsDisplay > 0 && (
              <div className="code-page-pagination code-page-pagination--framed">
                <Pagination totalItems={totalEventsDisplay} defaultPageSize={25} />
              </div>
            )}
          </div>
        </>
      ) : (
        <MergeGateLogsTab
          apiBase={apiBase}
          token={token}
          isSuperAdmin={isSuperAdmin}
          onTotalChange={setGateLogsTotal}
        />
      )}

      {/* Modal Detail Payload View */}
      <Modal
        open={viewingEvent !== null}
        title="Webhook 原始 Payload 数据"
        subtitle={
          viewingEvent ? `事件ID: ${viewingEvent.id} | MR序号: #${viewingEvent.mr_num}` : undefined
        }
        onClose={() => setViewingEvent(null)}
        width="lg"
        footer={
          <div className="code-mr-hook-modal-footer">
            <button
              type="button"
              onClick={() => setViewingEvent(null)}
              className="btn btn-secondary"
            >
              关闭
            </button>
          </div>
        }
      >
        {viewingEvent && (
          <div className="code-mr-hook-modal-body">
            {viewingInterfaceFiles.length > 0 && (
              <div className="code-mr-hook-modal-proto-box">
                <strong className="code-mr-hook-modal-proto-title">
                  ⚡ 接口修改所涉文件：
                </strong>
                <div className="code-mr-hook-modal-proto-list">
                  {viewingInterfaceFiles.map((f, idx) => (
                    <div key={idx} className="code-mr-hook-modal-proto-item">
                      {f}
                    </div>
                  ))}
                </div>
              </div>
            )}
            <pre className="code-mr-hook-modal-pre">
              <code>{formatPayload(viewingEvent.payload)}</code>
            </pre>
          </div>
        )}
      </Modal>

      {/* 清理历史 MR 事件弹窗 */}
      <RetentionCleanupModal
        open={cleanModalOpen}
        onClose={() => setCleanModalOpen(false)}
        title="清理历史 MR 事件"
        description="清理将永久删除指定天数之前的 MR 实时事件记录（含原始 Webhook Payload），此操作不可撤销。系统后台默认每日自动清理超过 15 天的历史事件。"
        defaultDays={15}
        cleaning={cleaning}
        onConfirm={handleExecuteCleanEvents}
      />
    </div>
  );
}
