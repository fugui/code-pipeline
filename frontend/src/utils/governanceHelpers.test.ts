import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import {
  STANDARD_EXEMPT_TAGS,
  buildTrendPolylinePoints,
  computeExemptionDaysLeft,
  findMatchedExemptTag,
  formatDeltaPercent,
  formatDeltaScore,
  getQuadrantMeta,
  hasExemptTag,
  isExemptionExpiringSoon,
  parseTagList,
  toggleTagInString,
} from './governanceHelpers.ts';

describe('governanceHelpers', () => {
  it('getQuadrantMeta 返回标准五象限与未知回退元数据', () => {
    assert.equal(getQuadrantMeta('retain').label, '保留纳管');
    assert.equal(getQuadrantMeta('retain').tone, 'success');
    assert.equal(getQuadrantMeta('bind_required').tone, 'warning');
    assert.equal(getQuadrantMeta('archive_candidate').tone, 'danger');
    assert.equal(getQuadrantMeta('exempt').tone, 'info');
    assert.equal(getQuadrantMeta('pending_refresh').tone, 'neutral');
    assert.equal(getQuadrantMeta('custom_unknown').tone, 'neutral');
    assert.equal(getQuadrantMeta('custom_unknown').label, 'custom_unknown');
  });

  it('formatDeltaPercent 与 formatDeltaScore 正确格式化符号与语义色调', () => {
    assert.deepEqual(formatDeltaPercent(null), { text: '--', tone: 'neutral' });
    assert.deepEqual(formatDeltaPercent(0), { text: '0.00%', tone: 'neutral' });
    assert.deepEqual(formatDeltaPercent(3.25), { text: '+3.25%', tone: 'positive' });
    assert.deepEqual(formatDeltaPercent(-2.5), { text: '-2.50%', tone: 'negative' });

    // 僵尸分支占比下降应判定为正向优化
    assert.deepEqual(formatDeltaPercent(-4.1, true), { text: '-4.10%', tone: 'positive' });
    assert.deepEqual(formatDeltaPercent(1.2, true), { text: '+1.20%', tone: 'negative' });

    assert.deepEqual(formatDeltaScore(undefined), { text: '--', tone: 'neutral' });
    assert.deepEqual(formatDeltaScore(0), { text: '0.0', tone: 'neutral' });
    assert.deepEqual(formatDeltaScore(5.5), { text: '+5.50', tone: 'positive' });
    assert.deepEqual(formatDeltaScore(-1.25), { text: '-1.25', tone: 'negative' });
  });

  it('buildTrendPolylinePoints 正确处理空数组、单点、全等极值与固定标度', () => {
    assert.equal(buildTrendPolylinePoints([], 600, 200), '');
    assert.equal(buildTrendPolylinePoints([50], 200, 120, 10, [0, 100]), '100.0,60.0');

    // 等值序列自适应扩展上下界保证不除零
    assert.equal(buildTrendPolylinePoints([42, 42, 42], 120, 60, 10), '10.0,30.0 60.0,30.0 110.0,30.0');

    // 固定 0..100 标度：值 0 在底部 (height-padding=90)，100 在顶部 (padding=10)
    assert.equal(
      buildTrendPolylinePoints([0, 50, 100], 220, 100, 10, [0, 100]),
      '10.0,90.0 110.0,50.0 210.0,10.0',
    );
  });

  it('computeExemptionDaysLeft 与 isExemptionExpiringSoon 精准识别 7 天内到期豁免', () => {
    const now = new Date('2026-12-10T00:00:00Z');
    assert.equal(computeExemptionDaysLeft(null, now), null);
    assert.equal(computeExemptionDaysLeft('invalid-date', now), null);

    assert.equal(computeExemptionDaysLeft('2026-12-13T12:00:00Z', now), 4);
    assert.equal(isExemptionExpiringSoon('2026-12-13T12:00:00Z', 'approved', 7, now), true);
    assert.equal(isExemptionExpiringSoon('2026-12-25T00:00:00Z', 'approved', 7, now), false);
    assert.equal(isExemptionExpiringSoon('2026-12-08T00:00:00Z', 'approved', 7, now), false);
    assert.equal(isExemptionExpiringSoon('2026-12-13T12:00:00Z', 'revoked', 7, now), false);
  });

  it('STANDARD_EXEMPT_TAGS 与标签工具函数支持新增中文豁免标签与去重切换', () => {
    for (const tag of ['common', 'infra', '构建', '公共', '接口', '文档']) {
      assert.ok((STANDARD_EXEMPT_TAGS as readonly string[]).includes(tag), `missing tag: ${tag}`);
    }
    assert.deepEqual(parseTagList('core， 公共 , 文档'), ['core', '公共', '文档']);
    assert.equal(toggleTagInString('core, tool', '公共'), 'core, tool, 公共');
    assert.equal(toggleTagInString('core, Tool, 公共', 'tool'), 'core, 公共');
    assert.equal(hasExemptTag('legacy, 公共'), true);
    assert.equal(hasExemptTag('legacy, backend'), false);
    assert.equal(hasExemptTag('custom-exempt', ['custom-exempt']), true);
    assert.equal(findMatchedExemptTag('legacy, 公共, 文档'), '公共');
    assert.equal(findMatchedExemptTag('legacy, TOOL, backend'), 'TOOL');
    assert.equal(findMatchedExemptTag('legacy, backend'), null);
  });
});
