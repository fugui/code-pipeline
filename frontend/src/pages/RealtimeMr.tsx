import { useEffect, useState, useCallback } from 'react';
import { useSearchParams } from 'react-router-dom';
import { Modal, Pagination, usePagination, useToast } from '@code/common';
import { getErrorMessage, listRealtimeMrHooks } from '../api';
import type { MrEvent } from '../types';
import './RealtimeMr.css';

// Premium SVG Icons
const RefreshIcon = ({ className = '' }) => (
  <svg
    className={className}
    width="16"
    height="16"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    strokeWidth="2.5"
    strokeLinecap="round"
    strokeLinejoin="round"
  >
    <path d="M21.5 2v6h-6M21.34 15.57a10 10 0 1 1-.57-8.38l5.67-5.67" />
  </svg>
);

const ExternalLinkIcon = () => (
  <svg
    width="13"
    height="13"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    strokeWidth="2.5"
    strokeLinecap="round"
    strokeLinejoin="round"
  >
    <path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6" />
    <polyline points="15 3 21 3 21 9" />
    <line x1="10" y1="14" x2="21" y2="3" />
  </svg>
);

const CodeIcon = () => (
  <svg
    width="15"
    height="15"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    strokeWidth="2"
    strokeLinecap="round"
    strokeLinejoin="round"
  >
    <polyline points="16 18 22 12 16 6" />
    <polyline points="8 6 2 12 8 18" />
  </svg>
);

interface RealtimeMrProps {
  apiBase: string;
  token: string | null;
}

const parseInterfaceFiles = (raw?: string): string[] => {
  if (!raw) return [];
  try {
    const parsed: unknown = JSON.parse(raw);
    if (Array.isArray(parsed)) {
      return parsed.filter((item): item is string => typeof item === 'string');
    }
  } catch {
    // ignore invalid json
  }
  return [];
};

export default function RealtimeMr({ apiBase, token }: RealtimeMrProps) {
  const { showToast } = useToast();
  const [searchParams, setSearchParams] = useSearchParams();
  const { page, pageSize } = usePagination({ defaultPageSize: 25 });
  const repoFilter = searchParams.get('repo') || '';
  const authorFilter = searchParams.get('author') || '';

  const [items, setItems] = useState<MrEvent[]>([]);
  const [totalItems, setTotalItems] = useState(0);
  const [loading, setLoading] = useState(false);

  // Modal detail view state
  const [viewingEvent, setViewingEvent] = useState<MrEvent | null>(null);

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
        setTotalItems(data.total || 0);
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
    fetchEvents();
  }, [fetchEvents]);

  const handleFilterChange = (key: string, val: string) => {
    setSearchParams(
      prev => {
        const next = new URLSearchParams(prev);
        if (val) {
          next.set(key, val);
        } else {
          next.delete(key);
        }
        next.delete('page');
        return next;
      },
      { replace: true },
    );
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

  return (
    <div className="code-page code-mr-hook-page">
      {/* Header Info Panel */}
      <div className="code-page-header code-mr-hook-header">
        <div className="code-mr-hook-header-main">
          <div className="code-mr-hook-header-title-row">
            <h2 className="code-mr-hook-title">Merge Request 实时事件流</h2>
            <span className="code-mr-hook-live-badge">
              <span className="code-mr-hook-live-dot" />
              LIVE 实时监听中
            </span>
          </div>
          <p className="code-mr-hook-subtitle">
            系统已自动对接研发托管平台 Webhook，实现对合并请求的秒级捕获与自动化质量卡口校验。
          </p>
        </div>
      </div>

      {/* Stats & Filters Card */}
      <div className="code-page-toolbar code-mr-hook-toolbar">
        <div className="code-mr-hook-filters">
          <div className="code-mr-hook-filter-field">
            <label className="code-mr-hook-filter-label">代码仓名称</label>
            <input
              type="text"
              className="code-mr-hook-input"
              placeholder="搜索代码仓..."
              value={repoFilter}
              onChange={e => handleFilterChange('repo', e.target.value)}
            />
          </div>
          <div className="code-mr-hook-filter-field">
            <label className="code-mr-hook-filter-label">提交人 / 责任人</label>
            <input
              type="text"
              className="code-mr-hook-input"
              placeholder="搜索推送作者..."
              value={authorFilter}
              onChange={e => handleFilterChange('author', e.target.value)}
            />
          </div>
          {(repoFilter || authorFilter) && (
            <button
              type="button"
              className="code-mr-hook-clear-btn"
              onClick={() => setSearchParams(new URLSearchParams(), { replace: true })}
            >
              <RefreshIcon />
              清除筛选
            </button>
          )}
        </div>

        <div className="code-mr-hook-actions">
          <span className="code-mr-hook-count">
            已接收 <strong>{totalItems}</strong> 个实时推送事件
          </span>
          <button
            type="button"
            className="code-mr-hook-refresh-btn"
            onClick={fetchEvents}
            disabled={loading}
          >
            <RefreshIcon className={loading ? 'code-mr-hook-spin' : ''} />
            手动刷新
          </button>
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
                          #{(page - 1) * 15 + idx + 1}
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
                              <ExternalLinkIcon />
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
                              <ExternalLinkIcon />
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
                                {files.length === 1 ? files[0] : `${files[0]} 等 ${files.length} 个文件`}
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
                          {item.created_at ? item.created_at.replace('T', ' ').substring(0, 19) : '-'}
                        </td>
                        <td className="code-mr-hook-cell-payload">
                          <button
                            type="button"
                            onClick={() => setViewingEvent(item)}
                            className="code-mr-hook-payload-btn"
                            title="查看原始 JSON"
                          >
                            <CodeIcon />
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
        {totalItems > 0 && (
          <div className="code-page-pagination code-page-pagination--framed">
            <Pagination totalItems={totalItems} defaultPageSize={25} />
          </div>
        )}
      </div>

      {/* Modal Detail Payload View */}
      <Modal
        open={viewingEvent !== null}
        title="Webhook 原始 Payload 数据"
        subtitle={viewingEvent ? `事件ID: ${viewingEvent.id} | MR序号: #${viewingEvent.mr_num}` : undefined}
        onClose={() => setViewingEvent(null)}
        width="lg"
        footer={
          <div className="code-mr-hook-modal-footer">
            <button type="button" onClick={() => setViewingEvent(null)} className="btn btn-secondary">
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
    </div>
  );
}
