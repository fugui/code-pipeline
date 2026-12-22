import React, { useCallback, useEffect, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import {
  Modal,
  Pagination,
  StatusTag,
  resolveRepoWebUrl,
  usePagination,
  useToast,
} from '@code/common';
import { ExternalLink, FileText, History, RefreshCw, Trash2, X } from 'lucide-react';
import { MergeGateLog } from '../../types';
import { cleanupMergeGateLogs, getErrorMessage, listMergeGateLogs } from '../../api';

export interface MergeGateLogsTabProps {
  apiBase: string;
  token: string | null;
  isSuperAdmin: boolean;
  onTotalChange?: (total: number) => void;
}

type PassedFilter = 'all' | 'false' | 'true';

const PASSED_OPTIONS: { value: PassedFilter; label: string }[] = [
  { value: 'all', label: '全部' },
  { value: 'false', label: '仅看拒绝' },
  { value: 'true', label: '仅看通过' },
];

const formatTime = (ts: string): string => {
  if (!ts) return '-';
  try {
    return new Date(ts).toLocaleString('zh-CN');
  } catch {
    return ts;
  }
};

export const MergeGateLogsTab: React.FC<MergeGateLogsTabProps> = ({
  apiBase,
  token,
  isSuperAdmin,
  onTotalChange,
}) => {
  const { showToast } = useToast();
  const [searchParams, setSearchParams] = useSearchParams();
  const { page: logPage, pageSize: logPageSize } = usePagination({
    defaultPageSize: 25,
  });

  const urlUsername = searchParams.get('username') || '';
  const urlProjectId = searchParams.get('project_id') || '';
  const rawPassed = searchParams.get('passed');
  const passedFilter: PassedFilter =
    rawPassed === 'true' || rawPassed === 'false' ? rawPassed : 'all';

  const [usernameInput, setUsernameInput] = useState(urlUsername);
  const [projectInput, setProjectInput] = useState(urlProjectId);

  const [gateLogs, setGateLogs] = useState<MergeGateLog[]>([]);
  const [gateLogTotal, setGateLogTotal] = useState(0);
  const [gateLogLoading, setGateLogLoading] = useState(false);

  const [viewingLog, setViewingLog] = useState<MergeGateLog | null>(null);
  const [cleanDays, setCleanDays] = useState(30);
  const [cleaning, setCleaning] = useState(false);
  const [cleanModalOpen, setCleanModalOpen] = useState(false);

  useEffect(() => {
    setUsernameInput(urlUsername);
  }, [urlUsername]);

  useEffect(() => {
    setProjectInput(urlProjectId);
  }, [urlProjectId]);

  useEffect(() => {
    const trimmedUser = usernameInput.trim();
    const trimmedProject = projectInput.trim();
    if (trimmedUser === urlUsername && trimmedProject === urlProjectId) {
      return;
    }
    const timer = window.setTimeout(() => {
      setSearchParams(
        prev => {
          const next = new URLSearchParams(prev);
          if (trimmedUser) {
            next.set('username', trimmedUser);
          } else {
            next.delete('username');
          }
          if (trimmedProject) {
            next.set('project_id', trimmedProject);
          } else {
            next.delete('project_id');
          }
          next.delete('page');
          return next;
        },
        { replace: true },
      );
    }, 300);
    return () => window.clearTimeout(timer);
  }, [usernameInput, projectInput, urlUsername, urlProjectId, setSearchParams]);

  const fetchGateLogs = useCallback(async () => {
    setGateLogLoading(true);
    try {
      const data = await listMergeGateLogs(
        {
          page: logPage,
          page_size: logPageSize,
          username: urlUsername || undefined,
          passed: passedFilter,
          project_id: urlProjectId || undefined,
        },
        { apiBase, token },
      );
      const nextTotal = data.total || 0;
      setGateLogs(data.items || []);
      setGateLogTotal(nextTotal);
      onTotalChange?.(nextTotal);
    } catch (err) {
      console.error('Failed to fetch gate logs:', err);
      showToast(getErrorMessage(err, '获取门禁日志失败'), 'error');
    } finally {
      setGateLogLoading(false);
    }
  }, [
    apiBase,
    token,
    logPage,
    logPageSize,
    urlUsername,
    passedFilter,
    urlProjectId,
    onTotalChange,
    showToast,
  ]);

  useEffect(() => {
    fetchGateLogs();
  }, [fetchGateLogs]);

  const handlePassedChange = (nextVal: PassedFilter) => {
    if (nextVal === passedFilter) return;
    setSearchParams(
      prev => {
        const next = new URLSearchParams(prev);
        if (nextVal === 'all') {
          next.delete('passed');
        } else {
          next.set('passed', nextVal);
        }
        next.delete('page');
        return next;
      },
      { replace: true },
    );
  };

  const handleClearFilters = () => {
    setUsernameInput('');
    setProjectInput('');
    setSearchParams(
      prev => {
        const next = new URLSearchParams();
        next.set('tab', 'gate-logs');
        const pageSize = prev.get('pageSize');
        if (pageSize) {
          next.set('pageSize', pageSize);
        }
        return next;
      },
      { replace: true },
    );
  };

  const handleExecuteClean = async () => {
    if (cleanDays <= 0) {
      showToast('保留天数必须大于 0', 'warning');
      return;
    }
    setCleaning(true);
    try {
      const data = await cleanupMergeGateLogs(cleanDays, { apiBase, token });
      showToast(data.message || '门禁日志已成功清理', 'success');
      setCleanModalOpen(false);
      if (logPage !== 1) {
        setSearchParams(
          prev => {
            const next = new URLSearchParams(prev);
            next.delete('page');
            return next;
          },
          { replace: true },
        );
      } else {
        fetchGateLogs();
      }
    } catch (err) {
      showToast(getErrorMessage(err, '清理日志失败'), 'error');
    } finally {
      setCleaning(false);
    }
  };

  const hasActiveFilters = Boolean(
    usernameInput.trim() || projectInput.trim() || passedFilter !== 'all',
  );

  const renderRepoCell = (log: MergeGateLog) => {
    const repoWebUrl = resolveRepoWebUrl(log.repo_url);
    if (log.repo_name) {
      if (repoWebUrl) {
        return (
          <a
            href={repoWebUrl}
            target="_blank"
            rel="noopener noreferrer"
            className="code-mr-hook-repo-link"
            title={repoWebUrl}
          >
            <span className="code-mr-hook-repo-name">{log.repo_name}</span>
            <ExternalLink size={12} />
          </a>
        );
      }
      return <span>{log.repo_name}</span>;
    }
    return <span className="code-mr-hook-gate-muted">{log.project_id}</span>;
  };

  const renderMrCell = (log: MergeGateLog) => {
    const repoWebUrl = resolveRepoWebUrl(log.repo_url);
    const mrUrl = repoWebUrl
      ? `${repoWebUrl.replace(/\.git$/, '')}/-/merge_requests/${log.mr_iid}`
      : '';
    if (mrUrl) {
      return (
        <a
          href={mrUrl}
          target="_blank"
          rel="noopener noreferrer"
          className="code-mr-hook-mr-link code-mr-hook-gate-mono"
          title={`打开 MR !${log.mr_iid}`}
        >
          <span>!{log.mr_iid}</span>
          <ExternalLink size={12} />
        </a>
      );
    }
    return <span className="code-mr-hook-gate-mono">!{log.mr_iid}</span>;
  };

  return (
    <>
      <div className="code-page-toolbar code-mr-hook-toolbar">
        <div className="code-mr-hook-filters">
          <div className="code-mr-hook-filter-field">
            <label className="code-mr-hook-filter-label">操作人 / 用户名</label>
            <input
              type="text"
              className="code-mr-hook-input"
              placeholder="搜索用户名..."
              value={usernameInput}
              onChange={e => setUsernameInput(e.target.value)}
            />
          </div>
          <div className="code-mr-hook-filter-field">
            <label className="code-mr-hook-filter-label">代码仓名称 / ID</label>
            <input
              type="text"
              className="code-mr-hook-input"
              placeholder="搜索仓库名称..."
              value={projectInput}
              onChange={e => setProjectInput(e.target.value)}
            />
          </div>
          <div className="code-mr-hook-filter-field code-mr-hook-filter-field--auto">
            <label className="code-mr-hook-filter-label">校验结果</label>
            <div className="code-mr-hook-gate-segmented" role="group" aria-label="校验结果筛选">
              {PASSED_OPTIONS.map(opt => (
                <button
                  key={opt.value}
                  type="button"
                  className={`code-mr-hook-gate-seg-btn ${
                    passedFilter === opt.value ? 'code-mr-hook-gate-seg-btn--active' : ''
                  }`}
                  onClick={() => handlePassedChange(opt.value)}
                >
                  {opt.label}
                </button>
              ))}
            </div>
          </div>
          {hasActiveFilters && (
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
            共 <strong>{gateLogTotal}</strong> 条门禁记录
          </span>
          <button
            type="button"
            className="code-mr-hook-refresh-btn"
            onClick={fetchGateLogs}
            disabled={gateLogLoading}
          >
            <RefreshCw size={15} className={gateLogLoading ? 'code-mr-hook-spin' : ''} />
            手动刷新
          </button>
          {isSuperAdmin && (
            <button
              type="button"
              className="btn btn-danger btn-small code-mr-hook-clean-btn"
              onClick={() => setCleanModalOpen(true)}
            >
              <Trash2 size={14} />
              清理历史日志
            </button>
          )}
        </div>
      </div>

      <div className="code-card code-page-main-card code-mr-hook-table-card">
        {gateLogLoading && gateLogs.length === 0 ? (
          <div className="code-page-state code-mr-hook-loading">
            <div className="code-mr-hook-spinner" />
            门禁日志加载中，请稍候...
          </div>
        ) : (
          <div className="code-table-wrap code-table-wrap--borderless">
            <table className="table">
              <thead>
                <tr>
                  <th className="code-mr-hook-col-time code-mr-hook-col-first">时间</th>
                  <th className="code-mr-hook-col-repo">代码仓</th>
                  <th className="code-mr-hook-gate-col-mr">MR IID</th>
                  <th className="code-mr-hook-col-author">操作人</th>
                  <th className="code-mr-hook-gate-col-result">结果</th>
                  <th className="code-mr-hook-gate-col-interceptor">拦截器</th>
                  <th>拦截 / 放行消息</th>
                  <th className="code-mr-hook-col-payload">详情</th>
                </tr>
              </thead>
              <tbody>
                {gateLogs.length === 0 ? (
                  <tr>
                    <td colSpan={8} className="code-mr-hook-empty-cell">
                      <History size={28} className="code-mr-hook-empty-icon" />
                      <div>暂无匹配的门禁拦截日志。</div>
                    </td>
                  </tr>
                ) : (
                  gateLogs.map(log => (
                    <tr key={log.id} className="code-mr-hook-row">
                      <td className="code-mr-hook-cell-time code-mr-hook-col-first">
                        {formatTime(log.created_at)}
                      </td>
                      <td className="code-mr-hook-cell-repo">{renderRepoCell(log)}</td>
                      <td>{renderMrCell(log)}</td>
                      <td className="code-mr-hook-cell-author">
                        {log.user_name ? (
                          <span>
                            {log.user_name}
                            {log.employee_id ? ` (${log.employee_id})` : ''}
                          </span>
                        ) : (
                          <span className="code-mr-hook-gate-mono code-mr-hook-gate-muted">
                            {log.username}
                          </span>
                        )}
                      </td>
                      <td>
                        <StatusTag
                          status={log.passed ? 'success' : 'error'}
                          text={log.passed ? '通过' : '拒绝'}
                          size="sm"
                        />
                      </td>
                      <td className="code-mr-hook-gate-text">{log.interceptor || '-'}</td>
                      <td
                        className="code-mr-hook-gate-message"
                        title={log.message || undefined}
                      >
                        <button
                          type="button"
                          className="code-mr-hook-gate-msg-btn"
                          onClick={() => setViewingLog(log)}
                        >
                          {log.message || '-'}
                        </button>
                      </td>
                      <td className="code-mr-hook-cell-payload">
                        <button
                          type="button"
                          className="code-mr-hook-payload-btn"
                          title="查看完整拦截详情"
                          onClick={() => setViewingLog(log)}
                        >
                          <FileText size={15} />
                        </button>
                      </td>
                    </tr>
                  ))
                )}
              </tbody>
            </table>
          </div>
        )}

        {gateLogTotal > 0 && (
          <div className="code-page-pagination code-page-pagination--framed">
            <Pagination totalItems={gateLogTotal} defaultPageSize={25} />
          </div>
        )}
      </div>

      {/* 门禁日志详情弹窗 */}
      <Modal
        open={viewingLog !== null}
        onClose={() => setViewingLog(null)}
        title="门禁校验详情"
        subtitle={
          viewingLog
            ? `记录 ID: #${viewingLog.id} | MR !${viewingLog.mr_iid} | ${formatTime(viewingLog.created_at)}`
            : undefined
        }
        width="lg"
        footer={
          <div className="code-mr-hook-modal-footer">
            <button
              type="button"
              className="btn btn-secondary"
              onClick={() => setViewingLog(null)}
            >
              关闭
            </button>
          </div>
        }
      >
        {viewingLog && (
          <div className="code-mr-hook-modal-body">
            <div className="code-mr-hook-gate-detail-grid">
              <div className="code-mr-hook-gate-detail-item">
                <span className="code-mr-hook-gate-detail-label">代码仓</span>
                <div>{renderRepoCell(viewingLog)}</div>
              </div>
              <div className="code-mr-hook-gate-detail-item">
                <span className="code-mr-hook-gate-detail-label">合并请求</span>
                <div>{renderMrCell(viewingLog)}</div>
              </div>
              <div className="code-mr-hook-gate-detail-item">
                <span className="code-mr-hook-gate-detail-label">操作人</span>
                <div>
                  {viewingLog.user_name
                    ? `${viewingLog.user_name}${viewingLog.employee_id ? ` (${viewingLog.employee_id})` : ''}`
                    : viewingLog.username || '-'}
                </div>
              </div>
              <div className="code-mr-hook-gate-detail-item">
                <span className="code-mr-hook-gate-detail-label">校验结果</span>
                <div>
                  <StatusTag
                    status={viewingLog.passed ? 'success' : 'error'}
                    text={viewingLog.passed ? '通过' : '拒绝'}
                    size="sm"
                  />
                </div>
              </div>
              <div className="code-mr-hook-gate-detail-item">
                <span className="code-mr-hook-gate-detail-label">拦截器</span>
                <div className="code-mr-hook-gate-mono">{viewingLog.interceptor || '-'}</div>
              </div>
              <div className="code-mr-hook-gate-detail-item">
                <span className="code-mr-hook-gate-detail-label">校验时间</span>
                <div>{formatTime(viewingLog.created_at)}</div>
              </div>
            </div>
            <div>
              <span className="code-mr-hook-gate-detail-label code-mr-hook-gate-detail-label--block">
                完整消息
              </span>
              <pre className="code-mr-hook-modal-pre">{viewingLog.message || '（无消息）'}</pre>
            </div>
          </div>
        )}
      </Modal>

      {/* 清理历史日志弹窗 */}
      <Modal
        open={cleanModalOpen}
        onClose={() => setCleanModalOpen(false)}
        title="清理门禁拦截日志"
        width="sm"
        footer={
          <div className="code-mr-hook-modal-footer code-mr-hook-modal-footer--gap">
            <button
              type="button"
              className="btn btn-secondary"
              onClick={() => setCleanModalOpen(false)}
              disabled={cleaning}
            >
              取消
            </button>
            <button
              type="button"
              className="btn btn-danger"
              onClick={handleExecuteClean}
              disabled={cleaning}
            >
              {cleaning ? '正在清理...' : '确认执行清理'}
            </button>
          </div>
        }
      >
        <p className="code-mr-hook-clean-desc">
          清理将永久删除指定天数之前的门禁拦截日志记录，此操作不可撤销。
        </p>
        <div>
          <label className="code-mr-hook-clean-label">保留最近天数：</label>
          <div className="code-mr-hook-clean-input-row">
            <input
              type="number"
              min="1"
              max="3650"
              className="code-input code-mr-hook-clean-input"
              value={cleanDays}
              onChange={e => setCleanDays(Math.max(1, parseInt(e.target.value, 10) || 1))}
            />
            <span className="code-mr-hook-clean-unit">天以前的记录将被删除</span>
          </div>
        </div>
      </Modal>
    </>
  );
};
