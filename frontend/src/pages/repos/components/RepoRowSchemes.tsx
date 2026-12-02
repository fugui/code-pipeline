import React, { useEffect, useState } from 'react'
import { useToast } from '@code/common'
import {
  AlertCircle,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  ExternalLink,
  Eye,
  GitBranch,
  Loader2,
  Play,
  Plus,
  Trash2,
  Zap,
} from 'lucide-react'
import type { ExecutionScheme } from '../../../types'
import { getErrorMessage, getRepoWebhookStatus, registerRepoWebhook } from '../../../api'
import type { Repo } from '../types'

export interface RepoRowSchemesProps {
  isAdmin?: boolean
  repo: Repo
  isExpanded: boolean
  schemes?: ExecutionScheme[]
  schemesLoading: boolean
  onToggle: () => void
  onAddScheme: () => void
  onEditScheme: (scheme: ExecutionScheme) => void
  onDeleteScheme: (id: number) => void
  onRunScheme: (id: number) => void
  runningSchemes: Record<number, boolean>
  hasMultipleProducts?: boolean
  token: string | null
  apiBase: string
}

export const RepoRowSchemes: React.FC<RepoRowSchemesProps> = ({
  isAdmin = true,
  repo,
  isExpanded,
  schemes,
  schemesLoading,
  onToggle,
  onAddScheme,
  onEditScheme,
  onDeleteScheme,
  onRunScheme,
  runningSchemes,
  hasMultipleProducts = false,
  token,
  apiBase,
}) => {
  const { showToast } = useToast()
  const [webhookStatus, setWebhookStatus] = useState<'idle' | 'checking' | 'registering'>('idle')
  const [webhookRegistered, setWebhookRegistered] = useState(repo.webhook_registered ?? false)

  useEffect(() => {
    setWebhookRegistered(repo.webhook_registered ?? false)
  }, [repo.webhook_registered])

  const handleCheckWebhook = (e: React.MouseEvent) => {
    e.stopPropagation()
    if (webhookStatus !== 'idle') return
    setWebhookStatus('checking')
    getRepoWebhookStatus(repo.id, { apiBase, token })
      .then(data => setWebhookRegistered(!!data.registered))
      .catch(err => console.error('check webhook failed', err))
      .finally(() => setWebhookStatus('idle'))
  }

  const handleRegisterWebhook = (e: React.MouseEvent) => {
    e.stopPropagation()
    if (webhookStatus !== 'idle') return
    setWebhookStatus('registering')
    registerRepoWebhook(repo.id, { apiBase, token })
      .then(() => {
        setWebhookRegistered(true)
        showToast('Webhook 注册成功！', 'success')
      })
      .catch(err => showToast(getErrorMessage(err, '注册 Webhook 失败'), 'error'))
      .finally(() => setWebhookStatus('idle'))
  }

  const schemeCount = schemes?.length ?? null

  const renderSchemeBadge = () => {
    if (schemeCount === null && !isExpanded) {
      return <span className="code-repos-muted--sm">-</span>
    }
    if (schemesLoading) {
      return <Loader2 size={12} className="code-repos-spin code-repos-spin--muted" />
    }
    if (!schemeCount) {
      return (
        <span className="code-repos-scheme-badge code-repos-scheme-badge--empty">
          <AlertCircle size={10} /> 未配置
        </span>
      )
    }
    return (
      <span className="code-repos-scheme-badge code-repos-scheme-badge--ready">
        <CheckCircle2 size={10} /> {schemeCount} 个方案
      </span>
    )
  }

  return (
    <>
      <tr
        className={`code-repos-row${isExpanded ? ' code-repos-row--expanded' : ''}`}
        onClick={onToggle}
      >
        <td className="code-repos-td-expand">
          {isExpanded ? (
            <ChevronDown size={15} className="code-repos-chevron-expanded" />
          ) : (
            <ChevronRight size={15} />
          )}
        </td>

        <td className="code-repos-td-name">
          {repo.http_url ? (
            <a
              href={repo.http_url}
              target="_blank"
              rel="noopener noreferrer"
              onClick={e => e.stopPropagation()}
              className="code-repos-link"
            >
              {repo.name}
              <ExternalLink size={12} className="code-repos-link-icon" />
            </a>
          ) : (
            repo.name
          )}
          {!repo.is_active && <span className="code-repos-frozen-tag">已冻结</span>}
        </td>

        <td className="code-repos-td-meta">
          {repo.subsystem ? (
            <span
              title={
                repo.subsystem.parent
                  ? `${repo.subsystem.parent.name} / ${repo.subsystem.name}`
                  : repo.subsystem.name
              }
            >
              {repo.subsystem.parent && hasMultipleProducts
                ? `${repo.subsystem.parent.name} / ${repo.subsystem.name}`
                : repo.subsystem.name}
            </span>
          ) : (
            repo.service_group || <span className="code-repos-muted">-</span>
          )}
        </td>

        <td className="code-repos-td-meta">
          {repo.owner_name || <span className="code-repos-muted">-</span>}
        </td>

        <td className="code-repos-td-schemes">{renderSchemeBadge()}</td>

        <td className="code-repos-td-actions" onClick={e => e.stopPropagation()}>
          <div className="code-repos-actions-group">
            {webhookStatus !== 'idle' ? (
              <span title="检查中...">
                <Loader2 size={14} className="code-repos-spin code-repos-spin--primary" />
              </span>
            ) : webhookRegistered ? (
              <button
                className="btn-action-add code-repos-webhook-btn--ready"
                onClick={handleCheckWebhook}
                title="Webhook 已就绪（点击重新检查）"
              >
                <Zap size={14} />
              </button>
            ) : (
              isAdmin && (
                <button
                  className="btn-action-add code-repos-webhook-btn--pending"
                  onClick={handleRegisterWebhook}
                  title="Webhook 未注册，点击注册"
                >
                  <Zap size={14} />
                </button>
              )
            )}
            {isAdmin && (
              <button
                className="btn-action-add"
                onClick={onAddScheme}
                title="为该仓库新增执行方案"
              >
                <Plus size={14} />
              </button>
            )}
          </div>
        </td>
      </tr>

      {isExpanded && (
        <tr>
          <td colSpan={6} className="code-repos-expanded-cell">
            <SubSchemeTable
              isAdmin={isAdmin}
              schemes={schemes}
              loading={schemesLoading}
              onEditScheme={onEditScheme}
              onDeleteScheme={onDeleteScheme}
              onRunScheme={onRunScheme}
              runningSchemes={runningSchemes}
            />
          </td>
        </tr>
      )}
    </>
  )
}

interface SubSchemeTableProps {
  isAdmin?: boolean
  schemes?: ExecutionScheme[]
  loading: boolean
  onEditScheme: (scheme: ExecutionScheme) => void
  onDeleteScheme: (id: number) => void
  onRunScheme: (id: number) => void
  runningSchemes: Record<number, boolean>
}

const SubSchemeTable: React.FC<SubSchemeTableProps> = ({
  isAdmin = true,
  schemes,
  loading,
  onEditScheme,
  onDeleteScheme,
  onRunScheme,
  runningSchemes,
}) => {
  if (loading) {
    return (
      <div className="code-repos-sub-loading">
        <Loader2 size={14} className="code-repos-spin" />
        正在拉取执行方案...
      </div>
    )
  }

  if (!schemes || schemes.length === 0) {
    return (
      <div className="code-repos-sub-empty">
        <AlertCircle size={14} className="code-repos-sub-empty-icon" />
        该仓库暂未配置任何流水线执行方案，请点击行右侧的&quot;新增方案&quot;按钮进行配置。
      </div>
    )
  }

  return (
    <div className="code-repos-sub-wrap">
      <table className="code-repos-sub-table">
        <thead>
          <tr className="code-repos-sub-thead-row">
            <th className="code-repos-sub-th code-repos-sub-th--w40"></th>
            <th className="code-repos-sub-th code-repos-sub-th--w110">分支</th>
            <th className="code-repos-sub-th code-repos-sub-th--w140">所属流水线</th>
            <th className="code-repos-sub-th code-repos-sub-th--w80">语言</th>
            <th className="code-repos-sub-th code-repos-sub-th--w130">MR触发</th>
            <th className="code-repos-sub-th code-repos-sub-th--w130">每日构建</th>
            <th className="code-repos-sub-th code-repos-sub-th--w180">检查任务</th>
            <th className="code-repos-sub-th code-repos-sub-th--w180">执行方案</th>
            <th className="code-repos-sub-th code-repos-sub-th--w100 code-repos-sub-th--right">
              操作
            </th>
          </tr>
        </thead>
        <tbody>
          {schemes.map(scheme => (
            <tr key={scheme.id} className="code-repos-sub-row">
              <td className="code-repos-sub-td--icon">
                <GitBranch size={12} className="code-repos-branch-icon" />
              </td>

              <td className="code-repos-sub-td">
                <div title={scheme.branchs || undefined} className="code-repos-branch-text">
                  {scheme.branchs || '-'}
                </div>
              </td>

              <td className="code-repos-sub-td--secondary">
                {scheme.pipeline?.web_url ? (
                  <a
                    href={scheme.pipeline.web_url}
                    target="_blank"
                    rel="noopener noreferrer"
                    onClick={e => e.stopPropagation()}
                    className="code-repos-sub-link"
                  >
                    {scheme.pipeline.name}
                    <ExternalLink size={12} className="code-repos-link-icon" />
                  </a>
                ) : (
                  scheme.pipeline?.name ||
                  scheme.pipeline_name || (
                    <span className="code-repos-muted">ID #{scheme.pipeline_id}</span>
                  )
                )}
              </td>

              <td className="code-repos-sub-td--secondary">
                {scheme.languages ? (
                  scheme.languages.split(',').map(l => (
                    <span key={l} className="code-repos-lang-tag">
                      {l}
                    </span>
                  ))
                ) : (
                  <span className="code-repos-muted">-</span>
                )}
              </td>

              <td className="code-repos-sub-td">
                {scheme.mr_binding_id ? (
                  <div className="code-repos-trigger-stack">
                    <div>
                      <TriggerTag
                        active={!!scheme.mr_trigger}
                        label={scheme.mr_trigger ? 'MR触发' : '已关闭'}
                        title={
                          scheme.mr_binding_name ? `绑定名称: ${scheme.mr_binding_name}` : undefined
                        }
                      />
                    </div>
                    <span className="code-repos-trigger-id" title={scheme.mr_binding_id}>
                      ({scheme.mr_binding_id})
                    </span>
                  </div>
                ) : (
                  <span className="code-repos-muted">-</span>
                )}
              </td>

              <td className="code-repos-sub-td">
                {scheme.execution_plan_id ? (
                  <div className="code-repos-trigger-stack">
                    <div>
                      <TriggerTag
                        active={!!scheme.daily_build}
                        label={
                          scheme.daily_build
                            ? `每日 ${scheme.daily_build_time || '00:30'}`
                            : '已关闭'
                        }
                        title={
                          scheme.execution_plan_name
                            ? `计划名称: ${scheme.execution_plan_name}`
                            : undefined
                        }
                      />
                    </div>
                    <span className="code-repos-trigger-id" title={scheme.execution_plan_id}>
                      ({scheme.execution_plan_id})
                    </span>
                  </div>
                ) : (
                  <span className="code-repos-muted">-</span>
                )}
              </td>

              <td className="code-repos-sub-td">
                <NameCell
                  name={scheme.code_checker_task_name}
                  id={scheme.code_checker_task_id}
                  linkUrl={scheme.code_checker_task_web_url}
                />
              </td>

              <td className="code-repos-sub-td">
                <NameCell name={scheme.execution_scheme_name} id={scheme.execution_scheme_id} />
              </td>

              <td className="code-repos-sub-td--actions">
                <div className="code-repos-actions-group">
                  <button
                    className="btn btn-secondary btn-small code-repos-icon-btn code-repos-icon-btn--run"
                    title="按执行方案启动流水线"
                    onClick={() => scheme.id && onRunScheme(scheme.id)}
                    disabled={scheme.id ? runningSchemes[scheme.id] : false}
                  >
                    {scheme.id && runningSchemes[scheme.id] ? (
                      <Loader2 size={12} className="code-repos-spin" />
                    ) : (
                      <Play size={12} />
                    )}
                  </button>
                  <button
                    className="btn btn-secondary btn-small code-repos-icon-btn"
                    title="查看/修改执行方案"
                    onClick={() => onEditScheme(scheme)}
                  >
                    <Eye size={12} />
                  </button>
                  {isAdmin && (
                    <button
                      className="btn btn-secondary btn-small code-repos-icon-btn code-repos-icon-btn--danger"
                      title="删除执行方案"
                      onClick={() => scheme.id && onDeleteScheme(scheme.id)}
                    >
                      <Trash2 size={12} />
                    </button>
                  )}
                </div>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

const NameCell: React.FC<{ name?: string; id?: string; linkUrl?: string }> = ({
  name,
  id,
  linkUrl,
}) => {
  if (!name && !id) return <span className="code-repos-muted">-</span>

  const renderContent = () => {
    if (name && id) {
      return (
        <div className="code-repos-name-stack">
          <span
            title={name}
            className={`code-repos-name-main${linkUrl ? ' code-repos-name-main--linked' : ''}`}
          >
            {name}
          </span>
          <span
            title={id}
            className={`code-repos-name-id${linkUrl ? ' code-repos-name-id--linked' : ''}`}
          >
            ({id})
          </span>
        </div>
      )
    }

    const displayName = name || id
    return (
      <span
        title={displayName}
        className={`code-repos-name-main code-repos-name-main--single${
          linkUrl ? ' code-repos-name-main--linked' : ''
        }`}
      >
        {displayName}
      </span>
    )
  }

  if (linkUrl) {
    return (
      <a
        href={linkUrl}
        target="_blank"
        rel="noopener noreferrer"
        onClick={e => e.stopPropagation()}
        className="code-repos-sub-link code-repos-sub-link--block"
      >
        {renderContent()}
      </a>
    )
  }

  return renderContent()
}

const TriggerTag: React.FC<{ active: boolean; label: string; title?: string }> = ({
  active,
  label,
  title,
}) => (
  <span
    title={title}
    className={`code-repos-trigger-tag ${
      active ? 'code-repos-trigger-tag--active' : 'code-repos-trigger-tag--inactive'
    }${title ? ' code-repos-trigger-tag--help' : ''}`}
  >
    {label}
  </span>
)
