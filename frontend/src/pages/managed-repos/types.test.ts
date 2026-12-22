import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import {
  getGroupAncestorIds,
  mergeExpandedGroupIds,
  type ManagedGroup,
} from './types.ts'

const makeGroup = (
  id: number,
  name: string,
  full_path: string,
  parent_id?: number,
): ManagedGroup => ({
  id,
  name,
  path: name,
  full_path,
  parent_id,
})

describe('getGroupAncestorIds', () => {
  it('根分组返回空数组', () => {
    const root = makeGroup(1, 'root', 'root')
    const child = makeGroup(2, 'child', 'root/child', 1)
    assert.deepEqual(getGroupAncestorIds(root, [root, child]), [])
  })

  it('多层嵌套分组返回全部祖先 ID 且不包含自身和子分组', () => {
    const root = makeGroup(1, 'root', 'root')
    const mid = makeGroup(2, 'mid', 'root/mid', 1)
    const leaf = makeGroup(3, 'leaf', 'root/mid/leaf', 2)
    const child = makeGroup(4, 'child', 'root/mid/leaf/child', 3)
    const groups = [root, mid, leaf, child]

    assert.deepEqual(getGroupAncestorIds(leaf, groups), [2, 1])
  })

  it('父分组缺失时安全中止', () => {
    const mid = makeGroup(2, 'mid', 'root/mid', 999)
    const leaf = makeGroup(3, 'leaf', 'root/mid/leaf', 2)
    assert.deepEqual(getGroupAncestorIds(leaf, [mid, leaf]), [2])
  })

  it('遇到循环 parent_id 引用时安全终止', () => {
    const a = makeGroup(1, 'a', 'a', 2)
    const b = makeGroup(2, 'b', 'b', 1)
    assert.deepEqual(getGroupAncestorIds(a, [a, b]), [2])
  })
})

describe('mergeExpandedGroupIds', () => {
  it('保留已展开的同级分组并展开新的祖先分组', () => {
    const prev: Record<number, boolean> = { 10: true, 20: false }
    const next = mergeExpandedGroupIds(prev, [2, 1, 20])
    assert.deepEqual(next, { 10: true, 20: true, 2: true, 1: true })
  })

  it('目标分组已全部展开或列表为空时返回原对象引用', () => {
    const prev: Record<number, boolean> = { 1: true, 2: true }
    assert.equal(mergeExpandedGroupIds(prev, [1, 2]), prev)
    assert.equal(mergeExpandedGroupIds(prev, []), prev)
  })
})
