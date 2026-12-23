import React, { useMemo } from 'react'
import { KeyRound, Link2Off, ShieldAlert } from 'lucide-react'
import type { CodeHubOAuthStatus } from '../../../types'
import {
  isRepoCoveredByOAuthGrant,
  resolveManagedRepoResourcePath,
} from '../../../utils/complianceHelpers'
import type { ManagedRepository } from '../types'
import './RepoOAuthBanner.css'

export interface RepoOAuthBannerProps {
  activeRepo: ManagedRepository
  oauthStatus: CodeHubOAuthStatus | null
  isRevokingIdentity: boolean
  onAuthorizeIdentity: (repoPath?: string) => void
  onRevokeIdentity: () => void
}

/**
 * 代码仓侧边抽屉顶部 CodeHub OAuth 本人身份授权横幅。
 * 供「合规诊断 / 分支审计 / 成员与权限」页签共用，在调用远端前即可完成当前仓授权，
 * 避免公共服务账号无权限时弹窗打不开的死锁。
 */
export const RepoOAuthBanner: React.FC<RepoOAuthBannerProps> = ({
  activeRepo,
  oauthStatus,
  isRevokingIdentity,
  onAuthorizeIdentity,
  onRevokeIdentity,
}) => {
  const oauthEnabled = oauthStatus?.enabled === true
  const oauthAuthorized = oauthEnabled && oauthStatus?.authorized === true
  const oauthInvalid = oauthEnabled && !oauthAuthorized && oauthStatus?.status === 'invalid'
  const identityExpiry =
    oauthAuthorized && oauthStatus?.expires_at
      ? new Date(oauthStatus.expires_at).toLocaleDateString('zh-CN')
      : ''
  const grantedResources = useMemo(
    () => (oauthAuthorized ? (oauthStatus?.granted_resources ?? []) : []),
    [oauthAuthorized, oauthStatus?.granted_resources],
  )
  const grantedResourcesSummary =
    grantedResources.length > 2
      ? `${grantedResources.slice(0, 2).join('、')} 等 ${grantedResources.length} 个仓库`
      : grantedResources.join('、')
  const currentRepoPath = useMemo(
    () => resolveManagedRepoResourcePath(activeRepo),
    [activeRepo],
  )
  const oauthCoversCurrentRepo =
    oauthAuthorized && isRepoCoveredByOAuthGrant(grantedResources, currentRepoPath)
  const oauthScopeMismatch = oauthAuthorized && !oauthCoversCurrentRepo

  if (!oauthEnabled) return null

  if (oauthAuthorized && oauthCoversCurrentRepo) {
    return (
      <div
        className="code-mrepo-oauth-banner code-mrepo-oauth-banner--success"
        title={grantedResources.length > 0 ? `已授权仓库：${grantedResources.join(', ')}` : undefined}
      >
        <KeyRound size={15} className="code-mrepo-oauth-icon" />
        <div className="code-mrepo-oauth-text">
          当前仓库的合规诊断、一键合格、分支与成员操作将优先以<strong>您的 CodeHub 身份</strong>执行
          {identityExpiry && <>（有效期至 {identityExpiry}，平台自动续期）</>}
          {grantedResourcesSummary && <>，已授权仓库：{grantedResourcesSummary}</>}。
        </div>
        <button
          type="button"
          className="btn btn-secondary btn-small code-mrepo-oauth-action"
          disabled={isRevokingIdentity}
          onClick={onRevokeIdentity}
        >
          <Link2Off size={12} />
          {isRevokingIdentity ? '解除中...' : '解除授权'}
        </button>
      </div>
    )
  }

  if (oauthScopeMismatch) {
    return (
      <div
        className="code-mrepo-oauth-banner code-mrepo-oauth-banner--warning"
        title={grantedResources.length > 0 ? `当前已授权仓库：${grantedResources.join(', ')}` : undefined}
      >
        <ShieldAlert size={15} className="code-mrepo-oauth-icon" />
        <div className="code-mrepo-oauth-text">
          您当前的 CodeHub 授权仅绑定仓库 <strong>{grantedResourcesSummary}</strong>，未覆盖当前仓库{' '}
          <strong>{currentRepoPath || activeRepo.name}</strong>，远端操作将回落至<strong>平台服务账号</strong>。
          若公共账号权限不足，请先为当前仓库授权。
        </div>
        <div className="code-mrepo-oauth-actions">
          <button
            type="button"
            className="btn btn-primary btn-small"
            onClick={() => onAuthorizeIdentity(currentRepoPath)}
          >
            <KeyRound size={12} />
            为当前仓库授权
          </button>
          <button
            type="button"
            className="btn btn-secondary btn-small"
            disabled={isRevokingIdentity}
            onClick={onRevokeIdentity}
          >
            <Link2Off size={12} />
            {isRevokingIdentity ? '解除中...' : '解除授权'}
          </button>
        </div>
      </div>
    )
  }

  if (oauthInvalid) {
    return (
      <div
        className="code-mrepo-oauth-banner code-mrepo-oauth-banner--danger"
        title={oauthStatus?.last_refresh_error || undefined}
      >
        <ShieldAlert size={15} className="code-mrepo-oauth-icon" />
        <div className="code-mrepo-oauth-text">
          您的 CodeHub 授权已失效，远端操作将回落至<strong>平台服务账号</strong>执行，请重新授权本人身份。
        </div>
        <button
          type="button"
          className="btn btn-primary btn-small code-mrepo-oauth-action"
          onClick={() => onAuthorizeIdentity(currentRepoPath)}
        >
          <KeyRound size={12} />
          重新授权
        </button>
      </div>
    )
  }

  return (
    <div className="code-mrepo-oauth-banner code-mrepo-oauth-banner--warning">
      <ShieldAlert size={15} className="code-mrepo-oauth-icon" />
      <div className="code-mrepo-oauth-text">
        您尚未授权 CodeHub 本人身份，当前仓库的远端操作将回落至<strong>平台服务账号</strong>执行。
        若公共账号权限不足，请先为当前仓库授权本人身份。
      </div>
      <button
        type="button"
        className="btn btn-primary btn-small code-mrepo-oauth-action"
        onClick={() => onAuthorizeIdentity(currentRepoPath)}
      >
        <KeyRound size={12} />
        为当前仓库授权
      </button>
    </div>
  )
}
