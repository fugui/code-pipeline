import React from 'react'
import {
  EmptyState,
  Pagination,
  getDepartmentDisplayPath,
  getShortDepartmentPath,
} from '@code/common'
import {
  AlertTriangle,
  Archive,
  CheckCircle2,
  Edit3,
  ExternalLink,
  FolderPlus,
  GitBranch,
  Layers,
  Plus,
  RefreshCw,
  RotateCcw,
  Shield,
} from 'lucide-react'
import type { ManagedDrawerTab, ManagedRepoLinkageItem } from '../../../utils/managedRepoLinkage'
import { getComplianceGradeTone } from '../../../utils/complianceHelpers'
import type { RepoComplianceReport } from '../../../types'
import {
  MACHINE_TYPE_LABEL_MAP,
  formatLastCommitTime,
  type ManagedRepository,
  type RepoSortField,
  type SortOrder,
} from '../types'

export interface RepoTableProps {
  isAdmin: boolean
  isEmbedded: boolean
  paginatedRepos: ManagedRepository[]
  totalItems: number
  hasActiveFilters: boolean
  hasAnyGroups: boolean
  linkageMap: Record<string, ManagedRepoLinkageItem>
  complianceMap: Record<string, RepoComplianceReport>
  selectedRepoIds: number[]
  busyActionRepoId: number | null
  isAuditing: boolean
  sortField: RepoSortField
  sortOrder: SortOrder
  onSort: (field: 'name' | 'branch_count' | 'last_commit_time') => void
  onResetFilters: () => void
  onOpenCreateRepo: () => void
  onOpenCreateGroup: () => void
  onToggleSelectPage: (checked: boolean) => void
  onToggleSelectRow: (repoId: number, checked: boolean) => void
  onNavigateBenchRepo: (benchRepoId: number) => void
  onRetrySync: (repoId: number) => void
  onOpenControlDrawer: (repo: ManagedRepository, tab: ManagedDrawerTab) => void
  onOpenEditDrawer: (repo: ManagedRepository) => void
  onTriggerAudit: (repoId: number) => void
  onToggleArchive: (repo: ManagedRepository) => void
}

export const RepoTable: React.FC<RepoTableProps> = ({
  isAdmin,
  isEmbedded,
  paginatedRepos,
  totalItems,
  hasActiveFilters,
  hasAnyGroups,
  linkageMap,
  complianceMap,
  selectedRepoIds,
  busyActionRepoId,
  isAuditing,
  sortField,
  sortOrder,
  onSort,
  onResetFilters,
  onOpenCreateRepo,
  onOpenCreateGroup,
  onToggleSelectPage,
  onToggleSelectRow,
  onNavigateBenchRepo,
  onRetrySync,
  onOpenControlDrawer,
  onOpenEditDrawer,
  onTriggerAudit,
  onToggleArchive,
}) => {
  const isPageAllSelected =
    paginatedRepos.length > 0 && paginatedRepos.every(r => selectedRepoIds.includes(r.id))

  return (
    <>
      <div className="code-mrepo-table-wrap">
        <table className="code-table code-mrepo-table">
          <thead>
            <tr>
              {isAdmin && (
                <th className="code-mrepo-th-check">
                  <input
                    type="checkbox"
                    checked={isPageAllSelected}
                    onChange={(e) => onToggleSelectPage(e.target.checked)}
                    aria-label="全选当前页"
                  />
                </th>
              )}
              <th className="code-mrepo-th-id">仓库 ID</th>
              <th
                onClick={() => onSort('name')}
                className="cursor-pointer"
                title="点击按仓库名称排序"
              >
                仓库名称 {sortField === 'name' ? (sortOrder === 'asc' ? '↑' : '↓') : '↕'}
              </th>
              <th>所属嵌套组</th>
              <th>Bench 纳管态</th>
              <th>架构关联</th>
              <th>合规状态</th>
              <th
                onClick={() => onSort('branch_count')}
                className="cursor-pointer"
                title="点击按分支总数排序"
              >
                分支数 (活/僵/已合并){' '}
                {sortField === 'branch_count' ? (sortOrder === 'asc' ? '↑' : '↓') : '↕'}
              </th>
              <th
                onClick={() => onSort('last_commit_time')}
                className="cursor-pointer"
                title="点击按最新提交时间排序"
              >
                最新提交时间{' '}
                {sortField === 'last_commit_time' ? (sortOrder === 'asc' ? '↑' : '↓') : '↕'}
              </th>
              <th className="code-mrepo-th-actions">操作</th>
            </tr>
          </thead>
          <tbody>
            {paginatedRepos.length === 0 ? (
              <EmptyState
                inTable
                colSpan={isAdmin ? 10 : 9}
                type={hasActiveFilters ? 'search' : 'folder'}
                title={hasActiveFilters ? '未找到匹配的被管代码仓' : '暂无被管代码仓'}
                description={
                  hasActiveFilters
                    ? '当前筛选条件下没有符合要求的代码仓，您可以调整或清空筛选条件'
                    : hasAnyGroups
                      ? '当前分组下尚未纳管代码仓，可立即申请新建并下发统一保护策略'
                      : '尚未引入分组或纳管代码仓，可先引入远程根组同步存量仓库，或直接申请新建代码仓'
                }
                action={
                  hasActiveFilters ? (
                    <button
                      type="button"
                      onClick={onResetFilters}
                      className="btn btn-secondary btn-small"
                    >
                      <RotateCcw size={13} /> 重置筛选条件
                    </button>
                  ) : (
                    <div className="code-mrepo-empty-actions">
                      {isAdmin && !hasAnyGroups && (
                        <button
                          type="button"
                          onClick={onOpenCreateGroup}
                          className="btn btn-secondary btn-small"
                        >
                          <FolderPlus size={13} /> 引入根组
                        </button>
                      )}
                      <button
                        type="button"
                        onClick={onOpenCreateRepo}
                        className="btn btn-primary btn-small"
                      >
                        <Plus size={13} /> 申请新建代码仓
                      </button>
                    </div>
                  )
                }
              />
            ) : (
              paginatedRepos.map(r => {
                const linkage = linkageMap[String(r.id)]
                const benchRepo = linkage?.bench_repo || null
                const archModules = linkage?.arch_modules || []
                const isChecked = selectedRepoIds.includes(r.id)
                const isRowBusy = busyActionRepoId === r.id

                return (
                  <tr key={r.id} className={r.is_archived ? 'code-mrepo-row--archived' : ''}>
                    {isAdmin && (
                      <td className="code-mrepo-td-center">
                        <input
                          type="checkbox"
                          checked={isChecked}
                          onChange={(e) => onToggleSelectRow(r.id, e.target.checked)}
                          aria-label={`选择仓库 ${r.name}`}
                        />
                      </td>
                    )}
                    <td className="text-secondary">{r.id}</td>
                    <td className="code-mrepo-td-name">
                      <div className="code-mrepo-name-col">
                        <div className="code-mrepo-name-row">
                          {r.http_url ? (
                            <a
                              href={r.http_url}
                              target="_blank"
                              rel="noopener noreferrer"
                              className="code-mrepo-repo-link"
                              title={`点击在浏览器中打开代码仓: ${r.http_url}`}
                            >
                              <span>{r.name}</span>
                              <ExternalLink size={13} className="code-mrepo-ext-icon" />
                            </a>
                          ) : (
                            <span>{r.name}</span>
                          )}
                          {r.is_archived && (
                            <span className="code-mrepo-tag-badge code-mrepo-tag-badge--archived">
                              已归档
                            </span>
                          )}
                          {r.language && (
                            <span className="code-mrepo-tag-badge code-mrepo-tag-badge--lang">
                              {r.language}
                            </span>
                          )}
                          {r.machine_type &&
                            r.machine_type.split(',').map((item, idx) => {
                              const trimmed = item.trim()
                              if (!trimmed) return null
                              return (
                                <span
                                  key={idx}
                                  className="code-mrepo-tag-badge code-mrepo-tag-badge--machine"
                                >
                                  {MACHINE_TYPE_LABEL_MAP[trimmed] || trimmed}
                                </span>
                              )
                            })}
                        </div>
                        {(r.owner || r.subsystem || r.department) && (
                          <div className="code-mrepo-submeta">
                            {r.owner && <span>责任人: {r.owner.name || r.owner.username}</span>}
                            {r.subsystem && (
                              <span>
                                子系统:{' '}
                                {r.subsystem.parent?.name
                                  ? `${r.subsystem.parent.name} / ${r.subsystem.name}`
                                  : r.subsystem.name}
                              </span>
                            )}
                            {r.department &&
                              (() => {
                                const fullPath = getDepartmentDisplayPath(r.department)
                                return (
                                  <span title={fullPath}>
                                    部门: {getShortDepartmentPath(fullPath, 2)}
                                  </span>
                                )
                              })()}
                          </div>
                        )}
                      </div>
                    </td>
                    <td className="code-mrepo-td-cell">
                      <span className="code-badge code-mrepo-tag-badge--group">
                        {r.group?.full_path || 'Default'}
                      </span>
                    </td>
                    <td className="code-mrepo-td-cell">
                      <div className="code-mrepo-cell-stack">
                        {r.bench_sync_status === 'failed' ? (
                          <div className="code-mrepo-cell-row">
                            <span
                              className="code-mrepo-pill code-mrepo-pill--danger"
                              title={r.bench_sync_error || '推送至 CodeBench 失败'}
                            >
                              <AlertTriangle size={11} /> 同步失败
                            </span>
                            {isAdmin && (
                              <button
                                type="button"
                                disabled={isRowBusy}
                                onClick={() => onRetrySync(r.id)}
                                className="code-mrepo-inline-action"
                              >
                                <RotateCcw size={11} /> 重试
                              </button>
                            )}
                          </div>
                        ) : benchRepo ? (
                          <>
                            <div className="code-mrepo-cell-row">
                              {isEmbedded ? (
                                <button
                                  type="button"
                                  onClick={() => onNavigateBenchRepo(benchRepo.id)}
                                  className="code-mrepo-pill code-mrepo-pill--success code-mrepo-pill--clickable"
                                  title={`在 CodeBench 代码仓台账中查看 #${benchRepo.id}`}
                                >
                                  <CheckCircle2 size={11} /> 已纳管 ↗
                                </button>
                              ) : (
                                <span className="code-mrepo-pill code-mrepo-pill--success">
                                  <CheckCircle2 size={11} /> 已纳管
                                </span>
                              )}
                              {!benchRepo.is_active && (
                                <span className="code-mrepo-pill code-mrepo-pill--muted">
                                  台账已停用
                                </span>
                              )}
                            </div>
                            {linkage?.metadata_drift && (
                              <div className="code-mrepo-cell-row--tight">
                                <span
                                  className="code-mrepo-pill code-mrepo-pill--warning"
                                  title="上游元数据与 CodeBench 台账存在差异"
                                >
                                  元数据漂移
                                </span>
                                {isAdmin && (
                                  <button
                                    type="button"
                                    disabled={isRowBusy}
                                    onClick={() => onRetrySync(r.id)}
                                    className="code-mrepo-inline-action"
                                    title="重新对齐至 CodeBench"
                                  >
                                    同步
                                  </button>
                                )}
                              </div>
                            )}
                            {r.is_archived && benchRepo.is_active && (
                              <span
                                className="code-mrepo-pill code-mrepo-pill--warning"
                                title="托管平台已归档，但 CodeBench 仍处于活跃状态"
                              >
                                归档仍活跃
                              </span>
                            )}
                          </>
                        ) : r.sync_to_bench ? (
                          <div className="code-mrepo-cell-row">
                            <span className="code-mrepo-pill code-mrepo-pill--warning">待同步</span>
                            {isAdmin && (
                              <button
                                type="button"
                                disabled={isRowBusy}
                                onClick={() => onRetrySync(r.id)}
                                className="code-mrepo-inline-action"
                              >
                                <RotateCcw size={11} /> 同步
                              </button>
                            )}
                          </div>
                        ) : (
                          <div className="code-mrepo-cell-row">
                            <span
                              className="code-mrepo-pill code-mrepo-pill--muted"
                              title="请在「台账与架构」中申请绑定架构模块或提交公共/工具仓豁免纳管"
                            >
                              未纳管
                            </span>
                          </div>
                        )}
                      </div>
                    </td>
                    <td className="code-mrepo-td-cell">
                      <div className="code-mrepo-cell-stack">
                        {archModules.length > 0 ? (
                          <button
                            type="button"
                            onClick={() => onOpenControlDrawer(r, 'links')}
                            className="code-mrepo-pill code-mrepo-pill--primary code-mrepo-pill--clickable"
                            title={archModules.map(m => m.full_path).join('\n')}
                          >
                            <Layers size={11} /> 已绑 {archModules.length} 模块
                          </button>
                        ) : (
                          <button
                            type="button"
                            onClick={() => onOpenControlDrawer(r, 'links')}
                            className="code-mrepo-pill code-mrepo-pill--muted code-mrepo-pill--clickable"
                            title="点击申请绑定架构模块或豁免纳管"
                          >
                            未绑模块
                          </button>
                        )}
                        {linkage?.pending_arch_bind_approval_id && (
                          <button
                            type="button"
                            onClick={() => onOpenControlDrawer(r, 'links')}
                            className="code-mrepo-pill code-mrepo-pill--warning code-mrepo-pill--clickable"
                            title={`架构绑定审批单 #${linkage.pending_arch_bind_approval_id} 待审核`}
                          >
                            绑定审批中 #{linkage.pending_arch_bind_approval_id}
                          </button>
                        )}
                      </div>
                    </td>
                    <td className="code-mrepo-td-cell">
                      {(() => {
                        const report = complianceMap[String(r.id)]
                        if (!report) {
                          return (
                            <button
                              type="button"
                              onClick={() => onOpenControlDrawer(r, 'compliance')}
                              className="code-mrepo-pill code-mrepo-pill--muted code-mrepo-pill--clickable"
                              title="点击查看合规诊断并发起巡检"
                            >
                              <Shield size={11} /> 未巡检
                            </button>
                          )
                        }
                        const gradeTone = getComplianceGradeTone(report.grade)
                        const unknownCount = report.unknown_checks || 0
                        return (
                          <div className="code-mrepo-cell-row">
                            <button
                              type="button"
                              onClick={() => onOpenControlDrawer(r, 'compliance')}
                              className={`code-mrepo-compliance-btn code-mrepo-compliance-btn--${gradeTone}`}
                              title={`点击查看合规诊断详情（通过 ${report.passed_checks}/${report.total_checks}）`}
                            >
                              <span className="code-mrepo-compliance-grade">{report.grade}</span>
                              <span>{report.score}分</span>
                            </button>
                            {unknownCount > 0 && (
                              <span
                                className="code-mrepo-pill code-mrepo-pill--warning"
                                title={`存在 ${unknownCount} 项远端采集异常`}
                              >
                                <AlertTriangle size={10} /> {unknownCount}
                              </span>
                            )}
                          </div>
                        )
                      })()}
                    </td>
                    <td className="code-mrepo-td-cell">
                      <div className="code-mrepo-cell-row">
                        <span className="code-mrepo-branch-total" title="分支总数">
                          共 {r.branch_count || 0}
                        </span>
                        {(r.branch_count || 0) > 0 && (
                          <>
                            <span
                              className="code-mrepo-branch-pill code-mrepo-branch-pill--active"
                              title="活跃分支"
                            >
                              活 {r.active_count || 0}
                            </span>
                            <span
                              className="code-mrepo-branch-pill code-mrepo-branch-pill--zombie"
                              title="未合并僵尸"
                            >
                              僵 {r.stale_unmerged_count || 0}
                            </span>
                            <span
                              className="code-mrepo-branch-pill code-mrepo-branch-pill--merged"
                              title="已合并待清理"
                            >
                              合 {r.stale_merged_count || 0}
                            </span>
                          </>
                        )}
                      </div>
                    </td>
                    <td className="code-mrepo-td-time">
                      {formatLastCommitTime(r.last_commit_time)}
                    </td>
                    <td className="code-mrepo-td-actions">
                      <div className="code-mrepo-row-actions">
                        <button
                          type="button"
                          onClick={() => onOpenControlDrawer(r, 'branches')}
                          className="btn btn-secondary btn-small"
                          title="查看仓库管控大盘、分支审计与台账架构"
                        >
                          <GitBranch size={13} /> 管控
                        </button>
                        {isAdmin && (
                          <button
                            type="button"
                            onClick={() => onOpenEditDrawer(r)}
                            className="btn btn-secondary btn-small"
                            title="编辑仓库元数据（单向同步至 CodeBench）"
                          >
                            <Edit3 size={13} /> 编辑
                          </button>
                        )}
                        <button
                          type="button"
                          disabled={isAuditing || r.is_archived}
                          onClick={() => onTriggerAudit(r.id)}
                          className="btn btn-secondary btn-small"
                          title={
                            r.is_archived
                              ? '已归档仓库无法审计分析'
                              : '手动即时触发该代码仓的分支审计分析'
                          }
                        >
                          <RefreshCw size={13} className={isAuditing ? 'animate-spin' : ''} />
                        </button>
                        {isAdmin && (
                          <button
                            type="button"
                            onClick={() => onToggleArchive(r)}
                            className={`btn btn-secondary btn-small ${r.is_archived ? 'code-mrepo-archive-btn--archived' : 'code-mrepo-archive-btn'}`}
                            title={
                              r.is_archived
                                ? '恢复归档（需填写原因，管理员可执行）'
                                : '发起 R2 归档审批单（不可直接绕过审批）'
                            }
                          >
                            <Archive size={13} /> {r.is_archived ? '恢复归档' : '发起归档'}
                          </button>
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

      {totalItems > 0 && (
        <div className="code-mrepo-pagination">
          <Pagination totalItems={totalItems} defaultPageSize={25} />
        </div>
      )}
    </>
  )
}
