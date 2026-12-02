import React from 'react'
import { ArrowDownLeft, ArrowUpRight, RefreshCw, Trash2 } from 'lucide-react'
import {
  buildAddSyncKey,
  buildDeletePushCreateSchemeData,
  buildDeleteSyncKey,
  buildUpdateFullSyncKey,
  isItemSyncing,
  isSyncBusy,
  type AddDiffItem,
  type DeleteDiffItem,
  type DiffTabKey,
  type SingleItemSyncParams,
  type UnchangedDiffItem,
  type UpdateDiffItem,
} from '../syncDiffUtils'
import { DiffAttributeChanges } from './DiffAttributeChanges'

interface DiffCategoryTableProps {
  activeTab: DiffTabKey
  updateList: UpdateDiffItem[]
  addList: AddDiffItem[]
  deleteList: DeleteDiffItem[]
  unchangedList: UnchangedDiffItem[]
  syncingKey: string | null
  onSyncItem: (params: SingleItemSyncParams) => void
}

export const DiffCategoryTable: React.FC<DiffCategoryTableProps> = ({
  activeTab,
  updateList,
  addList,
  deleteList,
  unchangedList,
  syncingKey,
  onSyncItem,
}) => {
  const busy = isSyncBusy(syncingKey)

  if (activeTab === 'update') {
    return (
      <div>
        <div className="code-sync-diff-section-header">
          <span className="code-sync-diff-section-title">
            属性与配置更替列表{' '}
            <span className="code-sync-diff-section-count code-sync-diff-section-count--update">
              ({updateList.length} 个方案变动)
            </span>
          </span>
        </div>
        {updateList.length > 0 ? (
          <div className="code-sync-diff-card-list">
            {updateList.map((item, idx) => {
              const fullPullKey = buildUpdateFullSyncKey(item.local_id, 'pull_to_local')
              const fullPushKey = buildUpdateFullSyncKey(item.local_id, 'push_to_remote')

              return (
                <div key={item.local_id || idx} className="code-sync-diff-card">
                  <div className="code-sync-diff-card-header">
                    <div className="code-sync-diff-card-title">
                      <span className="code-sync-diff-repo-name">{item.repository_name}</span>
                      {item.name && (
                        <span className="code-sync-diff-scheme-name">({item.name})</span>
                      )}
                      <span className="code-sync-diff-branch-tag">
                        分支: {item.branchs || '未设置'}
                      </span>
                    </div>

                    <div className="code-sync-diff-card-tools">
                      <div className="code-sync-diff-card-meta">
                        <span>
                          本地 DB ID: <strong>{item.local_id}</strong>
                        </span>
                        <span>
                          三方方案:{' '}
                          <strong className="code-sync-diff-meta-strong">
                            {item.name || '未设置'}
                          </strong>
                          {item.remote_scheme_id && (
                            <span
                              className="code-sync-diff-meta-mono"
                              title={`Scheme ID: ${item.remote_scheme_id}`}
                            >
                              ({item.remote_scheme_id})
                            </span>
                          )}
                        </span>
                      </div>

                      <button
                        className="btn btn-secondary btn-small code-sync-diff-action-btn code-sync-diff-action-btn--pull"
                        disabled={busy}
                        onClick={() =>
                          onSyncItem({
                            key: fullPullKey,
                            direction: 'pull_to_local',
                            category: 'full',
                            local_id: item.local_id,
                            remote_scheme_id: item.remote_scheme_id,
                            scheme_data: item.new_scheme_data,
                          })
                        }
                        title="将该方案在三方系统的全部配置覆盖修正至本地 DB"
                      >
                        {isItemSyncing(syncingKey, fullPullKey) ? (
                          <RefreshCw size={12} className="code-sync-diff-spin" />
                        ) : (
                          <ArrowDownLeft size={13} />
                        )}
                        整方案拉取至本地
                      </button>
                      <button
                        className="btn btn-secondary btn-small code-sync-diff-action-btn code-sync-diff-action-btn--push"
                        disabled={busy}
                        onClick={() =>
                          onSyncItem({
                            key: fullPushKey,
                            direction: 'push_to_remote',
                            category: 'full',
                            local_id: item.local_id,
                            remote_scheme_id: item.remote_scheme_id,
                            scheme_data: item.new_scheme_data,
                          })
                        }
                        title="将该方案在本地 DB 的配置修改覆盖推送至三方系统"
                      >
                        {isItemSyncing(syncingKey, fullPushKey) ? (
                          <RefreshCw size={12} className="code-sync-diff-spin" />
                        ) : (
                          <ArrowUpRight size={13} />
                        )}
                        整方案推送至三方
                      </button>
                    </div>
                  </div>

                  <DiffAttributeChanges
                    item={item}
                    syncingKey={syncingKey}
                    onSyncItem={onSyncItem}
                  />
                </div>
              )
            })}
          </div>
        ) : (
          <div className="code-sync-diff-empty-box">暂无属性或配置发生更替的执行方案</div>
        )}
      </div>
    )
  }

  if (activeTab === 'add') {
    return (
      <div>
        <div className="code-sync-diff-section-header">
          <span className="code-sync-diff-section-title">
            三方控制台拟新增执行方案{' '}
            <span className="code-sync-diff-section-count code-sync-diff-section-count--add">
              ({addList.length} 个新方案)
            </span>
          </span>
        </div>
        {addList.length > 0 ? (
          <div className="code-sync-diff-table-wrap code-sync-diff-table-wrap--add">
            <table className="code-sync-diff-table">
              <thead>
                <tr className="code-sync-diff-table-head--add">
                  <th className="code-sync-diff-th">代码仓 / 方案名称</th>
                  <th className="code-sync-diff-th code-sync-diff-th--w140">MR触发生效分支</th>
                  <th className="code-sync-diff-th code-sync-diff-th--w110">MR 触发状态</th>
                  <th className="code-sync-diff-th code-sync-diff-th--w110">每日构建状态</th>
                  <th className="code-sync-diff-th code-sync-diff-th--w160">三方方案名称 / ID</th>
                  <th className="code-sync-diff-th code-sync-diff-th--w250 code-sync-diff-th--center">
                    定向操作
                  </th>
                </tr>
              </thead>
              <tbody>
                {addList.map((item, idx) => {
                  const pullKey = buildAddSyncKey(item.remote_scheme_id, 'pull')
                  const delRemoteKey = buildAddSyncKey(item.remote_scheme_id, 'delremote')

                  return (
                    <tr key={item.remote_scheme_id || idx} className="code-sync-diff-tr">
                      <td className="code-sync-diff-td code-sync-diff-td--title">
                        <div>{item.repository_name}</div>
                        <div className="code-sync-diff-sub-name">{item.name}</div>
                      </td>
                      <td className="code-sync-diff-td code-sync-diff-td--branch">
                        {item.branchs || '未指定'}
                      </td>
                      <td className="code-sync-diff-td">
                        {item.mr_trigger ? (
                          <span className="code-sync-diff-flag-pill code-sync-diff-flag-pill--purple">
                            含 MR 触发
                          </span>
                        ) : (
                          <span className="code-sync-diff-flag-off">未开启</span>
                        )}
                      </td>
                      <td className="code-sync-diff-td">
                        {item.daily_build ? (
                          <span className="code-sync-diff-flag-pill code-sync-diff-flag-pill--info">
                            含 每日构建
                          </span>
                        ) : (
                          <span className="code-sync-diff-flag-off">未开启</span>
                        )}
                      </td>
                      <td className="code-sync-diff-td code-sync-diff-td--remote">
                        {item.name && (
                          <div className="code-sync-diff-remote-name">{item.name}</div>
                        )}
                        <div className="code-sync-diff-remote-id">{item.remote_scheme_id}</div>
                      </td>
                      <td className="code-sync-diff-td code-sync-diff-td--center">
                        <div className="code-sync-diff-btn-group">
                          <button
                            className="btn btn-secondary btn-small code-sync-diff-action-btn code-sync-diff-action-btn--pull"
                            disabled={busy}
                            onClick={() =>
                              onSyncItem({
                                key: pullKey,
                                direction: 'pull_to_local',
                                action: 'upsert',
                                category: 'full',
                                remote_scheme_id: item.remote_scheme_id,
                                scheme_data: item.scheme_data,
                              })
                            }
                            title="在本地数据库创建导入该三方新增方案"
                          >
                            {isItemSyncing(syncingKey, pullKey) ? (
                              <RefreshCw size={12} className="code-sync-diff-spin" />
                            ) : (
                              <ArrowDownLeft size={13} />
                            )}
                            拉取导入本地
                          </button>
                          <button
                            className="btn btn-secondary btn-small code-sync-diff-action-btn code-sync-diff-action-btn--danger"
                            disabled={busy}
                            onClick={() =>
                              onSyncItem({
                                key: delRemoteKey,
                                direction: 'push_to_remote',
                                action: 'delete_remote',
                                remote_scheme_id: item.remote_scheme_id,
                                scheme_data: item.scheme_data,
                              })
                            }
                            title="在三方系统中物理下架该废弃方案"
                          >
                            {isItemSyncing(syncingKey, delRemoteKey) ? (
                              <RefreshCw size={12} className="code-sync-diff-spin" />
                            ) : (
                              <Trash2 size={13} />
                            )}
                            清理三方远程
                          </button>
                        </div>
                      </td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        ) : (
          <div className="code-sync-diff-empty-box">未发现需要新增的三方执行方案</div>
        )}
      </div>
    )
  }

  if (activeTab === 'delete') {
    return (
      <div>
        <div className="code-sync-diff-section-header">
          <span className="code-sync-diff-section-title">
            本地拟废弃/移除的执行方案{' '}
            <span className="code-sync-diff-section-count code-sync-diff-section-count--delete">
              ({deleteList.length} 个废弃方案)
            </span>
          </span>
        </div>
        {deleteList.length > 0 ? (
          <div className="code-sync-diff-table-wrap code-sync-diff-table-wrap--delete">
            <table className="code-sync-diff-table">
              <thead>
                <tr className="code-sync-diff-table-head--delete">
                  <th className="code-sync-diff-th">代码仓 / 方案名称</th>
                  <th className="code-sync-diff-th code-sync-diff-th--w140">MR触发生效分支</th>
                  <th className="code-sync-diff-th code-sync-diff-th--w100">本地 DB ID</th>
                  <th className="code-sync-diff-th">物理删除说明</th>
                  <th className="code-sync-diff-th code-sync-diff-th--w250 code-sync-diff-th--center">
                    定向操作
                  </th>
                </tr>
              </thead>
              <tbody>
                {deleteList.map((item, idx) => {
                  const pushCreateKey = buildDeleteSyncKey(item.local_id, 'pushcreate')
                  const delLocalKey = buildDeleteSyncKey(item.local_id, 'dellocal')

                  return (
                    <tr key={item.local_id || idx} className="code-sync-diff-tr">
                      <td className="code-sync-diff-td code-sync-diff-td--title-danger">
                        <div>{item.repository_name}</div>
                        <div className="code-sync-diff-sub-name">{item.name}</div>
                      </td>
                      <td className="code-sync-diff-td code-sync-diff-td--branch-secondary">
                        {item.branchs || '未指定'}
                      </td>
                      <td className="code-sync-diff-td code-sync-diff-td--mono-muted">
                        {item.local_id}
                      </td>
                      <td className="code-sync-diff-td code-sync-diff-td--danger-note">
                        ⚠️ 三方控制台已无此方案
                      </td>
                      <td className="code-sync-diff-td code-sync-diff-td--center">
                        <div className="code-sync-diff-btn-group">
                          <button
                            className="btn btn-secondary btn-small code-sync-diff-action-btn code-sync-diff-action-btn--push"
                            disabled={busy}
                            onClick={() =>
                              onSyncItem({
                                key: pushCreateKey,
                                direction: 'push_to_remote',
                                action: 'create_remote',
                                category: 'full',
                                local_id: item.local_id,
                                scheme_data: buildDeletePushCreateSchemeData(item),
                              })
                            }
                            title="以本地配置为准，在三方控制台中重新新建该方案"
                          >
                            {isItemSyncing(syncingKey, pushCreateKey) ? (
                              <RefreshCw size={12} className="code-sync-diff-spin" />
                            ) : (
                              <ArrowUpRight size={13} />
                            )}
                            推送新建至三方
                          </button>
                          <button
                            className="btn btn-secondary btn-small code-sync-diff-action-btn code-sync-diff-action-btn--danger"
                            disabled={busy}
                            onClick={() =>
                              onSyncItem({
                                key: delLocalKey,
                                direction: 'pull_to_local',
                                action: 'delete',
                                local_id: item.local_id,
                              })
                            }
                            title="确认废弃，物理下架清理本地数据库记录"
                          >
                            {isItemSyncing(syncingKey, delLocalKey) ? (
                              <RefreshCw size={12} className="code-sync-diff-spin" />
                            ) : (
                              <Trash2 size={13} />
                            )}
                            清理本地 DB
                          </button>
                        </div>
                      </td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        ) : (
          <div className="code-sync-diff-empty-box">未发现需要废弃或移除的本地方案记录</div>
        )}
      </div>
    )
  }

  return (
    <div>
      <div className="code-sync-diff-section-header">
        <span className="code-sync-diff-section-title">
          两端保持完全一致的方案 ({unchangedList.length} 个一致项)
        </span>
      </div>
      {unchangedList.length > 0 ? (
        <div className="code-sync-diff-table-wrap">
          <table className="code-sync-diff-table">
            <thead>
              <tr className="code-sync-diff-table-head--unchanged">
                <th className="code-sync-diff-th">代码仓 / 方案名称</th>
                <th className="code-sync-diff-th code-sync-diff-th--w140">MR触发生效分支</th>
                <th className="code-sync-diff-th code-sync-diff-th--w120">本地 DB ID</th>
                <th className="code-sync-diff-th code-sync-diff-th--w180">三方方案名称 / ID</th>
                <th className="code-sync-diff-th code-sync-diff-th--w110 code-sync-diff-th--right">
                  同步状态
                </th>
              </tr>
            </thead>
            <tbody>
              {unchangedList.map((item, idx) => (
                <tr key={item.local_id || idx} className="code-sync-diff-tr">
                  <td className="code-sync-diff-td code-sync-diff-td--title-muted">
                    <div>{item.repository_name}</div>
                    {item.name && <div className="code-sync-diff-sub-name">{item.name}</div>}
                  </td>
                  <td className="code-sync-diff-td code-sync-diff-td--mono-muted">
                    {item.branchs || '-'}
                  </td>
                  <td className="code-sync-diff-td code-sync-diff-td--mono-muted">
                    {item.local_id}
                  </td>
                  <td className="code-sync-diff-td code-sync-diff-td--remote">
                    {item.name && (
                      <div className="code-sync-diff-remote-name--secondary">{item.name}</div>
                    )}
                    <div className="code-sync-diff-remote-id">{item.remote_scheme_id}</div>
                  </td>
                  <td className="code-sync-diff-td code-sync-diff-td--status-ok">
                    ✓ 两端配置一致
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : (
        <div className="code-sync-diff-empty-box">无完全一致的方案</div>
      )}
    </div>
  )
}
