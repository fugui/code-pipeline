import React from 'react'
import { Drawer, StatusTag, getDepartmentDisplayPath } from '@code/common'
import { CheckCircle2, Clock, XCircle } from 'lucide-react'
import { ChangeLogEntry, ManagedCommitter } from '../../../types'

export interface CommitterDetailDrawerProps {
  committer: ManagedCommitter | null
  onClose: () => void
}

const formatTime = (ts: string): string => {
  if (!ts) return '-'
  try {
    return new Date(ts).toLocaleString('zh-CN')
  } catch {
    return ts
  }
}

const getDeptFullPath = (cm: ManagedCommitter): string => {
  const dept = cm.user?.department
  if (!dept) return ''
  if (typeof dept === 'string') return dept
  return getDepartmentDisplayPath(dept)
}

const renderChangeLog = (log: ChangeLogEntry[] | undefined) => {
  if (!log || log.length === 0) {
    return <span className="code-committers-muted-text">无变更记录</span>
  }
  return (
    <div className="code-committers-changelog">
      {log.map((entry, i) => (
        <div key={i} className="code-committers-changelog-item">
          {entry.action === 'appoint' ? (
            <CheckCircle2 size={14} className="code-committers-changelog-icon--appoint" />
          ) : (
            <XCircle size={14} className="code-committers-changelog-icon--dismiss" />
          )}
          <span className="code-committers-changelog-action">
            {entry.action === 'appoint' ? '任命' : '免职'}
          </span>
          <span className="code-committers-changelog-meta">·</span>
          <span className="code-committers-changelog-meta">
            {entry.source === 'star_sync' ? 'Star同步' : '手动'}
          </span>
          <span className="code-committers-changelog-meta">·</span>
          <span className="code-committers-changelog-meta">{formatTime(entry.operated_at)}</span>
          {entry.note && <span className="code-committers-changelog-meta">· {entry.note}</span>}
        </div>
      ))}
    </div>
  )
}

export const CommitterDetailDrawer: React.FC<CommitterDetailDrawerProps> = ({
  committer,
  onClose,
}) => {
  return (
    <Drawer open={!!committer} onClose={onClose} title="Committer 详情" width={480}>
      {committer && (
        <div className="code-committers-detail">
          <div>
            <label className="code-committers-detail-label">账号 ID</label>
            <div className="code-committers-detail-account">{committer.account}</div>
          </div>
          <div>
            <label className="code-committers-detail-label">关联用户</label>
            <div>
              {committer.user?.name || '-'}{' '}
              {committer.user?.email ? `(${committer.user.email})` : ''}
            </div>
          </div>
          <div className="code-committers-detail-row">
            <div>
              <label className="code-committers-detail-label">角色</label>
              <div>{committer.role || '-'}</div>
            </div>
            <div>
              <label className="code-committers-detail-label">岗位类型</label>
              <div>{committer.position_type || '-'}</div>
            </div>
            <div>
              <label className="code-committers-detail-label">部门</label>
              <div>{getDeptFullPath(committer) || '-'}</div>
            </div>
          </div>
          <div className="code-committers-detail-row">
            <div>
              <label className="code-committers-detail-label">状态</label>
              <div>
                <StatusTag
                  status={committer.status === 'active' ? 'success' : 'neutral'}
                  text={committer.status === 'active' ? '在任' : '已免职'}
                  size="sm"
                />
              </div>
            </div>
            <div>
              <label className="code-committers-detail-label">External ID</label>
              <div>{committer.external_id || '-'}</div>
            </div>
          </div>
          <div className="code-committers-detail-row">
            <div>
              <label className="code-committers-detail-label">任命时间</label>
              <div className="code-committers-detail-time">{formatTime(committer.appointed_at)}</div>
            </div>
            <div>
              <label className="code-committers-detail-label">免职时间</label>
              <div className="code-committers-detail-time">
                {committer.dismissed_at ? formatTime(committer.dismissed_at) : '-'}
              </div>
            </div>
          </div>
          <div>
            <label className="code-committers-detail-label code-committers-detail-label--icon">
              <Clock size={12} /> 变更历史
            </label>
            {renderChangeLog(committer.change_log)}
          </div>
        </div>
      )}
    </Drawer>
  )
}
