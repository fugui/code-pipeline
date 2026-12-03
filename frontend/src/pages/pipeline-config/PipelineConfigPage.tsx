import React, { useCallback, useEffect, useMemo, useState } from 'react'
import {
  Box,
  CheckCircle2,
  Filter,
  FolderTree,
  GitBranch,
  Layers,
  Plus,
  RefreshCw,
  Search,
} from 'lucide-react'
import { useConfirm, useToast } from '@code/common'
import { ExecutionScheme, Pipeline, PipelineGroup, SyncSchemeData } from '../../types'
import { CalculateDiffResponse, SyncDiffModal } from '../../components/SyncDiffModal'
import {
  confirmSyncExecutionSchemes,
  deletePipelineGroup,
  diffExecutionSchemes,
  getErrorMessage,
  listExecutionSchemes,
  savePipelineGroup,
  updatePipelineGroupMembers,
} from '../../api'
import { PipelineGroupSection } from './components/PipelineGroupSection'
import { PipelineListSection } from './components/PipelineListSection'
import { PipelineGroupModal } from './components/PipelineGroupModal'
import { GroupPipelinesModal } from './components/GroupPipelinesModal'
import './PipelineConfig.css'

export interface PipelineConfigProps {
  isAdmin?: boolean
  apiBase?: string
  token?: string
  pipelines: Pipeline[]
  pipelineGroups?: PipelineGroup[]
  onRefreshGroups?: () => void
  onRefreshPipelines?: () => void
  selectedPipeline?: Pipeline | null
  schemes?: ExecutionScheme[]
  loading?: boolean
  searchQuery: string
  setSearchQuery: (query: string) => void
  onSelectPipeline?: (pipeline: Pipeline) => void
  onAddPipeline: () => void
  onEditPipeline: (pipeline: Pipeline) => void
  onDeletePipeline: (id: number) => void
  onEditScheme?: (scheme: ExecutionScheme) => void
  onDeleteScheme?: (id: number) => void
  onSyncPipeline?: (pipeline: Pipeline) => void
}

export const PipelineConfigPage: React.FC<PipelineConfigProps> = ({
  isAdmin = true,
  apiBase = '/api',
  token = '',
  pipelines = [],
  pipelineGroups = [],
  onRefreshGroups,
  onRefreshPipelines,
  loading = false,
  searchQuery,
  setSearchQuery,
  onAddPipeline,
  onEditPipeline,
  onDeletePipeline,
}) => {
  const { showToast } = useToast()
  const confirmDialog = useConfirm()
  const [selectedType, setSelectedType] = useState<string>('ALL')
  const [allSchemes, setAllSchemes] = useState<ExecutionScheme[]>([])

  // 展开折叠状态管理
  const [expandedGroupIds, setExpandedGroupIds] = useState<Set<number>>(new Set())
  const [unassignedExpanded, setUnassignedExpanded] = useState<boolean>(true)

  // 流水线组新建 / 编辑弹窗
  const [showGroupModal, setShowGroupModal] = useState<boolean>(false)
  const [activeGroup, setActiveGroup] = useState<Partial<PipelineGroup> | null>(null)
  const [savingGroup, setSavingGroup] = useState<boolean>(false)

  // 批量关联流水线到组弹窗 (从组发起)
  const [attachModalGroup, setAttachModalGroup] = useState<PipelineGroup | null>(null)
  const [selectedPipelineIdsToAttach, setSelectedPipelineIdsToAttach] = useState<number[]>([])
  const [attaching, setAttaching] = useState<boolean>(false)

  // 单条流水线加入组弹窗 (从未纳入分组发起)
  const [joinModalPipeline, setJoinModalPipeline] = useState<Pipeline | null>(null)
  const [targetGroupIdToJoin, setTargetGroupIdToJoin] = useState<number | ''>('')
  const [joining, setJoining] = useState<boolean>(false)

  // Diff Modal States
  const [diffModalVisible, setDiffModalVisible] = useState<boolean>(false)
  const [diffLoading, setDiffLoading] = useState<boolean>(false)
  const [diffResult, setDiffResult] = useState<CalculateDiffResponse | null>(null)
  const [syncTargetPipeline, setSyncTargetPipeline] = useState<Pipeline | null>(null)

  const fetchAllSchemes = useCallback(async () => {
    try {
      const data = await listExecutionSchemes(undefined, { apiBase, token })
      setAllSchemes(Array.isArray(data) ? data : [])
    } catch (err) {
      console.error('Failed to fetch all execution schemes', err)
    }
  }, [apiBase, token])

  useEffect(() => {
    fetchAllSchemes()
  }, [fetchAllSchemes])

  // 初始化展开所有有数据的流水线组
  useEffect(() => {
    if (pipelineGroups.length > 0) {
      setExpandedGroupIds(new Set(pipelineGroups.map((g) => g.id)))
    }
  }, [pipelineGroups.length])

  // 方案映射
  const schemesByPipelineId = useMemo(() => {
    const map = new Map<number, ExecutionScheme[]>()
    const strMap = new Map<string, ExecutionScheme[]>()

    allSchemes.forEach((s) => {
      if (s.pipeline_id) {
        const existing = map.get(s.pipeline_id) || []
        existing.push(s)
        map.set(s.pipeline_id, existing)
      }
      if (s.pipeline?.pipeline_id) {
        const existing = strMap.get(s.pipeline.pipeline_id) || []
        existing.push(s)
        strMap.set(s.pipeline.pipeline_id, existing)
      }
    })

    return { map, strMap }
  }, [allSchemes])

  const getSchemesForPipeline = useCallback(
    (p: Pipeline): ExecutionScheme[] => {
      if (p.id && schemesByPipelineId.map.has(p.id)) {
        return schemesByPipelineId.map.get(p.id) || []
      }
      if (p.pipeline_id && schemesByPipelineId.strMap.has(p.pipeline_id)) {
        return schemesByPipelineId.strMap.get(p.pipeline_id) || []
      }
      return []
    },
    [schemesByPipelineId],
  )

  const getPipelineWebURL = useCallback(
    (p: Pipeline): string => {
      if (p.web_url) return p.web_url
      const pSchemes = getSchemesForPipeline(p)
      const schemeWithUrl = pSchemes.find((s) => s.pipeline?.web_url)
      return schemeWithUrl?.pipeline?.web_url || ''
    },
    [getSchemesForPipeline],
  )

  // 触发类型选项
  const availableTypes = useMemo(() => {
    const types = new Set<string>()
    pipelineGroups.forEach((g) => {
      if (g.type) types.add(g.type)
    })
    pipelines.forEach((p) => {
      if (p.type) types.add(p.type)
    })
    return Array.from(types)
  }, [pipelineGroups, pipelines])

  // 汇总统计指标
  const stats = useMemo(() => {
    const totalPipelines = pipelines.length
    const totalGroups = pipelineGroups.length
    const assignedCount = pipelines.filter((p) => p.group_id && p.group_id > 0).length
    const unassignedCount = totalPipelines - assignedCount
    const totalSchemes = allSchemes.length

    return {
      totalPipelines,
      totalGroups,
      assignedCount,
      unassignedCount,
      totalSchemes,
    }
  }, [pipelines, pipelineGroups, allSchemes])

  // 流水线匹配过滤判断函数
  const isPipelineMatched = useCallback(
    (p: Pipeline, query: string, typeFilter: string) => {
      if (typeFilter !== 'ALL' && p.type !== typeFilter) return false
      if (!query) return true

      const q = query.toLowerCase()
      const matchId = p.pipeline_id?.toLowerCase().includes(q)
      const matchName = p.name?.toLowerCase().includes(q)
      const matchService = p.service_name?.toLowerCase().includes(q)
      const matchDesc = p.description?.toLowerCase().includes(q)
      const matchOwner = p.owner_name?.toLowerCase().includes(q)

      const pSchemes = getSchemesForPipeline(p)
      const matchScheme = pSchemes.some(
        (s) => s.repository?.name?.toLowerCase().includes(q) || s.branchs?.toLowerCase().includes(q),
      )

      return matchId || matchName || matchService || matchDesc || matchOwner || matchScheme
    },
    [getSchemesForPipeline],
  )

  // 计算每个组及其过滤后的流水线
  const groupedData = useMemo(() => {
    const q = searchQuery.trim().toLowerCase()

    return pipelineGroups.map((g) => {
      const groupPipelines = pipelines.filter((p) => p.group_id === g.id)
      const matchedPipelines = groupPipelines.filter((p) => isPipelineMatched(p, q, selectedType))

      const matchType = selectedType === 'ALL' || g.type === selectedType
      const matchGroupSelf =
        !q ||
        g.name?.toLowerCase().includes(q) ||
        g.group_key?.toLowerCase().includes(q) ||
        g.description?.toLowerCase().includes(q)

      const isGroupVisible = (matchType && matchGroupSelf) || matchedPipelines.length > 0
      const totalSchemesInGroup = groupPipelines.reduce(
        (acc, p) => acc + getSchemesForPipeline(p).length,
        0,
      )

      return {
        group: g,
        allPipelines: groupPipelines,
        matchedPipelines,
        totalSchemesInGroup,
        isVisible: isGroupVisible,
        hasChildMatch: matchedPipelines.length > 0,
      }
    })
  }, [pipelineGroups, pipelines, searchQuery, selectedType, isPipelineMatched, getSchemesForPipeline])

  // 当搜索框输入时，自动展开有匹配子项的组
  useEffect(() => {
    if (searchQuery.trim()) {
      setExpandedGroupIds((prev) => {
        const newExpanded = new Set(prev)
        groupedData.forEach((item) => {
          if (item.hasChildMatch) {
            newExpanded.add(item.group.id)
          }
        })
        return newExpanded
      })
    }
  }, [searchQuery, groupedData])

  // 未纳入分组的流水线列表
  const unassignedPipelinesData = useMemo(() => {
    const unassigned = pipelines.filter((p) => !p.group_id || p.group_id === 0)
    const q = searchQuery.trim().toLowerCase()
    const matched = unassigned.filter((p) => isPipelineMatched(p, q, selectedType))
    return {
      all: unassigned,
      matched,
      isVisible: matched.length > 0 || (!q && selectedType === 'ALL' && unassigned.length > 0),
    }
  }, [pipelines, searchQuery, selectedType, isPipelineMatched])

  const toggleGroupExpand = (groupId: number) => {
    setExpandedGroupIds((prev) => {
      const next = new Set(prev)
      if (next.has(groupId)) {
        next.delete(groupId)
      } else {
        next.add(groupId)
      }
      return next
    })
  }

  const handleSaveGroup = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!activeGroup || !activeGroup.group_key || !activeGroup.name) return
    setSavingGroup(true)
    try {
      await savePipelineGroup(
        {
          id: activeGroup.id,
          group_key: activeGroup.group_key,
          name: activeGroup.name,
          is_active: activeGroup.is_active ?? true,
          description: activeGroup.description || '',
        },
        { apiBase, token },
      )
      setShowGroupModal(false)
      setActiveGroup(null)
      onRefreshGroups?.()
      onRefreshPipelines?.()
      showToast('流水线组保存成功', 'success')
    } catch (err) {
      console.error(err)
      showToast(`保存流水线组失败: ${getErrorMessage(err, '保存流水线组请求异常')}`, 'error')
    } finally {
      setSavingGroup(false)
    }
  }

  const handleDeleteGroup = async (group: PipelineGroup) => {
    const pipelinesInThisGroup = pipelines.filter((p) => p.group_id === group.id)
    if (pipelinesInThisGroup.length > 0) {
      showToast(
        `无法删除流水线组 "${group.name}": 组内仍有 ${pipelinesInThisGroup.length} 条物理流水线，请先将流水线移出组后再删除。`,
        'warning',
      )
      return
    }

    const ok = await confirmDialog({
      title: '删除流水线组',
      content: `确定要删除流水线组 "${group.name}" 吗？此操作不可撤销。`,
      type: 'danger',
      confirmText: '确认删除',
    })
    if (!ok) {
      return
    }

    try {
      await deletePipelineGroup(group.id, { apiBase, token })
      onRefreshGroups?.()
      onRefreshPipelines?.()
      showToast('流水线组已删除', 'success')
    } catch (err) {
      console.error(err)
      showToast(`删除流水线组失败: ${getErrorMessage(err, '删除流水线组请求异常')}`, 'error')
    }
  }

  const handleOpenAttachModal = (group: PipelineGroup) => {
    setAttachModalGroup(group)
    setSelectedPipelineIdsToAttach([])
  }

  const handleConfirmAttach = async () => {
    if (!attachModalGroup || selectedPipelineIdsToAttach.length === 0) return
    setAttaching(true)
    try {
      await updatePipelineGroupMembers(
        attachModalGroup.id,
        {
          pipeline_ids: selectedPipelineIdsToAttach,
          action: 'attach',
        },
        { apiBase, token },
      )
      setAttachModalGroup(null)
      setSelectedPipelineIdsToAttach([])
      onRefreshGroups?.()
      onRefreshPipelines?.()
      showToast('关联流水线入组成功', 'success')
    } catch (err) {
      console.error(err)
      showToast(`关联流水线入组失败: ${getErrorMessage(err, '关联流水线请求异常')}`, 'error')
    } finally {
      setAttaching(false)
    }
  }

  const handleDetachPipeline = async (pipeline: Pipeline) => {
    if (!pipeline.group_id || !pipeline.id) return
    const ok = await confirmDialog({
      title: '移出流水线组',
      content: `确定要将流水线 "${pipeline.name}" 移出当前流水线组吗？移出后它将变为未纳入分组状态。`,
      type: 'warning',
      confirmText: '确认移出',
    })
    if (!ok) {
      return
    }

    try {
      await updatePipelineGroupMembers(
        pipeline.group_id,
        {
          pipeline_ids: [pipeline.id],
          action: 'detach',
        },
        { apiBase, token },
      )
      onRefreshGroups?.()
      onRefreshPipelines?.()
      showToast('流水线已移出分组', 'success')
    } catch (err) {
      console.error(err)
      showToast(`移出流水线失败: ${getErrorMessage(err, '移出流水线请求异常')}`, 'error')
    }
  }

  const handleOpenJoinModal = (pipeline: Pipeline) => {
    setJoinModalPipeline(pipeline)
    setTargetGroupIdToJoin(pipelineGroups.length > 0 ? pipelineGroups[0].id : '')
  }

  const handleConfirmJoin = async () => {
    if (!joinModalPipeline || !joinModalPipeline.id || !targetGroupIdToJoin) return
    setJoining(true)
    try {
      await updatePipelineGroupMembers(
        Number(targetGroupIdToJoin),
        {
          pipeline_ids: [joinModalPipeline.id],
          action: 'attach',
        },
        { apiBase, token },
      )
      setJoinModalPipeline(null)
      setTargetGroupIdToJoin('')
      onRefreshGroups?.()
      onRefreshPipelines?.()
      showToast('流水线加入分组成功', 'success')
    } catch (err) {
      console.error(err)
      showToast(`加入流水线组失败: ${getErrorMessage(err, '加入流水线组请求异常')}`, 'error')
    } finally {
      setJoining(false)
    }
  }

  const handleTriggerSync = async (p: Pipeline) => {
    setSyncTargetPipeline(p)
    setDiffModalVisible(true)
    setDiffLoading(true)
    setDiffResult(null)

    try {
      const data = await diffExecutionSchemes<CalculateDiffResponse>(
        p.pipeline_id || p.id || '',
        { apiBase, token },
      )
      setDiffResult(data)
    } catch (err) {
      console.error('Failed to calculate diff', err)
      showToast(`差异计算失败: ${getErrorMessage(err, '计算流水线同步差异失败')}`, 'error')
      setDiffModalVisible(false)
    } finally {
      setDiffLoading(false)
    }
  }

  const handleConfirmSync = async (payload: {
    pipeline_id: number
    add_schemes: SyncSchemeData[]
    update_schemes: SyncSchemeData[]
    delete_local_ids: number[]
  }) => {
    const data = await confirmSyncExecutionSchemes(payload, { apiBase, token })
    showToast(data.message || '同步更新已成功应用！', 'success')
    await fetchAllSchemes()
  }

  const visibleGroups = groupedData.filter((g) => g.isVisible)

  return (
    <div className="animate-fade-in code-page">
      {/* 顶部标题与操作栏 */}
      <div className="code-page-header code-pconfig-header">
        <div>
          <h2 className="code-pconfig-title">构建与流水线管理</h2>
          <p className="code-pconfig-subtitle">
            自主创建流水线组并组织物理流水线，实时查看节点方案负载，支持按容量最小方案数智能调度。
          </p>
        </div>
        <div className="code-pconfig-header-actions">
          {isAdmin && (
            <button
              type="button"
              className="btn btn-secondary code-pconfig-btn-icon"
              onClick={() => {
                setActiveGroup({
                  group_key: '',
                  name: '',
                  is_active: true,
                  description: '',
                })
                setShowGroupModal(true)
              }}
            >
              <Plus size={16} /> 新建流水线组
            </button>
          )}
          {isAdmin && (
            <button
              type="button"
              className="btn btn-primary code-pconfig-btn-icon"
              onClick={onAddPipeline}
            >
              <Plus size={16} /> 导入物理流水线
            </button>
          )}
        </div>
      </div>

      {/* 极简概览统计胶囊栏 */}
      <div className="code-pconfig-stats">
        <div className="glass-card code-pconfig-stat-card">
          <div className="code-pconfig-stat-icon code-pconfig-stat-icon--primary">
            <FolderTree size={20} />
          </div>
          <div>
            <div className="code-pconfig-stat-label">流水线组</div>
            <div className="code-pconfig-stat-value">
              {stats.totalGroups} <span className="code-pconfig-stat-unit">个组</span>
            </div>
          </div>
        </div>

        <div className="glass-card code-pconfig-stat-card">
          <div className="code-pconfig-stat-icon code-pconfig-stat-icon--info">
            <Layers size={20} />
          </div>
          <div>
            <div className="code-pconfig-stat-label">物理流水线总数</div>
            <div className="code-pconfig-stat-value">
              {stats.totalPipelines} <span className="code-pconfig-stat-unit">条节点</span>
            </div>
          </div>
        </div>

        <div className="glass-card code-pconfig-stat-card">
          <div className="code-pconfig-stat-icon code-pconfig-stat-icon--success">
            <CheckCircle2 size={20} />
          </div>
          <div>
            <div className="code-pconfig-stat-label">分组归属分布</div>
            <div className="code-pconfig-stat-dist">
              <span className="code-pconfig-stat-assigned">已纳入 {stats.assignedCount}</span>
              <span className="code-pconfig-stat-sep">/</span>
              <span
                className={
                  stats.unassignedCount > 0
                    ? 'code-pconfig-stat-unassigned--warn'
                    : 'code-pconfig-stat-unassigned--muted'
                }
              >
                未分组 {stats.unassignedCount}
              </span>
            </div>
          </div>
        </div>

        <div className="glass-card code-pconfig-stat-card">
          <div className="code-pconfig-stat-icon code-pconfig-stat-icon--danger">
            <GitBranch size={20} />
          </div>
          <div>
            <div className="code-pconfig-stat-label">绑定执行方案</div>
            <div className="code-pconfig-stat-value">
              {stats.totalSchemes} <span className="code-pconfig-stat-unit">个方案</span>
            </div>
          </div>
        </div>
      </div>

      {/* 搜索与类型过滤工具栏 */}
      <div className="glass-card code-page-toolbar code-pconfig-toolbar">
        <div className="code-pconfig-toolbar-left">
          <div className="code-pconfig-search-wrap">
            <Search className="code-pconfig-search-icon" size={16} />
            <input
              type="text"
              placeholder="搜索流水线组名称、标识、物理流水线 ID 或关联方案..."
              className="code-pconfig-search-input"
              value={searchQuery}
              onChange={(e) => setSearchQuery(e.target.value)}
            />
          </div>

          <div className="code-pconfig-filter-group">
            <Filter size={14} className="code-pconfig-filter-icon" />
            <select
              value={selectedType}
              onChange={(e) => setSelectedType(e.target.value)}
              className="code-pconfig-type-select"
            >
              <option value="ALL">全部物理流水线类型</option>
              {availableTypes.map((t) => (
                <option key={t} value={t}>
                  {t}
                </option>
              ))}
            </select>
          </div>
        </div>

        {(selectedType !== 'ALL' || searchQuery.trim()) && (
          <button
            type="button"
            className="btn btn-secondary btn-small code-pconfig-reset-btn"
            onClick={() => {
              setSelectedType('ALL')
              setSearchQuery('')
            }}
          >
            重置筛选
          </button>
        )}
      </div>

      {/* 主双层折叠表格 (Master-Detail Table) */}
      <div className="glass-card code-page-main-card code-pconfig-table-card">
        <div className="code-table-wrap code-table-wrap--borderless">
          <table className="code-pconfig-table">
            <thead>
              <tr className="code-pconfig-thead-row">
                <th className="code-pconfig-th--expand" />
                <th className="code-pconfig-th code-pconfig-th--name">
                  流水线组名称 / 标识 (Key)
                </th>
                <th className="code-pconfig-th code-pconfig-th--count">组内物理节点</th>
                <th className="code-pconfig-th code-pconfig-th--count">挂载方案数</th>
                <th className="code-pconfig-th">组功能描述</th>
                <th className="code-pconfig-th code-pconfig-th--actions">操作</th>
              </tr>
            </thead>
            <tbody>
              {loading ? (
                <tr>
                  <td colSpan={6} className="code-pconfig-state-cell">
                    <RefreshCw size={24} className="animate-spin code-pconfig-state-icon" />
                    <div>正在读取流水线配置数据...</div>
                  </td>
                </tr>
              ) : visibleGroups.length > 0 || unassignedPipelinesData.isVisible ? (
                <>
                  {visibleGroups.map(
                    ({ group, matchedPipelines, allPipelines, totalSchemesInGroup }) => (
                      <PipelineGroupSection
                        key={`group-${group.id}`}
                        group={group}
                        allPipelines={allPipelines}
                        matchedPipelines={matchedPipelines}
                        totalSchemesInGroup={totalSchemesInGroup}
                        isExpanded={expandedGroupIds.has(group.id)}
                        isAdmin={isAdmin}
                        onToggleExpand={toggleGroupExpand}
                        onOpenAttachModal={handleOpenAttachModal}
                        onEditGroup={(g) => {
                          setActiveGroup(g)
                          setShowGroupModal(true)
                        }}
                        onDeleteGroup={handleDeleteGroup}
                        getSchemesForPipeline={getSchemesForPipeline}
                        getPipelineWebURL={getPipelineWebURL}
                        onDetachPipeline={handleDetachPipeline}
                        onTriggerSync={handleTriggerSync}
                        onEditPipeline={onEditPipeline}
                        onDeletePipeline={onDeletePipeline}
                      />
                    ),
                  )}

                  {unassignedPipelinesData.isVisible && (
                    <PipelineListSection
                      allUnassignedCount={unassignedPipelinesData.all.length}
                      matchedPipelines={unassignedPipelinesData.matched}
                      expanded={unassignedExpanded}
                      isAdmin={isAdmin}
                      onToggleExpand={() => setUnassignedExpanded((prev) => !prev)}
                      getSchemesForPipeline={getSchemesForPipeline}
                      getPipelineWebURL={getPipelineWebURL}
                      onJoinPipeline={handleOpenJoinModal}
                      onTriggerSync={handleTriggerSync}
                      onEditPipeline={onEditPipeline}
                      onDeletePipeline={onDeletePipeline}
                    />
                  )}
                </>
              ) : (
                <tr>
                  <td colSpan={6} className="code-pconfig-state-cell">
                    <Box size={24} className="code-pconfig-empty-icon" />
                    <div>未找到匹配的流水线组或流水线记录</div>
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </div>

      {/* 流水线组新建 / 编辑 Modal */}
      <PipelineGroupModal
        open={showGroupModal}
        activeGroup={activeGroup}
        saving={savingGroup}
        onChange={setActiveGroup}
        onClose={() => setShowGroupModal(false)}
        onSubmit={handleSaveGroup}
      />

      {/* 批量关联入组 + 单条加入组 Modal */}
      <GroupPipelinesModal
        pipelines={pipelines}
        pipelineGroups={pipelineGroups}
        attachModalGroup={attachModalGroup}
        selectedPipelineIdsToAttach={selectedPipelineIdsToAttach}
        attaching={attaching}
        onChangeSelectedIds={setSelectedPipelineIdsToAttach}
        onCloseAttach={() => setAttachModalGroup(null)}
        onConfirmAttach={handleConfirmAttach}
        joinModalPipeline={joinModalPipeline}
        targetGroupIdToJoin={targetGroupIdToJoin}
        joining={joining}
        onChangeTargetGroupId={setTargetGroupIdToJoin}
        onCloseJoin={() => setJoinModalPipeline(null)}
        onConfirmJoin={handleConfirmJoin}
      />

      {/* Sync Diff Modal */}
      <SyncDiffModal
        visible={diffModalVisible}
        pipeline={syncTargetPipeline}
        loading={diffLoading}
        diffResult={diffResult}
        apiBase={apiBase}
        onClose={() => setDiffModalVisible(false)}
        onRefreshDiff={() => {
          if (syncTargetPipeline) return handleTriggerSync(syncTargetPipeline)
        }}
        onConfirmSync={handleConfirmSync}
      />
    </div>
  )
}

export const PipelineConfig = PipelineConfigPage
