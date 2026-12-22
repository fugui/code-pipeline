import { STANDARD_EXEMPT_TAGS, hasExemptTag } from './governanceHelpers.ts';

export type LinkageFilterKey =
  | 'all'
  | 'linked_bench'
  | 'unlinked_bench'
  | 'linked_arch'
  | 'exempt_arch'
  | 'unlinked_arch'
  | 'sync_failed'
  | 'archived_warning';

export interface ManagedRepoBenchBrief {
  id: number;
  name: string;
  project_id: string;
  owner_id: number;
  department_id?: number;
  subsystem_id?: number;
  service_group: string;
  is_active: boolean;
  is_archived: boolean;
  source_type: string;
  managed_group_path: string;
}

export interface ManagedRepoArchModule {
  id: number;
  identifier: string;
  name_cn: string;
  name_en: string;
  type: string;
  fd_code?: string;
  subdirectory?: string;
  full_path: string;
}

export interface ManagedRepoLinkageItem {
  bench_repo: ManagedRepoBenchBrief | null;
  match_type: 'project_id' | 'url_path' | 'none';
  metadata_drift: boolean;
  arch_modules: ManagedRepoArchModule[];
  pending_arch_bind_approval_id?: number;
}

export interface ManagedRepoLinkageStats {
  total: number;
  linked_bench: number;
  unlinked_bench: number;
  linked_arch: number;
  exempt_arch: number;
  unlinked_arch: number;
  sync_failed: number;
  archived_still_active: number;
}

export interface ManagedRepoLinkageCandidate {
  id: number;
  tags?: string;
  is_archived?: boolean;
  bench_sync_status?: string;
}

export type ManagedDrawerTab = 'links' | 'branches' | 'compliance' | 'acl' | 'settings';

export interface ManagedRepoDeepLink {
  repoId: number;
  tab: ManagedDrawerTab;
}

export interface EditManagedRepoForm {
  owner_id: number | '';
  department_id: number | '';
  subsystem_id: number | '';
  default_branch: string;
  language: string;
  machine_types: string[];
  tags: string;
  related_members: string[];
  description: string;
}

export interface BatchEditFieldFlags {
  owner_id: boolean;
  department_id: boolean;
  subsystem_id: boolean;
  default_branch: boolean;
  language: boolean;
  machine_type: boolean;
}

export interface BatchEditManagedRepoForm {
  enabled: BatchEditFieldFlags;
  owner_id: number | '';
  department_id: number | '';
  subsystem_id: number | '';
  default_branch: string;
  language: string;
  machine_types: string[];
}

/**
 * 判断 CodeBench 台账记录是否处于在管状态（活跃或已归档）。
 * 因取消纳管而被软停用（!is_active && !is_archived）的记录不视为在管。
 */
export function isBenchRepoManaged(
  benchRepo: ManagedRepoBenchBrief | null | undefined,
): boolean {
  return Boolean(benchRepo && (benchRepo.is_active || benchRepo.is_archived));
}

/**
 * 判断代码仓当前是否允许触发「立即/重试同步 CodeBench」。
 * 仅在管仓存在元数据漂移，或上次同步失败时允许触发，避免对未纳管/已停用仓调用后返回 400。
 */
export function canTriggerBenchSync(
  repo: Pick<ManagedRepoLinkageCandidate, 'bench_sync_status'>,
  linkage?: ManagedRepoLinkageItem,
): boolean {
  if (repo.bench_sync_status === 'failed') {
    return true;
  }
  return Boolean(isBenchRepoManaged(linkage?.bench_repo) && linkage?.metadata_drift);
}

/**
 * 基于当前作用域的仓库集合与三端关联映射，实时统计覆盖率与异常指标。
 * 确保切换左侧组或归档开关后，顶部统计数字与表格列表严格一致。
 */
export function computeManagedRepoLinkageStats(
  repos: ManagedRepoLinkageCandidate[],
  linkageMap: Record<string, ManagedRepoLinkageItem | undefined>,
  exemptTags: readonly string[] = STANDARD_EXEMPT_TAGS,
): ManagedRepoLinkageStats {
  const stats: ManagedRepoLinkageStats = {
    total: repos.length,
    linked_bench: 0,
    unlinked_bench: 0,
    linked_arch: 0,
    exempt_arch: 0,
    unlinked_arch: 0,
    sync_failed: 0,
    archived_still_active: 0,
  };

  for (const repo of repos) {
    if (repo.bench_sync_status === 'failed') {
      stats.sync_failed += 1;
    }

    const linkage = linkageMap[String(repo.id)];
    const isManaged = isBenchRepoManaged(linkage?.bench_repo);
    if (isManaged) {
      stats.linked_bench += 1;
      if (repo.is_archived && linkage?.bench_repo?.is_active === true) {
        stats.archived_still_active += 1;
      }
    } else {
      stats.unlinked_bench += 1;
    }

    const archCount = linkage?.arch_modules?.length ?? 0;
    if (archCount > 0) {
      stats.linked_arch += 1;
    } else if (hasExemptTag(repo.tags || '', exemptTags)) {
      stats.exempt_arch += 1;
    } else {
      stats.unlinked_arch += 1;
    }
  }

  return stats;
}

/**
 * 判断被管仓库是否满足顶部联动筛选条件。
 */
export function matchesLinkageFilter(
  repo: ManagedRepoLinkageCandidate,
  linkage: ManagedRepoLinkageItem | undefined,
  filter: LinkageFilterKey,
  exemptTags: readonly string[] = STANDARD_EXEMPT_TAGS,
): boolean {
  switch (filter) {
    case 'all':
      return true;
    case 'linked_bench':
      return isBenchRepoManaged(linkage?.bench_repo);
    case 'unlinked_bench':
      return !isBenchRepoManaged(linkage?.bench_repo);
    case 'linked_arch':
      return (linkage?.arch_modules?.length ?? 0) > 0;
    case 'exempt_arch':
      return (linkage?.arch_modules?.length ?? 0) === 0 && hasExemptTag(repo.tags || '', exemptTags);
    case 'unlinked_arch':
      return (linkage?.arch_modules?.length ?? 0) === 0 && !hasExemptTag(repo.tags || '', exemptTags);
    case 'sync_failed':
      return repo.bench_sync_status === 'failed';
    case 'archived_warning':
      return Boolean(repo.is_archived && linkage?.bench_repo?.is_active === true);
    default:
      return true;
  }
}

/**
 * 解析 URL 查询参数中的深链目标（?repo_id=<id>&tab=links|branches|acl|compliance|settings）。
 */
export function parseManagedRepoDeepLink(searchParams: URLSearchParams): ManagedRepoDeepLink | null {
  const rawId = searchParams.get('repo_id');
  if (!rawId) return null;

  const repoId = Number(rawId);
  if (!Number.isInteger(repoId) || repoId <= 0) {
    return null;
  }

  const rawTab = searchParams.get('tab');
  const tab: ManagedDrawerTab =
    rawTab === 'branches' ||
    rawTab === 'acl' ||
    rawTab === 'links' ||
    rawTab === 'compliance' ||
    rawTab === 'settings'
      ? rawTab
      : 'links';

  return { repoId, tab };
}

/**
 * 构造单个被管仓库元数据修订的 PATCH 请求体。
 * 部门与子系统清空时使用 0 哨兵值以对齐后端清空语义。
 */
export function buildEditRepoPayload(
  form: EditManagedRepoForm,
): Record<string, unknown> {
  const payload: Record<string, unknown> = {
    department_id: form.department_id === '' ? 0 : Number(form.department_id),
    subsystem_id: form.subsystem_id === '' ? 0 : Number(form.subsystem_id),
    default_branch: form.default_branch.trim(),
    language: form.language.trim(),
    machine_type: form.machine_types.join(', '),
    tags: form.tags.trim(),
    related_members: form.related_members.filter((m) => m.trim() !== ''),
    description: form.description.trim(),
  };

  if (form.owner_id !== '' && Number(form.owner_id) > 0) {
    payload.owner_id = Number(form.owner_id);
  }

  return payload;
}

/**
 * 构造批量元数据修订的 PATCH 请求体，仅写入明确勾选启用的字段。
 */
export function buildBatchEditPayload(
  repoIds: number[],
  form: BatchEditManagedRepoForm,
): Record<string, unknown> {
  const payload: Record<string, unknown> = {
    repo_ids: repoIds,
  };

  if (form.enabled.owner_id && form.owner_id !== '' && Number(form.owner_id) > 0) {
    payload.owner_id = Number(form.owner_id);
  }
  if (form.enabled.department_id) {
    payload.department_id = form.department_id === '' ? 0 : Number(form.department_id);
  }
  if (form.enabled.subsystem_id) {
    payload.subsystem_id = form.subsystem_id === '' ? 0 : Number(form.subsystem_id);
  }
  if (form.enabled.default_branch && form.default_branch.trim() !== '') {
    payload.default_branch = form.default_branch.trim();
  }
  if (form.enabled.language) {
    payload.language = form.language.trim();
  }
  if (form.enabled.machine_type) {
    payload.machine_type = form.machine_types.join(', ');
  }

  return payload;
}
