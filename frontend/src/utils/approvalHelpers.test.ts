import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import type { ArchTreeNodeOption, ManagedRepoApproval } from '../types.ts';
import {
  buildArchBindApprovalPayload,
  buildRepoCreateApprovalPayload,
  buildSelectableArchParentTree,
  evaluateRepoNameConflict,
  extractRepoCreateDraftFromApproval,
  filterArchParentTreeByKeyword,
  findArchParentChildConflict,
  getArchCandidateState,
  getArchNodeDisableReason,
  getDirectBindableChildren,
  resolveSubsystemForSelection,
  type RepoCreateArchFormInput,
} from './approvalHelpers.ts';

const sampleTree: ArchTreeNodeOption[] = [
  {
    id: 1,
    identifier: 'PROD_A',
    name_cn: '产品A',
    name_en: 'ProdA',
    type: 'product',
    parent_id: null,
    repo_id: null,
    full_path: '产品A',
    product_id: 1,
  },
  {
    id: 10,
    identifier: 'SUB_1',
    name_cn: '子系统1',
    name_en: 'Sub1',
    type: 'subsystem',
    parent_id: 1,
    repo_id: null,
    full_path: '产品A / 子系统1',
    product_id: 1,
    subsystem_id: 10,
  },
  {
    id: 20,
    identifier: 'SUB_2',
    name_cn: '子系统2',
    name_en: 'Sub2',
    type: 'subsystem',
    parent_id: 1,
    repo_id: null,
    full_path: '产品A / 子系统2',
    product_id: 1,
    subsystem_id: 20,
  },
  {
    id: 50,
    identifier: 'GRP_CORE',
    name_cn: '核心功能组',
    name_en: 'CoreGroup',
    type: 'group',
    parent_id: 10,
    repo_id: null,
    full_path: '产品A / 子系统1 / 核心功能组',
    product_id: 1,
    subsystem_id: 10,
  },
  {
    id: 51,
    identifier: 'MOD_IN_GRP',
    name_cn: '组内认证模块',
    name_en: 'AuthInGrp',
    type: 'module',
    parent_id: 50,
    repo_id: null,
    full_path: '产品A / 子系统1 / 核心功能组 / 组内认证模块',
    product_id: 1,
    subsystem_id: 10,
  },
  {
    id: 101,
    identifier: 'MOD_FREE_1',
    name_cn: '自由模块1',
    name_en: 'FreeMod1',
    type: 'module',
    parent_id: 10,
    repo_id: null,
    full_path: '产品A / 子系统1 / 自由模块1',
    product_id: 1,
    subsystem_id: 10,
  },
  {
    id: 102,
    identifier: 'MOD_FREE_2',
    name_cn: '自由模块2',
    name_en: 'FreeMod2',
    type: 'module',
    parent_id: 10,
    repo_id: null,
    full_path: '产品A / 子系统1 / 自由模块2',
    product_id: 1,
    subsystem_id: 10,
  },
  {
    id: 103,
    identifier: 'MOD_OCCUPIED',
    name_cn: '已绑仓模块',
    name_en: 'OccMod',
    type: 'module',
    parent_id: 10,
    repo_id: 888,
    repo_name: 'legacy-auth',
    full_path: '产品A / 子系统1 / 已绑仓模块',
    product_id: 1,
    subsystem_id: 10,
  },
  {
    id: 104,
    identifier: 'MOD_PENDING',
    name_cn: '在途模块',
    name_en: 'PendMod',
    type: 'module',
    parent_id: 10,
    repo_id: null,
    pending_approval_id: 45,
    full_path: '产品A / 子系统1 / 在途模块',
    product_id: 1,
    subsystem_id: 10,
  },
  {
    id: 201,
    identifier: 'MOD_SUB2',
    name_cn: '子系统2模块',
    name_en: 'Sub2Mod',
    type: 'module',
    parent_id: 20,
    repo_id: null,
    full_path: '产品A / 子系统2 / 子系统2模块',
    product_id: 1,
    subsystem_id: 20,
  },
];

describe('approvalHelpers', () => {
  it('identifies disabled reason with repo_name for bound and pending-occupied arch nodes', () => {
    const freeNode = sampleTree.find((n) => n.id === 101)!;
    const boundNode = sampleTree.find((n) => n.id === 103)!;
    const pendingNode = sampleTree.find((n) => n.id === 104)!;
    assert.equal(getArchNodeDisableReason(freeNode), '');
    assert.equal(getArchNodeDisableReason(boundNode), '已绑仓 (legacy-auth)');
    assert.match(getArchNodeDisableReason(pendingNode), /#45/);
  });

  it('derives common product and subsystem and rejects cross-subsystem selection', () => {
    const okRes = resolveSubsystemForSelection([101, 102], sampleTree);
    assert.equal(okRes.error, undefined);
    assert.equal(okRes.productId, 1);
    assert.equal(okRes.subsystemId, 10);

    const crossRes = resolveSubsystemForSelection([101, 201], sampleTree);
    assert.match(crossRes.error || '', /同一个子系统/);
  });

  it('enforces parent-child mutual exclusion in both directions and cross-subsystem lock', () => {
    const grpNode = sampleTree.find((n) => n.id === 50)!;
    const childMod = sampleTree.find((n) => n.id === 51)!;
    const sub2Mod = sampleTree.find((n) => n.id === 201)!;
    const freeMod = sampleTree.find((n) => n.id === 101)!;

    // 选中功能组 -> 下属模块置灰，跨子系统置灰，同子系统平级自由模块可选
    const childWhenGrpSelected = getArchCandidateState(childMod, [50], sampleTree);
    assert.equal(childWhenGrpSelected.selectable, false);
    assert.equal(childWhenGrpSelected.statusType, 'ancestor_selected');

    const sub2WhenGrpSelected = getArchCandidateState(sub2Mod, [50], sampleTree);
    assert.equal(sub2WhenGrpSelected.selectable, false);
    assert.equal(sub2WhenGrpSelected.statusType, 'cross_subsystem');

    const freeWhenGrpSelected = getArchCandidateState(freeMod, [50], sampleTree);
    assert.equal(freeWhenGrpSelected.selectable, true);
    assert.equal(freeWhenGrpSelected.statusType, 'available');

    // 选中子模块 -> 父功能组置灰
    const grpWhenChildSelected = getArchCandidateState(grpNode, [51], sampleTree);
    assert.equal(grpWhenChildSelected.selectable, false);
    assert.equal(grpWhenChildSelected.statusType, 'descendant_selected');

    // 达到上限时拦截新选，已选仍可取消
    const freeWhenLimit = getArchCandidateState(freeMod, [51, 102], sampleTree, 2);
    assert.equal(freeWhenLimit.selectable, false);
    assert.equal(freeWhenLimit.statusType, 'limit');

    // 提交兜底冲突检查
    assert.match(findArchParentChildConflict([50, 51], sampleTree), /不能同时绑定/);
    assert.equal(findArchParentChildConflict([101, 102], sampleTree), '');
  });

  it('validates and builds existing-mode repo_create payload with forced sync_to_bench=true', () => {
    const baseInput: RepoCreateArchFormInput = {
      managed_group_id: 3,
      repo_name: 'auth-service',
      default_branch: 'main',
      owner_id: 12,
      department_id: 5,
      language: 'Go',
      machine_types: ['SCH', 'DHH'],
      tags: 'core,auth',
      description: '统一认证服务',
      arch_bindings: [
        { element_id: 101, subdirectory: 'cmd/a' },
        { element_id: 102, subdirectory: 'cmd/b' },
      ],
    };

    const built = buildRepoCreateApprovalPayload(baseInput, sampleTree);
    assert.equal(built.error, undefined);
    assert.ok(built.payload);
    assert.equal(built.payload.sync_to_bench, true);
    assert.equal(built.payload.subsystem_id, 10);
    assert.equal(built.payload.arch_bind_mode, 'existing');
    assert.equal(built.payload.machine_type, 'SCH, DHH');

    const missingArch = buildRepoCreateApprovalPayload({ ...baseInput, arch_bindings: [] }, sampleTree);
    assert.match(missingArch.error || '', /至少选择/);

    const parentChildErr = buildRepoCreateApprovalPayload(
      {
        ...baseInput,
        arch_bindings: [{ element_id: 50 }, { element_id: 51 }],
      },
      sampleTree,
    );
    assert.match(parentChildErr.error || '', /不能同时绑定/);
  });

  it('extracts resubmit draft from rejected repo_create approval', () => {
    const app: ManagedRepoApproval = {
      id: 99,
      type: 'repo_create',
      applicant_id: 1,
      managed_group_id: 3,
      repo_name: 'order-svc',
      owner_id: 12,
      department_id: 5,
      subsystem_id: 10,
      language: 'Go',
      machine_type: 'SCH, LCH',
      tags: 'order',
      description: '订单服务',
      default_branch: 'main',
      sync_to_bench: true,
      arch_bind_mode: 'existing',
      arch_bindings: [{ element_id: 101, subdirectory: 'src' }],
      status: 'rejected',
      created_at: '2026-12-02T10:00:00Z',
      updated_at: '2026-12-02T11:00:00Z',
    };

    const draft = extractRepoCreateDraftFromApproval(app, sampleTree);
    assert.equal(draft.repo_name, 'order-svc');
    assert.equal(draft.managed_group_id, 3);
    assert.equal(draft.product_id, 1);
    assert.equal(draft.subsystem_id, 10);
    assert.deepEqual(draft.machine_types, ['SCH', 'LCH']);
    assert.equal(draft.arch_bindings.length, 1);
  });

  it('builds parent arch tree with depth, counts, keyword filtering and direct-only children', () => {
    const parentTree = buildSelectableArchParentTree(sampleTree);
    // 含 PROD_A(0), SUB_1(1), GRP_CORE(2), SUB_2(1)，不含任何 module
    assert.deepEqual(
      parentTree.map((p) => ({
        id: p.node.id,
        depth: p.depth,
        selectable: p.selectable,
        total: p.directChildCount,
        avail: p.directAvailableCount,
      })),
      [
        { id: 1, depth: 0, selectable: false, total: 0, avail: 0 },
        { id: 10, depth: 1, selectable: true, total: 5, avail: 3 },
        { id: 50, depth: 2, selectable: true, total: 1, avail: 1 },
        { id: 20, depth: 1, selectable: true, total: 1, avail: 1 },
      ],
    );

    // 关键词过滤命中 GRP_CORE 时应保留祖先 PROD_A 与 SUB_1，排除 SUB_2
    const filtered = filterArchParentTreeByKeyword(parentTree, '核心功能组');
    assert.deepEqual(
      filtered.map((p) => p.node.id),
      [1, 10, 50],
    );

    // 直接下级仅返回一级：选 SUB_1(10) 不包含 GRP_CORE 下的 MOD_IN_GRP(51)
    const sub1Children = getDirectBindableChildren(10, sampleTree);
    assert.deepEqual(
      sub1Children.map((n) => n.id),
      [50, 101, 102, 103, 104],
    );

    // 选 GRP_CORE(50) 仅返回其直接下级 MOD_IN_GRP(51)
    const grpChildren = getDirectBindableChildren(50, sampleTree);
    assert.deepEqual(
      grpChildren.map((n) => n.id),
      [51],
    );

    assert.deepEqual(getDirectBindableChildren(null, sampleTree), []);
  });

  it('supports existingBoundIds & lockedSubsystemId in getArchCandidateState and buildArchBindApprovalPayload', () => {
    const grpNode = sampleTree.find((n) => n.id === 50)!;
    const childMod = sampleTree.find((n) => n.id === 51)!;
    const freeMod = sampleTree.find((n) => n.id === 101)!;
    const freeMod2 = sampleTree.find((n) => n.id === 102)!;
    const sub2Mod = sampleTree.find((n) => n.id === 201)!;

    // 存量仓已绑 childMod(51) -> 自身显示已绑本仓、父级 grpNode(50) 置灰、跨子系统 sub2Mod(201) 置灰、同子系统 freeMod(101) 可选
    const boundSelf = getArchCandidateState(childMod, [], sampleTree, 20, { existingBoundIds: [51] });
    assert.equal(boundSelf.selectable, false);
    assert.equal(boundSelf.reason, '已绑本仓');

    const parentOfExisting = getArchCandidateState(grpNode, [], sampleTree, 20, { existingBoundIds: [51] });
    assert.equal(parentOfExisting.selectable, false);
    assert.equal(parentOfExisting.statusType, 'descendant_selected');

    const crossSubExisting = getArchCandidateState(sub2Mod, [], sampleTree, 20, { existingBoundIds: [51], lockedSubsystemId: 10 });
    assert.equal(crossSubExisting.selectable, false);
    assert.equal(crossSubExisting.statusType, 'cross_subsystem');

    const sameSubAvail = getArchCandidateState(freeMod, [], sampleTree, 20, { existingBoundIds: [51] });
    assert.equal(sameSubAvail.selectable, true);

    // 累计上限校验（existing 1 + selected 1 = 2）
    const limitState = getArchCandidateState(freeMod2, [101], sampleTree, 2, { existingBoundIds: [51] });
    assert.equal(limitState.selectable, false);
    assert.equal(limitState.statusType, 'limit');

    // buildArchBindApprovalPayload 校验与构建
    const built = buildArchBindApprovalPayload(
      {
        repo_id: 88,
        arch_bindings: [{ element_id: 101, subdirectory: ' svc/a ' }],
        existing_bound_ids: [51],
        owner_id: 12,
        department_id: 5,
        reason: '补绑模块',
      },
      sampleTree,
    );
    assert.equal(built.error, undefined);
    assert.deepEqual(built.payload, {
      type: 'arch_bind',
      repo_id: 88,
      subsystem_id: 10,
      arch_bind_mode: 'existing',
      arch_bindings: [{ element_id: 101, subdirectory: 'svc/a' }],
      owner_id: 12,
      department_id: 5,
      reason: '补绑模块',
    });

    const dupErr = buildArchBindApprovalPayload(
      {
        repo_id: 88,
        arch_bindings: [{ element_id: 51 }],
        existing_bound_ids: [51],
      },
      sampleTree,
    );
    assert.match(dupErr.error || '', /已绑定当前代码仓/);

    const crossErr = buildArchBindApprovalPayload(
      {
        repo_id: 88,
        arch_bindings: [{ element_id: 201 }],
        existing_bound_ids: [51],
      },
      sampleTree,
    );
    assert.match(crossErr.error || '', /同一个子系统/);
  });

  it('validates and builds exempt repo_create approval payload with optional sync_to_bench (default true)', () => {
    const baseExempt = {
      managed_group_id: 3,
      repo_name: 'bench-tool',
      default_branch: 'master',
      owner_id: 12 as const,
      department_id: 5 as const,
      language: 'Go',
      machine_types: ['SCH'],
      tags: '构建, internal',
      description: '内部构建脚本仓',
      arch_bind_mode: 'exempt' as const,
      exempt_reason: '非生产架构模块工具仓',
      arch_bindings: [],
    };

    const builtDefault = buildRepoCreateApprovalPayload(baseExempt, sampleTree);
    assert.equal(builtDefault.error, undefined);
    assert.ok(builtDefault.payload);
    assert.equal(builtDefault.payload.arch_bind_mode, 'exempt');
    assert.equal(builtDefault.payload.sync_to_bench, true);
    assert.equal(builtDefault.payload.exempt_reason, '非生产架构模块工具仓');

    const builtNoSync = buildRepoCreateApprovalPayload(
      { ...baseExempt, sync_to_bench: false },
      sampleTree,
    );
    assert.equal(builtNoSync.error, undefined);
    assert.equal(builtNoSync.payload?.sync_to_bench, false);

    const missingReason = buildRepoCreateApprovalPayload(
      { ...baseExempt, exempt_reason: '  ' },
      sampleTree,
    );
    assert.match(missingReason.error || '', /豁免理由/);

    const missingTag = buildRepoCreateApprovalPayload(
      { ...baseExempt, tags: 'business-api' },
      sampleTree,
    );
    assert.match(missingTag.error || '', /标准豁免标签/);
  });

  it('validates and builds exempt arch_bind approval payload for existing common/doc repos', () => {
    const alreadyBound = buildArchBindApprovalPayload(
      {
        repo_id: 88,
        arch_bind_mode: 'exempt',
        arch_bindings: [],
        existing_bound_ids: [51],
        tags: '公共',
        exempt_reason: '公共仓',
      },
      sampleTree,
    );
    assert.match(alreadyBound.error || '', /已绑定架构元素/);

    const missingReason = buildArchBindApprovalPayload(
      {
        repo_id: 88,
        arch_bind_mode: 'exempt',
        arch_bindings: [],
        tags: '文档',
        exempt_reason: '',
      },
      sampleTree,
    );
    assert.match(missingReason.error || '', /豁免理由/);

    const missingTag = buildArchBindApprovalPayload(
      {
        repo_id: 88,
        arch_bind_mode: 'exempt',
        arch_bindings: [],
        tags: 'misc',
        exempt_reason: '纯文档仓',
      },
      sampleTree,
    );
    assert.match(missingTag.error || '', /标准豁免标签/);

    const okBuilt = buildArchBindApprovalPayload(
      {
        repo_id: 88,
        arch_bind_mode: 'exempt',
        arch_bindings: [],
        tags: '公共, 文档',
        exempt_reason: '跨子系统公共文档仓',
        owner_id: 12,
        department_id: 5,
      },
      sampleTree,
    );
    assert.equal(okBuilt.error, undefined);
    assert.deepEqual(okBuilt.payload, {
      type: 'arch_bind',
      repo_id: 88,
      arch_bind_mode: 'exempt',
      arch_bindings: [],
      tags: '公共, 文档',
      exempt_reason: '跨子系统公共文档仓',
      sync_to_bench: true,
      owner_id: 12,
      department_id: 5,
      reason: '跨子系统公共文档仓',
    });

    const draft = extractRepoCreateDraftFromApproval(
      {
        id: 100,
        type: 'repo_create',
        applicant_id: 1,
        managed_group_id: 3,
        repo_name: 'common-docs',
        sync_to_bench: false,
        arch_bind_mode: 'exempt',
        exempt_reason: '文档仓',
        tags: '文档',
        status: 'rejected',
        created_at: '2026-12-22T10:00:00Z',
        updated_at: '2026-12-22T10:00:00Z',
      },
      sampleTree,
    );
    assert.equal(draft.sync_to_bench, false);
    assert.equal(draft.arch_bind_mode, 'exempt');
  });

  it('evaluates repo name conflict states for binding guidance and submit blocking', () => {
    assert.deepEqual(evaluateRepoNameConflict(null), {
      kind: 'none',
      blocksSubmit: false,
      title: '',
      description: '',
    });

    const noneState = evaluateRepoNameConflict({ exists_in_group: false });
    assert.equal(noneState.kind, 'none');
    assert.equal(noneState.blocksSubmit, false);

    const activeConflict = evaluateRepoNameConflict({
      exists_in_group: true,
      existing_repo: {
        id: 101,
        name: 'auth-service',
        group_id: 10,
        group_full_path: 'org/core',
        is_archived: false,
        is_hidden: false,
      },
    });
    assert.equal(activeConflict.kind, 'exists_in_group');
    assert.equal(activeConflict.blocksSubmit, true);
    assert.match(activeConflict.description, /架构绑定/);
    assert.match(activeConflict.description, /纳管/);
    assert.equal(activeConflict.existingRepo?.id, 101);

    const archivedConflict = evaluateRepoNameConflict({
      exists_in_group: true,
      existing_repo: {
        id: 102,
        name: 'legacy-repo',
        group_id: 10,
        group_full_path: 'org/core',
        is_archived: true,
        is_hidden: true,
      },
    });
    assert.equal(archivedConflict.kind, 'exists_in_group');
    assert.equal(archivedConflict.blocksSubmit, true);
    assert.match(archivedConflict.description, /恢复/);

    const pendingConflict = evaluateRepoNameConflict({
      exists_in_group: false,
      pending_approval_id: 88,
    });
    assert.equal(pendingConflict.kind, 'pending_in_group');
    assert.equal(pendingConflict.blocksSubmit, true);
    assert.equal(pendingConflict.pendingApprovalId, 88);

    const otherGroupWarn = evaluateRepoNameConflict({
      exists_in_group: false,
      other_group_matches: [
        {
          id: 201,
          name: 'shared-lib',
          group_id: 20,
          group_full_path: 'org/tools',
          is_archived: false,
          is_hidden: false,
        },
      ],
    });
    assert.equal(otherGroupWarn.kind, 'exists_in_other_group');
    assert.equal(otherGroupWarn.blocksSubmit, false);
    assert.equal(otherGroupWarn.otherGroupMatches?.length, 1);
  });
});
