import React from 'react'
import { Modal } from '@code/common'
import { AlertCircle } from 'lucide-react'
import { Pipeline, PipelineGroup } from '../../../types'
import { getPipelineTypeBadgeClass } from './PipelineListSection'

export interface GroupPipelinesModalProps {
  pipelines: Pipeline[]
  pipelineGroups: PipelineGroup[]
  // 从组发起：批量关联流水线入组
  attachModalGroup: PipelineGroup | null
  selectedPipelineIdsToAttach: number[]
  attaching: boolean
  onChangeSelectedIds: (ids: number[]) => void
  onCloseAttach: () => void
  onConfirmAttach: () => void
  // 从未分组流水线发起：单条加入指定组
  joinModalPipeline: Pipeline | null
  targetGroupIdToJoin: number | ''
  joining: boolean
  onChangeTargetGroupId: (groupId: number | '') => void
  onCloseJoin: () => void
  onConfirmJoin: () => void
}

export const GroupPipelinesModal: React.FC<GroupPipelinesModalProps> = ({
  pipelines,
  pipelineGroups,
  attachModalGroup,
  selectedPipelineIdsToAttach,
  attaching,
  onChangeSelectedIds,
  onCloseAttach,
  onConfirmAttach,
  joinModalPipeline,
  targetGroupIdToJoin,
  joining,
  onChangeTargetGroupId,
  onCloseJoin,
  onConfirmJoin,
}) => {
  const eligiblePipelines = pipelines.filter((p) => !p.group_id || p.group_id === 0)
  const selectedGroup = pipelineGroups.find((g) => g.id === Number(targetGroupIdToJoin))

  return (
    <>
      <Modal
        open={!!attachModalGroup}
        title={`关联物理流水线至 [${attachModalGroup?.name || ''}]`}
        subtitle="请勾选尚未归组的物理流水线节点加入该组"
        onClose={onCloseAttach}
        width="lg"
        footer={
          <div className="code-pconfig-modal-footer">
            <button
              type="button"
              className="btn btn-secondary"
              onClick={onCloseAttach}
              disabled={attaching}
            >
              取消
            </button>
            <button
              type="button"
              className="btn btn-primary"
              onClick={onConfirmAttach}
              disabled={attaching || selectedPipelineIdsToAttach.length === 0}
            >
              {attaching ? '正在关联...' : `确认添加 (${selectedPipelineIdsToAttach.length})`}
            </button>
          </div>
        }
      >
        {attachModalGroup &&
          (eligiblePipelines.length === 0 ? (
            <div className="code-pconfig-modal-empty">
              <AlertCircle size={22} className="code-pconfig-modal-empty-icon" />
              <div>当前没有可加入该组的未归组物理流水线</div>
            </div>
          ) : (
            <div className="code-pconfig-attach-list">
              {eligiblePipelines.map((p) => {
                const isChecked = p.id ? selectedPipelineIdsToAttach.includes(p.id) : false
                return (
                  <label
                    key={p.id || p.pipeline_id}
                    className={`code-pconfig-attach-item ${
                      isChecked ? 'code-pconfig-attach-item--checked' : ''
                    }`}
                  >
                    <input
                      type="checkbox"
                      checked={isChecked}
                      onChange={(e) => {
                        if (!p.id) return
                        if (e.target.checked) {
                          onChangeSelectedIds([...selectedPipelineIdsToAttach, p.id])
                        } else {
                          onChangeSelectedIds(
                            selectedPipelineIdsToAttach.filter((id) => id !== p.id),
                          )
                        }
                      }}
                    />
                    <div className="code-pconfig-attach-body">
                      <div className="code-pconfig-attach-title">
                        <span>{p.name}</span>
                        <span className={getPipelineTypeBadgeClass(p.type)}>{p.type}</span>
                      </div>
                      <div className="code-pconfig-attach-meta">
                        ID: {p.pipeline_id} - 负责人: {p.owner_name || '未分配'}
                      </div>
                    </div>
                  </label>
                )
              })}
            </div>
          ))}
      </Modal>

      <Modal
        open={!!joinModalPipeline}
        title="将流水线加入流水线组"
        subtitle={
          joinModalPipeline
            ? `请选择要将物理流水线 ${joinModalPipeline.name} ${
                joinModalPipeline.type ? `(${joinModalPipeline.type})` : ''
              } 归入的目标组`
            : undefined
        }
        onClose={onCloseJoin}
        width="md"
        footer={
          <div className="code-pconfig-modal-footer">
            <button
              type="button"
              className="btn btn-secondary"
              onClick={onCloseJoin}
              disabled={joining}
            >
              取消
            </button>
            <button
              type="button"
              className="btn btn-primary"
              onClick={onConfirmJoin}
              disabled={joining || !targetGroupIdToJoin}
            >
              {joining ? '正在加入...' : '确认加入'}
            </button>
          </div>
        }
      >
        {joinModalPipeline &&
          (pipelineGroups.length === 0 ? (
            <div className="code-pconfig-modal-empty">
              <AlertCircle size={22} className="code-pconfig-modal-empty-icon" />
              <div>当前系统中暂无流水线组，请先在上方点击“新建流水线组”。</div>
            </div>
          ) : (
            <div className="code-pconfig-join-body">
              <div>
                <label className="code-pconfig-label code-pconfig-label--lg">
                  目标流水线组 (资源池) <span className="code-pconfig-required">*</span>
                </label>
                <select
                  value={targetGroupIdToJoin || ''}
                  onChange={(e) =>
                    onChangeTargetGroupId(e.target.value ? Number(e.target.value) : '')
                  }
                  className="code-select code-pconfig-full-field"
                >
                  <option value="">-- 请选择目标流水线组 --</option>
                  {pipelineGroups.map((g) => (
                    <option key={g.id} value={g.id}>
                      {g.name} ({g.group_key}) - 包含 {g.pipeline_count || 0} 条物理流水线
                    </option>
                  ))}
                </select>
              </div>

              {selectedGroup && (
                <div className="code-pconfig-join-preview">
                  <div className="code-pconfig-join-preview-head">
                    <span className="code-pconfig-join-preview-name">{selectedGroup.name}</span>
                    <span className="code-pconfig-join-preview-key">
                      {selectedGroup.group_key}
                    </span>
                  </div>
                  <div className="code-pconfig-join-preview-meta">
                    <span>
                      组内物理节点:{' '}
                      <strong className="code-pconfig-join-preview-strong">
                        {selectedGroup.pipeline_count || 0}
                      </strong>{' '}
                      条
                    </span>
                  </div>
                  {selectedGroup.description && (
                    <div className="code-pconfig-join-preview-desc">
                      {selectedGroup.description}
                    </div>
                  )}
                </div>
              )}
            </div>
          ))}
      </Modal>
    </>
  )
}
