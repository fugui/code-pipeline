import { describe, it, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import {
  PIPELINE_BASE_PATH,
  resolveEffectiveEmbedded,
  resolvePipelineHostPath,
  resolvePipelinePath,
} from './routingPath.ts';

interface GlobalWithWindow {
  window?: { __POWERED_BY_PORTAL__?: boolean };
}

const g = globalThis as unknown as GlobalWithWindow;
const originalWindow = g.window;

afterEach(() => {
  if (originalWindow === undefined) {
    delete g.window;
  } else {
    g.window = originalWindow;
  }
});

describe('code-pipeline routingPath', () => {
  it('模块前缀常量固定为 /pipeline', () => {
    assert.equal(PIPELINE_BASE_PATH, '/pipeline');
  });

  it('嵌入 CodeBench 模式自动补齐 /pipeline 前缀（覆盖 Dashboard、审批中心与分支健康跳转场景）', () => {
    assert.equal(
      resolvePipelinePath('/managed-repos/hub?repo_id=42&tab=compliance', true),
      '/pipeline/managed-repos/hub?repo_id=42&tab=compliance',
    );
    assert.equal(
      resolvePipelinePath('/managed-repos/approvals', true),
      '/pipeline/managed-repos/approvals',
    );
    assert.equal(
      resolvePipelinePath('/managed-repos/hub', true),
      '/pipeline/managed-repos/hub',
    );
    assert.equal(
      resolvePipelinePath('/dashboard', true),
      '/pipeline/dashboard',
    );
  });

  it('独立运行模式保留模块内根路径，由 BrowserRouter basename="/pipeline" 承接', () => {
    assert.equal(
      resolvePipelinePath('/managed-repos/hub?repo_id=42&tab=compliance', false),
      '/managed-repos/hub?repo_id=42&tab=compliance',
    );
    assert.equal(
      resolvePipelinePath('/managed-repos/approvals', false),
      '/managed-repos/approvals',
    );
    assert.equal(
      resolvePipelinePath('/pipeline-config', false),
      '/pipeline-config',
    );
  });

  it('严格区分已有 /pipeline 前缀幂等保护与 /pipeline-config 不同路径段', () => {
    // 已含 /pipeline 前缀（如 ManagedReposPage 清除 location.state 时传入 location.pathname）不重复拼接
    assert.equal(
      resolvePipelinePath('/pipeline/managed-repos/hub?repo_id=10', true),
      '/pipeline/managed-repos/hub?repo_id=10',
    );
    assert.equal(resolvePipelinePath('/pipeline', true), '/pipeline');
    assert.equal(resolvePipelinePath('/pipeline/', true), '/pipeline/');

    // /pipeline-config 不是 /pipeline 子路径，嵌入态必须正确拼接为 /pipeline/pipeline-config
    assert.equal(
      resolvePipelinePath('/pipeline-config', true),
      '/pipeline/pipeline-config',
    );
  });

  it('未显式传 isEmbedded 时自动根据 window.__POWERED_BY_PORTAL__ 判定', () => {
    delete g.window;
    assert.equal(resolveEffectiveEmbedded(false), false);
    assert.equal(resolvePipelinePath('/managed-repos/approvals'), '/managed-repos/approvals');

    g.window = { __POWERED_BY_PORTAL__: true };
    assert.equal(resolveEffectiveEmbedded(false), true);
    assert.equal(
      resolvePipelinePath('/managed-repos/approvals'),
      '/pipeline/managed-repos/approvals',
    );
  });

  it('宿主路由显式不附加 /pipeline 前缀', () => {
    assert.equal(
      resolvePipelineHostPath('/admin/teams/repositories?repo_id=101'),
      '/admin/teams/repositories?repo_id=101',
    );
    assert.equal(
      resolvePipelineHostPath('/admin/teams/architecture?element_id=55'),
      '/admin/teams/architecture?element_id=55',
    );
  });
});
