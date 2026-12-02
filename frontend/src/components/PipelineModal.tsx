import React from 'react'
import { Loader2, HelpCircle, RefreshCw, Cloud, Info } from 'lucide-react'
import { Modal } from '@code/common'
import { Pipeline, PipelineGroup } from '../types'
import './PipelineModal.css'

interface PipelineModalProps {
  isAdmin?: boolean
  visible: boolean
  activePipeline: Pipeline | null
  pipelineGroups?: PipelineGroup[]
  onChange: (pipeline: Pipeline) => void
  onSave: (e: React.FormEvent) => void
  onClose: () => void
  isFetchingPipeline: boolean
  pipelineFetchError: string
  onFetchRemoteInfo: (pipelineID: string) => void
}

export const PipelineModal: React.FC<PipelineModalProps> = ({
  isAdmin = true,
  visible,
  activePipeline,
  pipelineGroups = [],
  onChange,
  onSave,
  onClose,
  isFetchingPipeline,
  pipelineFetchError,
  onFetchRemoteInfo
}) => {
  if (!activePipeline) return null

  const modalFooter = (
    <div className="code-pipeline-modal-footer">
      <button type="button" className="btn btn-secondary" onClick={onClose}>
        {isAdmin ? '取消' : '关闭'}
      </button>
      {isAdmin && (
        <button
          form="pipeline-modal-form"
          type="submit"
          className="btn btn-primary"
          disabled={isFetchingPipeline}
        >
          {isFetchingPipeline ? (
            <>
              <Loader2 className="animate-spin" size={14} />
              处理中...
            </>
          ) : (
            activePipeline.id ? '保存修改' : '确认导入'
          )}
        </button>
      )}
    </div>
  )

  const isInfoNotice = pipelineFetchError.includes('提示')

  return (
    <Modal
      open={visible}
      onClose={onClose}
      title={activePipeline.id ? (isAdmin ? '编辑流水线元数据' : '查看流水线元数据 (只读)') : '导入流水线'}
      subtitle={activePipeline.id ? '维护流水线基本配置及关联的三方元数据' : '通过流水线唯一 ID 同步三方元数据并导入本地管理'}
      width="lg"
      footer={modalFooter}
    >
      <form id="pipeline-modal-form" onSubmit={onSave} className="code-pipeline-modal-form">
        {/* 1. 流水线唯一 ID */}
        <div>
          <label className="code-pipeline-modal-label--inline">
            流水线唯一 ID (Pipeline ID)
            <span title="从三方流水线系统获取的唯一标识" className="code-pipeline-modal-help-wrap">
              <HelpCircle size={14} className="code-pipeline-modal-help-icon" />
            </span>
          </label>
          <div className="code-pipeline-modal-id-row">
            <input
              type="text"
              className="code-input code-pipeline-modal-id-input"
              placeholder="例如: pipeline_demo_01"
              value={activePipeline.pipeline_id || ''}
              onChange={(e) => onChange({ ...activePipeline, pipeline_id: e.target.value })}
              onBlur={() => !activePipeline.id && activePipeline.pipeline_id && onFetchRemoteInfo(activePipeline.pipeline_id)}
              disabled={!!activePipeline.id || !isAdmin}
              required
            />
            {!activePipeline.id && isAdmin && (
              <button
                type="button"
                className="btn btn-secondary code-pipeline-modal-fetch-btn"
                onClick={() => onFetchRemoteInfo(activePipeline.pipeline_id)}
                disabled={isFetchingPipeline || !activePipeline.pipeline_id}
                title="根据流水线 ID 自动拉取三方服务信息与方案名称"
              >
                {isFetchingPipeline ? <Loader2 className="animate-spin" size={14} /> : <RefreshCw size={14} />}
                {isFetchingPipeline ? '正在拉取...' : '同步三方信息'}
              </button>
            )}
          </div>
          {pipelineFetchError && (
            <div
              className={`code-pipeline-modal-notice ${
                isInfoNotice ? 'code-pipeline-modal-notice--info' : 'code-pipeline-modal-notice--danger'
              }`}
            >
              <Info size={16} className="code-pipeline-modal-notice__icon" />
              <span>{pipelineFetchError}</span>
            </div>
          )}
        </div>

        {/* 2. 流水线名称 */}
        <div>
          <label className="code-pipeline-modal-label">流水线名称</label>
          <input
            type="text"
            className="code-input code-pipeline-modal-full-input"
            placeholder="例如: 每日合并扫描流水线"
            value={activePipeline.name || ''}
            onChange={(e) => onChange({ ...activePipeline, name: e.target.value })}
            disabled={!isAdmin}
            required
          />
        </div>

        {/* 3. 流水线类型与所属分组 */}
        <div className="code-pipeline-modal-grid">
          <div>
            <label className="code-pipeline-modal-label">流水线类型</label>
            <div className="code-pipeline-modal-type-group">
              <label
                className={`code-pipeline-modal-checkbox-label ${
                  !isAdmin ? 'code-pipeline-modal-checkbox-label--readonly' : ''
                }`}
              >
                <input
                  type="checkbox"
                  className="code-pipeline-modal-checkbox"
                  checked={(activePipeline.type || '').includes('MR')}
                  disabled={!isAdmin}
                  onChange={(e) => {
                    const currentTypes = activePipeline.type ? activePipeline.type.split(',').filter(Boolean) : []
                    const newTypes = e.target.checked
                      ? [...currentTypes, 'MR']
                      : currentTypes.filter(t => t !== 'MR')
                    onChange({ ...activePipeline, type: newTypes.join(',') })
                  }}
                />
                MR 定时看护
              </label>
              <label
                className={`code-pipeline-modal-checkbox-label ${
                  !isAdmin ? 'code-pipeline-modal-checkbox-label--readonly' : ''
                }`}
              >
                <input
                  type="checkbox"
                  className="code-pipeline-modal-checkbox"
                  checked={(activePipeline.type || '').includes('每日构建')}
                  disabled={!isAdmin}
                  onChange={(e) => {
                    const currentTypes = activePipeline.type ? activePipeline.type.split(',').filter(Boolean) : []
                    const newTypes = e.target.checked
                      ? [...currentTypes, '每日构建']
                      : currentTypes.filter(t => t !== '每日构建')
                    onChange({ ...activePipeline, type: newTypes.join(',') })
                  }}
                />
                每日构建
              </label>
            </div>
          </div>
          <div>
            <label className="code-pipeline-modal-label">所属流水线组 (资源池)</label>
            <select
              className="code-select code-pipeline-modal-full-input"
              value={activePipeline.group_id || ''}
              onChange={(e) => {
                const val = e.target.value ? Number(e.target.value) : undefined
                onChange({ ...activePipeline, group_id: val })
              }}
              disabled={!isAdmin}
            >
              <option value="">-- 未加入流水线组 (独立流水线) --</option>
              {pipelineGroups.map(g => (
                <option key={g.id} value={g.id}>
                  {g.name} ({g.group_key})
                </option>
              ))}
            </select>
          </div>
        </div>

        {/* 4. 三方平台只读元数据 (卡片展示) */}
        <div className="code-pipeline-modal-remote-card">
          <div className="code-pipeline-modal-remote-card__header">
            <span className="code-pipeline-modal-remote-card__title">
              <Cloud size={15} className="code-pipeline-modal-remote-card__icon" />
              三方平台关联属性
            </span>
            <span className="code-pipeline-modal-remote-card__badge">只读同步</span>
          </div>
          <div className="code-pipeline-modal-remote-grid">
            <div className="code-pipeline-modal-remote-item">
              <span className="code-pipeline-modal-remote-item__label">三方服务 ID (ServiceID)</span>
              <span
                className={`code-pipeline-modal-remote-item__value ${
                  !activePipeline.service_id ? 'code-pipeline-modal-remote-item__value--empty' : ''
                }`}
              >
                {activePipeline.service_id || '未拉取'}
              </span>
            </div>
            <div className="code-pipeline-modal-remote-item">
              <span className="code-pipeline-modal-remote-item__label">三方 Workspace ID</span>
              <span
                className={`code-pipeline-modal-remote-item__value ${
                  !activePipeline.workspace_id ? 'code-pipeline-modal-remote-item__value--empty' : ''
                }`}
              >
                {activePipeline.workspace_id || '未拉取'}
              </span>
            </div>
            <div className="code-pipeline-modal-remote-item">
              <span className="code-pipeline-modal-remote-item__label">三方项目 ID (OwnerID)</span>
              <span
                className={`code-pipeline-modal-remote-item__value ${
                  !activePipeline.owner_id ? 'code-pipeline-modal-remote-item__value--empty' : ''
                }`}
              >
                {activePipeline.owner_id || '未拉取'}
              </span>
            </div>
            <div className="code-pipeline-modal-remote-item">
              <span className="code-pipeline-modal-remote-item__label">三方项目名称 (OwnerName)</span>
              <span
                className={`code-pipeline-modal-remote-item__value ${
                  !activePipeline.owner_name ? 'code-pipeline-modal-remote-item__value--empty' : ''
                }`}
              >
                {activePipeline.owner_name || '未拉取'}
              </span>
            </div>
          </div>
        </div>

        {/* 5. 描述说明 */}
        <div>
          <label className="code-pipeline-modal-label">描述说明</label>
          <textarea
            className="code-textarea code-pipeline-modal-textarea"
            placeholder="请输入流水线的描述与用途..."
            rows={3}
            value={activePipeline.description || ''}
            onChange={(e) => onChange({ ...activePipeline, description: e.target.value })}
            disabled={!isAdmin}
          />
        </div>
      </form>
    </Modal>
  )
}
