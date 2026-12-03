import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import type { ArchTreeNodeOption, ManagedRepoApproval } from '../types.ts';
import {
  buildRepoCreateApprovalPayload,
  extractRepoCreateDraftFromApproval,
  findArchParentChildConflict,
  getArchCandidateState,
  getArchNodeDisableReason,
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
        { element_id: 101, subdirectory: 'cmd/a', build_dir: 'build/a' },
        { element_id: 102, subdirectory: 'cmd/b', build_dir: 'build/b' },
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
      arch_bindings: [{ element_id: 101, subdirectory: 'src', build_dir: 'build' }],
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
});
