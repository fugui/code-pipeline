import React from 'react'
import { Drawer } from '@code/common'
import { Terminal, Square, AlertCircle } from 'lucide-react'
import { ExecutionLog } from '../types'
import './ExecutionLogModal.css'

interface ExecutionLogModalProps {
  activeExec: ExecutionLog | null
  onClose: () => void
  onCancel: (id: number) => void
}

export const ExecutionLogModal: React.FC<ExecutionLogModalProps> = ({
  activeExec,
  onClose,
  onCancel
}) => {
  const formatTime = (isoString: string | null | undefined) => {
    if (!isoString) return '-'
    const date = new Date(isoString)
    return date.toLocaleString('zh-CN', { hour12: false })
  }

  const drawerTitle = activeExec ? (
    <div className="code-exec-log-title">
      <Terminal size={18} className="code-exec-log-title__icon" />
      <span className="code-exec-log-title__text">
        控制台执行日志 #{activeExec.task_id || activeExec.id}
      </span>
    </div>
  ) : undefined

  const drawerSubtitle = activeExec ? (
    <span>
      项目: <strong className="code-exec-log-subtitle__strong">{activeExec.repo_name}</strong> | 分支:{' '}
      <strong className="code-exec-log-subtitle__strong">{activeExec.branch}</strong>
    </span>
  ) : undefined

  return (
    <Drawer
      open={!!activeExec}
      onClose={onClose}
      width="max(520px, 50%)"
      title={drawerTitle}
      subtitle={drawerSubtitle}
    >
      {activeExec && (
        <div className="code-exec-log-body">
          {/* Status overview */}
          <div className="glass-card code-exec-log-overview">
            <div className="code-exec-log-meta">
              <span className="code-exec-log-meta__label">运行状态</span>
              <span className="code-exec-log-meta__value--status">{activeExec.status}</span>
            </div>
            <div className="code-exec-log-meta">
              <span className="code-exec-log-meta__label">开始时间</span>
              <span className="code-exec-log-meta__value">{formatTime(activeExec.start_time)}</span>
            </div>
            <div className="code-exec-log-meta">
              <span className="code-exec-log-meta__label">运行时长</span>
              <span className="code-exec-log-meta__value">
                {activeExec.duration_sec ? `${activeExec.duration_sec} 秒` : '运行中'}
              </span>
            </div>

            {(activeExec.status === 'running' || activeExec.status === 'pending') && (
              <button type="button" className="btn btn-danger btn-small" onClick={() => onCancel(activeExec.id)}>
                <Square size={12} /> 停止任务
              </button>
            )}
          </div>

          {/* Error Message if failed */}
          {activeExec.error_msg && (
            <div className="glass-card code-exec-log-error">
              <span className="code-exec-log-error__title">
                <AlertCircle size={16} /> 报错中断原因
              </span>
              <p className="code-exec-log-error__msg">{activeExec.error_msg}</p>
            </div>
          )}

          {/* Execution Log Terminal */}
          <div className="code-exec-log-terminal-section">
            <h4 className="code-exec-log-terminal-section__title">控制台日志输出 (Execution Console Output)</h4>
            <div className="terminal">
              <div className="terminal-header">
                <div className="terminal-dots">
                  <div className="terminal-dot dot-red"></div>
                  <div className="terminal-dot dot-yellow"></div>
                  <div className="terminal-dot dot-green"></div>
                </div>
                <span>bash -c &quot;{activeExec.log_content || activeExec.build_log || activeExec.check_log ? 'completed' : 'waiting'}&quot;</span>
              </div>
              <div className="terminal-body">
                {activeExec.log_content || activeExec.build_log || activeExec.check_log || '$ (无控制台日志上报内容 / No execution log content)'}
              </div>
            </div>
          </div>
        </div>
      )}
    </Drawer>
  )
}
