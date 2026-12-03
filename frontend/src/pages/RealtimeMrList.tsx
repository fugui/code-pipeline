import React, { useEffect, useState, useCallback } from 'react';
import { Pagination, usePagination, EmptyState, useToast } from '@code/common';
import { getErrorMessage, listRealtimeMrList, listRepos } from '../api';
import type { GitMr } from '../types';
import './RealtimeMrList.css';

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

interface RepoOption {
  id: number;
  name: string;
  project_id?: string;
}

interface RealtimeMrListProps {
  apiBase: string;
  token: string | null;
}

export default function RealtimeMrList({ apiBase, token }: RealtimeMrListProps) {
  const { showToast } = useToast();
  const [mrs, setMrs] = useState<GitMr[]>([]);
  const [repos, setRepos] = useState<RepoOption[]>([]);
  const [selectedRepoId, setSelectedRepoId] = useState<string>('');
  const [selectedState, setSelectedState] = useState<string>('');
  const [searchQuery, setSearchQuery] = useState<string>('');
  const [loading, setLoading] = useState(false);
  const [hasSynced, setHasSynced] = useState(false);
  const { page, pageSize, setPage } = usePagination({ defaultPageSize: 25 });

  // 获取所有仓库列表，以用于下拉筛选
  const fetchRepos = useCallback(() => {
    listRepos<RepoOption>({ page_size: 500 }, { apiBase, token })
      .then(data => {
        setRepos(data.items || []);
      })
      .catch(err => {
        console.error('Failed to fetch repos:', err);
      });
  }, [apiBase, token]);

  // 从后端实时向 Git 平台拉取合并请求数据
  const fetchMRs = useCallback(
    (repoIdFilter: string = '') => {
      setLoading(true);
      listRealtimeMrList(repoIdFilter || undefined, { apiBase, token })
        .then(data => {
          setMrs(Array.isArray(data) ? data : []);
          setPage(1); // 重置页码
          setHasSynced(true);
          showToast('已从 Git 托管平台同步最新 MR 数据', 'success');
        })
        .catch(err => {
          console.error('Failed to fetch MRs from Git:', err);
          showToast(getErrorMessage(err, '拉取 MR 数据失败'), 'error');
        })
        .finally(() => {
          setLoading(false);
        });
    },
    [apiBase, token, showToast],
  );

  useEffect(() => {
    fetchRepos();
  }, [fetchRepos]);

  const handleRepoChange = (e: React.ChangeEvent<HTMLSelectElement>) => {
    const val = e.target.value;
    setSelectedRepoId(val);
    setMrs([]);
    setHasSynced(false);
    setPage(1);
  };

  const getStatusBadgeClass = (state: string) => {
    const st = state.toLowerCase();
    if (st === 'opened' || st === 'open' || st === 'active') {
      return 'code-mr-list-status-badge code-mr-list-status-badge--open';
    }
    if (st === 'merged' || st === 'merge') {
      return 'code-mr-list-status-badge code-mr-list-status-badge--merged';
    }
    if (st === 'closed' || st === 'close' || st === 'rejected') {
      return 'code-mr-list-status-badge code-mr-list-status-badge--closed';
    }
    return 'code-mr-list-status-badge';
  };

  const getStatusText = (state: string) => {
    const st = state.toLowerCase();
    if (st === 'opened' || st === 'open') return '开启中';
    if (st === 'merged') return '已合并';
    if (st === 'closed') return '已关闭';
    return state.toUpperCase();
  };

  // 格式化展示时间，去除无用秒及T字符
  const formatTime = (timeStr: string) => {
    if (!timeStr) return '-';
    return timeStr.replace('T', ' ').substring(0, 16);
  };

  // 前端过滤：根据搜索标题和状态做动态筛选
  const filteredMRs = mrs.filter(mr => {
    const matchesSearch =
      searchQuery === '' ||
      mr.title.toLowerCase().includes(searchQuery.toLowerCase()) ||
      String(mr.iid).includes(searchQuery);

    const matchesState =
      selectedState === '' ||
      mr.state.toLowerCase() === selectedState.toLowerCase() ||
      (selectedState === 'opened' && mr.state.toLowerCase() === 'open') ||
      (selectedState === 'closed' && mr.state.toLowerCase() === 'close');

    return matchesSearch && matchesState;
  });

  // 前端分页
  const totalItems = filteredMRs.length;
  const paginatedMRs = filteredMRs.slice((page - 1) * pageSize, page * pageSize);

  return (
    <div className="code-page code-mr-list-page">
      {/* Header Info Panel */}
      <div className="code-page-header code-mr-list-header">
        <div className="code-mr-list-header-main">
          <h2 className="code-mr-list-title">Merge Request 全览</h2>
          <p className="code-mr-list-subtitle">
            在此展现从代码托管平台 (CodeArts CodeHub) 获取的所有历史合并请求。点击同步最新数据按钮即可手动刷新。
          </p>
        </div>
      </div>

      {/* Stats & Filters Card */}
      <div className="code-page-toolbar code-mr-list-toolbar">
        <div className="code-mr-list-filters">
          {/* 仓库筛选 */}
          <div className="code-mr-list-filter-field code-mr-list-filter-field--repo">
            <label className="code-mr-list-filter-label">选择代码仓</label>
            <select
              className="code-mr-list-select"
              value={selectedRepoId}
              onChange={handleRepoChange}
            >
              <option value="">全部代码仓</option>
              {repos.map(r => (
                <option key={r.id} value={r.id}>
                  {r.name}
                </option>
              ))}
            </select>
          </div>

          {/* 状态筛选 */}
          <div className="code-mr-list-filter-field code-mr-list-filter-field--state">
            <label className="code-mr-list-filter-label">状态过滤</label>
            <select
              className="code-mr-list-select"
              value={selectedState}
              onChange={e => {
                setSelectedState(e.target.value);
                setPage(1);
              }}
            >
              <option value="">全部状态</option>
              <option value="opened">开启中</option>
              <option value="merged">已合并</option>
              <option value="closed">已关闭</option>
            </select>
          </div>

          {/* 标题搜索 */}
          <div className="code-mr-list-filter-field code-mr-list-filter-field--search">
            <label className="code-mr-list-filter-label">模糊搜索</label>
            <input
              type="text"
              className="code-mr-list-input"
              placeholder="搜索标题或 MR 序号..."
              value={searchQuery}
              onChange={e => {
                setSearchQuery(e.target.value);
                setPage(1);
              }}
            />
          </div>
        </div>

        <div className="code-mr-list-actions">
          <span className="code-mr-list-count">
            共 <strong>{totalItems}</strong> 个合并请求
          </span>
          <button
            type="button"
            className="code-mr-list-sync-btn"
            onClick={() => fetchMRs(selectedRepoId)}
            disabled={loading}
          >
            <RefreshIcon className={loading ? 'code-mr-list-spin' : ''} />
            同步最新数据
          </button>
        </div>
      </div>

      {/* Table Card */}
      <div className="code-card code-page-main-card code-mr-list-table-card">
        {loading ? (
          <div className="code-page-state code-mr-list-loading">
            <div className="code-mr-list-spinner" />
            正在拉取三方 Git 平台最新 MR 数据，请稍候...
          </div>
        ) : (
          <div className="code-table-wrap code-table-wrap--borderless">
            <table className="table">
              <thead>
                <tr>
                  <th className="code-mr-list-col-iid">序号</th>
                  <th className="code-mr-list-col-repo">代码仓</th>
                  <th>合并请求 (MR) 标题</th>
                  <th className="code-mr-list-col-branch">源分支</th>
                  <th className="code-mr-list-col-branch">目标分支</th>
                  <th className="code-mr-list-col-author">创建人</th>
                  <th className="code-mr-list-col-status">状态</th>
                  <th className="code-mr-list-col-created">创建时间</th>
                  <th className="code-mr-list-col-updated">更新时间</th>
                </tr>
              </thead>
              <tbody>
                {paginatedMRs.length === 0 ? (
                  <EmptyState
                    inTable
                    colSpan={9}
                    type={hasSynced ? 'data' : 'search'}
                    title={!hasSynced ? '暂无数据，请同步最新合并请求' : '暂无相关的 Merge Request 记录'}
                    description={
                      !hasSynced
                        ? '点击右上角“同步最新数据”按钮即可实时拉取三方合并请求列表。'
                        : '未检索到匹配的合并请求。'
                    }
                    action={
                      !hasSynced ? (
                        <button
                          type="button"
                          className="btn btn-primary code-mr-list-empty-btn"
                          onClick={() => fetchMRs(selectedRepoId)}
                        >
                          立即同步数据
                        </button>
                      ) : undefined
                    }
                  />
                ) : (
                  paginatedMRs.map(item => (
                    <tr key={item.id} className="code-mr-list-row">
                      <td className="code-mr-list-cell-iid">!{item.iid}</td>
                      <td className="code-mr-list-cell-repo">
                        <span className="code-mr-list-repo-name" title={item.repo_name}>
                          {item.repo_name}
                        </span>
                      </td>
                      <td>
                        {item.web_url ? (
                          <a
                            href={item.web_url}
                            target="_blank"
                            rel="noreferrer"
                            className="code-mr-list-mr-link"
                            title="在新标签页中打开托管平台合并请求"
                          >
                            <span className="code-mr-list-mr-title">{item.title}</span>
                            <ExternalLinkIcon />
                          </a>
                        ) : (
                          <span className="code-mr-list-mr-title-text">{item.title}</span>
                        )}
                      </td>
                      <td>
                        <span className="code-mr-list-branch-tag">{item.source_branch}</span>
                      </td>
                      <td>
                        <span className="code-mr-list-branch-tag">{item.target_branch}</span>
                      </td>
                      <td className="code-mr-list-cell-author">
                        {item.author.name || item.author.username || '匿名'}
                      </td>
                      <td>
                        <span className={getStatusBadgeClass(item.state)}>
                          {getStatusText(item.state)}
                        </span>
                      </td>
                      <td className="code-mr-list-cell-time">{formatTime(item.created_at)}</td>
                      <td className="code-mr-list-cell-time code-mr-list-cell-time--end">
                        {formatTime(item.updated_at)}
                      </td>
                    </tr>
                  ))
                )}
              </tbody>
            </table>
          </div>
        )}

        {/* Pagination Footer */}
        {!loading && totalItems > 0 && (
          <div className="code-page-pagination code-page-pagination--framed">
            <Pagination totalItems={totalItems} defaultPageSize={25} />
          </div>
        )}
      </div>
    </div>
  );
}
