import React from 'react'
import {
  Pagination,
  StatusTag,
  getDepartmentDisplayPath,
  getShortDepartmentPath,
} from '@code/common'
import {
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Edit3,
  Eye,
  RefreshCw,
  Trash2,
  Users,
  XCircle,
} from 'lucide-react'
import { ManagedCommitter } from '../../../types'

export interface CommitterTableProps {
  committers: ManagedCommitter[]
  total: number
  loading: boolean
  currentPage: number
  pageSize: number
  sortField: string
  sortOrder: 'asc' | 'desc'
  isSuperAdmin: boolean
  onSort: (field: string) => void
  onPageChange: (page: number) => void
  onViewDetail: (committer: ManagedCommitter) => void
  onEdit: (committer: ManagedCommitter) => void
  onToggleStatus: (committer: ManagedCommitter) => void
  onDelete: (committer: ManagedCommitter) => void
}

const formatDate = (ts: string): string => {
  if (!ts) return '-'
  try {
    return new Date(ts).toLocaleDateString('zh-CN')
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

export const CommitterTable: React.FC<CommitterTableProps> = ({
  committers,
  total,
  loading,
  currentPage,
  pageSize,
  sortField,
  sortOrder,
  isSuperAdmin,
  onSort,
  onPageChange,
  onViewDetail,
  onEdit,
  onToggleStatus,
  onDelete,
}) => {
  const renderSortIcon = (field: string) => {
    if (sortField !== field) {
      return <ChevronDown size={13} className="code-committers-sort-icon--inactive" />
    }
    return sortOrder === 'asc' ? <ChevronUp size={13} /> : <ChevronDown size={13} />
  }

  if (loading) {
    return (
      <div className="code-committers-state">
        <RefreshCw size={32} className="animate-spin code-committers-state-icon" />
        <p className="code-committers-state-text">加载中...</p>
      </div>
    )
  }

  if (committers.length === 0) {
    return (
      <div className="code-committers-state">
        <Users size={32} className="code-committers-state-icon" />
        <p className="code-committers-state-text">暂无 Committer 数据</p>
      </div>
    )
  }

  return (
    <>
      <div className="code-committers-table-wrap">
        <table className="table code-committers-table">
          <thead>
            <tr>
              <th>账号 ID</th>
              <th>姓名</th>
              <th className="code-committers-th--sortable" onClick={() => onSort('department')}>
                部门 {renderSortIcon('department')}
              </th>
              <th className="code-committers-th--sortable" onClick={() => onSort('role')}>
                角色 {renderSortIcon('role')}
              </th>
              <th>岗位类型</th>
              <th className="code-committers-th--sortable" onClick={() => onSort('status')}>
                状态 {renderSortIcon('status')}
              </th>
              <th className="code-committers-th--sortable" onClick={() => onSort('appointed_at')}>
                任命时间 {renderSortIcon('appointed_at')}
              </th>
              <th className="code-committers-th--right">操作</th>
            </tr>
          </thead>
          <tbody>
            {committers.map((cm) => {
              const fullPath = getDeptFullPath(cm)
              return (
                <tr key={cm.id}>
                  <td className="code-committers-td--mono">{cm.account}</td>
                  <td>{cm.user?.name || '-'}</td>
                  <td title={fullPath || undefined}>
                    {fullPath ? getShortDepartmentPath(fullPath, 2) : '-'}
                  </td>
                  <td>{cm.role || '-'}</td>
                  <td>{cm.position_type || '-'}</td>
                  <td>
                    <StatusTag
                      status={cm.status === 'active' ? 'success' : 'neutral'}
                      text={cm.status === 'active' ? '在任' : '已免职'}
                      size="sm"
                    />
                  </td>
                  <td className="code-committers-td--time">{formatDate(cm.appointed_at)}</td>
                  <td className="code-committers-td--right">
                    <div className="code-committers-row-actions">
                      <button
                        type="button"
                        className="btn btn-secondary btn-small"
                        title="详情"
                        onClick={() => onViewDetail(cm)}
                      >
                        <Eye size={14} />
                      </button>
                      {isSuperAdmin && (
                        <>
                          <button
                            type="button"
                            className="btn btn-secondary btn-small"
                            title="编辑"
                            onClick={() => onEdit(cm)}
                          >
                            <Edit3 size={14} />
                          </button>
                          <button
                            type="button"
                            className="btn btn-secondary btn-small"
                            title={cm.status === 'active' ? '免职' : '复任'}
                            onClick={() => onToggleStatus(cm)}
                          >
                            {cm.status === 'active' ? (
                              <XCircle size={14} />
                            ) : (
                              <CheckCircle2 size={14} />
                            )}
                          </button>
                          <button
                            type="button"
                            className="btn btn-secondary btn-small"
                            title="删除"
                            onClick={() => onDelete(cm)}
                          >
                            <Trash2 size={14} />
                          </button>
                        </>
                      )}
                    </div>
                  </td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>

      {total > 0 && (
        <div className="code-committers-pagination">
          <Pagination
            totalItems={total}
            page={currentPage}
            pageSize={pageSize}
            onPageChange={onPageChange}
          />
        </div>
      )}
    </>
  )
}
