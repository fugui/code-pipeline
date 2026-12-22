import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import {
  buildRealtimeMrTabSearchParams,
  computeRowSequence,
  parseInterfaceFiles,
  resolveRealtimeMrTab,
} from './realtimeMrHelpers.ts';

describe('resolveRealtimeMrTab', () => {
  it('仅当参数严格为 gate-logs 时返回 gate-logs，其余回退 events', () => {
    assert.equal(resolveRealtimeMrTab('gate-logs'), 'gate-logs');
    assert.equal(resolveRealtimeMrTab('events'), 'events');
    assert.equal(resolveRealtimeMrTab(null), 'events');
    assert.equal(resolveRealtimeMrTab(''), 'events');
    assert.equal(resolveRealtimeMrTab('unknown'), 'events');
  });
});

describe('buildRealtimeMrTabSearchParams', () => {
  it('从 events 切到 gate-logs 时重置 page 与筛选条件并保留 pageSize', () => {
    const prev = new URLSearchParams('page=3&pageSize=50&repo=foo&author=bar&extra=1');
    const next = buildRealtimeMrTabSearchParams(prev, 'gate-logs');
    assert.equal(next.get('tab'), 'gate-logs');
    assert.equal(next.get('pageSize'), '50');
    assert.equal(next.get('extra'), '1');
    assert.equal(next.get('page'), null);
    assert.equal(next.get('repo'), null);
    assert.equal(next.get('author'), null);
  });

  it('从 gate-logs 切回 events 时移除 tab、page 与门禁筛选条件并保留 pageSize', () => {
    const prev = new URLSearchParams(
      'tab=gate-logs&page=4&pageSize=25&username=alice&passed=false&project_id=101',
    );
    const next = buildRealtimeMrTabSearchParams(prev, 'events');
    assert.equal(next.get('tab'), null);
    assert.equal(next.get('page'), null);
    assert.equal(next.get('pageSize'), '25');
    assert.equal(next.get('username'), null);
    assert.equal(next.get('passed'), null);
    assert.equal(next.get('project_id'), null);
  });

  it('未传 pageSize 时不写入空参数', () => {
    const prev = new URLSearchParams('page=2&repo=demo');
    const next = buildRealtimeMrTabSearchParams(prev, 'gate-logs');
    assert.equal(next.toString(), 'tab=gate-logs');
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
