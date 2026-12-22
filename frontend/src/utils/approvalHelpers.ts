import type {
  ApprovalArchBindingItem,
  ArchTreeNodeOption,
  ManagedRepoApproval,
} from '../types.ts';
import { STANDARD_EXEMPT_TAGS, hasExemptTag } from './governanceHelpers.ts';

export interface RepoCreateArchFormInput {
  managed_group_id: number;
  repo_name: string;
  default_branch: string;
  owner_id: number | '';
  department_id: number | '';
  language: string;
  machine_types: string[];
  tags: string;
  description: string;
  arch_bind_mode?: 'existing' | 'exempt';
  exempt_reason?: string;
  sync_to_bench?: boolean;
  arch_bindings: ApprovalArchBindingItem[];
}

export interface ArchBindFormInput {
  repo_id: number;
  arch_bind_mode?: 'existing' | 'exempt';
  arch_bindings: ApprovalArchBindingItem[];
  existing_bound_ids?: number[];
  tags?: string;
  exempt_reason?: string;
  sync_to_bench?: boolean;
  owner_id?: number | '';
  department_id?: number | '';
  reason?: string;
}

export interface ArchCandidateOptions {
  existingBoundIds?: number[];
  lockedSubsystemId?: number | null;
}

export interface RepoCreateDraft {
  managed_group_id: number;
  repo_name: string;
  default_branch: string;
  owner_id: number | '';
  department_id: number | '';
  product_id: number | '';
  subsystem_id: number | '';
  language: string;
  machine_types: string[];
  tags: string;
  description: string;
  arch_bind_mode?: 'existing' | 'exempt';
  exempt_reason?: string;
  sync_to_bench?: boolean;
  arch_bindings: ApprovalArchBindingItem[];
}

export type ArchCandidateStatusType =
  | 'available'
  | 'selected'
  | 'bound'
  | 'pending'
  | 'cross_subsystem'
  | 'ancestor_selected'
  | 'descendant_selected'
  | 'limit';

export interface ArchCandidateState {
  selectable: boolean;
  selected: boolean;
  statusType: ArchCandidateStatusType;
  reason: string;
}

export const MAX_ARCH_BINDINGS_PER_REPO = 20;

export interface ArchParentTreeOption {
  node: ArchTreeNodeOption;
  depth: number;
  selectable: boolean;
  directChildCount: number;
  directAvailableCount: number;
}

export function buildSelectableArchParentTree(
  archTree: ArchTreeNodeOption[],
): ArchParentTreeOption[] {
  const parentNodes = archTree.filter(
    (n) => n.type === 'product' || n.type === 'subsystem' || n.type === 'group',
  );
  const parentIdSet = new Set(parentNodes.map((n) => n.id));

  const directChildrenStats = new Map<number, { total: number; available: number }>();
  for (const n of archTree) {
    if (!n.parent_id || (n.type !== 'group' && n.type !== 'module')) continue;
    const prev = directChildrenStats.get(n.parent_id) ?? { total: 0, available: 0 };
    prev.total += 1;
    if (!getArchNodeDisableReason(n)) {
      prev.available += 1;
    }
    directChildrenStats.set(n.parent_id, prev);
  }

  const childrenMap = new Map<number | null, ArchTreeNodeOption[]>();
  for (const n of parentNodes) {
    const pid = n.parent_id && parentIdSet.has(n.parent_id) ? n.parent_id : null;
    const list = childrenMap.get(pid);
    if (list) {
      list.push(n);
    } else {
      childrenMap.set(pid, [n]);
    }
  }

  const result: ArchParentTreeOption[] = [];
  const visited = new Set<number>();

  const walk = (parentId: number | null, depth: number) => {
    const list = childrenMap.get(parentId);
    if (!list) return;
    for (const node of list) {
      if (visited.has(node.id)) continue;
      visited.add(node.id);
      const stats = directChildrenStats.get(node.id) ?? { total: 0, available: 0 };
      result.push({
        node,
        depth,
        selectable: node.type === 'subsystem' || node.type === 'group',
        directChildCount: stats.total,
        directAvailableCount: stats.available,
      });
      walk(node.id, depth + 1);
    }
  };

  walk(null, 0);
  return result;
}

export function filterArchParentTreeByKeyword(
  flatItems: ArchParentTreeOption[],
  keyword: string,
): ArchParentTreeOption[] {
  const q = keyword.trim().toLowerCase();
  if (!q) return flatItems;

  const itemMap = new Map<number, ArchParentTreeOption>();
  for (const item of flatItems) {
    itemMap.set(item.node.id, item);
  }

  const keepIds = new Set<number>();
  for (const item of flatItems) {
    const { node } = item;
    const hit = [node.name_cn, node.name_en, node.identifier, node.full_path].some(
      (v) => v && v.toLowerCase().includes(q),
    );
    if (!hit) continue;

    keepIds.add(node.id);
    const visited = new Set<number>([node.id]);
    let pid = node.parent_id;
    while (pid !== null && pid > 0 && !visited.has(pid)) {
      visited.add(pid);
      const parentItem = itemMap.get(pid);
      if (!parentItem) break;
      keepIds.add(parentItem.node.id);
      pid = parentItem.node.parent_id;
    }
  }

  return flatItems.filter((item) => keepIds.has(item.node.id));
}

export function getDirectBindableChildren(
  parentId: number | null,
  archTree: ArchTreeNodeOption[],
): ArchTreeNodeOption[] {
  if (parentId === null || parentId <= 0) {
    return [];
  }
  return archTree.filter(
    (node) => node.parent_id === parentId && (node.type === 'group' || node.type === 'module'),
  );
}

export function getArchNodeDisableReason(node: ArchTreeNodeOption): string {
  if (node.repo_id && node.repo_id > 0) {
    return node.repo_name ? `已绑仓 (${node.repo_name})` : '已绑仓';
  }
  if (node.pending_approval_id && node.pending_approval_id > 0) {
    return `审批单 #${node.pending_approval_id} 占用中`;
  }
  return '';
}

function buildArchNodeMap(archTree: ArchTreeNodeOption[]): Map<number, ArchTreeNodeOption> {
  const map = new Map<number, ArchTreeNodeOption>();
  for (const n of archTree) {
    map.set(n.id, n);
  }
  return map;
}

function hasAncestorInSet(
  startNode: ArchTreeNodeOption,
  targetIds: Set<number>,
  nodeMap: Map<number, ArchTreeNodeOption>,
): ArchTreeNodeOption | undefined {
  const visited = new Set<number>([startNode.id]);
  let currId = startNode.parent_id;
  while (currId !== null && currId > 0 && !visited.has(currId)) {
    visited.add(currId);
    const parentNode = nodeMap.get(currId);
    if (!parentNode) {
      break;
    }
    if (targetIds.has(parentNode.id)) {
      return parentNode;
    }
    currId = parentNode.parent_id;
  }
  return undefined;
}

export function findArchParentChildConflict(
  elementIds: number[],
  archTree: ArchTreeNodeOption[],
): string {
  if (elementIds.length <= 1) {
    return '';
  }
  const nodeMap = buildArchNodeMap(archTree);
  const selectedSet = new Set(elementIds);
  for (const id of selectedSet) {
    const node = nodeMap.get(id);
    if (!node) continue;
    const ancestor = hasAncestorInSet(node, selectedSet, nodeMap);
    if (ancestor) {
      return `架构元素 ${node.name_cn || node.identifier} [${node.identifier}] 与其父级功能组 ${ancestor.name_cn || ancestor.identifier} [${ancestor.identifier}] 不能同时绑定到同一代码仓`;
    }
  }
  return '';
}

export function getArchCandidateState(
  node: ArchTreeNodeOption,
  selectedIds: number[],
  archTree: ArchTreeNodeOption[],
  maxCount = MAX_ARCH_BINDINGS_PER_REPO,
  options?: ArchCandidateOptions,
): ArchCandidateState {
  const existingBoundIds = options?.existingBoundIds ?? [];
  const existingBoundSet = new Set(existingBoundIds);
  const selectedSet = new Set(selectedIds);
  if (selectedSet.has(node.id)) {
    return {
      selectable: true,
      selected: true,
      statusType: 'selected',
      reason: '已选中',
    };
  }
  if (existingBoundSet.has(node.id)) {
    return {
      selectable: false,
      selected: false,
      statusType: 'bound',
      reason: '已绑本仓',
    };
  }
  if (node.repo_id && node.repo_id > 0) {
    return {
      selectable: false,
      selected: false,
      statusType: 'bound',
      reason: node.repo_name ? `已绑仓 (${node.repo_name})` : '已绑仓',
    };
  }
  if (node.pending_approval_id && node.pending_approval_id > 0) {
    return {
      selectable: false,
      selected: false,
      statusType: 'pending',
      reason: `审批单 #${node.pending_approval_id} 占用中`,
    };
  }

  const combinedIds = Array.from(new Set([...existingBoundIds, ...selectedIds]));
  const combinedSet = new Set(combinedIds);

  if (combinedIds.length > 0 || options?.lockedSubsystemId) {
    const nodeMap = buildArchNodeMap(archTree);
    let lockedSubsystemId: number | undefined = options?.lockedSubsystemId ?? undefined;
    if (!lockedSubsystemId) {
      for (const sid of combinedIds) {
        const sNode = nodeMap.get(sid);
        if (sNode?.subsystem_id) {
          lockedSubsystemId = sNode.subsystem_id;
          break;
        }
      }
    }
    if (lockedSubsystemId && node.subsystem_id && node.subsystem_id !== lockedSubsystemId) {
      return {
        selectable: false,
        selected: false,
        statusType: 'cross_subsystem',
        reason: '跨子系统不可混选',
      };
    }

    if (hasAncestorInSet(node, combinedSet, nodeMap)) {
      return {
        selectable: false,
        selected: false,
        statusType: 'ancestor_selected',
        reason: '父级功能组已绑定/选中',
      };
    }

    const curNodeSet = new Set<number>([node.id]);
    for (const sid of combinedIds) {
      const sNode = nodeMap.get(sid);
      if (sNode && hasAncestorInSet(sNode, curNodeSet, nodeMap)) {
        return {
          selectable: false,
          selected: false,
          statusType: 'descendant_selected',
          reason: '下属节点已绑定/选中',
        };
      }
    }

    if (combinedIds.length >= maxCount) {
      return {
        selectable: false,
        selected: false,
        statusType: 'limit',
        reason: `已达 ${maxCount} 项上限`,
      };
    }
  }

  return {
    selectable: true,
    selected: false,
    statusType: 'available',
    reason: '可绑定',
  };
}

export function resolveSubsystemForSelection(
  elementIds: number[],
  archTree: ArchTreeNodeOption[],
): { productId?: number; subsystemId?: number; error?: string } {
  if (elementIds.length === 0) {
    return {};
  }
  const nodeMap = buildArchNodeMap(archTree);

  let productId: number | undefined;
  let subsystemId: number | undefined;
  for (const id of elementIds) {
    const node = nodeMap.get(id);
    if (!node) {
      return { error: `架构元素 #${id} 不存在` };
    }
    if (!node.subsystem_id) {
      return { error: `架构元素 ${node.name_cn || node.identifier} 无法解析所属子系统` };
    }
    if (subsystemId === undefined) {
      subsystemId = node.subsystem_id;
      productId = node.product_id;
    } else if (subsystemId !== node.subsystem_id) {
      return { error: '单仓绑定的多个架构元素必须归属同一个子系统' };
    }
  }
  return { productId, subsystemId };
}

export function buildRepoCreateApprovalPayload(
  input: RepoCreateArchFormInput,
  archTree: ArchTreeNodeOption[],
  exemptTags: readonly string[] = STANDARD_EXEMPT_TAGS,
): { payload?: Record<string, unknown>; error?: string } {
  const repoName = input.repo_name.trim();
  if (!repoName) {
    return { error: '请填写代码仓名称' };
  }
  if (!input.managed_group_id) {
    return { error: '请选择归属代码组' };
  }
  if (!input.department_id) {
    return { error: '请选择所属部门' };
  }

  if (input.arch_bind_mode === 'exempt') {
    const exemptReason = (input.exempt_reason || '').trim();
    if (!exemptReason) {
      return { error: '公共/工具/验证仓豁免建仓必须填写豁免理由' };
    }
    if (!hasExemptTag(input.tags, exemptTags)) {
      return {
        error: `公共/工具/验证仓豁免建仓必须包含至少一个标准豁免标签（${exemptTags.join(', ')}）`,
      };
    }

    return {
      payload: {
        type: 'repo_create',
        managed_group_id: input.managed_group_id,
        repo_name: repoName,
        owner_id: input.owner_id || undefined,
        department_id: input.department_id,
        language: input.language,
        machine_type: input.machine_types.join(', '),
        tags: input.tags.trim(),
        description: input.description.trim(),
        default_branch: input.default_branch || 'master',
        target_branch: input.default_branch || 'master',
        sync_to_bench: input.sync_to_bench ?? true,
        arch_bind_mode: 'exempt',
        arch_bindings: [],
        exempt_reason: exemptReason,
        reason: input.description.trim() || exemptReason,
      },
    };
  }

  if (!input.arch_bindings || input.arch_bindings.length === 0) {
    return { error: '请至少选择一个未绑定的架构功能组或功能模块' };
  }
  if (input.arch_bindings.length > MAX_ARCH_BINDINGS_PER_REPO) {
    return { error: `单次建仓最多绑定 ${MAX_ARCH_BINDINGS_PER_REPO} 个架构元素` };
  }

  const nodeMap = buildArchNodeMap(archTree);
  const ids = input.arch_bindings.map((b) => b.element_id);
  for (const id of ids) {
    const node = nodeMap.get(id);
    if (!node) {
      return { error: `所选架构元素 #${id} 不存在` };
    }
    if (node.type !== 'group' && node.type !== 'module') {
      return { error: `仅允许绑定功能组或功能模块，当前节点类型为 ${node.type}` };
    }
    const disabledReason = getArchNodeDisableReason(node);
    if (disabledReason) {
      return { error: `架构元素 ${node.name_cn || node.identifier} 不可用（${disabledReason}）` };
    }
  }

  const resolved = resolveSubsystemForSelection(ids, archTree);
  if (resolved.error) {
    return { error: resolved.error };
  }
  const parentChildError = findArchParentChildConflict(ids, archTree);
  if (parentChildError) {
    return { error: parentChildError };
  }

  const normalizedBindings: ApprovalArchBindingItem[] = input.arch_bindings.map((b) => ({
    element_id: b.element_id,
    subdirectory: (b.subdirectory || '').trim(),
  }));

  return {
    payload: {
      type: 'repo_create',
      managed_group_id: input.managed_group_id,
      repo_name: repoName,
      owner_id: input.owner_id || undefined,
      department_id: input.department_id,
      subsystem_id: resolved.subsystemId,
      language: input.language,
      machine_type: input.machine_types.join(', '),
      tags: input.tags.trim(),
      description: input.description.trim(),
      default_branch: input.default_branch || 'master',
      target_branch: input.default_branch || 'master',
      sync_to_bench: true,
      arch_bind_mode: 'existing',
      arch_bindings: normalizedBindings,
      reason: input.description.trim() || '申请新建被管代码仓',
    },
  };
}

export function buildArchBindApprovalPayload(
  input: ArchBindFormInput,
  archTree: ArchTreeNodeOption[],
  exemptTags: readonly string[] = STANDARD_EXEMPT_TAGS,
): { payload?: Record<string, unknown>; error?: string } {
  if (!input.repo_id || input.repo_id <= 0) {
    return { error: '缺少目标代码仓 ID' };
  }

  const existingBoundIds = Array.from(new Set(input.existing_bound_ids ?? []));
  if (input.arch_bind_mode === 'exempt') {
    if (existingBoundIds.length > 0) {
      return { error: '该代码仓已绑定架构元素，无需申请豁免绑定' };
    }
    const exemptReason = (input.exempt_reason || '').trim();
    if (!exemptReason) {
      return { error: '公共/工具/验证仓豁免绑定必须填写豁免理由' };
    }
    if (!hasExemptTag(input.tags || '', exemptTags)) {
      return {
        error: `公共/工具/验证仓豁免绑定必须包含至少一个标准豁免标签（${exemptTags.join(', ')}）`,
      };
    }

    const payload: Record<string, unknown> = {
      type: 'arch_bind',
      repo_id: input.repo_id,
      arch_bind_mode: 'exempt',
      arch_bindings: [],
      tags: (input.tags || '').trim(),
      exempt_reason: exemptReason,
      sync_to_bench: input.sync_to_bench ?? true,
      reason: (input.reason || '').trim() || exemptReason,
    };

    if (input.owner_id !== undefined && input.owner_id !== '' && Number(input.owner_id) > 0) {
      payload.owner_id = Number(input.owner_id);
    }
    if (
      input.department_id !== undefined &&
      input.department_id !== '' &&
      Number(input.department_id) > 0
    ) {
      payload.department_id = Number(input.department_id);
    }
    return { payload };
  }

  if (!input.arch_bindings || input.arch_bindings.length === 0) {
    return { error: '请至少选择一个未绑定的架构功能组或功能模块' };
  }

  const newIds = input.arch_bindings.map((b) => b.element_id);
  const totalCount = existingBoundIds.length + newIds.length;
  if (totalCount > MAX_ARCH_BINDINGS_PER_REPO) {
    return {
      error: `单仓累计最多绑定 ${MAX_ARCH_BINDINGS_PER_REPO} 个架构元素（当前已绑 ${existingBoundIds.length} 个，本次选择 ${newIds.length} 个）`,
    };
  }

  const nodeMap = buildArchNodeMap(archTree);
  const existingSet = new Set(existingBoundIds);
  for (const id of newIds) {
    const node = nodeMap.get(id);
    if (!node) {
      return { error: `所选架构元素 #${id} 不存在` };
    }
    if (node.type !== 'group' && node.type !== 'module') {
      return { error: `仅允许绑定功能组或功能模块，当前节点类型为 ${node.type}` };
    }
    if (existingSet.has(id)) {
      return { error: `架构元素 ${node.name_cn || node.identifier} 已绑定当前代码仓` };
    }
    const disabledReason = getArchNodeDisableReason(node);
    if (disabledReason) {
      return { error: `架构元素 ${node.name_cn || node.identifier} 不可用（${disabledReason}）` };
    }
  }

  const combinedIds = Array.from(new Set([...existingBoundIds, ...newIds]));
  const resolved = resolveSubsystemForSelection(combinedIds, archTree);
  if (resolved.error) {
    return { error: resolved.error };
  }
  const parentChildError = findArchParentChildConflict(combinedIds, archTree);
  if (parentChildError) {
    return { error: parentChildError };
  }

  const normalizedBindings: ApprovalArchBindingItem[] = input.arch_bindings.map((b) => ({
    element_id: b.element_id,
    subdirectory: (b.subdirectory || '').trim(),
  }));

  const payload: Record<string, unknown> = {
    type: 'arch_bind',
    repo_id: input.repo_id,
    subsystem_id: resolved.subsystemId,
    arch_bind_mode: 'existing',
    arch_bindings: normalizedBindings,
    reason: (input.reason || '').trim() || '申请绑定架构元素并纳管至 CodeBench',
  };

  if (input.owner_id !== undefined && input.owner_id !== '' && Number(input.owner_id) > 0) {
    payload.owner_id = Number(input.owner_id);
  }
  if (
    input.department_id !== undefined &&
    input.department_id !== '' &&
    Number(input.department_id) > 0
  ) {
    payload.department_id = Number(input.department_id);
  }

  return { payload };
}

export function extractRepoCreateDraftFromApproval(
  approval: ManagedRepoApproval,
  archTree: ArchTreeNodeOption[],
): RepoCreateDraft {
  const nodeMap = buildArchNodeMap(archTree);

  const subNode = approval.subsystem_id ? nodeMap.get(approval.subsystem_id) : undefined;
  const machineTypes = approval.machine_type
    ? approval.machine_type.split(',').map((s) => s.trim()).filter(Boolean)
    : ['SCH'];

  const archBindings =
    approval.arch_bind_mode === 'existing' && Array.isArray(approval.arch_bindings)
      ? approval.arch_bindings.map((b) => ({
          element_id: b.element_id,
          subdirectory: b.subdirectory || '',
        }))
      : [];

  return {
    managed_group_id: approval.managed_group_id || 0,
    repo_name: approval.repo_name || '',
    default_branch: approval.default_branch || 'master',
    owner_id: approval.owner_id ?? '',
    department_id: approval.department_id ?? '',
    product_id: subNode?.product_id ?? '',
    subsystem_id: approval.subsystem_id ?? '',
    language: approval.language || 'C',
    machine_types: machineTypes.length > 0 ? machineTypes : ['SCH'],
    tags: approval.tags || '',
    description: approval.description || approval.reason || '',
    arch_bind_mode: approval.arch_bind_mode === 'exempt' ? 'exempt' : 'existing',
    exempt_reason: approval.exempt_reason || '',
    sync_to_bench: approval.sync_to_bench,
    arch_bindings: archBindings,
  };
}
