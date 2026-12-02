import React from 'react'
import { Edit3, ExternalLink, Layers, RotateCcw } from 'lucide-react'
import type { ManagedRepoLinkageItem } from '../../../utils/managedRepoLinkage'
import {
  formatLastCommitTime,
  type ArchElementOption,
  type ManagedRepository,
} from '../types'

export interface DrawerLinksTabProps {
  activeRepo: ManagedRepository
  linkage?: ManagedRepoLinkageItem
  isAdmin: boolean
  isEmbedded: boolean
  canManageArch: boolean
  busyActionRepoId: number | null
  archElements: ArchElementOption[]
  archBindMode: 'existing' | 'create'
  archBindTargetId: number | ''
  archBindSubdir: string
  archBindBuildDir: string
  archNewParentId: number | ''
  archNewIdentifier: string
  archNewNameCn: string
  archNewNameEn: string
  archNewFdCode: string
  isBindingArch: boolean
  onNavigateBenchRepo: (benchRepoId: number) => void
  onNavigateArchTree: (elementId?: number) => void
  onOpenEditDrawer: (repo: ManagedRepository) => void
  onRetrySync: (repoId: number) => void
  onOnboardRepo: (repoId: number) => void
  onOffboardRepo: (repoId: number) => void
  onArchBindModeChange: (mode: 'existing' | 'create') => void
  onArchBindTargetIdChange: (id: number | '') => void
  onArchBindSubdirChange: (val: string) => void
  onArchBindBuildDirChange: (val: string) => void
  onArchNewParentIdChange: (id: number | '') => void
  onArchNewIdentifierChange: (val: string) => void
  onArchNewNameCnChange: (val: string) => void
  onArchNewNameEnChange: (val: string) => void
  onArchNewFdCodeChange: (val: string) => void
  onQuickBindArchModule: (e: React.FormEvent, benchRepoId: number) => void
}

export const DrawerLinksTab: React.FC<DrawerLinksTabProps> = ({
  activeRepo,
  linkage,
  isAdmin,
  isEmbedded,
  canManageArch,
  busyActionRepoId,
  archElements,
  archBindMode,
  archBindTargetId,
  archBindSubdir,
  archBindBuildDir,
  archNewParentId,
  archNewIdentifier,
  archNewNameCn,
  archNewNameEn,
  archNewFdCode,
  isBindingArch,
  onNavigateBenchRepo,
  onNavigateArchTree,
  onOpenEditDrawer,
  onRetrySync,
  onOnboardRepo,
  onOffboardRepo,
  onArchBindModeChange,
  onArchBindTargetIdChange,
  onArchBindSubdirChange,
  onArchBindBuildDirChange,
  onArchNewParentIdChange,
  onArchNewIdentifierChange,
  onArchNewNameCnChange,
  onArchNewNameEnChange,
  onArchNewFdCodeChange,
  onQuickBindArchModule,
}) => {
  const benchRepo = linkage?.bench_repo || null
  const archModules = linkage?.arch_modules || []
  const bindableArchNodes = archElements.filter(el => el.type === 'group' || el.type === 'module')
  const parentCandidates = archElements.filter(el => el.type === 'subsystem' || el.type === 'group')

  return (
    <div className="code-mrepo-tab-panel--scroll">
      {/* 区块 A：CodeBench 纳管状态与操作 */}
      <div className="code-mrepo-drawer-card">
        <div className="code-mrepo-drawer-card-header">
          <div className="code-mrepo-cell-row">
            <strong className="code-mrepo-card-heading">CodeBench 共享台账</strong>
            {activeRepo.bench_sync_status === 'failed' ? (
              <span className="code-mrepo-pill code-mrepo-pill--danger">同步失败</span>
            ) : benchRepo ? (
              <span className="code-mrepo-pill code-mrepo-pill--success">
                {benchRepo.is_active ? '已纳管（活跃）' : '已纳管（台账已停用）'}
              </span>
            ) : (
              <span className="code-mrepo-pill code-mrepo-pill--muted">未纳管</span>
            )}
            {linkage?.metadata_drift && (
              <span className="code-mrepo-pill code-mrepo-pill--warning">检测到元数据漂移</span>
            )}
          </div>
          <div className="code-mrepo-card-actions">
            {isEmbedded && benchRepo && (
              <button
                type="button"
                onClick={() => onNavigateBenchRepo(benchRepo.id)}
                className="btn btn-primary btn-small"
              >
                在 CodeBench 台账查看 <ExternalLink size={12} />
              </button>
            )}
            {isAdmin && (
              <button
                type="button"
                onClick={() => onOpenEditDrawer(activeRepo)}
                className="btn btn-secondary btn-small"
              >
                <Edit3 size={12} /> 编辑元数据
              </button>
            )}
            {isAdmin &&
              (!benchRepo || activeRepo.bench_sync_status === 'failed' || linkage?.metadata_drift) && (
                <button
                  type="button"
                  disabled={busyActionRepoId === activeRepo.id}
                  onClick={() =>
                    activeRepo.sync_to_bench
                      ? onRetrySync(activeRepo.id)
                      : onOnboardRepo(activeRepo.id)
                  }
                  className="btn btn-secondary btn-small"
                >
                  <RotateCcw size={12} /> {activeRepo.sync_to_bench ? '重试同步' : '立即纳管'}
                </button>
              )}
            {isAdmin && activeRepo.sync_to_bench && (
              <button
                type="button"
                disabled={busyActionRepoId === activeRepo.id}
                onClick={() => onOffboardRepo(activeRepo.id)}
                className="btn btn-danger btn-small"
              >
                取消纳管
              </button>
            )}
          </div>
        </div>

        <div className="code-mrepo-meta-grid">
          <div>
            <span className="code-mrepo-meta-label">单向同步开关</span>
            <span className="code-mrepo-meta-value">
              {activeRepo.sync_to_bench ? '已开启' : '未开启'}
            </span>
          </div>
          <div>
            <span className="code-mrepo-meta-label">Bench 仓库 ID / 匹配方式</span>
            <span className="code-mrepo-meta-value">
              {benchRepo ? `#${benchRepo.id} (${linkage?.match_type || 'project_id'})` : '-'}
            </span>
          </div>
          <div>
            <span className="code-mrepo-meta-label">最近同步时间</span>
            <span className="code-mrepo-meta-value">
              {activeRepo.bench_synced_at ? formatLastCommitTime(activeRepo.bench_synced_at) : '-'}
            </span>
          </div>
          <div>
            <span className="code-mrepo-meta-label">归属子系统标识</span>
            <span className="code-mrepo-meta-value">
              {benchRepo?.service_group || activeRepo.subsystem?.identifier || '-'}
            </span>
          </div>
        </div>

        {activeRepo.bench_sync_error && (
          <div className="code-mrepo-pill code-mrepo-pill--danger code-mrepo-pill--start">
            最近错误: {activeRepo.bench_sync_error}
          </div>
        )}
      </div>

      {/* 区块 B：已绑定的架构模块 */}
      <div className="code-mrepo-drawer-card">
        <div className="code-mrepo-drawer-card-header">
          <strong className="code-mrepo-card-heading">
            已关联架构元素 ({archModules.length})
          </strong>
          {isEmbedded && (
            <button
              type="button"
              onClick={() => onNavigateArchTree()}
              className="btn btn-secondary btn-small"
            >
              <Layers size={12} /> 前往架构元素树
            </button>
          )}
        </div>

        {archModules.length === 0 ? (
          <div className="code-mrepo-card-empty">当前代码仓尚未绑定任何架构功能组或模块。</div>
        ) : (
          <div className="code-mrepo-module-list">
            {archModules.map(m => (
              <div key={m.id} className="code-mrepo-module-item">
                <div className="code-mrepo-module-info">
                  <div className="code-mrepo-cell-row">
                    <span className="code-mrepo-module-title">{m.full_path}</span>
                    <span className="code-mrepo-pill code-mrepo-pill--primary">
                      {m.type === 'group' ? '功能组' : '功能模块'}
                    </span>
                    {m.fd_code && (
                      <span className="code-mrepo-pill code-mrepo-pill--muted">{m.fd_code}</span>
                    )}
                  </div>
                  <div className="code-mrepo-module-meta">
                    <span>标识: {m.identifier}</span>
                    {m.subdirectory && <span>子目录: {m.subdirectory}</span>}
                    {m.build_dir && <span>构建目录: {m.build_dir}</span>}
                  </div>
                </div>
                {isEmbedded && (
                  <button
                    type="button"
                    onClick={() => onNavigateArchTree(m.id)}
                    className="btn btn-secondary btn-small"
                  >
                    定位架构树 <ExternalLink size={12} />
                  </button>
                )}
              </div>
            ))}
          </div>
        )}
      </div>

      {/* 区块 C：快捷绑定架构模块 */}
      <div className="code-mrepo-drawer-card">
        <div className="code-mrepo-drawer-card-header">
          <strong className="code-mrepo-card-heading">快捷绑定架构模块</strong>
          {isEmbedded && canManageArch && benchRepo && (
            <div className="code-mrepo-mode-switch">
              <button
                type="button"
                onClick={() => onArchBindModeChange('existing')}
                className={`btn btn-small ${archBindMode === 'existing' ? 'btn-primary' : 'btn-secondary'}`}
              >
                绑定已有节点
              </button>
              <button
                type="button"
                onClick={() => {
                  onArchBindModeChange('create')
                  if (!archNewParentId && activeRepo.subsystem_id) {
                    onArchNewParentIdChange(activeRepo.subsystem_id)
                  }
                }}
                className={`btn btn-small ${archBindMode === 'create' ? 'btn-primary' : 'btn-secondary'}`}
              >
                新建模块并绑定
              </button>
            </div>
          )}
        </div>

        {!isEmbedded ? (
          <div className="code-mrepo-hint-text">
            当前为独立运行模式，请在 CodeBench 门户中打开以快捷维护架构模块绑定。
          </div>
        ) : !benchRepo ? (
          <div className="code-mrepo-hint-text">
            请先将该代码仓纳管至 CodeBench 台账，然后即可在此直接绑定架构功能组或模块。
          </div>
        ) : !canManageArch ? (
          <div className="code-mrepo-hint-text">
            当前账号无 CodeBench 架构维护权限（需 bench_admin 或 super_admin），仅支持只读查看与跳转架构树。
          </div>
        ) : (
          <form
            onSubmit={(e) => onQuickBindArchModule(e, benchRepo.id)}
            className="code-mrepo-form--compact"
          >
            {archBindMode === 'existing' ? (
              <div className="code-mrepo-field-group">
                <label className="code-mrepo-field-label">选择功能组或功能模块 *</label>
                <select
                  required
                  value={archBindTargetId}
                  onChange={(e) => {
                    const val = e.target.value ? Number(e.target.value) : ''
                    onArchBindTargetIdChange(val)
                    const found = bindableArchNodes.find(n => n.id === val)
                    if (found) {
                      onArchBindSubdirChange(found.subdirectory || '')
                      onArchBindBuildDirChange(found.build_dir || '')
                    }
                  }}
                  className="code-select w-full"
                >
                  <option value="">请选择架构元素（功能组 / 功能模块）...</option>
                  {bindableArchNodes.map(n => (
                    <option key={n.id} value={n.id}>
                      {n.name_cn} [{n.identifier}] ({n.type === 'group' ? '功能组' : '功能模块'})
                      {n.repo_id
                        ? n.repo_id === benchRepo.id
                          ? ' [已绑本仓]'
                          : ' [已绑其他仓]'
                        : ' [未绑仓]'}
                    </option>
                  ))}
                </select>
              </div>
            ) : (
              <div className="code-mrepo-form-grid-2--tight">
                <div className="code-mrepo-field-group">
                  <label className="code-mrepo-field-label">父级节点（子系统/功能组） *</label>
                  <select
                    required
                    value={archNewParentId}
                    onChange={(e) =>
                      onArchNewParentIdChange(e.target.value ? Number(e.target.value) : '')
                    }
                    className="code-select w-full"
                  >
                    <option value="">请选择父级节点...</option>
                    {parentCandidates.map(p => (
                      <option key={p.id} value={p.id}>
                        {p.name_cn} [{p.identifier}] ({p.type === 'subsystem' ? '子系统' : '功能组'})
                      </option>
                    ))}
                  </select>
                </div>
                <div className="code-mrepo-field-group">
                  <label className="code-mrepo-field-label">模块标识 (Identifier) *</label>
                  <input
                    required
                    type="text"
                    placeholder="如 MOD_AUTH"
                    value={archNewIdentifier}
                    onChange={(e) => onArchNewIdentifierChange(e.target.value)}
                    className="code-input w-full"
                  />
                </div>
                <div className="code-mrepo-field-group">
                  <label className="code-mrepo-field-label">中文名称 *</label>
                  <input
                    required
                    type="text"
                    placeholder="如 认证模块"
                    value={archNewNameCn}
                    onChange={(e) => onArchNewNameCnChange(e.target.value)}
                    className="code-input w-full"
                  />
                </div>
                <div className="code-mrepo-field-group">
                  <label className="code-mrepo-field-label">英文名称 *</label>
                  <input
                    required
                    type="text"
                    placeholder="如 Auth Module"
                    value={archNewNameEn}
                    onChange={(e) => onArchNewNameEnChange(e.target.value)}
                    className="code-input w-full"
                  />
                </div>
                <div className="code-mrepo-field-group">
                  <label className="code-mrepo-field-label">所属 FD（可选，如 FD0102）</label>
                  <input
                    type="text"
                    placeholder="FD0102"
                    value={archNewFdCode}
                    onChange={(e) => onArchNewFdCodeChange(e.target.value)}
                    className="code-input w-full"
                  />
                </div>
              </div>
            )}

            <div className="code-mrepo-form-grid-2--tight">
              <div className="code-mrepo-field-group">
                <label className="code-mrepo-field-label">代码子目录（可选）</label>
                <input
                  type="text"
                  placeholder="如 src/auth"
                  value={archBindSubdir}
                  onChange={(e) => onArchBindSubdirChange(e.target.value)}
                  className="code-input w-full"
                />
              </div>
              <div className="code-mrepo-field-group">
                <label className="code-mrepo-field-label">构建目录（可选）</label>
                <input
                  type="text"
                  placeholder="如 build/auth"
                  value={archBindBuildDir}
                  onChange={(e) => onArchBindBuildDirChange(e.target.value)}
                  className="code-input w-full"
                />
              </div>
            </div>

            <div className="code-mrepo-form-actions--end">
              <button type="submit" disabled={isBindingArch} className="btn btn-primary btn-small">
                {isBindingArch
                  ? '提交中...'
                  : archBindMode === 'existing'
                    ? '确认绑定'
                    : '创建并绑定'}
              </button>
            </div>
          </form>
        )}
      </div>
    </div>
  )
}
