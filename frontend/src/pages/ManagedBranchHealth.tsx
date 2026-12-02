import React, { useState, useEffect } from 'react'
import { Activity, RefreshCw, Send, Trash2, AlertTriangle, CheckCircle2, Server, GitBranch } from 'lucide-react'
import { BranchAuditItem, ManagedRepository } from '../types'
import { useConfirm, useToast } from '@code/common'
import {
  cleanupManagedRepoBranches,
  getErrorMessage,
  getManagedRepoBranchesAudit,
  listManagedRepos,
  notifyManagedRepoBranchOwner,
} from '../api'
import './ManagedBranchHealth.css'

interface ManagedBranchHealthProps {
  isAdmin?: boolean
  apiBase: string
  token: string
}

export const ManagedBranchHealth: React.FC<ManagedBranchHealthProps> = ({ isAdmin = true, apiBase, token }) => {
  const { showToast } = useToast()
  const confirmDialog = useConfirm()
  
  const [repos, setRepos] = useState<ManagedRepository[]>([])
  const [loading, setLoading] = useState(false)

  // Active Audit Details
  const [activeRepoID, setActiveRepoID] = useState<number | null>(null)
  const [branches, setBranches] = useState<BranchAuditItem[]>([])
  const [loadingBranches, setLoadingBranches] = useState(false)
  const [selectedBranchNames, setSelectedBranchNames] = useState<string[]>([])
  const [isCleaning, setIsCleaning] = useState(false)

  const fetchRepos = async () => {
    setLoading(true)
    try {
      const data = await listManagedRepos({ include_hidden: false }, { apiBase, token })
      const list = Array.isArray(data) ? data : []
      setRepos(list)
      if (list.length > 0 && !activeRepoID) {
        setActiveRepoID(list[0].id)
      }
    } catch (err) {
      console.error('Failed to fetch repos:', err)
    } finally {
      setLoading(false)
    }
  }

  const fetchBranchAudit = async (repoID: number) => {
    setLoadingBranches(true)
    try {
      const data = await getManagedRepoBranchesAudit(repoID, undefined, { apiBase, token })
      setBranches(Array.isArray(data) ? data : [])
    } catch (err) {
      console.error('Failed to fetch branch audit:', err)
    } finally {
      setLoadingBranches(false)
    }
  }

  useEffect(() => {
    fetchRepos()
  }, [apiBase, token])

  useEffect(() => {
    if (activeRepoID) {
      fetchBranchAudit(activeRepoID)
    }
  }, [activeRepoID])

  const handleNotifyOwner = async (repoID: number) => {
    try {
      await notifyManagedRepoBranchOwner(repoID, undefined, { apiBase, token })
      showToast('已向代码仓负责人发送沉淀分支清理催办通知', 'success')
    } catch (err) {
      showToast(getErrorMessage(err, '催办通知发送失败'), 'error')
    }
  }

  const handleCleanupSelected = async () => {
    if (!activeRepoID || selectedBranchNames.length === 0) return

    const ok = await confirmDialog({
      title: '确认物理清理分支',
      content: `确定要物理清理这 ${selectedBranchNames.length} 个已合并分支吗？此操作不可逆！`,
      type: 'danger',
      confirmText: '确认清理',
    })
    if (!ok) return

    setIsCleaning(true)
    try {
      await cleanupManagedRepoBranches(activeRepoID, selectedBranchNames, { apiBase, token })
      showToast(`成功清理 ${selectedBranchNames.length} 个分支`, 'success')
      setSelectedBranchNames([])
      fetchBranchAudit(activeRepoID)
      fetchRepos()
    } catch (err) {
      showToast(`清理失败: ${getErrorMessage(err, '未知错误')}`, 'error')
    } finally {
      setIsCleaning(false)
    }
  }

  const toggleSelectBranch = (bName: string) => {
    if (selectedBranchNames.includes(bName)) {
      setSelectedBranchNames(selectedBranchNames.filter(b => b !== bName))
    } else {
      setSelectedBranchNames([...selectedBranchNames, bName])
    }
  }

  const selectedRepo = repos.find(r => r.id === activeRepoID)

  return (
    <div className="code-branch-health-page">
      {/* Header Banner */}
      <div className="glass-card code-branch-health-banner">
        <div className="code-branch-health-banner-row">
          <div className="code-branch-health-banner-icon">
            <Activity size={22} />
          </div>
          <div>
            <h2 className="code-branch-health-banner-title">分支健康度诊断与沉淀清理</h2>
            <p className="code-branch-health-banner-desc">
              全仓监控未合并僵尸分支 (`unmerged_stale`) 和已合并待清理分支 (`merged_stale`)，支持一键催办田主或物理批量清理。
            </p>
          </div>
        </div>
      </div>

      <div className="code-branch-health-layout">
        {/* Left Column: Repository Selection List */}
        <div className="glass-card code-branch-health-sidebar">
          <div className="code-branch-health-sidebar-header">
            <h3 className="code-branch-health-sidebar-title">被管代码仓列表</h3>
            <button onClick={fetchRepos} className="btn btn-secondary btn-small" title="刷新">
              <RefreshCw size={12} className={loading ? 'animate-spin' : ''} />
            </button>
          </div>

          <div className="code-branch-health-repo-list">
            {repos.map(repo => {
              const isActive = repo.id === activeRepoID
              const totalStale = (repo.stale_unmerged_count || 0) + (repo.stale_merged_count || 0)
              return (
                <div
                  key={repo.id}
                  onClick={() => { setActiveRepoID(repo.id); setSelectedBranchNames([]) }}
                  className={`code-branch-health-repo-item${isActive ? ' code-branch-health-repo-item--active' : ''}`}
                >
                  <div className="code-branch-health-repo-top">
                    <span className="code-branch-health-repo-name">
                      {repo.name}
                    </span>
                    {totalStale > 0 && (
                      <span className="code-badge code-badge--danger code-branch-health-stale-badge">
                        {totalStale} 待处理
                      </span>
                    )}
                  </div>

                  <div className="code-branch-health-repo-meta">
                    <span>分支: {repo.branch_count || 0}</span>
                    <span>已合并沉淀: {repo.stale_merged_count || 0}</span>
                  </div>
                </div>
              )
            })}
          </div>
        </div>

        {/* Right Column: Branch Audit Details for Selected Repo */}
        <div className="glass-card code-branch-health-detail">
          {selectedRepo ? (
            <>
              <div className="code-branch-health-detail-header">
                <div>
                  <h3 className="code-branch-health-detail-title">
                    <Server size={18} className="code-branch-health-icon--primary" /> {selectedRepo.name} 分支健康诊断表
                  </h3>
                  <div className="code-branch-health-detail-meta">
                    归属组: {selectedRepo.group?.full_path || '根组'} | 主干: <code>master</code>
                  </div>
                </div>

                <div className="code-branch-health-detail-actions">
                  <button
                    onClick={() => handleNotifyOwner(selectedRepo.id)}
                    className="btn btn-secondary btn-small code-branch-health-action-btn"
                  >
                    <Send size={14} /> 催办代码仓田主
                  </button>

                  {isAdmin && selectedBranchNames.length > 0 && (
                    <button
                      onClick={handleCleanupSelected}
                      className="btn btn-danger btn-small code-branch-health-action-btn"
                      disabled={isCleaning}
                    >
                      <Trash2 size={14} /> 物理清理已选 ({selectedBranchNames.length})
                    </button>
                  )}
                </div>
              </div>

              {/* Branch List Table */}
              {loadingBranches ? (
                <div className="code-branch-health-state">
                  <RefreshCw className="animate-spin code-branch-health-state-icon" size={24} />
                  <p className="code-branch-health-state-text">正在诊断仓库分支健康状态...</p>
                </div>
              ) : branches.length === 0 ? (
                <div className="code-branch-health-state">
                  <CheckCircle2 size={32} className="code-branch-health-state-icon code-branch-health-icon--success" />
                  <p className="code-branch-health-state-text code-branch-health-state-text--lg">该仓库分支非常健康，暂无沉淀僵尸分支！</p>
                </div>
              ) : (
                <div className="code-branch-health-table-wrap">
                  <table className="table code-table code-branch-health-table">
                    <thead>
                      <tr>
                        {isAdmin && <th className="code-branch-health-col-check">勾选</th>}
                        <th>分支名称</th>
                        <th>最后提交 Hash</th>
                        <th>最后提交时间</th>
                        <th>最后提交人</th>
                        <th>状态标记</th>
                      </tr>
                    </thead>
                    <tbody>
                      {branches.map((b) => {
                        const isChecked = selectedBranchNames.includes(b.branch_name)
                        return (
                          <tr key={b.id}>
                            {isAdmin && (
                              <td>
                                <input
                                  type="checkbox"
                                  checked={isChecked}
                                  onChange={() => toggleSelectBranch(b.branch_name)}
                                  disabled={!b.is_merged}
                                />
                              </td>
                            )}
                            <td className="code-branch-health-branch-cell">
                              <div className="code-branch-health-branch-name">
                                <GitBranch size={14} className="code-branch-health-icon--primary" />
                                {b.branch_name}
                              </div>
                            </td>
                            <td className="code-branch-health-hash-cell">
                              {b.last_commit_hash ? b.last_commit_hash.substring(0, 8) : '-'}
                            </td>
                            <td className="code-branch-health-time-cell">
                              {b.last_commit_time ? new Date(b.last_commit_time).toLocaleString('zh-CN', { hour12: false }) : '-'}
                            </td>
                            <td className="code-branch-health-author-cell">{b.last_author || '-'}</td>
                            <td>
                              {b.status === 'merged_stale' && (
                                <span className="code-badge code-badge--warning code-branch-health-status-badge">
                                  <AlertTriangle size={12} /> 已合并待清理
                                </span>
                              )}
                              {b.status === 'unmerged_stale' && (
                                <span className="code-badge code-badge--danger code-branch-health-status-badge">
                                  <AlertTriangle size={12} /> 僵尸未合并
                                </span>
                              )}
                              {b.status === 'active' && (
                                <span className="code-badge code-badge--success code-branch-health-status-badge">
                                  <CheckCircle2 size={12} /> 活跃分支
                                </span>
                              )}
                            </td>
                          </tr>
                        )
                      })}
                    </tbody>
                  </table>
                </div>
              )}
            </>
          ) : (
            <div className="code-branch-health-empty">
              请在左侧选择代码仓查看分支健康度诊断
            </div>
          )}
        </div>
      </div>
    </div>
  )
}
