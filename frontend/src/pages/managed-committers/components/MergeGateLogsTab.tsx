import React, { useCallback, useEffect, useState } from 'react'
import {
  Modal,
  Pagination,
  StatusTag,
  resolveRepoWebUrl,
  usePagination,
  useToast,
} from '@code/common'
import { ExternalLink, History, RefreshCw, Trash2 } from 'lucide-react'
import { MergeGateLog } from '../../../types'
import { cleanupMergeGateLogs, getErrorMessage, listMergeGateLogs } from '../../../api'

export interface MergeGateLogsTabProps {
  apiBase: string
  token: string
  isSuperAdmin: boolean
}

const formatTime = (ts: string): string => {
  if (!ts) return '-'
  try {
    return new Date(ts).toLocaleString('zh-CN')
  } catch {
    return ts
  }
}

export const MergeGateLogsTab: React.FC<MergeGateLogsTabProps> = ({
  apiBase,
  token,
  isSuperAdmin,
}) => {
  const { showToast } = useToast()
  const [gateLogs, setGateLogs] = useState<MergeGateLog[]>([])
  const [gateLogTotal, setGateLogTotal] = useState(0)
  const [gateLogLoading, setGateLogLoading] = useState(false)
  const [gateLogFilter, setGateLogFilter] = useState({
    username: '',
    passed: 'all',
    project_id: '',
  })
  const { page: logPage, pageSize: logPageSize, setPage: setLogPage } = usePagination({
    defaultPageSize: 25,
  })

  const [cleanDays, setCleanDays] = useState(30)
  const [cleaning, setCleaning] = useState(false)
  const [cleanModalOpen, setCleanModalOpen] = useState(false)

  const fetchGateLogs = useCallback(async () => {
    setGateLogLoading(true)
    try {
      const data = await listMergeGateLogs(
        {
          page: logPage,
          page_size: logPageSize,
          username: gateLogFilter.username || undefined,
          passed: gateLogFilter.passed,
          project_id: gateLogFilter.project_id || undefined,
        },
        { apiBase, token },
      )
      setGateLogs(data.items || [])
      setGateLogTotal(data.total || 0)
    } catch (err) {
      console.error('Failed to fetch gate logs:', err)
    } finally {
      setGateLogLoading(false)
    }
  }, [apiBase, token, logPage, logPageSize, gateLogFilter])

  useEffect(() => {
    fetchGateLogs()
  }, [fetchGateLogs])

  const handleExecuteClean = async () => {
    if (cleanDays <= 0) {
      showToast('保留天数必须大于 0', 'warning')
      return
    }
    setCleaning(true)
    try {
      const data = await cleanupMergeGateLogs(cleanDays, { apiBase, token })
      showToast(data.message || '门禁日志已成功清理', 'success')
      setCleanModalOpen(false)
      setLogPage(1)
      fetchGateLogs()
    } catch (err) {
      showToast(getErrorMessage(err, '清理日志失败'), 'error')
    } finally {
      setCleaning(false)
    }
  }

  return (
    <>
      <div className="code-committers-filters">
        <input
          type="text"
          className="input code-committers-log-input--user"
          placeholder="用户名..."
          value={gateLogFilter.username}
          onChange={(e) => {
            setGateLogFilter((prev) => ({ ...prev, username: e.target.value }))
            setLogPage(1)
          }}
        />
        <select
          className="input code-committers-select--status"
          value={gateLogFilter.passed}
          onChange={(e) => {
            setGateLogFilter((prev) => ({ ...prev, passed: e.target.value }))
            setLogPage(1)
          }}
        >
          <option value="all">全部结果</option>
          <option value="true">通过</option>
          <option value="false">拒绝</option>
        </select>
        <input
          type="text"
          className="input code-committers-log-input--project"
          placeholder="仓库名称..."
          value={gateLogFilter.project_id}
          onChange={(e) => {
            setGateLogFilter((prev) => ({ ...prev, project_id: e.target.value }))
            setLogPage(1)
          }}
        />
        {isSuperAdmin && (
          <button
            type="button"
            className="code-committers-clean-btn"
            onClick={() => setCleanModalOpen(true)}
          >
            <Trash2 size={14} />
            清理历史日志
          </button>
        )}
      </div>

      {gateLogLoading ? (
        <div className="code-committers-state">
          <RefreshCw size={32} className="animate-spin code-committers-state-icon" />
          <p className="code-committers-state-text">加载中...</p>
        </div>
      ) : gateLogs.length === 0 ? (
        <div className="code-committers-state">
          <History size={32} className="code-committers-state-icon" />
          <p className="code-committers-state-text">暂无门禁日志</p>
        </div>
      ) : (
        <>
          <div className="code-committers-table-wrap">
            <table className="table code-committers-table">
              <thead>
                <tr>
                  <th>时间</th>
                  <th>代码仓</th>
                  <th>MR IID</th>
                  <th>用户</th>
                  <th>结果</th>
                  <th>拦截器</th>
                  <th>消息</th>
                </tr>
              </thead>
              <tbody>
                {gateLogs.map((log) => {
                  const repoWebUrl = resolveRepoWebUrl(log.repo_url)
                  const mrUrl = repoWebUrl
                    ? `${repoWebUrl.replace(/\.git$/, '')}/-/merge_requests/${log.mr_iid}`
                    : ''
                  return (
                    <tr key={log.id}>
                      <td className="code-committers-td--time">{formatTime(log.created_at)}</td>
                      <td className="code-committers-td--text">
                        {log.repo_name ? (
                          repoWebUrl ? (
                            <a
                              href={repoWebUrl}
                              target="_blank"
                              rel="noopener noreferrer"
                              className="code-committers-link"
                              title={repoWebUrl}
                            >
                              <span>{log.repo_name}</span>
                              <ExternalLink size={12} className="code-committers-link-icon" />
                            </a>
                          ) : (
                            <span>{log.repo_name}</span>
                          )
                        ) : (
                          <span className="code-committers-muted-text">{log.project_id}</span>
                        )}
                      </td>
                      <td className="code-committers-td--text">
                        {mrUrl ? (
                          <a
                            href={mrUrl}
                            target="_blank"
                            rel="noopener noreferrer"
                            className="code-committers-link code-committers-link--mono"
                            title={`打开 MR !${log.mr_iid}`}
                          >
                            <span>!{log.mr_iid}</span>
                            <ExternalLink size={12} className="code-committers-link-icon" />
                          </a>
                        ) : (
                          <span className="code-committers-mono-text">!{log.mr_iid}</span>
                        )}
                      </td>
                      <td className="code-committers-td--text">
                        {log.user_name ? (
                          <span>
                            {log.user_name}
                            {log.employee_id ? ` (${log.employee_id})` : ''}
                          </span>
                        ) : (
                          <span className="code-committers-mono-muted">{log.username}</span>
                        )}
                      </td>
                      <td>
                        <StatusTag
                          status={log.passed ? 'success' : 'error'}
                          text={log.passed ? '通过' : '拒绝'}
                          size="sm"
                        />
                      </td>
                      <td className="code-committers-td--text">{log.interceptor || '-'}</td>
                      <td className="code-committers-td--message">{log.message || '-'}</td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>

          {gateLogTotal > 0 && (
            <div className="code-committers-pagination">
              <Pagination
                totalItems={gateLogTotal}
                page={logPage}
                pageSize={logPageSize}
                onPageChange={setLogPage}
              />
            </div>
          )}
        </>
      )}

      <Modal
        open={cleanModalOpen}
        onClose={() => setCleanModalOpen(false)}
        title="清理门禁拦截日志"
        width="sm"
        footer={
          <div className="code-committers-modal-footer">
            <button
              type="button"
              className="btn btn-secondary"
              onClick={() => setCleanModalOpen(false)}
              disabled={cleaning}
            >
              取消
            </button>
            <button
              type="button"
              className="btn btn-danger"
              onClick={handleExecuteClean}
              disabled={cleaning}
            >
              {cleaning ? '正在清理...' : '确认执行清理'}
            </button>
          </div>
        }
      >
        <p className="code-committers-clean-desc">
          清理将永久删除指定天数之前的门禁拦截日志记录，此操作不可撤销。
        </p>
        <div>
          <label className="code-committers-clean-label">保留最近天数：</label>
          <div className="code-committers-clean-input-row">
            <input
              type="number"
              min="1"
              max="3650"
              className="code-input code-committers-clean-input"
              value={cleanDays}
              onChange={(e) => setCleanDays(Math.max(1, parseInt(e.target.value, 10) || 1))}
            />
            <span className="code-committers-clean-unit">天以前的记录将被删除</span>
          </div>
        </div>
      </Modal>
    </>
  )
}
