import React, { useMemo, useState } from 'react'
import { AlertTriangle, RefreshCw, Search, ShieldCheck, Users, X } from 'lucide-react'
import { formatLastCommitTime, type ManagedRepoMember, type ManagedRepoMembersResponse } from '../types'

export interface DrawerAclTabProps {
  membersData: ManagedRepoMembersResponse | null
  isLoading: boolean
  error: string
  onRefresh: () => void
}

type MemberFilterMode = 'all' | 'direct' | 'inherited' | 'committer'

function getAccessLevelMeta(level: number): { label: string; className: string } {
  if (level >= 50) return { label: 'Owner', className: 'code-mrepo-pill code-mrepo-pill--danger' }
  if (level >= 40) return { label: 'Maintainer', className: 'code-mrepo-pill code-mrepo-pill--warning' }
  if (level >= 30) return { label: 'Developer', className: 'code-mrepo-pill code-mrepo-pill--primary' }
  if (level >= 20) return { label: 'Reporter', className: 'code-mrepo-pill code-mrepo-pill--muted' }
  if (level >= 10) return { label: 'Guest', className: 'code-mrepo-pill code-mrepo-pill--muted' }
  return { label: `Level ${level}`, className: 'code-mrepo-pill code-mrepo-pill--muted' }
}

function formatExpiry(raw?: string | null): string {
  if (!raw) return '长期有效'
  const datePart = raw.includes('T') ? raw.split('T')[0] : raw
  return datePart || '长期有效'
}

function matchesSearch(member: ManagedRepoMember, keyword: string): boolean {
  const q = keyword.trim().toLowerCase()
  if (!q) return true
  const candidates = [
    member.name,
    member.name_cn,
    member.username,
    member.email,
    member.inherit_from,
    member.inherit_from_path,
    ...(Array.isArray(member.role_names) ? member.role_names : []),
  ]
  return candidates.some(v => v && v.toLowerCase().includes(q))
}

export const DrawerAclTab: React.FC<DrawerAclTabProps> = ({
  membersData,
  isLoading,
  error,
  onRefresh,
}) => {
  const [searchQuery, setSearchQuery] = useState('')
  const [filterMode, setFilterMode] = useState<MemberFilterMode>('all')

  const items = useMemo(() => membersData?.items ?? [], [membersData])
  const summary = membersData?.summary ?? { total: 0, direct: 0, inherited: 0, committer: 0 }

  const filteredItems = useMemo(() => {
    return items.filter(m => {
      if (filterMode === 'direct' && !m.is_current_source_member) return false
      if (filterMode === 'inherited' && m.is_current_source_member) return false
      if (filterMode === 'committer' && !m.is_committer) return false
      return matchesSearch(m, searchQuery)
    })
  }, [items, filterMode, searchQuery])

  return (
    <div className="code-mrepo-tab-panel">
      <div className="flex-between code-mrepo-member-header">
        <div className="code-mrepo-member-header-text">
          <span className="code-mrepo-acl-desc">
            实时同步自远端托管平台（只读视图，成员变更请前往托管平台或 Committer 管理维护）。
          </span>
          {membersData?.fetched_at && (
            <span className="code-mrepo-member-fetched">
              最近拉取：{formatLastCommitTime(membersData.fetched_at)}
            </span>
          )}
        </div>
        <button
          type="button"
          onClick={onRefresh}
          disabled={isLoading}
          className="btn btn-secondary btn-small"
          title="重新从远端托管平台拉取最新成员列表"
        >
          <RefreshCw size={13} className={isLoading ? 'animate-spin' : ''} />
          {isLoading ? '拉取中...' : '刷新成员'}
        </button>
      </div>

      {/* 统计摘要 */}
      <div className="code-mrepo-drawer-summary code-mrepo-member-summary">
        <div className="code-mrepo-drawer-summary-item">
          <span className="code-mrepo-meta-label">总成员数</span>
          <span className="code-mrepo-member-stat-num">{summary.total}</span>
        </div>
        <div className="code-mrepo-drawer-summary-item">
          <span className="code-mrepo-meta-label">直属成员</span>
          <span className="code-mrepo-member-stat-num code-mrepo-member-stat-num--primary">
            {summary.direct}
          </span>
        </div>
        <div className="code-mrepo-drawer-summary-item">
          <span className="code-mrepo-meta-label">组继承成员</span>
          <span className="code-mrepo-member-stat-num">{summary.inherited}</span>
        </div>
        <div className="code-mrepo-drawer-summary-item">
          <span className="code-mrepo-meta-label">Committer</span>
          <span className="code-mrepo-member-stat-num code-mrepo-member-stat-num--success">
            {summary.committer}
          </span>
        </div>
      </div>

      {/* 本地检索与来源筛选 */}
      <div className="code-mrepo-member-toolbar">
        <div className="code-mrepo-search-wrap--inline">
          <Search size={14} className="code-mrepo-search-icon" />
          <input
            type="text"
            placeholder="搜索姓名、账号、邮箱、角色或继承组..."
            value={searchQuery}
            onChange={(e) => setSearchQuery(e.target.value)}
            className="code-input code-mrepo-search-input"
            aria-label="搜索仓库成员"
          />
          {searchQuery && (
            <button
              type="button"
              onClick={() => setSearchQuery('')}
              className="code-mrepo-search-clear"
              aria-label="清空成员搜索"
            >
              <X size={13} />
            </button>
          )}
        </div>

        <div className="code-mrepo-kpi-group" role="tablist" aria-label="成员来源筛选">
          {(
            [
              { key: 'all', label: `全部 (${summary.total})` },
              { key: 'direct', label: `直属 (${summary.direct})` },
              { key: 'inherited', label: `继承 (${summary.inherited})` },
              { key: 'committer', label: `Committer (${summary.committer})` },
            ] as ReadonlyArray<{ key: MemberFilterMode; label: string }>
          ).map(opt => (
            <button
              key={opt.key}
              type="button"
              role="tab"
              aria-selected={filterMode === opt.key}
              onClick={() => setFilterMode(opt.key)}
              className={`code-mrepo-kpi-chip${filterMode === opt.key ? ' code-mrepo-kpi-chip--active' : ''}`}
            >
              {opt.label}
            </button>
          ))}
        </div>
      </div>

      {/* 错误提示 */}
      {error && (
        <div className="code-mrepo-member-error">
          <div className="code-mrepo-cell-row">
            <AlertTriangle size={14} />
            <span>{error}</span>
          </div>
          <button type="button" onClick={onRefresh} disabled={isLoading} className="btn btn-secondary btn-small">
            重新拉取
          </button>
        </div>
      )}

      {/* 成员表格 */}
      <div className="code-mrepo-subtable-wrap">
        <table className="table code-mrepo-subtable">
          <thead>
            <tr>
              <th>成员信息</th>
              <th>权限与角色</th>
              <th>成员来源</th>
              <th>到期时间 / 状态</th>
            </tr>
          </thead>
          <tbody>
            {isLoading && !membersData ? (
              <tr>
                <td colSpan={4} className="code-mrepo-member-empty">
                  正在从远端托管平台拉取成员列表...
                </td>
              </tr>
            ) : filteredItems.length === 0 ? (
              <tr>
                <td colSpan={4} className="code-mrepo-member-empty">
                  <div className="code-mrepo-member-empty-inner">
                    <Users size={18} />
                    <span>
                      {error
                        ? '暂未获取到成员数据，请点击上方“重新拉取”重试。'
                        : items.length === 0
                          ? '远端托管平台暂无该代码仓的成员记录。'
                          : '没有符合当前搜索或筛选条件的成员。'}
                    </span>
                  </div>
                </td>
              </tr>
            ) : (
              filteredItems.map(m => {
                const levelMeta = getAccessLevelMeta(m.access_level)
                const displayName = m.name_cn || m.name || m.username || `#${m.id}`
                const extraRoles = (m.role_names || []).filter(
                  r => r.toLowerCase() !== levelMeta.label.toLowerCase(),
                )
                const inheritLabel = m.inherit_from_path || m.inherit_from || '上级代码组'
                return (
                  <tr key={`${m.id}-${m.username}`}>
                    <td>
                      <div className="code-mrepo-member-cell">
                        <div className="code-mrepo-cell-row">
                          <span className="code-mrepo-acl-name">{displayName}</span>
                          {m.is_committer && (
                            <span className="code-mrepo-pill code-mrepo-pill--success">
                              <ShieldCheck size={11} /> Committer
                            </span>
                          )}
                        </div>
                        <div className="code-mrepo-member-sub">
                          {m.username && <span>@{m.username}</span>}
                          {m.email && <span>{m.email}</span>}
                        </div>
                      </div>
                    </td>
                    <td>
                      <div className="code-mrepo-cell-row">
                        <span className={levelMeta.className}>{levelMeta.label}</span>
                        {extraRoles.map(role => (
                          <span key={role} className="code-mrepo-pill code-mrepo-pill--info">
                            {role}
                          </span>
                        ))}
                      </div>
                    </td>
                    <td>
                      {m.is_current_source_member ? (
                        <span className="code-mrepo-pill code-mrepo-pill--primary">直属成员</span>
                      ) : (
                        <span
                          className="code-mrepo-pill code-mrepo-pill--muted code-mrepo-member-inherit"
                          title={`继承自：${inheritLabel}`}
                        >
                          继承 · {inheritLabel}
                        </span>
                      )}
                    </td>
                    <td>
                      <div className="code-mrepo-cell-row">
                        <span className="text-secondary">{formatExpiry(m.expires_at)}</span>
                        {m.state && m.state.toLowerCase() !== 'active' && (
                          <span className="code-mrepo-pill code-mrepo-pill--warning">{m.state}</span>
                        )}
                      </div>
                    </td>
                  </tr>
                )
              })
            )}
          </tbody>
        </table>
      </div>
    </div>
  )
}
