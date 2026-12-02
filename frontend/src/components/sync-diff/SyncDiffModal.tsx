import React, { useEffect, useState } from 'react'
import { Drawer } from '@code/common'
import {
  AlertTriangle,
  Check,
  CheckCircle2,
  PlusCircle,
  RefreshCw,
} from 'lucide-react'
import { Pipeline, SyncSchemeData } from '../../types'
import { getErrorMessage, syncExecutionSchemeItem } from '../../api'
import {
  getDefaultActiveTab,
  getDiffGroups,
  isSyncBusy,
  resolveSyncApiBase,
  summarizeDiffCounts,
  type AddDiffItem,
  type CalculateDiffResponse,
  type DeleteDiffItem,
  type DiffItemChange,
  type DiffTabKey,
  type SingleItemSyncParams,
  type UnchangedDiffItem,
  type UpdateDiffItem,
} from './syncDiffUtils'
import { DiffCategoryTable } from './components/DiffCategoryTable'
import './SyncDiffModal.css'

export type {
  AddDiffItem,
  CalculateDiffResponse,
  DeleteDiffItem,
  DiffItemChange,
  UnchangedDiffItem,
  UpdateDiffItem,
}

export interface SyncDiffModalProps {
  visible: boolean
  pipeline: Pipeline | null
  loading: boolean
  diffResult: CalculateDiffResponse | null
  onClose: () => void
  apiBase?: string
  onRefreshDiff?: () => Promise<void> | void
  onConfirmSync?: (payload: {
    pipeline_id: number
    add_schemes: SyncSchemeData[]
    update_schemes: SyncSchemeData[]
    delete_local_ids: number[]
  }) => Promise<void>
}

export const SyncDiffModal: React.FC<SyncDiffModalProps> = ({
  visible,
  pipeline,
  loading,
  diffResult,
  onClose,
  apiBase: propApiBase,
  onRefreshDiff,
}) => {
  const [activeTab, setActiveTab] = useState<DiffTabKey>('update')
  const [syncingKey, setSyncingKey] = useState<string | null>(null)
  const [msgNotice, setMsgNotice] = useState<{ type: 'success' | 'error'; text: string } | null>(
    null,
  )

  const { addList, updateList, deleteList, unchangedList } = getDiffGroups(diffResult)
  const summaryCounts = summarizeDiffCounts(diffResult)
  const busy = isSyncBusy(syncingKey)

  useEffect(() => {
    if (diffResult?.diff_details) {
      setActiveTab(getDefaultActiveTab(diffResult))
    }
  }, [diffResult])

  const handleSingleItemSync = async (params: SingleItemSyncParams) => {
    if (!diffResult && !pipeline) return
    setSyncingKey(params.key)
    setMsgNotice(null)

    const resolvedApiBase = resolveSyncApiBase(propApiBase, window.location.pathname)

    try {
      const data = await syncExecutionSchemeItem(
        {
          pipeline_id: diffResult?.pipeline_id || pipeline?.id || 0,
          direction: params.direction,
          category: params.category || 'full',
          action: params.action || 'upsert',
          local_id: params.local_id || 0,
          remote_scheme_id: params.remote_scheme_id || '',
          scheme_data: params.scheme_data || {},
        },
        { apiBase: resolvedApiBase },
      )
      setMsgNotice({ type: 'success', text: data.message || '定向同步成功！' })
      if (onRefreshDiff) {
        await onRefreshDiff()
      }
    } catch (err) {
      console.error('Failed to sync single item', err)
      setMsgNotice({ type: 'error', text: getErrorMessage(err, '定向同步失败') })
    } finally {
      setSyncingKey(null)
    }
  }

  const drawerTitle = (
    <h3 className="code-sync-diff-title">
      <RefreshCw
        size={20}
        className={`code-sync-diff-title-icon${loading ? ' code-sync-diff-spin' : ''}`}
      />
      流水线同步差异比对与二次确认
    </h3>
  )

  const drawerSubtitle = (
    <div className="code-sync-diff-subtitle">
      <span>
        流水线：<strong className="code-sync-diff-subtitle-name">{pipeline?.name}</strong>
      </span>
      <span className="code-sync-diff-id-pill">ID: {pipeline?.pipeline_id}</span>
      {pipeline?.group_name && (
        <span className="code-sync-diff-group-pill">分组: {pipeline.group_name}</span>
      )}
    </div>
  )

  const drawerFooter = (
    <>
      <div className="code-sync-diff-footer-hint">
        <span>
          💡 <strong>操作说明：</strong>
          您可以对任意差异记录或模块选择【⬇️ 拉取至本地】(修正本地数据库) 或【⬆️
          推送至三方】(更新/创建远程系统)，变更即时应用生效。
        </span>
      </div>
      <div className="code-sync-diff-footer-actions">
        {onRefreshDiff && (
          <button
            className="btn btn-secondary code-sync-diff-footer-btn"
            onClick={() => onRefreshDiff()}
            disabled={loading || busy}
          >
            <RefreshCw size={14} className={loading ? 'code-sync-diff-spin' : undefined} />
            重新比对
          </button>
        )}
        <button
          className="btn btn-primary code-sync-diff-footer-btn code-sync-diff-footer-btn--close"
          onClick={onClose}
          disabled={busy}
        >
          完成 / 关闭
        </button>
      </div>
    </>
  )

  return (
    <Drawer
      visible={visible}
      onClose={onClose}
      title={drawerTitle}
      subtitle={drawerSubtitle}
      footer={drawerFooter}
      width="min(1092px, 96vw)"
    >
      {loading ? (
        <div className="code-sync-diff-loading">
          <RefreshCw size={36} className="code-sync-diff-spin code-sync-diff-loading-icon" />
          <div className="code-sync-diff-loading-text">
            正在抓取第三方控制台与本地数据库，比对【执行方案 + MR触发 + 执行计划】全量差异...
          </div>
        </div>
      ) : diffResult ? (
        <>
          {msgNotice && (
            <div className={`code-sync-diff-notice code-sync-diff-notice--${msgNotice.type}`}>
              <span className="code-sync-diff-notice-text">
                {msgNotice.type === 'success' ? <Check size={16} /> : <AlertTriangle size={16} />}
                {msgNotice.text}
              </span>
              <button
                className="code-sync-diff-notice-close"
                onClick={() => setMsgNotice(null)}
              >
                ✕
              </button>
            </div>
          )}

          <div className="code-sync-diff-tabs">
            <div
              onClick={() => setActiveTab('update')}
              className={`code-sync-diff-tab code-sync-diff-tab--update${
                activeTab === 'update' ? ' code-sync-diff-tab--active' : ''
              }`}
            >
              <RefreshCw size={20} className="code-sync-diff-tab-icon--update" />
              <div>
                <div className="code-sync-diff-tab-label">属性与配置更替</div>
                <div className="code-sync-diff-tab-count code-sync-diff-tab-count--update">
                  {summaryCounts.updateCount}{' '}
                  <span className="code-sync-diff-tab-unit">项</span>
                </div>
              </div>
            </div>

            <div
              onClick={() => setActiveTab('add')}
              className={`code-sync-diff-tab code-sync-diff-tab--add${
                activeTab === 'add' ? ' code-sync-diff-tab--active' : ''
              }`}
            >
              <PlusCircle size={20} className="code-sync-diff-tab-icon--add" />
              <div>
                <div className="code-sync-diff-tab-label">三方拟新增方案</div>
                <div className="code-sync-diff-tab-count code-sync-diff-tab-count--add">
                  +{summaryCounts.addCount}{' '}
                  <span className="code-sync-diff-tab-unit">个</span>
                </div>
              </div>
            </div>

            <div
              onClick={() => setActiveTab('delete')}
              className={`code-sync-diff-tab code-sync-diff-tab--delete${
                activeTab === 'delete' ? ' code-sync-diff-tab--active' : ''
              }`}
            >
              <AlertTriangle size={20} className="code-sync-diff-tab-icon--delete" />
              <div>
                <div className="code-sync-diff-tab-label">本地拟移除方案</div>
                <div className="code-sync-diff-tab-count code-sync-diff-tab-count--delete">
                  -{summaryCounts.deleteCount}{' '}
                  <span className="code-sync-diff-tab-unit">个</span>
                </div>
              </div>
            </div>

            <div
              onClick={() => setActiveTab('unchanged')}
              className={`code-sync-diff-tab code-sync-diff-tab--unchanged${
                activeTab === 'unchanged' ? ' code-sync-diff-tab--active' : ''
              }`}
            >
              <CheckCircle2 size={20} className="code-sync-diff-tab-icon--unchanged" />
              <div>
                <div className="code-sync-diff-tab-label">保持一致无变化</div>
                <div className="code-sync-diff-tab-count code-sync-diff-tab-count--unchanged">
                  {summaryCounts.unchangedCount}{' '}
                  <span className="code-sync-diff-tab-unit">个</span>
                </div>
              </div>
            </div>
          </div>

          <div className="code-sync-diff-body">
            <DiffCategoryTable
              activeTab={activeTab}
              updateList={updateList}
              addList={addList}
              deleteList={deleteList}
              unchangedList={unchangedList}
              syncingKey={syncingKey}
              onSyncItem={handleSingleItemSync}
            />
          </div>
        </>
      ) : (
        <div className="code-sync-diff-empty-root">未检索到差异数据</div>
      )}
    </Drawer>
  )
}
