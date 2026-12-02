import React from 'react'
import { ChevronDown, ChevronRight, Edit, FolderPlus, Layers, Trash2 } from 'lucide-react'
import { ExecutionScheme, Pipeline, PipelineGroup } from '../../../types'
import { PipelineSubTable } from './PipelineListSection'

export interface PipelineGroupSectionProps {
  group: PipelineGroup
  allPipelines: Pipeline[]
  matchedPipelines: Pipeline[]
  totalSchemesInGroup: number
  isExpanded: boolean
  isAdmin: boolean
  onToggleExpand: (groupId: number) => void
  onOpenAttachModal: (group: PipelineGroup) => void
  onEditGroup: (group: PipelineGroup) => void
  onDeleteGroup: (group: PipelineGroup) => void
  getSchemesForPipeline: (p: Pipeline) => ExecutionScheme[]
  getPipelineWebURL: (p: Pipeline) => string
  onDetachPipeline: (p: Pipeline) => void
  onTriggerSync: (p: Pipeline) => void
  onEditPipeline: (p: Pipeline) => void
  onDeletePipeline: (id: number) => void
}

export const PipelineGroupSection: React.FC<PipelineGroupSectionProps> = ({
  group,
  allPipelines,
  matchedPipelines,
  totalSchemesInGroup,
  isExpanded,
  isAdmin,
  onToggleExpand,
  onOpenAttachModal,
  onEditGroup,
  onDeleteGroup,
  getSchemesForPipeline,
  getPipelineWebURL,
  onDetachPipeline,
  onTriggerSync,
  onEditPipeline,
  onDeletePipeline,
}) => {
  return (
    <React.Fragment>
      <tr
        className={`code-pconfig-group-row ${
          isExpanded ? 'code-pconfig-group-row--expanded' : ''
        }`}
        onClick={() => onToggleExpand(group.id)}
      >
        <td className="code-pconfig-td--expand">
          <div className="code-pconfig-expand-box">
            {isExpanded ? (
              <ChevronDown size={15} className="code-pconfig-expand-icon--active" />
            ) : (
              <ChevronRight size={15} />
            )}
          </div>
        </td>

        <td className="code-pconfig-td">
          <div className="code-pconfig-group-name-wrap">
            <span className="code-pconfig-group-name">{group.name}</span>
            <span className="code-pconfig-group-key">{group.group_key}</span>
          </div>
        </td>

        <td className="code-pconfig-td">
          <span
            className={`code-pconfig-count ${
              allPipelines.length > 0 ? 'code-pconfig-count--active' : 'code-pconfig-count--muted'
            }`}
          >
            {allPipelines.length} 条物理节点
          </span>
        </td>

        <td className="code-pconfig-td">
          <span
            className={`code-pconfig-count ${
              totalSchemesInGroup > 0 ? 'code-pconfig-count--info' : 'code-pconfig-count--muted'
            }`}
          >
            {totalSchemesInGroup} 个方案
          </span>
        </td>

        <td className="code-pconfig-td code-pconfig-td--desc">
          {group.description || <span className="code-pconfig-desc-empty">暂无描述</span>}
        </td>

        <td className="code-pconfig-td code-pconfig-td--actions" onClick={(e) => e.stopPropagation()}>
          <div className="code-pconfig-row-actions">
            {isAdmin && (
              <>
                <button
                  type="button"
                  className="btn btn-secondary btn-small code-pconfig-btn-attach"
                  onClick={() => onOpenAttachModal(group)}
                  title="关联物理流水线入组"
                >
                  <FolderPlus size={13} />
                  <span>关联流水线</span>
                </button>
                <button
                  type="button"
                  className="btn btn-secondary btn-small code-pconfig-btn-compact"
                  onClick={() => onEditGroup(group)}
                  title="编辑流水线组"
                >
                  <Edit size={13} />
                </button>
                <button
                  type="button"
                  className="btn btn-danger btn-small code-pconfig-btn-compact code-pconfig-btn-disabled-soft"
                  onClick={() => onDeleteGroup(group)}
                  title={allPipelines.length > 0 ? '组内仍有流水线，不可直接删除' : '删除流水线组'}
                  disabled={allPipelines.length > 0}
                >
                  <Trash2 size={13} />
                </button>
              </>
            )}
          </div>
        </td>
      </tr>

      {isExpanded && (
        <tr className="code-pconfig-child-row">
          <td colSpan={6} className="code-pconfig-child-cell">
            <div className="code-pconfig-child-panel">
              <div className="code-pconfig-child-header">
                <div className="code-pconfig-child-title">
                  <Layers size={13} className="code-pconfig-child-title-icon" />
                  <span>组内物理流水线节点 ({matchedPipelines.length} 条)</span>
                </div>
                {allPipelines.length === 0 && (
                  <span className="code-pconfig-child-hint">
                    提示：当前组暂无物理流水线，无法接收智能调度，请点击右上方“关联流水线”添加
                  </span>
                )}
              </div>

              {matchedPipelines.length > 0 ? (
                <PipelineSubTable
                  pipelines={matchedPipelines}
                  variant="grouped"
                  isAdmin={isAdmin}
                  getSchemesForPipeline={getSchemesForPipeline}
                  getPipelineWebURL={getPipelineWebURL}
                  onDetachPipeline={onDetachPipeline}
                  onTriggerSync={onTriggerSync}
                  onEditPipeline={onEditPipeline}
                  onDeletePipeline={onDeletePipeline}
                />
              ) : (
                <div className="code-pconfig-sub-empty">
                  {allPipelines.length === 0
                    ? '该组下尚未添加任何物理流水线节点'
                    : '没有匹配筛选条件的物理流水线'}
                </div>
              )}
            </div>
          </td>
        </tr>
      )}
    </React.Fragment>
  )
}
