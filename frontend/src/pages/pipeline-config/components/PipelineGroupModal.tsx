import React from 'react'
import { Modal } from '@code/common'
import { PipelineGroup } from '../../../types'

export interface PipelineGroupModalProps {
  open: boolean
  activeGroup: Partial<PipelineGroup> | null
  saving: boolean
  onChange: (group: Partial<PipelineGroup>) => void
  onClose: () => void
  onSubmit: (e: React.FormEvent) => void
}

export const PipelineGroupModal: React.FC<PipelineGroupModalProps> = ({
  open,
  activeGroup,
  saving,
  onChange,
  onClose,
  onSubmit,
}) => {
  return (
    <Modal
      open={open && !!activeGroup}
      title={activeGroup?.id ? '编辑流水线组' : '新建流水线组 (资源池)'}
      subtitle={
        activeGroup?.id
          ? '修改流水线组的基础配置信息'
          : '创建用于管理和调度物理流水线节点的资源池'
      }
      onClose={onClose}
      width="md"
      footer={
        <div className="code-pconfig-modal-footer">
          <button
            type="button"
            className="btn btn-secondary"
            onClick={onClose}
            disabled={saving}
          >
            取消
          </button>
          <button
            type="submit"
            form="pipeline-group-form"
            className="btn btn-primary"
            disabled={saving}
          >
            {saving ? '正在保存...' : '确认保存'}
          </button>
        </div>
      }
    >
      {activeGroup && (
        <form id="pipeline-group-form" onSubmit={onSubmit} className="code-pconfig-form">
          <div>
            <label className="code-pconfig-label">
              组唯一标识 (Group Key) <span className="code-pconfig-required">*</span>
            </label>
            <input
              type="text"
              placeholder="例如: backend-group"
              value={activeGroup.group_key || ''}
              onChange={(e) => onChange({ ...activeGroup, group_key: e.target.value })}
              disabled={!!activeGroup.id}
              className="code-input code-pconfig-full-field"
              required
            />
          </div>

          <div>
            <label className="code-pconfig-label">
              流水线组展示名称 <span className="code-pconfig-required">*</span>
            </label>
            <input
              type="text"
              placeholder="例如: 后端流水线组"
              value={activeGroup.name || ''}
              onChange={(e) => onChange({ ...activeGroup, name: e.target.value })}
              className="code-input code-pconfig-full-field"
              required
            />
          </div>

          <div>
            <label className="code-pconfig-label">描述说明</label>
            <textarea
              rows={3}
              placeholder="请输入该流水线组的功能用途与承载说明..."
              value={activeGroup.description || ''}
              onChange={(e) => onChange({ ...activeGroup, description: e.target.value })}
              className="code-textarea code-pconfig-textarea"
            />
          </div>
        </form>
      )}
    </Modal>
  )
}
