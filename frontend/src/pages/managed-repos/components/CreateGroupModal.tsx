import React from 'react'
import { Modal } from '@code/common'
import { Info } from 'lucide-react'

export interface CreateGroupModalProps {
  open: boolean
  newGroupName: string
  newGroupPath: string
  onClose: () => void
  onGroupNameChange: (value: string) => void
  onGroupPathChange: (value: string) => void
  onSubmit: (e: React.FormEvent) => void
}

export const CreateGroupModal: React.FC<CreateGroupModalProps> = ({
  open,
  newGroupName,
  newGroupPath,
  onClose,
  onGroupNameChange,
  onGroupPathChange,
  onSubmit,
}) => {
  return (
    <Modal open={open} onClose={onClose} title="引入远程根组" width="sm" footer={null}>
      <form onSubmit={onSubmit} className="code-mrepo-form">
        <div className="code-mrepo-alert-banner">
          <Info size={16} className="code-mrepo-alert-icon" />
          <div>
            此功能用于将代码托管平台（CodeHub / GitLab 等）上<b>已存在的顶层根组</b>引入本平台。系统<b>不会</b>在远程平台创建新组。如需引入子组，请在根组导入后点击“同步”按钮递归拉取。
          </div>
        </div>

        <div className="code-mrepo-field-group">
          <label className="code-mrepo-label">组显示名称</label>
          <input
            type="text"
            required
            placeholder="例如：后端开发组"
            value={newGroupName}
            onChange={(e) => onGroupNameChange(e.target.value)}
            className="code-mrepo-input"
          />
        </div>

        <div className="code-mrepo-field-group">
          <label className="code-mrepo-label">远程组路径 (Path)</label>
          <input
            type="text"
            required
            placeholder="例如：backend (需与托管平台上的 Path 准确一致)"
            value={newGroupPath}
            onChange={(e) => onGroupPathChange(e.target.value)}
            className="code-mrepo-input"
          />
        </div>

        <div className="code-mrepo-form-actions">
          <button type="button" onClick={onClose} className="btn btn-secondary">
            取消
          </button>
          <button type="submit" className="btn btn-primary">
            确认引入
          </button>
        </div>
      </form>
    </Modal>
  )
}
