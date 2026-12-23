import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import {
  COMPLIANCE_DIMENSION_ORDER,
  buildOAuthReturnToPath,
  canRollbackRemediationLog,
  computeAuditJobProgress,
  getDefaultSelectedRemediationKeys,
  groupChecksByDimension,
  groupRemediationPlanItems,
  hasPermissionDeniedResult,
  hasSelectedBlockingKey,
  isRepoCoveredByOAuthGrant,
  matchesComplianceFilter,
  normalizeCheckStatus,
  parseBaselineGroupIds,
  resolveManagedRepoResourcePath,
  summarizeComplianceReport,
} from './complianceHelpers.ts';
import type {
  ComplianceAuditJob,
  ComplianceCheckResult,
  ComplianceRemediationLog,
  RemediationPlanItem,
  RepoComplianceReport,
} from '../types.ts';

describe('normalizeCheckStatus & summarizeComplianceReport', () => {
  it('兼容四态 status 与旧版仅 passed 布尔字段', () => {
    assert.equal(normalizeCheckStatus({ passed: true }), 'passed');
    assert.equal(normalizeCheckStatus({ passed: false }), 'failed');
    assert.equal(normalizeCheckStatus({ passed: false, status: 'unknown' }), 'unknown');
    assert.equal(normalizeCheckStatus({ passed: true, status: 'exempted' }), 'exempted');
  });

  it('准确汇总四态计数与 critical 红线标识', () => {
    const details: ComplianceCheckResult[] = [
      {
        check_key: 'private_repo_required',
        dimension: 'global_config',
        label: '私有代码仓',
        severity: 'critical',
        status: 'failed',
        passed: false,
        current_value: 'public',
        expected_value: 'private',
      },
      {
        check_key: 'non_open_source_required',
        dimension: 'global_config',
        label: '非开源受控仓',
        severity: 'critical',
        status: 'passed',
        passed: true,
        current_value: 'confidential',
        expected_value: 'confidential',
      },
      {
        check_key: 'merge_gate_registered',
        dimension: 'engineering',
        label: 'Merge Gate 已注册',
        severity: 'important',
        status: 'unknown',
        passed: false,
        current_value: '远端采集失败',
        expected_value: '已注册',
        error_reason: '403 CH.00401008',
      },
      {
        check_key: 'has_description',
        dimension: 'global_config',
        label: '仓库有描述信息',
        severity: 'suggestion',
        status: 'exempted',
        passed: true,
        current_value: '无描述',
        expected_value: '有描述',
      },
    ];

    const summary = summarizeComplianceReport({
      id: 1,
      managed_repository_id: 101,
      baseline_id: 1,
      score: 70,
      grade: 'B',
      total_checks: 4,
      passed_checks: 1,
      failed_checks: 1,
      unknown_checks: 1,
      exempted_checks: 1,
      details,
      audited_at: '2026-12-03T10:00:00Z',
      created_at: '2026-12-03T10:00:00Z',
    });

    assert.deepEqual(summary, {
      total: 4,
      passed: 1,
      failed: 1,
      unknown: 1,
      exempted: 1,
      hasCriticalFailure: true,
    });
  });
});

describe('groupChecksByDimension', () => {
  it('按 8 大维度标准顺序分组并过滤空维度', () => {
    const checks: ComplianceCheckResult[] = [
      {
        check_key: 'webhook_registered',
        dimension: 'engineering',
        label: 'Webhook 已注册',
        severity: 'important',
        status: 'passed',
        passed: true,
        current_value: 'true',
        expected_value: 'true',
      },
      {
        check_key: 'private_repo_required',
        dimension: 'global_config',
        label: '私有代码仓',
        severity: 'critical',
        status: 'passed',
        passed: true,
        current_value: 'private',
        expected_value: 'private',
      },
      {
        check_key: 'has_owner',
        dimension: 'ownership',
        label: '有明确负责人',
        severity: 'critical',
        status: 'failed',
        passed: false,
        current_value: '0',
        expected_value: '>0',
      },
    ];

    const groups = groupChecksByDimension(checks);
    assert.deepEqual(
      groups.map((g) => g.dimension),
      ['global_config', 'ownership', 'engineering'],
    );
    assert.ok(COMPLIANCE_DIMENSION_ORDER.indexOf('global_config') < COMPLIANCE_DIMENSION_ORDER.indexOf('engineering'));
    assert.equal(groups[0].items.length, 1);
    assert.equal(groups[1].items[0].check_key, 'has_owner');
  });
});

describe('matchesComplianceFilter', () => {
  const reportB: RepoComplianceReport = {
    id: 1,
    managed_repository_id: 101,
    baseline_id: 1,
    score: 80,
    grade: 'B',
    total_checks: 2,
    passed_checks: 1,
    failed_checks: 1,
    details: [
      {
        check_key: 'disable_merge_by_self',
        dimension: 'mr_review_security',
        label: '禁止自己合并自己的 MR',
        severity: 'critical',
        status: 'failed',
        passed: false,
        current_value: 'false',
        expected_value: 'true',
      },
      {
        check_key: 'has_owner',
        dimension: 'ownership',
        label: '有明确负责人',
        severity: 'critical',
        status: 'passed',
        passed: true,
        current_value: '1',
        expected_value: '>0',
      },
    ],
    audited_at: '2026-12-03T10:00:00Z',
    created_at: '2026-12-03T10:00:00Z',
  };

  it('按等级 A/B/C/D 及 unaudited 精确筛选', () => {
    assert.equal(matchesComplianceFilter(undefined, 'unaudited', ''), true);
    assert.equal(matchesComplianceFilter(reportB, 'unaudited', ''), false);
    assert.equal(matchesComplianceFilter(reportB, 'B', ''), true);
    assert.equal(matchesComplianceFilter(reportB, 'A', ''), false);
  });

  it('按缺失 check_key 精确筛选（仅匹配 status=failed 项）', () => {
    assert.equal(matchesComplianceFilter(undefined, '', 'disable_merge_by_self'), false);
    assert.equal(matchesComplianceFilter(reportB, '', 'disable_merge_by_self'), true);
    assert.equal(matchesComplianceFilter(reportB, '', 'has_owner'), false);
    assert.equal(matchesComplianceFilter(reportB, 'B', 'disable_merge_by_self'), true);
    assert.equal(matchesComplianceFilter(reportB, 'A', 'disable_merge_by_self'), false);
  });
});

describe('computeAuditJobProgress', () => {
  it('正确计算运行中与终态任务的进度百分比', () => {
    const running: ComplianceAuditJob = {
      id: 10,
      trigger_type: 'manual',
      triggered_by: 1,
      status: 'running',
      total_repos: 20,
      completed_repos: 5,
      success_count: 4,
      fail_count: 1,
      created_at: '2026-12-03T10:00:00Z',
      updated_at: '2026-12-03T10:00:10Z',
    };
    const progRun = computeAuditJobProgress(running);
    assert.equal(progRun.percent, 25);
    assert.equal(progRun.isTerminal, false);

    const completed: ComplianceAuditJob = {
      ...running,
      status: 'completed',
      total_repos: 0,
      completed_repos: 0,
      success_count: 0,
      fail_count: 0,
    };
    const progDone = computeAuditJobProgress(completed);
    assert.equal(progDone.percent, 100);
    assert.equal(progDone.isTerminal, true);
  });
});

describe('remediation helpers (M6)', () => {
  const planItems: RemediationPlanItem[] = [
    {
      check_key: 'disable_merge_by_self',
      dimension: 'mr_review_security',
      label: '禁止自合',
      severity: 'critical',
      remediation_type: 'auto',
      risk_level: 'safe',
      default_selected: true,
      preflight_passed: true,
      before_value: 'false',
      target_value: 'true',
    },
    {
      check_key: 'default_branch_protected',
      dimension: 'branch_protection',
      label: '默认分支保护',
      severity: 'critical',
      remediation_type: 'auto',
      risk_level: 'safe',
      default_selected: false,
      preflight_passed: false,
      preflight_warning: '空仓尚无分支',
      before_value: '未保护',
      target_value: '保护 main',
    },
    {
      check_key: 'pipeline_succeed_required',
      dimension: 'quality_gate',
      label: '流水线成功合入',
      severity: 'critical',
      remediation_type: 'auto',
      risk_level: 'blocking',
      default_selected: false,
      preflight_passed: true,
      before_value: 'false',
      target_value: 'true',
    },
    {
      check_key: 'has_owner',
      dimension: 'ownership',
      label: '有明确负责人',
      severity: 'critical',
      remediation_type: 'guided',
      risk_level: 'safe',
      default_selected: false,
      preflight_passed: true,
      before_value: '0',
      target_value: '>0',
    },
  ];

  it('按 safe / blocking / guidedOrManual 正确分组并计算 D-1 默认勾选', () => {
    const grouped = groupRemediationPlanItems(planItems);
    assert.equal(grouped.safeAuto.length, 2);
    assert.equal(grouped.blockingAuto.length, 1);
    assert.equal(grouped.guidedOrManual.length, 1);

    assert.deepEqual(getDefaultSelectedRemediationKeys(planItems), ['disable_merge_by_self']);
    assert.equal(hasSelectedBlockingKey(planItems, ['disable_merge_by_self']), false);
    assert.equal(hasSelectedBlockingKey(planItems, ['disable_merge_by_self', 'pipeline_succeed_required']), true);
  });

  it('精准识别 CH.00401008 与可回滚流水条件', () => {
    assert.equal(
      hasPermissionDeniedResult([
        { check_key: 'disable_merge_by_self', label: '禁止自合', status: 'failed', before_value: 'false', target_value: 'true', error_code: 'CH.00401008' },
      ]),
      true,
    );
    assert.equal(
      hasPermissionDeniedResult([
        { check_key: 'disable_merge_by_self', label: '禁止自合', status: 'success', before_value: 'false', target_value: 'true' },
      ]),
      false,
    );

    const applyLog: ComplianceRemediationLog = {
      id: 10,
      managed_repository_id: 101,
      action_type: 'apply',
      operator_id: 1,
      operator_name: 'alice',
      status: 'success',
      selected_keys: ['disable_merge_by_self'],
      item_results: [],
      created_at: '2026-12-03T10:00:00Z',
    };
    assert.equal(canRollbackRemediationLog(applyLog), true);
    assert.equal(canRollbackRemediationLog({ ...applyLog, action_type: 'rollback' }), false);
    assert.equal(canRollbackRemediationLog({ ...applyLog, status: 'running' }), false);
    assert.equal(canRollbackRemediationLog({ ...applyLog, selected_keys: [] }), false);
  });
});

describe('parseBaselineGroupIds', () => {
  it('兼容数组、JSON 字符串、非法输入与去重', () => {
    assert.deepEqual(parseBaselineGroupIds(undefined), []);
    assert.deepEqual(parseBaselineGroupIds(null), []);
    assert.deepEqual(parseBaselineGroupIds(''), []);
    assert.deepEqual(parseBaselineGroupIds('not-json'), []);
    assert.deepEqual(parseBaselineGroupIds([10, 20, 10, 0, -1]), [10, 20]);
    assert.deepEqual(parseBaselineGroupIds('[3, 5, 3]'), [3, 5]);
  });
});

describe('OAuth 按仓授权辅助函数', () => {
  it('resolveManagedRepoResourcePath 按计划路径 > URL > group/name 优先级提取', () => {
    assert.equal(
      resolveManagedRepoResourcePath(
        {
          name: 'fallback-name',
          http_url: 'https://codehub.example.com/CMC/from-url.git',
          group: { full_path: 'ORG/grp' },
        },
        ' /CMC/from-plan/ ',
      ),
      'CMC/from-plan',
    );
    assert.equal(
      resolveManagedRepoResourcePath({
        name: 'demo1',
        http_url: 'https://codehub.example.com/CMC/team/demo1.git/',
      }),
      'CMC/team/demo1',
    );
    assert.equal(
      resolveManagedRepoResourcePath({
        name: 'demo2',
        ssh_url: 'git@codehub.example.com:CMC/demo2.git',
      }),
      'CMC/demo2',
    );
    assert.equal(
      resolveManagedRepoResourcePath({
        name: 'demo3',
        group: { full_path: '/ORG/sub/' },
      }),
      'ORG/sub/demo3',
    );
    assert.equal(resolveManagedRepoResourcePath(null), '');
  });

  it('isRepoCoveredByOAuthGrant 区分通用授权与仓库级授权失配', () => {
    assert.equal(isRepoCoveredByOAuthGrant(undefined, 'CMC/demo1'), true);
    assert.equal(isRepoCoveredByOAuthGrant([], 'CMC/demo1'), true);
    assert.equal(isRepoCoveredByOAuthGrant(['CMC/demo1', 'ORG/repo2'], ' /CMC/demo1/ '), true);
    assert.equal(isRepoCoveredByOAuthGrant(['CMC/demo1'], 'CMC/demo2'), false);
    assert.equal(isRepoCoveredByOAuthGrant(['CMC/demo1'], 'CMC/demo2', true), true);
    assert.equal(isRepoCoveredByOAuthGrant(['CMC/demo1'], ''), false);
  });

  it('buildOAuthReturnToPath 清理旧回调参数并保留当前仓合规抽屉上下文', () => {
    assert.equal(
      buildOAuthReturnToPath('/pipeline/managed-repos', '?group_id=3&codehub_oauth=error', 101),
      '/pipeline/managed-repos?group_id=3&repo_id=101&tab=compliance',
    );
    assert.equal(
      buildOAuthReturnToPath('/pipeline/managed-repos', '?group_id=3', 101, 'acl'),
      '/pipeline/managed-repos?group_id=3&repo_id=101&tab=acl',
    );
    assert.equal(
      buildOAuthReturnToPath('/pipeline/managed-repos', '?codehub_oauth=success', null),
      '/pipeline/managed-repos',
    );
  });
});
