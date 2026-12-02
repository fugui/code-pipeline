import type {
  ApprovalArchBindingItem,
  ApprovalArchCreateSpec,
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
  arch_bind_mode: 'existing' | 'create';
  arch_bindings: ApprovalArchBindingItem[];
  arch_create_spec?: ApprovalArchCreateSpec;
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
  arch_bind_mode: 'existing' | 'create';
  arch_bindings: ApprovalArchBindingItem[];
  arch_create_spec: ApprovalArchCreateSpec;
}

const ARCH_IDENTIFIER_RE = /^[A-Z0-9_-]+$/;
const FD_CODE_RE = /^FD\d{4}$/;

export function getArchNodeDisableReason(node: ArchTreeNodeOption): string {
  if (node.repo_id && node.repo_id > 0) {
    return '已绑仓';
  }
  if (node.pending_approval_id && node.pending_approval_id > 0) {
    return `审批单 #${node.pending_approval_id} 占用中`;
  }
  return '';
}

export function resolveSubsystemForSelection(
  elementIds: number[],
  archTree: ArchTreeNodeOption[],
): { productId?: number; subsystemId?: number; error?: string } {
  if (elementIds.length === 0) {
    return {};
  }
  const nodeMap = new Map<number, ArchTreeNodeOption>();
  for (const n of archTree) {
    nodeMap.set(n.id, n);
  }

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

  const nodeMap = new Map<number, ArchTreeNodeOption>();
  for (const n of archTree) {
    nodeMap.set(n.id, n);
  }

  let resolvedSubsystemId: number | undefined;
  let normalizedBindings: ApprovalArchBindingItem[] | undefined;
  let normalizedCreateSpec: ApprovalArchCreateSpec | undefined;

  if (input.arch_bind_mode === 'existing') {
    if (!input.arch_bindings || input.arch_bindings.length === 0) {
      return { error: '请至少选择一个未绑定的架构功能组或功能模块' };
    }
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
    resolvedSubsystemId = resolved.subsystemId;
    normalizedBindings = input.arch_bindings.map((b) => ({
      element_id: b.element_id,
      subdirectory: (b.subdirectory || '').trim(),
      build_dir: (b.build_dir || '').trim(),
    }));
  } else {
    const spec = input.arch_create_spec;
    if (!spec || !spec.parent_id) {
      return { error: '请选择新建架构元素的父级节点（子系统或功能组）' };
    }
    const parentNode = nodeMap.get(spec.parent_id);
    if (!parentNode) {
      return { error: '所选父级架构节点不存在' };
    }
    if (parentNode.type !== 'subsystem' && parentNode.type !== 'group') {
      return { error: '父级节点必须为子系统或功能组' };
    }
    const identifier = spec.identifier.trim().toUpperCase();
    if (!identifier || !ARCH_IDENTIFIER_RE.test(identifier)) {
      return { error: '架构元素标识必须由大写英文字母、数字、下划线或连字符组成' };
    }
    const nameCn = spec.name_cn.trim();
    const nameEn = spec.name_en.trim();
    if (!nameCn || !nameEn) {
      return { error: '请填写新建架构元素的中英文名称' };
    }
    const fdCode = (spec.fd_code || '').trim().toUpperCase();
    if (fdCode && !FD_CODE_RE.test(fdCode)) {
      return { error: '所属 FD 格式非法，应为 FD 加 4 位数字（如 FD0102）' };
    }
    resolvedSubsystemId = parentNode.subsystem_id;
    normalizedCreateSpec = {
      parent_id: spec.parent_id,
      type: spec.type === 'group' ? 'group' : 'module',
      identifier,
      name_cn: nameCn,
      name_en: nameEn,
      fd_code: fdCode,
      subdirectory: (spec.subdirectory || '').trim(),
      build_dir: (spec.build_dir || '').trim(),
      artifacts: (spec.artifacts || '').trim(),
      description: (spec.description || '').trim(),
    };
  }

  return {
    payload: {
      type: 'repo_create',
      managed_group_id: input.managed_group_id,
      repo_name: repoName,
      owner_id: input.owner_id || undefined,
      department_id: input.department_id,
      subsystem_id: resolvedSubsystemId,
      language: input.language,
      machine_type: input.machine_types.join(', '),
      tags: input.tags.trim(),
      description: input.description.trim(),
      default_branch: input.default_branch || 'master',
      target_branch: input.default_branch || 'master',
      sync_to_bench: true,
      arch_bind_mode: input.arch_bind_mode,
      arch_bindings: normalizedBindings,
      arch_create_spec: normalizedCreateSpec,
      reason: input.description.trim() || '申请新建被管代码仓',
    },
  };
}

export function extractRepoCreateDraftFromApproval(
  approval: ManagedRepoApproval,
  archTree: ArchTreeNodeOption[],
): RepoCreateDraft {
  const nodeMap = new Map<number, ArchTreeNodeOption>();
  for (const n of archTree) {
    nodeMap.set(n.id, n);
  }

  const subNode = approval.subsystem_id ? nodeMap.get(approval.subsystem_id) : undefined;
  const machineTypes = approval.machine_type
    ? approval.machine_type.split(',').map((s) => s.trim()).filter(Boolean)
    : ['SCH'];

  const archBindMode: 'existing' | 'create' =
    approval.arch_bind_mode === 'create' ? 'create' : 'existing';

  const archBindings = Array.isArray(approval.arch_bindings)
    ? approval.arch_bindings.map((b) => ({
        element_id: b.element_id,
        subdirectory: b.subdirectory || '',
        build_dir: b.build_dir || '',
      }))
    : [];

  const spec: ApprovalArchCreateSpec = approval.arch_create_spec
    ? {
        parent_id: approval.arch_create_spec.parent_id || 0,
        type: approval.arch_create_spec.type || 'module',
        identifier: approval.arch_create_spec.identifier || '',
        name_cn: approval.arch_create_spec.name_cn || '',
        name_en: approval.arch_create_spec.name_en || '',
        fd_code: approval.arch_create_spec.fd_code || '',
        subdirectory: approval.arch_create_spec.subdirectory || '',
        build_dir: approval.arch_create_spec.build_dir || '',
        artifacts: approval.arch_create_spec.artifacts || '',
        description: approval.arch_create_spec.description || '',
      }
    : {
        parent_id: 0,
        type: 'module',
        identifier: '',
        name_cn: '',
        name_en: '',
        fd_code: '',
        subdirectory: '',
        build_dir: '',
        artifacts: '',
        description: '',
      };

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
    arch_bind_mode: archBindMode,
    arch_bindings: archBindings,
    arch_create_spec: spec,
  };
}
