import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import type { ArchTreeNodeOption, ManagedRepoApproval } from '../types.ts';
import {
  buildRepoCreateApprovalPayload,
  extractRepoCreateDraftFromApproval,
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
  it('identifies disabled reason for bound and pending-occupied arch nodes', () => {
    assert.equal(getArchNodeDisableReason(sampleTree[3]), '');
    assert.match(getArchNodeDisableReason(sampleTree[5]), /已绑仓/);
    assert.match(getArchNodeDisableReason(sampleTree[6]), /#45/);
  });

  it('derives common product and subsystem and rejects cross-subsystem selection', () => {
    const okRes = resolveSubsystemForSelection([101, 102], sampleTree);
    assert.equal(okRes.error, undefined);
    assert.equal(okRes.productId, 1);
    assert.equal(okRes.subsystemId, 10);

    const crossRes = resolveSubsystemForSelection([101, 201], sampleTree);
    assert.match(crossRes.error || '', /同一个子系统/);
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
      arch_bind_mode: 'existing',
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
  });

  it('validates and builds create-mode repo_create payload', () => {
    const input: RepoCreateArchFormInput = {
      managed_group_id: 3,
      repo_name: 'pay-service',
      default_branch: 'master',
      owner_id: 12,
      department_id: 5,
      language: 'Go',
      machine_types: ['SCH'],
      tags: '',
      description: '支付服务',
      arch_bind_mode: 'create',
      arch_bindings: [],
      arch_create_spec: {
        parent_id: 10,
        type: 'module',
        identifier: 'mod_pay_core',
        name_cn: '支付核心',
        name_en: 'Pay Core',
        fd_code: 'fd0102',
        subdirectory: 'src/pay',
        build_dir: 'build/pay',
        artifacts: 'pay.so:SCH',
      },
    };

    const built = buildRepoCreateApprovalPayload(input, sampleTree);
    assert.equal(built.error, undefined);
    assert.ok(built.payload);
    assert.equal(built.payload.sync_to_bench, true);
    assert.equal(built.payload.subsystem_id, 10);
    const spec = built.payload.arch_create_spec as Record<string, unknown>;
    assert.equal(spec.identifier, 'MOD_PAY_CORE');
    assert.equal(spec.fd_code, 'FD0102');

    const badIdent = buildRepoCreateApprovalPayload(
      {
        ...input,
        arch_create_spec: { ...input.arch_create_spec!, identifier: 'bad name!' },
      },
      sampleTree,
    );
    assert.match(badIdent.error || '', /大写英文字母/);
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
    assert.equal(draft.arch_bind_mode, 'existing');
    assert.equal(draft.arch_bindings.length, 1);
  });
});
