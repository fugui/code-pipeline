import React from 'react'
import { ArrowDownLeft, ArrowUpRight, Cloud, Database, RefreshCw } from 'lucide-react'
import {
  buildUpdateFieldSyncKey,
  formatDiffFieldValue,
  getDiffCategoryBadgeMeta,
  isItemSyncing,
  isSyncBusy,
  type SingleItemSyncParams,
  type UpdateDiffItem,
} from '../syncDiffUtils'

interface DiffAttributeChangesProps {
  item: UpdateDiffItem
  syncingKey: string | null
  onSyncItem: (params: SingleItemSyncParams) => void
}

export const DiffAttributeChanges: React.FC<DiffAttributeChangesProps> = ({
  item,
  syncingKey,
  onSyncItem,
}) => {
  const busy = isSyncBusy(syncingKey)
  const changes = item.changes || []

  return (
    <table className="code-sync-diff-attr-table">
      <thead>
        <tr className="code-sync-diff-attr-head-row">
          <th className="code-sync-diff-attr-th code-sync-diff-attr-th--category">变更模块</th>
          <th className="code-sync-diff-attr-th code-sync-diff-attr-th--field">对比属性/字段</th>
          <th className="code-sync-diff-attr-th code-sync-diff-attr-th--local">
            <span className="code-sync-diff-col-label">
              <Database size={13} /> 本地数据库 (Local DB)
            </span>
          </th>
          <th className="code-sync-diff-attr-th code-sync-diff-attr-th--remote">
            <span className="code-sync-diff-col-label">
              <Cloud size={13} /> 第三方控制台 (Remote System)
            </span>
          </th>
          <th className="code-sync-diff-attr-th code-sync-diff-attr-th--actions">分项精准同步</th>
        </tr>
      </thead>
      <tbody>
        {changes.map((change, cIdx) => {
          const badge = getDiffCategoryBadgeMeta(change.category)
          const pullKey = buildUpdateFieldSyncKey(item.local_id, change.category, 'pull_to_local')
          const pushKey = buildUpdateFieldSyncKey(item.local_id, change.category, 'push_to_remote')

          return (
            <tr key={cIdx} className="code-sync-diff-attr-row">
              <td className="code-sync-diff-attr-td">
                <span
                  className={`code-sync-diff-category-badge code-sync-diff-category-badge--${badge.variant}`}
                >
                  {badge.label}
                </span>
              </td>
              <td className="code-sync-diff-attr-td code-sync-diff-attr-td--field">
                {change.field_name}
              </td>
              <td className="code-sync-diff-attr-td">
                <span className="code-sync-diff-value-chip code-sync-diff-value-chip--old">
                  {formatDiffFieldValue(change.old_value)}
                </span>
              </td>
              <td className="code-sync-diff-attr-td">
                <span className="code-sync-diff-value-chip code-sync-diff-value-chip--new">
                  {formatDiffFieldValue(change.new_value)}
                </span>
              </td>
              <td className="code-sync-diff-attr-td code-sync-diff-attr-td--actions">
                <div className="code-sync-diff-btn-group">
                  <button
                    className="btn btn-secondary btn-small code-sync-diff-action-btn code-sync-diff-action-btn--compact code-sync-diff-action-btn--pull"
                    disabled={busy}
                    onClick={() =>
                      onSyncItem({
                        key: pullKey,
                        direction: 'pull_to_local',
                        category: change.category,
                        local_id: item.local_id,
                        remote_scheme_id: item.remote_scheme_id,
                        scheme_data: item.new_scheme_data,
                      })
                    }
                    title="以三方的这项配置为准，覆盖更正本地 DB 对应字段"
                  >
                    {isItemSyncing(syncingKey, pullKey) ? (
                      <RefreshCw size={11} className="code-sync-diff-spin" />
                    ) : (
                      <ArrowDownLeft size={12} />
                    )}
                    拉取至本地
                  </button>
                  <button
                    className="btn btn-secondary btn-small code-sync-diff-action-btn code-sync-diff-action-btn--compact code-sync-diff-action-btn--push"
                    disabled={busy}
                    onClick={() =>
                      onSyncItem({
                        key: pushKey,
                        direction: 'push_to_remote',
                        category: change.category,
                        local_id: item.local_id,
                        remote_scheme_id: item.remote_scheme_id,
                        scheme_data: item.new_scheme_data,
                      })
                    }
                    title="以本地此项配置为准，在三方新建/更新该模块或规则"
                  >
                    {isItemSyncing(syncingKey, pushKey) ? (
                      <RefreshCw size={11} className="code-sync-diff-spin" />
                    ) : (
                      <ArrowUpRight size={12} />
                    )}
                    推送至三方
                  </button>
                </div>
              </td>
            </tr>
          )
        })}
      </tbody>
    </table>
  )
}
