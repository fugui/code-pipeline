import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import {
  buildBatchEditPayload,
  buildEditRepoPayload,
  canTriggerBenchSync,
  computeManagedRepoLinkageStats,
  isBenchRepoManaged,
  matchesLinkageFilter,
  parseManagedRepoDeepLink,
  type ManagedRepoLinkageItem,
} from './managedRepoLinkage.ts';

describe('computeManagedRepoLinkageStats & matchesLinkageFilter', () => {
  const repos = [
    { id: 1, bench_sync_status: 'synced', is_archived: false },
    { id: 2, bench_sync_status: '', is_archived: false },
    { id: 3, bench_sync_status: 'failed', is_archived: false },
    { id: 4, bench_sync_status: 'synced', is_archived: true },
  ];

  const linkageMap: Record<string, ManagedRepoLinkageItem> = {
    '1': {
      bench_repo: {
        id: 101,
        name: 'repo-one',
        project_id: '1',
        owner_id: 10,
        service_group: 'core',
        is_active: true,
        is_archived: false,
        source_type: 'managed',
        managed_group_path: 'org/core',
      },
      match_type: 'project_id',
      metadata_drift: false,
      arch_modules: [
        {
          id: 501,
          identifier: 'MOD_A',
          name_cn: '模块A',
          name_en: 'Module A',
          type: 'module',
          full_path: '产品 / 子系统 / 模块A',
        },
      ],
    },
    '2': {
      bench_repo: null,
      match_type: 'none',
      metadata_drift: false,
      arch_modules: [],
    },
    '3': {
      bench_repo: null,
      match_type: 'none',
      metadata_drift: false,
      arch_modules: [],
    },
    '4': {
      bench_repo: {
        id: 104,
        name: 'repo-four',
        project_id: '4',
        owner_id: 10,
        service_group: 'legacy',
        is_active: true,
        is_archived: false,
        source_type: 'managed',
        managed_group_path: 'org/legacy',
      },
      match_type: 'project_id',
      metadata_drift: true,
      arch_modules: [],
    },
  };

  it('准确统计已纳管、未纳管、架构绑定、同步失败与归档预警数量', () => {
    const stats = computeManagedRepoLinkageStats(repos, linkageMap);
    assert.deepEqual(stats, {
      total: 4,
      linked_bench: 2,
      unlinked_bench: 2,
      linked_arch: 1,
      exempt_arch: 0,
      unlinked_arch: 3,
      sync_failed: 1,
      archived_still_active: 1,
    });
  });

  it('将命中豁免标签的未绑仓计入 exempt_arch 而非 unlinked_arch，已绑仓优先计入 linked_arch', () => {
    const exemptRepos = [
      { id: 1, tags: '公共, 文档' },
      { id: 2, tags: '公共' },
      { id: 3, tags: 'backend' },
    ];
    const exemptLinkage: Record<string, ManagedRepoLinkageItem> = {
      '1': {
        bench_repo: null,
        match_type: 'none',
        metadata_drift: false,
        arch_modules: [
          {
            id: 501,
            identifier: 'MOD_A',
            name_cn: '模块A',
            name_en: 'Module A',
            type: 'module',
            full_path: '产品 / 子系统 / 模块A',
          },
        ],
      },
      '2': { bench_repo: null, match_type: 'none', metadata_drift: false, arch_modules: [] },
      '3': { bench_repo: null, match_type: 'none', metadata_drift: false, arch_modules: [] },
    };

    const stats = computeManagedRepoLinkageStats(exemptRepos, exemptLinkage);
    assert.equal(stats.linked_arch, 1);
    assert.equal(stats.exempt_arch, 1);
    assert.equal(stats.unlinked_arch, 1);
    assert.equal(matchesLinkageFilter(exemptRepos[0], exemptLinkage['1'], 'exempt_arch'), false);
    assert.equal(matchesLinkageFilter(exemptRepos[1], exemptLinkage['2'], 'exempt_arch'), true);
    assert.equal(matchesLinkageFilter(exemptRepos[1], exemptLinkage['2'], 'unlinked_arch'), false);
    assert.equal(matchesLinkageFilter(exemptRepos[2], exemptLinkage['3'], 'unlinked_arch'), true);
  });

  it('空列表与缺失 linkageMap 条目时统计指标安全归零', () => {
    assert.deepEqual(computeManagedRepoLinkageStats([], {}), {
      total: 0,
      linked_bench: 0,
      unlinked_bench: 0,
      linked_arch: 0,
      exempt_arch: 0,
      unlinked_arch: 0,
      sync_failed: 0,
      archived_still_active: 0,
    });

    const partialStats = computeManagedRepoLinkageStats(
      [
        { id: 10, is_archived: true },
        { id: 11, bench_sync_status: 'synced', is_archived: true },
        { id: 12, bench_sync_status: '', is_archived: false },
      ],
      {
        '11': {
          bench_repo: {
            id: 211,
            name: 'inactive-bench',
            project_id: '11',
            owner_id: 1,
            service_group: 'svc',
            is_active: false,
            is_archived: true,
            source_type: 'managed',
            managed_group_path: 'org/svc',
          },
          match_type: 'url_path',
          metadata_drift: false,
          arch_modules: [],
        },
        '12': {
          bench_repo: {
            id: 212,
            name: 'deactivated-bench',
            project_id: '12',
            owner_id: 1,
            service_group: 'svc',
            is_active: false,
            is_archived: false,
            source_type: 'managed',
            managed_group_path: 'org/svc',
          },
          match_type: 'project_id',
          metadata_drift: false,
          arch_modules: [],
        },
      },
    );
    assert.deepEqual(partialStats, {
      total: 3,
      linked_bench: 1,
      unlinked_bench: 2,
      linked_arch: 0,
      exempt_arch: 0,
      unlinked_arch: 3,
      sync_failed: 0,
      archived_still_active: 0,
    });
  });

  it('isBenchRepoManaged 与 canTriggerBenchSync 遵循 CodeBench 单源口径', () => {
    const activeBench = {
      id: 1, name: 'a', project_id: '1', owner_id: 1, service_group: 'g',
      is_active: true, is_archived: false, source_type: 'managed', managed_group_path: 'g',
    };
    const archivedBench = { ...activeBench, is_active: false, is_archived: true };
    const deactivatedBench = { ...activeBench, is_active: false, is_archived: false };

    assert.equal(isBenchRepoManaged(null), false);
    assert.equal(isBenchRepoManaged(activeBench), true);
    assert.equal(isBenchRepoManaged(archivedBench), true);
    assert.equal(isBenchRepoManaged(deactivatedBench), false);

    // 活跃或归档在管仓出现漂移时可触发同步
    assert.equal(canTriggerBenchSync({ bench_sync_status: '' }, { bench_repo: activeBench, match_type: 'url_path', metadata_drift: true, arch_modules: [] }), true);
    assert.equal(canTriggerBenchSync({ bench_sync_status: '' }, { bench_repo: archivedBench, match_type: 'project_id', metadata_drift: true, arch_modules: [] }), true);
    // 已停用（已取消纳管）或未纳管仓即使带 drift 也不允许触发立即同步
    assert.equal(canTriggerBenchSync({ bench_sync_status: '' }, { bench_repo: deactivatedBench, match_type: 'project_id', metadata_drift: true, arch_modules: [] }), false);
    assert.equal(canTriggerBenchSync({ bench_sync_status: '' }, { bench_repo: null, match_type: 'none', metadata_drift: true, arch_modules: [] }), false);
    // 上次同步失败允许重试
    assert.equal(canTriggerBenchSync({ bench_sync_status: 'failed' }, { bench_repo: null, match_type: 'none', metadata_drift: false, arch_modules: [] }), true);
  });

  it('按 7 种过滤状态精确筛选仓库', () => {
    assert.equal(matchesLinkageFilter(repos[0], linkageMap['1'], 'all'), true);
    assert.equal(matchesLinkageFilter(repos[0], linkageMap['1'], 'linked_bench'), true);
    assert.equal(matchesLinkageFilter(repos[1], linkageMap['2'], 'linked_bench'), false);
    assert.equal(matchesLinkageFilter(repos[1], linkageMap['2'], 'unlinked_bench'), true);
    assert.equal(matchesLinkageFilter(repos[0], linkageMap['1'], 'linked_arch'), true);
    assert.equal(matchesLinkageFilter(repos[3], linkageMap['4'], 'linked_arch'), false);
    assert.equal(matchesLinkageFilter(repos[3], linkageMap['4'], 'unlinked_arch'), true);
    assert.equal(matchesLinkageFilter(repos[2], linkageMap['3'], 'sync_failed'), true);
    assert.equal(matchesLinkageFilter(repos[3], linkageMap['4'], 'archived_warning'), true);
    assert.equal(matchesLinkageFilter(repos[0], linkageMap['1'], 'archived_warning'), false);
  });

  it('linkage 为 undefined 或已归档但台账已停用时正确过滤', () => {
    const repo = { id: 99, is_archived: true, bench_sync_status: 'failed' };
    assert.equal(matchesLinkageFilter(repo, undefined, 'all'), true);
    assert.equal(matchesLinkageFilter(repo, undefined, 'linked_bench'), false);
    assert.equal(matchesLinkageFilter(repo, undefined, 'unlinked_bench'), true);
    assert.equal(matchesLinkageFilter(repo, undefined, 'linked_arch'), false);
    assert.equal(matchesLinkageFilter(repo, undefined, 'unlinked_arch'), true);
    assert.equal(matchesLinkageFilter(repo, undefined, 'sync_failed'), true);
    assert.equal(matchesLinkageFilter(repo, undefined, 'archived_warning'), false);

    const inactiveLinkage: ManagedRepoLinkageItem = {
      bench_repo: {
        id: 299,
        name: 'archived-inactive',
        project_id: '99',
        owner_id: 2,
        service_group: 'svc',
        is_active: false,
        is_archived: true,
        source_type: 'managed',
        managed_group_path: 'org/svc',
      },
      match_type: 'project_id',
      metadata_drift: false,
      arch_modules: [],
    };
    assert.equal(matchesLinkageFilter(repo, inactiveLinkage, 'archived_warning'), false);
  });
});

describe('parseManagedRepoDeepLink', () => {
  it('解析合法 repo_id 与 tab，无效或缺失 tab 默认回退至 links', () => {
    assert.deepEqual(
      parseManagedRepoDeepLink(new URLSearchParams('repo_id=42&tab=branches')),
      { repoId: 42, tab: 'branches' },
    );
    assert.deepEqual(
      parseManagedRepoDeepLink(new URLSearchParams('repo_id=42&tab=acl')),
      { repoId: 42, tab: 'acl' },
    );
    assert.deepEqual(
      parseManagedRepoDeepLink(new URLSearchParams('repo_id=42&tab=links')),
      { repoId: 42, tab: 'links' },
    );
    assert.deepEqual(
      parseManagedRepoDeepLink(new URLSearchParams('repo_id=101&tab=compliance')),
      { repoId: 101, tab: 'compliance' },
    );
    assert.deepEqual(
      parseManagedRepoDeepLink(new URLSearchParams('repo_id=102&tab=settings')),
      { repoId: 102, tab: 'settings' },
    );
    assert.deepEqual(
      parseManagedRepoDeepLink(new URLSearchParams('repo_id=42&tab=unknown')),
      { repoId: 42, tab: 'links' },
    );
    assert.deepEqual(
      parseManagedRepoDeepLink(new URLSearchParams('repo_id=42&tab=')),
      { repoId: 42, tab: 'links' },
    );
    assert.deepEqual(
      parseManagedRepoDeepLink(new URLSearchParams('repo_id=7')),
      { repoId: 7, tab: 'links' },
    );
  });

  it('缺失或非法 repo_id（含小数与负数）返回 null', () => {
    assert.equal(parseManagedRepoDeepLink(new URLSearchParams('')), null);
    assert.equal(parseManagedRepoDeepLink(new URLSearchParams('repo_id=0')), null);
    assert.equal(parseManagedRepoDeepLink(new URLSearchParams('repo_id=-5')), null);
    assert.equal(parseManagedRepoDeepLink(new URLSearchParams('repo_id=abc')), null);
    assert.equal(parseManagedRepoDeepLink(new URLSearchParams('repo_id=3.14&tab=branches')), null);
    assert.equal(parseManagedRepoDeepLink(new URLSearchParams('repo_id=Infinity')), null);
  });
});

describe('buildEditRepoPayload & buildBatchEditPayload', () => {
  it('单个编辑在清空部门与子系统时显式传 0 哨兵值', () => {
    const payload = buildEditRepoPayload({
      owner_id: 12,
      department_id: '',
      subsystem_id: '',
      default_branch: ' main ',
      language: 'Go',
      machine_types: ['SCH', 'DHH'],
      tags: 'core, api ',
      related_members: ['u001', '', '   ', 'u002'],
      description: ' 核心服务 ',
    });
    assert.deepEqual(payload, {
      owner_id: 12,
      department_id: 0,
      subsystem_id: 0,
      default_branch: 'main',
      language: 'Go',
      machine_type: 'SCH, DHH',
      tags: 'core, api',
      related_members: ['u001', 'u002'],
      description: '核心服务',
    });
    assert.equal('sync_to_bench' in payload, false);
  });

  it('单个编辑未填写 owner_id 时省略该字段且保留非空部门/子系统数值', () => {
    const payload = buildEditRepoPayload({
      owner_id: '',
      department_id: 8,
      subsystem_id: 15,
      default_branch: 'master',
      language: ' C++ ',
      machine_types: [],
      tags: '',
      related_members: [],
      description: '',
    });
    assert.deepEqual(payload, {
      department_id: 8,
      subsystem_id: 15,
      default_branch: 'master',
      language: 'C++',
      machine_type: '',
      tags: '',
      related_members: [],
      description: '',
    });
    assert.equal('owner_id' in payload, false);
    assert.equal('sync_to_bench' in payload, false);
  });

  it('批量编辑仅包含勾选启用的字段', () => {
    const payload = buildBatchEditPayload([1, 2, 3], {
      enabled: {
        owner_id: true,
        department_id: false,
        subsystem_id: true,
        default_branch: false,
        language: true,
        machine_type: false,
      },
      owner_id: 99,
      department_id: 5,
      subsystem_id: '',
      default_branch: 'develop',
      language: 'Rust',
      machine_types: ['SCH'],
    });
    assert.deepEqual(payload, {
      repo_ids: [1, 2, 3],
      owner_id: 99,
      subsystem_id: 0,
      language: 'Rust',
    });
  });

  it('批量编辑全空勾选时仅返回 repo_ids', () => {
    const payload = buildBatchEditPayload([7, 8], {
      enabled: {
        owner_id: false,
        department_id: false,
        subsystem_id: false,
        default_branch: false,
        language: false,
        machine_type: false,
      },
      owner_id: 99,
      department_id: 5,
      subsystem_id: 6,
      default_branch: 'main',
      language: 'Go',
      machine_types: ['SCH'],
    });
    assert.deepEqual(payload, { repo_ids: [7, 8] });
  });

  it('批量编辑多字段组合含 0 哨兵值与空值过滤', () => {
    const payload = buildBatchEditPayload([10, 20], {
      enabled: {
        owner_id: true,
        department_id: true,
        subsystem_id: true,
        default_branch: true,
        language: true,
        machine_type: true,
      },
      owner_id: '',
      department_id: '',
      subsystem_id: '',
      default_branch: '   ',
      language: ' Python ',
      machine_types: ['SCH', 'LCH'],
    });
    assert.deepEqual(payload, {
      repo_ids: [10, 20],
      department_id: 0,
      subsystem_id: 0,
      language: 'Python',
      machine_type: 'SCH, LCH',
    });

    const fullPayload = buildBatchEditPayload([10], {
      enabled: {
        owner_id: true,
        department_id: true,
        subsystem_id: true,
        default_branch: true,
        language: true,
        machine_type: true,
      },
      owner_id: 42,
      department_id: 3,
      subsystem_id: 9,
      default_branch: ' main ',
      language: 'Go',
      machine_types: ['DHH', 'OTHER'],
    });
    assert.deepEqual(fullPayload, {
      repo_ids: [10],
      owner_id: 42,
      department_id: 3,
      subsystem_id: 9,
      default_branch: 'main',
      language: 'Go',
      machine_type: 'DHH, OTHER',
    });
  });
});
