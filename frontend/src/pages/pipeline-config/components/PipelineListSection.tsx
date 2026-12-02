import React from 'react'
import {
  ChevronDown,
  ChevronRight,
  Edit,
  ExternalLink,
  FolderPlus,
  LogOut,
  RefreshCw,
  Trash2,
  Unlink,
} from 'lucide-react'
import { ExecutionScheme, Pipeline } from '../../../types'

export const getPipelineTypeBadgeClass = (type: string): string => {
  switch (type) {
    case '每日构建':
      return 'code-pconfig-type-badge code-pconfig-type-badge--daily'
    case 'MR':
    case 'MR触发':
      return 'code-pconfig-type-badge code-pconfig-type-badge--mr'
    case '手动触发':
      return 'code-pconfig-type-badge code-pconfig-type-badge--manual'
    default:
      return 'code-pconfig-type-badge code-pconfig-type-badge--default'
  }
}

export interface PipelineSubTableProps {
  pipelines: Pipeline[]
  variant: 'grouped' | 'unassigned'
  isAdmin: boolean
  getSchemesForPipeline: (p: Pipeline) => ExecutionScheme[]
  getPipelineWebURL: (p: Pipeline) => string
  onDetachPipeline?: (p: Pipeline) => void
  onJoinPipeline?: (p: Pipeline) => void
  onTriggerSync: (p: Pipeline) => void
  onEditPipeline: (p: Pipeline) => void
  onDeletePipeline: (id: number) => void
}

export const PipelineSubTable: React.FC<PipelineSubTableProps> = ({
  pipelines,
  variant,
  isAdmin,
  getSchemesForPipeline,
  getPipelineWebURL,
  onDetachPipeline,
  onJoinPipeline,
  onTriggerSync,
  onEditPipeline,
  onDeletePipeline,
}) => {
  const isUnassigned = variant === 'unassigned'

  return (
    <table className="code-pconfig-subtable">
      <thead>
        <tr className="code-pconfig-subtable-head">
          <th className="code-pconfig-subth code-pconfig-subth--id">物理流水线 ID</th>
          <th className="code-pconfig-subth code-pconfig-subth--name">流水线名称</th>
          <th className="code-pconfig-subth code-pconfig-subth--type">类型</th>
          <th className="code-pconfig-subth code-pconfig-subth--status">节点状态</th>
          <th className="code-pconfig-subth code-pconfig-subth--schemes">绑定方案数</th>
          <th className="code-pconfig-subth code-pconfig-subth--owner">负责人</th>
          <th className="code-pconfig-subth">描述</th>
          <th
            className={`code-pconfig-subth ${
              isUnassigned ? 'code-pconfig-subth--actions-wide' : 'code-pconfig-subth--actions'
            }`}
          >
            操作
          </th>
        </tr>
      </thead>
      <tbody>
        {pipelines.map((p) => {
          const pSchemes = getSchemesForPipeline(p)
          const webURL = getPipelineWebURL(p)

          return (
            <tr key={p.id || p.pipeline_id} className="code-pconfig-subrow">
              <td className="code-pconfig-subtd code-pconfig-subtd--id">
                <span className="code-pconfig-pipeline-id">{p.pipeline_id}</span>
              </td>
              <td className="code-pconfig-subtd code-pconfig-subtd--name">
                <div className="code-pconfig-name-wrap">
                  {webURL ? (
                    <a
                      href={webURL}
                      target="_blank"
                      rel="noopener noreferrer"
                      className="code-pconfig-ext-link"
                      title="跳转至三方控制台"
                    >
                      <span>{p.name}</span>
                      <ExternalLink size={12} className="code-pconfig-ext-icon" />
                    </a>
                  ) : (
                    <span>{p.name}</span>
                  )}
                </div>
              </td>
              <td className="code-pconfig-subtd">
                <span className={getPipelineTypeBadgeClass(p.type)}>{p.type}</span>
              </td>
              <td className="code-pconfig-subtd">
                <span className="code-pconfig-status-active">活跃中</span>
              </td>
              <td className="code-pconfig-subtd">
                <span
                  className={`code-pconfig-scheme-count ${
                    pSchemes.length > 0
                      ? 'code-pconfig-scheme-count--has'
                      : 'code-pconfig-scheme-count--zero'
                  }`}
                >
                  {pSchemes.length} 个方案
                </span>
              </td>
              <td className="code-pconfig-subtd code-pconfig-subtd--owner">
                {p.owner_name || <span className="code-pconfig-muted">-</span>}
              </td>
              <td className="code-pconfig-subtd code-pconfig-subtd--desc">
                {p.description || '-'}
              </td>
              <td className="code-pconfig-subtd code-pconfig-subtd--actions">
                <div className="code-pconfig-row-actions">
                  {isAdmin && (
                    <>
                      {isUnassigned
                        ? onJoinPipeline && (
                            <button
                              type="button"
                              className="btn btn-primary btn-small code-pconfig-btn-join"
                              onClick={() => onJoinPipeline(p)}
                              title="将该物理流水线加入指定组"
                            >
                              <FolderPlus size={12} /> 加入组
                            </button>
                          )
                        : onDetachPipeline && (
                            <button
                              type="button"
                              className="btn btn-secondary btn-small code-pconfig-btn-detach"
                              onClick={() => onDetachPipeline(p)}
                              title="移出流水线组"
                            >
                              <LogOut size={11} /> 移出组
                            </button>
                          )}
                      <button
                        type="button"
                        className="btn btn-secondary btn-small code-pconfig-btn-mini"
                        onClick={() => onTriggerSync(p)}
                        title="同步三方执行方案"
                      >
                        <RefreshCw size={11} />
                      </button>
                      <button
                        type="button"
                        className="btn btn-secondary btn-small code-pconfig-btn-mini"
                        onClick={() => onEditPipeline(p)}
                        title="编辑物理流水线"
                      >
                        <Edit size={11} />
                      </button>
                      {p.id && (
                        <button
                          type="button"
                          className="btn btn-danger btn-small code-pconfig-btn-mini"
                          onClick={() => onDeletePipeline(p.id!)}
                          title="删除物理流水线"
                        >
                          <Trash2 size={11} />
                        </button>
                      )}
                    </>
                  )}
                </div>
              </td>
            </tr>
          )
        })}
      </tbody>
    </table>
  )
}

export interface PipelineListSectionProps {
  allUnassignedCount: number
  matchedPipelines: Pipeline[]
  expanded: boolean
  isAdmin: boolean
  onToggleExpand: () => void
  getSchemesForPipeline: (p: Pipeline) => ExecutionScheme[]
  getPipelineWebURL: (p: Pipeline) => string
  onJoinPipeline: (p: Pipeline) => void
  onTriggerSync: (p: Pipeline) => void
  onEditPipeline: (p: Pipeline) => void
  onDeletePipeline: (id: number) => void
}

export const PipelineListSection: React.FC<PipelineListSectionProps> = ({
  allUnassignedCount,
  matchedPipelines,
  expanded,
  isAdmin,
  onToggleExpand,
  getSchemesForPipeline,
  getPipelineWebURL,
  onJoinPipeline,
  onTriggerSync,
  onEditPipeline,
  onDeletePipeline,
}) => {
  return (
    <React.Fragment>
      <tr
        className={`code-pconfig-unassigned-row ${
          expanded ? 'code-pconfig-unassigned-row--expanded' : ''
        }`}
        onClick={onToggleExpand}
      >
        <td className="code-pconfig-td--expand code-pconfig-td--expand-warn">
          <div className="code-pconfig-expand-box code-pconfig-expand-box--warn">
            {expanded ? (
              <ChevronDown size={15} className="code-pconfig-expand-icon--warn" />
            ) : (
              <ChevronRight size={15} />
            )}
          </div>
        </td>
        <td className="code-pconfig-td">
          <div className="code-pconfig-group-name-wrap">
            <Unlink size={16} className="code-pconfig-unassigned-icon" />
            <span className="code-pconfig-group-name">未纳入分组</span>
            <span className="code-pconfig-unassigned-badge">独立物理流水线</span>
          </div>
        </td>
        <td className="code-pconfig-td">
          <span
            className={`code-pconfig-count ${
              allUnassignedCount > 0 ? 'code-pconfig-count--warn' : 'code-pconfig-count--muted'
            }`}
          >
            {allUnassignedCount} 条未归组
          </span>
        </td>
        <td className="code-pconfig-td">
          <span className="code-pconfig-count--muted">-</span>
        </td>
        <td className="code-pconfig-td code-pconfig-td--unassigned-desc">
          尚未加入任何流水线组，不会参与组智能负载均衡调度，可点击“加入组”快速分配。
        </td>
        <td className="code-pconfig-td code-pconfig-td--actions">
          <span className="code-pconfig-unassigned-toggle">
            {expanded ? '点击收起' : '点击展开'}
          </span>
        </td>
      </tr>

      {expanded && (
        <tr className="code-pconfig-child-row--unassigned">
          <td colSpan={6} className="code-pconfig-child-cell">
            <div className="code-pconfig-child-panel code-pconfig-child-panel--unassigned">
              <PipelineSubTable
                pipelines={matchedPipelines}
                variant="unassigned"
                isAdmin={isAdmin}
                getSchemesForPipeline={getSchemesForPipeline}
                getPipelineWebURL={getPipelineWebURL}
                onJoinPipeline={onJoinPipeline}
                onTriggerSync={onTriggerSync}
                onEditPipeline={onEditPipeline}
                onDeletePipeline={onDeletePipeline}
              />
            </div>
          </td>
        </tr>
      )}
    </React.Fragment>
  )
}
