import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import {
  computeRowSequence,
  isLegacyGateLogsQuery,
  parseInterfaceFiles,
} from './realtimeMrHelpers.ts';

describe('isLegacyGateLogsQuery', () => {
  it('仅当 tab=gate-logs 时返回 true', () => {
    assert.equal(isLegacyGateLogsQuery(new URLSearchParams('tab=gate-logs')), true);
    assert.equal(isLegacyGateLogsQuery(new URLSearchParams('tab=gate-logs&page=2')), true);
    assert.equal(isLegacyGateLogsQuery(new URLSearchParams('tab=events')), false);
    assert.equal(isLegacyGateLogsQuery(new URLSearchParams('page=1')), false);
    assert.equal(isLegacyGateLogsQuery(new URLSearchParams('')), false);
  });
});

describe('computeRowSequence', () => {
  it('按真实 pageSize 正确计算跨页序号', () => {
    assert.equal(computeRowSequence(1, 25, 0), 1);
    assert.equal(computeRowSequence(1, 25, 24), 25);
    assert.equal(computeRowSequence(2, 25, 0), 26);
    assert.equal(computeRowSequence(3, 50, 4), 105);
  });

  it('对非法或越界输入兜底为合法正整数', () => {
    assert.equal(computeRowSequence(0, 25, 0), 1);
    assert.equal(computeRowSequence(-2, 0, -1), 1);
    assert.equal(computeRowSequence(Number.NaN, 15, 2), 3);
  });
});

describe('parseInterfaceFiles', () => {
  it('正常解析字符串数组并过滤非字符串元素', () => {
    assert.deepEqual(
      parseInterfaceFiles('["api/a.proto", 123, null, "pg/b.sql"]'),
      ['api/a.proto', 'pg/b.sql'],
    );
  });

  it('空值、非法 JSON 与非数组返回空数组', () => {
    assert.deepEqual(parseInterfaceFiles(undefined), []);
    assert.deepEqual(parseInterfaceFiles(''), []);
    assert.deepEqual(parseInterfaceFiles('{bad json'), []);
    assert.deepEqual(parseInterfaceFiles('{"file":"a.proto"}'), []);
  });
});
