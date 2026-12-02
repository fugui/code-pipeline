import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import {
  buildBatchEditPayload,
  buildEditRepoPayload,
  computeManagedRepoLinkageStats,
  matchesLinkageFilter,
  parseManagedRepoDeepLink,
  type ManagedRepoLinkageItem,
} from './managedRepoLinkage.ts';

describe('computeManagedRepoLinkageStats & matchesLinkageFilter', () => {
  const repos = [
    { id: 1, sync_to_bench: true, bench_sync_status: 'synced', is_archived: false },
    { id: 2, sync_to_bench: false, bench_sync_status: '', is_archived: false },
    { id: 3, sync_to_bench: true, bench_sync_status: 'failed', is_archived: false },
    { id: 4, sync_to_bench: true, bench_sync_status: 'synced', is_archived: true },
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
      synced_to_bench: 3,
      linked_bench: 2,
      unlinked_bench: 2,
      linked_arch: 1,
      unlinked_arch: 3,
      sync_failed: 1,
      archived_still_active: 1,
    });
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
});

describe('parseManagedRepoDeepLink', () => {
  it('解析合法 repo_id 与 tab，默认回退至 links', () => {
    assert.deepEqual(
      parseManagedRepoDeepLink(new URLSearchParams('repo_id=42&tab=branches')),
      { repoId: 42, tab: 'branches' },
    );
    assert.deepEqual(
      parseManagedRepoDeepLink(new URLSearchParams('repo_id=42&tab=unknown')),
      { repoId: 42, tab: 'links' },
    );
    assert.deepEqual(
      parseManagedRepoDeepLink(new URLSearchParams('repo_id=7')),
      { repoId: 7, tab: 'links' },
    );
  });

  it('缺失或非法 repo_id 返回 null', () => {
    assert.equal(parseManagedRepoDeepLink(new URLSearchParams('')), null);
    assert.equal(parseManagedRepoDeepLink(new URLSearchParams('repo_id=0')), null);
    assert.equal(parseManagedRepoDeepLink(new URLSearchParams('repo_id=-5')), null);
    assert.equal(parseManagedRepoDeepLink(new URLSearchParams('repo_id=abc')), null);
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
      related_members: ['u001', '', 'u002'],
      description: ' 核心服务 ',
      sync_to_bench: true,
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
      sync_to_bench: true,
    });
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
});
