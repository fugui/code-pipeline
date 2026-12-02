import React from 'react'
import { Plus, RefreshCw, Send, Trash2, Zap } from 'lucide-react'
import type { BranchMonitor, ManagedRepository } from '../types'

export interface DrawerBranchesTabProps {
  activeRepo: ManagedRepository
  branches: BranchMonitor[]
  branchStatusFilter: string
  selectedBranchNames: string[]
  isAuditing: boolean
  isCleaningBranches: boolean
  onBranchStatusFilterChange: (status: string) => void
  onSelectedBranchNamesChange: React.Dispatch<React.SetStateAction<string[]>>
  onCleanupBranches: (branchNames: string[]) => void
  onOpenCreateBranch: () => void
  onTriggerAudit: (repoId: number) => void
  onNotifyOwner: (repoId: number, branchName: string, author: string) => void
}

export const DrawerBranchesTab: React.FC<DrawerBranchesTabProps> = ({
  activeRepo,
  branches,
  branchStatusFilter,
  selectedBranchNames,
  isAuditing,
  isCleaningBranches,
  onBranchStatusFilterChange,
  onSelectedBranchNamesChange,
  onCleanupBranches,
  onOpenCreateBranch,
  onTriggerAudit,
  onNotifyOwner,
}) => {
  const selectableBranches = branches.filter(b => b.status !== 'active')
  const allSelectableNames = selectableBranches.map(b => b.branch_name)
  const isAllSelected =
    allSelectableNames.length > 0 &&
    allSelectableNames.every(name => selectedBranchNames.includes(name))

  const mergedStaleBranches = branches.filter(b => b.status === 'merged_stale')
  const unmergedStaleBranches = branches.filter(b => b.status === 'unmerged_stale')
  const activeBranches = branches.filter(b => b.status === 'active')

  const handleToggleSelectAll = () => {
    if (isAllSelected) {
      onSelectedBranchNamesChange([])
    } else {
      onSelectedBranchNamesChange(allSelectableNames)
    }
  }

  const handleToggleSelectBranch = (branchName: string) => {
    onSelectedBranchNamesChange(prev =>
      prev.includes(branchName) ? prev.filter(name => name !== branchName) : [...prev, branchName],
    )
  }

  return (
    <div className="code-mrepo-tab-panel">
      <div className="code-mrepo-mini-stat-grid">
        <div className="code-mrepo-mini-stat">
          <span className="code-mrepo-mini-stat-label">已合并待清理 (Merged)</span>
          <div className="code-mrepo-mini-stat-row">
            <span className="code-mrepo-mini-stat-num code-mrepo-mini-stat-num--warning">
              {mergedStaleBranches.length}
            </span>
            <span className="code-mrepo-mini-stat-label">个分支</span>
          </div>
        </div>
        <div className="code-mrepo-mini-stat">
          <span className="code-mrepo-mini-stat-label">未合并僵尸 (Zombie)</span>
          <div className="code-mrepo-mini-stat-row">
            <span className="code-mrepo-mini-stat-num code-mrepo-mini-stat-num--danger">
              {unmergedStaleBranches.length}
            </span>
            <span className="code-mrepo-mini-stat-label">个分支</span>
          </div>
        </div>
        <div className="code-mrepo-mini-stat">
          <span className="code-mrepo-mini-stat-label">安全活跃分支 (Active)</span>
          <div className="code-mrepo-mini-stat-row">
            <span className="code-mrepo-mini-stat-num code-mrepo-mini-stat-num--success">
              {activeBranches.length}
            </span>
            <span className="code-mrepo-mini-stat-label">个分支</span>
          </div>
        </div>
      </div>

      <div className="code-mrepo-branch-toolbar">
        <div className="code-mrepo-branch-filter">
          <span className="code-mrepo-branch-filter-label">分支状态过滤:</span>
          <select
            value={branchStatusFilter}
            onChange={(e) => onBranchStatusFilterChange(e.target.value)}
            className="code-mrepo-branch-select"
          >
            <option value="all">[全部存量分支]</option>
            <option value="active">🟢 活跃分支 (Active)</option>
            <option value="merged_stale">🟡 已合并待清理 (Merged)</option>
            <option value="unmerged_stale">🔴 未合并僵尸 (Zombie)</option>
          </select>
        </div>

        <div className="code-mrepo-branch-actions">
          <button
            type="button"
            disabled={isCleaningBranches || mergedStaleBranches.length === 0}
            onClick={() => onCleanupBranches(mergedStaleBranches.map(b => b.branch_name))}
            className={`code-mrepo-branch-btn ${mergedStaleBranches.length > 0 ? 'code-mrepo-branch-btn--clean' : ''}`.trim()}
            title="一键物理删除所有已合入 master 的安全分支"
          >
            <Zap size={13} />
            一键清理 ({mergedStaleBranches.length})
          </button>

          <button
            type="button"
            disabled={isCleaningBranches || selectedBranchNames.length === 0}
            onClick={() => onCleanupBranches(selectedBranchNames)}
            className={`code-mrepo-branch-btn ${selectedBranchNames.length > 0 ? 'code-mrepo-branch-btn--delete' : ''}`.trim()}
            title="批量物理删除已选中的非活动分支"
          >
            <Trash2 size={13} />
            批量删除 ({selectedBranchNames.length})
          </button>

          <button
            type="button"
            onClick={onOpenCreateBranch}
            className="btn btn-secondary btn-small"
            title="新建保护 feature 分支"
          >
            <Plus size={13} /> 新建分支
          </button>
          <button
            type="button"
            disabled={isAuditing}
            onClick={() => onTriggerAudit(activeRepo.id)}
            className="btn btn-secondary btn-small"
            title="手动即时触发该代码仓的分支审计分析"
          >
            <RefreshCw size={13} className={isAuditing ? 'animate-spin' : ''} /> 审计
          </button>
        </div>
      </div>

      <div className="code-mrepo-subtable-wrap">
        <table className="table code-mrepo-subtable">
          <thead>
            <tr>
              <th className="code-mrepo-subtable-check">
                <input
                  type="checkbox"
                  checked={isAllSelected}
                  disabled={allSelectableNames.length === 0}
                  onChange={handleToggleSelectAll}
                />
              </th>
              <th>分支名称</th>
              <th>最后提交人</th>
              <th>更新时间</th>
              <th>状态</th>
              <th className="code-mrepo-subtable-right">建议操作</th>
            </tr>
          </thead>
          <tbody>
            {branches.length === 0 ? (
              <tr>
                <td colSpan={6} className="code-mrepo-subtable-empty">
                  无匹配的分支审计结果。
                </td>
              </tr>
            ) : (
              branches.map(b => (
                <tr key={b.id}>
                  <td className="code-mrepo-td-center">
                    {b.status !== 'active' ? (
                      <input
                        type="checkbox"
                        checked={selectedBranchNames.includes(b.branch_name)}
                        onChange={() => handleToggleSelectBranch(b.branch_name)}
                      />
                    ) : null}
                  </td>
                  <td className="code-mrepo-mono-bold">{b.branch_name}</td>
                  <td>{b.last_author || 'unknown'}</td>
                  <td className="text-secondary">
                    {new Date(b.last_commit_time).toLocaleDateString()}
                  </td>
                  <td>
                    {b.status === 'active' && (
                      <span className="code-mrepo-status-active">🟢 Active</span>
                    )}
                    {b.status === 'merged_stale' && (
                      <span className="code-mrepo-status-merged">🟡 已合并待删</span>
                    )}
                    {b.status === 'unmerged_stale' && (
                      <span className="code-mrepo-status-zombie">🔴 僵尸分支</span>
                    )}
                  </td>
                  <td className="code-mrepo-subtable-right">
                    {b.status !== 'active' ? (
                      <div className="code-mrepo-branch-row-actions">
                        <button
                          type="button"
                          onClick={() => onNotifyOwner(activeRepo.id, b.branch_name, b.last_author)}
                          className="btn btn-secondary btn-small code-mrepo-icon-btn-xs"
                          title="提醒分支负责人清理"
                        >
                          <Send size={10} />
                        </button>
                        <button
                          type="button"
                          onClick={() => onCleanupBranches([b.branch_name])}
                          disabled={isCleaningBranches}
                          className="btn btn-secondary btn-small code-mrepo-icon-btn-xs--danger"
                          title="在远程 Git 平台物理删除该分支"
                        >
                          <Trash2 size={10} />
                        </button>
                      </div>
                    ) : (
                      <span className="code-mrepo-protected-text">已安全保护</span>
                    )}
                  </td>
                </tr>
              ))
            )}
          </tbody>
        </table>
      </div>

      <div className="code-mrepo-note-box">
        💡 <b>安全清理原则说明：</b>系统支持【一键清理已合并分支】与在线【批量物理删除】。未合并的僵尸分支强行物理删除时须输入{' '}
        <code>DELETE</code> 二次确认。删除后会自动同步清空远程 Git 平台及本地审计数据。
      </div>
    </div>
  )
}
