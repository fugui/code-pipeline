import type {
  ApprovalArchBindingItem,
  ArchTreeNodeOption,
  ManagedRepoApproval,
} from '../types.ts';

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
  arch_bindings: ApprovalArchBindingItem[];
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
): ArchCandidateState {
  const selectedSet = new Set(selectedIds);
  if (selectedSet.has(node.id)) {
    return {
      selectable: true,
      selected: true,
      statusType: 'selected',
      reason: '已选中',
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

  if (selectedIds.length > 0) {
    const nodeMap = buildArchNodeMap(archTree);
    let lockedSubsystemId: number | undefined;
    for (const sid of selectedIds) {
      const sNode = nodeMap.get(sid);
      if (sNode?.subsystem_id) {
        lockedSubsystemId = sNode.subsystem_id;
        break;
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

    if (hasAncestorInSet(node, selectedSet, nodeMap)) {
      return {
        selectable: false,
        selected: false,
        statusType: 'ancestor_selected',
        reason: '父级功能组已选中',
      };
    }

    const curNodeSet = new Set<number>([node.id]);
    for (const sid of selectedIds) {
      const sNode = nodeMap.get(sid);
      if (sNode && hasAncestorInSet(sNode, curNodeSet, nodeMap)) {
        return {
          selectable: false,
          selected: false,
          statusType: 'descendant_selected',
          reason: '下属节点已选中',
        };
      }
    }

    if (selectedIds.length >= maxCount) {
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
    build_dir: (b.build_dir || '').trim(),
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
          build_dir: b.build_dir || '',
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
    arch_bindings: archBindings,
  };
}
