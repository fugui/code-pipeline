import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import {
  buildAddSyncKey,
  buildDeletePushCreateSchemeData,
  buildDeleteSyncKey,
  buildUpdateFieldSyncKey,
  buildUpdateFullSyncKey,
  formatDiffFieldValue,
  getDefaultActiveTab,
  getDiffCategoryBadgeMeta,
  getDiffGroups,
  isItemSyncing,
  isSyncBusy,
  resolveSyncApiBase,
  summarizeDiffCounts,
  type CalculateDiffResponse,
} from './syncDiffUtils.ts'

function createDiffResponse(
  overrides?: Partial<{
    summary: CalculateDiffResponse['summary']
    diff_details: Partial<CalculateDiffResponse['diff_details']>
  }>,
): CalculateDiffResponse {
  return {
    pipeline_id: 101,
    pipeline_code: 'pipe-101',
    pipeline_name: '核心构建流水线',
    summary: overrides?.summary ?? {
      add_count: 0,
      update_count: 0,
      delete_count: 0,
      unchanged_count: 0,
    },
    diff_details: {
      add_list: overrides?.diff_details?.add_list ?? [],
      update_list: overrides?.diff_details?.update_list ?? [],
      delete_list: overrides?.diff_details?.delete_list ?? [],
      unchanged_list: overrides?.diff_details?.unchanged_list ?? [],
    },
  }
}

describe('getDiffGroups & summarizeDiffCounts', () => {
  it('空值输入时安全回退为空分组与全零统计', () => {
    const groups = getDiffGroups(null)
    assert.deepEqual(groups, {
      addList: [],
      updateList: [],
      deleteList: [],
      unchangedList: [],
    })

    assert.deepEqual(summarizeDiffCounts(undefined), {
      updateCount: 0,
      addCount: 0,
      deleteCount: 0,
      unchangedCount: 0,
      totalDiffCount: 0,
    })
  })

  it('准确分组并汇总新增/变更/删除/一致四类差异计数', () => {
    const diff = createDiffResponse({
      summary: {
        update_count: 2,
        add_count: 1,
        delete_count: 3,
        unchanged_count: 5,
      },
      diff_details: {
        update_list: [
          {
            local_id: 11,
            remote_scheme_id: 'rem-11',
            name: '方案A',
            repository_name: 'repo-a',
            branchs: 'main',
            changes: [
              {
                category: 'mr_binding',
                field_name: '触发分支',
                old_value: 'dev',
                new_value: 'main',
              },
            ],
            new_scheme_data: { name: '方案A' },
          },
        ],
        add_list: [
          {
            remote_scheme_id: 'rem-22',
            name: '新增方案B',
            repository_id: 22,
            repository_name: 'repo-b',
            branchs: 'release',
            mr_trigger: true,
            daily_build: false,
            scheme_data: { name: '新增方案B' },
          },
        ],
        delete_list: [
          {
            local_id: 33,
            remote_scheme_id: 'rem-33',
            name: '废弃方案C',
            repository_name: 'repo-c',
            branchs: 'legacy',
            had_mr_trigger: true,
            had_daily_build: true,
          },
        ],
        unchanged_list: [
          {
            local_id: 44,
            remote_scheme_id: 'rem-44',
            name: '一致方案D',
            repository_name: 'repo-d',
            branchs: 'main',
          },
        ],
      },
    })

    const groups = getDiffGroups(diff)
    assert.equal(groups.updateList.length, 1)
    assert.equal(groups.addList.length, 1)
    assert.equal(groups.deleteList.length, 1)
    assert.equal(groups.unchangedList.length, 1)

    assert.deepEqual(summarizeDiffCounts(diff), {
      updateCount: 2,
      addCount: 1,
      deleteCount: 3,
      unchangedCount: 5,
      totalDiffCount: 6,
    })
  })
})

describe('getDefaultActiveTab', () => {
  it('按 update -> add -> delete -> unchanged 优先级选择默认激活 Tab', () => {
    const withAll = createDiffResponse({
      diff_details: {
        update_list: [
          {
            local_id: 1,
            remote_scheme_id: 'r1',
            name: 'u',
            repository_name: 'repo',
            branchs: 'main',
            changes: [],
            new_scheme_data: {},
          },
        ],
        add_list: [
          {
            remote_scheme_id: 'r2',
            name: 'a',
            repository_id: 2,
            repository_name: 'repo',
            branchs: 'main',
            mr_trigger: false,
            daily_build: false,
            scheme_data: {},
          },
        ],
        delete_list: [
          {
            local_id: 3,
            remote_scheme_id: 'r3',
            name: 'd',
            repository_name: 'repo',
            branchs: 'main',
            had_mr_trigger: false,
            had_daily_build: false,
          },
        ],
      },
    })
    assert.equal(getDefaultActiveTab(withAll), 'update')

    const onlyAddAndDelete = createDiffResponse({
      diff_details: {
        add_list: withAll.diff_details.add_list,
        delete_list: withAll.diff_details.delete_list,
      },
    })
    assert.equal(getDefaultActiveTab(onlyAddAndDelete), 'add')

    const onlyDelete = createDiffResponse({
      diff_details: {
        delete_list: withAll.diff_details.delete_list,
      },
    })
    assert.equal(getDefaultActiveTab(onlyDelete), 'delete')

    const onlyUnchanged = createDiffResponse({
      diff_details: {
        unchanged_list: [
          {
            local_id: 4,
            remote_scheme_id: 'r4',
            name: 'ok',
            repository_name: 'repo',
            branchs: 'main',
          },
        ],
      },
    })
    assert.equal(getDefaultActiveTab(onlyUnchanged), 'unchanged')
    assert.equal(getDefaultActiveTab(null), 'unchanged')
  })
})

describe('getDiffCategoryBadgeMeta & formatDiffFieldValue', () => {
  it('准确映射变更模块文案与徽章语义变体', () => {
    assert.deepEqual(getDiffCategoryBadgeMeta('mr_binding'), {
      label: '🔀 MR 触发',
      variant: 'purple',
    })
    assert.deepEqual(getDiffCategoryBadgeMeta('execution_plan'), {
      label: '📅 执行计划',
      variant: 'info',
    })
    assert.deepEqual(getDiffCategoryBadgeMeta('scheme'), {
      label: '⚙️ 执行方案',
      variant: 'primary',
    })
    assert.deepEqual(getDiffCategoryBadgeMeta('unknown'), {
      label: '⚙️ 执行方案',
      variant: 'primary',
    })
  })

  it('空值字段显示为“无”，非空值保持原样', () => {
    assert.equal(formatDiffFieldValue(''), '无')
    assert.equal(formatDiffFieldValue(undefined), '无')
    assert.equal(formatDiffFieldValue(null), '无')
    assert.equal(formatDiffFieldValue('main'), 'main')
  })
})

describe('同步键构造与状态辅助函数', () => {
  it('生成稳定的单项与整方案同步状态键并校验忙碌态', () => {
    const fullPullKey = buildUpdateFullSyncKey(12, 'pull_to_local')
    const fullPushKey = buildUpdateFullSyncKey(12, 'push_to_remote')
    const fieldPullKey = buildUpdateFieldSyncKey(12, 'mr_binding', 'pull_to_local')
    const fieldPushKey = buildUpdateFieldSyncKey(12, 'execution_plan', 'push_to_remote')
    const addPullKey = buildAddSyncKey('rem-9', 'pull')
    const addDelKey = buildAddSyncKey('rem-9', 'delremote')
    const delPushKey = buildDeleteSyncKey(7, 'pushcreate')
    const delLocalKey = buildDeleteSyncKey(7, 'dellocal')

    assert.equal(fullPullKey, 'update-12-full-pull')
    assert.equal(fullPushKey, 'update-12-full-push')
    assert.equal(fieldPullKey, 'update-12-mr_binding-pull')
    assert.equal(fieldPushKey, 'update-12-execution_plan-push')
    assert.equal(addPullKey, 'add-rem-9-pull')
    assert.equal(addDelKey, 'add-rem-9-delremote')
    assert.equal(delPushKey, 'delete-7-pushcreate')
    assert.equal(delLocalKey, 'delete-7-dellocal')

    assert.equal(isSyncBusy(null), false)
    assert.equal(isSyncBusy(fullPullKey), true)
    assert.equal(isItemSyncing(fullPullKey, fullPullKey), true)
    assert.equal(isItemSyncing(fullPullKey, fullPushKey), false)
  })

  it('构造删除项回推远程的新建载荷并解析嵌入式 API 前缀', () => {
    const payload = buildDeletePushCreateSchemeData({
      local_id: 99,
      remote_scheme_id: 'rem-99',
      name: '每日构建方案',
      repository_name: 'repo-x',
      branchs: 'main',
      had_mr_trigger: true,
      had_daily_build: false,
    })
    assert.deepEqual(payload, {
      id: 99,
      name: '每日构建方案',
      branch: 'main',
      mr_trigger: true,
      daily_build: false,
    })

    assert.equal(resolveSyncApiBase('/custom/api', '/pipeline/config'), '/custom/api')
    assert.equal(resolveSyncApiBase(undefined, '/pipeline/config'), '/pipeline/api')
    assert.equal(resolveSyncApiBase(undefined, '/config'), '/api')
  })
})
