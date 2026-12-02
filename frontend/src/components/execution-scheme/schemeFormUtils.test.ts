import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import {
  computeFormSnapshot,
  extractCustomAttrsAndBuildTypes,
  formatAttrsForCopy,
  generateDefaultSchemeName,
  getRandomDailyBuildTime,
  isReservedAttrKey,
  isSensitiveParamKey,
  mergeBatchPasteAttrs,
  mergeCustomAttributes,
  normalizeManualBranches,
  parseBatchPasteAttrs,
  parseCustomAttributesPayload,
  sortBranchOptions,
  updateSelectedBranchsInCustomAttrs,
  validateExecutionSchemeForm,
  type SchemeValidationInput,
} from './schemeFormUtils.ts';

function buildValidInput(overrides: Partial<SchemeValidationInput> = {}): SchemeValidationInput {
  return {
    scheme: {
      name: 'demo_service_a1b2',
      repository_id: 10,
      group_id: 2,
      branchs: 'master,develop',
      languages: 'Go,C++',
    },
    mrTrigger: true,
    dailyBuild: true,
    dailyBuildTime: '03:30',
    buildTypes: ['SCH'],
    baselineLangs: ['Go'],
    customAttrs: [{ key: 'TIMEOUT', value: '300' }],
    ...overrides,
  };
}

describe('isReservedAttrKey & isSensitiveParamKey', () => {
  it('大小写不敏感地识别全部系统保留参数名', () => {
    const reserved = [
      'code_checker_task_id',
      'REPOSITORY',
      ' branch ',
      'selectedBranchs',
      'Languages',
      'codehubTargetRepoHttpUrl',
      'BUILD_TYPE',
    ];
    for (const key of reserved) {
      assert.equal(isReservedAttrKey(key), true, `expected ${key} to be reserved`);
    }
    assert.equal(isReservedAttrKey('TIMEOUT'), false);
    assert.equal(isReservedAttrKey(''), false);
  });

  it('识别包含敏感词的参数名', () => {
    assert.equal(isSensitiveParamKey('DB_PASSWORD'), true);
    assert.equal(isSensitiveParamKey('user_passwd'), true);
    assert.equal(isSensitiveParamKey('git_pwd'), true);
    assert.equal(isSensitiveParamKey('API_SECRET_KEY'), true);
    assert.equal(isSensitiveParamKey('TIMEOUT'), false);
    assert.equal(isSensitiveParamKey(''), false);
  });
});

describe('getRandomDailyBuildTime & generateDefaultSchemeName', () => {
  it('在 00:00 至 07:59 范围内格式化随机每日构建时间', () => {
    assert.equal(getRandomDailyBuildTime(() => 0), '00:00');
    assert.equal(getRandomDailyBuildTime(() => 65 / 480), '01:05');
    assert.equal(getRandomDailyBuildTime(() => 0.999999), '07:59');
  });

  it('根据仓库路径清理非法字符并生成合法默认方案名', () => {
    const name1 = generateDefaultSchemeName('org/team/My-Repo.Name', () => 0.5);
    assert.match(name1, /^my_repo_name_[0-9a-f]+$/);

    // 纯数字开头自动补 s_ 前缀
    const name2 = generateDefaultSchemeName('org/123-service', () => 0.25);
    assert.match(name2, /^s_123_service_[0-9a-f]+$/);

    // 空白或纯符号回退至 scheme
    const name3 = generateDefaultSchemeName('///---', () => 0.125);
    assert.match(name3, /^scheme_[0-9a-f]+$/);
  });
});

describe('custom_attributes 解析、合并与分支同步', () => {
  it('兼容标准 JSON、双重 JSON 序列化及非法输入容错', () => {
    assert.deepEqual(parseCustomAttributesPayload('{"foo":"bar"}'), { foo: 'bar' });
    const doubleEncoded = JSON.stringify(
      JSON.stringify({ buildParameters: [{ name: 'TIMEOUT', value: '600' }] }),
    );
    assert.deepEqual(parseCustomAttributesPayload(doubleEncoded), {
      buildParameters: [{ name: 'TIMEOUT', value: '600' }],
    });
    assert.deepEqual(parseCustomAttributesPayload('invalid-json'), {});
    assert.deepEqual(parseCustomAttributesPayload('["not-object"]'), {});
    assert.deepEqual(parseCustomAttributesPayload(undefined), {});
  });

  it('提取自定义构建参数与 build_type（过滤系统保留字段，缺失 build_type 默认 SCH）', () => {
    const raw = JSON.stringify({
      buildParameters: [
        { name: 'build_type', value: 'SCH, LCH' },
        { name: 'selectedBranchs', value: 'master' },
        { name: 'TIMEOUT', value: 300 },
        { name: 'EMPTY_VAL', value: null },
      ],
    });
    const extracted = extractCustomAttrsAndBuildTypes(raw);
    assert.deepEqual(extracted.buildTypes, ['SCH', 'LCH']);
    assert.deepEqual(extracted.customAttrs, [
      { key: 'TIMEOUT', value: '300' },
      { key: 'EMPTY_VAL', value: '' },
    ]);

    const fallback = extractCustomAttrsAndBuildTypes('{}');
    assert.deepEqual(fallback.buildTypes, ['SCH']);
    assert.deepEqual(fallback.customAttrs, []);
  });

  it('合并自定义参数与 build_type 时保留顶层其他属性并剔除空键和保留键', () => {
    const raw = JSON.stringify({
      extraFlag: true,
      buildParameters: [{ name: 'OLD', value: '1' }],
    });
    const mergedStr = mergeCustomAttributes(
      raw,
      [
        { key: ' ENV ', value: 'prod' },
        { key: 'branch', value: 'hack' },
        { key: '   ', value: 'ignored' },
      ],
      ['SCH', 'DHH'],
    );
    const merged = JSON.parse(mergedStr);
    assert.equal(merged.extraFlag, true);
    assert.deepEqual(merged.buildParameters, [
      { name: 'ENV', value: 'prod' },
      { name: 'build_type', value: 'SCH,DHH' },
    ]);
  });

  it('同步更新或新增 custom_attributes 中的 selectedBranchs', () => {
    const first = updateSelectedBranchsInCustomAttrs('{}', 'master,develop');
    assert.deepEqual(JSON.parse(first), {
      buildParameters: [{ name: 'selectedBranchs', value: 'master,develop' }],
    });

    const second = updateSelectedBranchsInCustomAttrs(
      JSON.stringify({
        meta: 1,
        buildParameters: [
          { name: 'TIMEOUT', value: '300' },
          { name: 'selectedBranchs', value: 'master' },
        ],
      }),
      'release/*',
    );
    assert.deepEqual(JSON.parse(second), {
      meta: 1,
      buildParameters: [
        { name: 'TIMEOUT', value: '300' },
        { name: 'selectedBranchs', value: 'release/*' },
      ],
    });
  });
});

describe('validateExecutionSchemeForm', () => {
  it('创建态与编辑态合法配置均校验通过', () => {
    assert.equal(validateExecutionSchemeForm(buildValidInput()), null);

    // 编辑态已有 id，无需再选 group_id / pipeline_id；关闭 MR 触发时分支可为空；关闭每日构建时时间可为空
    assert.equal(
      validateExecutionSchemeForm(
        buildValidInput({
          scheme: {
            id: 99,
            name: 'edit_scheme',
            repository_id: 10,
            branchs: '',
            languages: 'Go,Python',
          },
          mrTrigger: false,
          dailyBuild: false,
          dailyBuildTime: '',
          baselineLangs: ['Go'],
        }),
      ),
      null,
    );
  });

  it('校验方案名称、代码仓、流水线/组与 MR 触发分支必填', () => {
    const errName = validateExecutionSchemeForm(
      buildValidInput({
        scheme: { name: '   ', repository_id: 10, group_id: 1, branchs: 'master', languages: 'Go' },
      }),
    );
    assert.match(errName || '', /执行方案名称/);

    const errRepo = validateExecutionSchemeForm(
      buildValidInput({
        scheme: { name: 's1', repository_id: 0, group_id: 1, branchs: 'master', languages: 'Go' },
      }),
    );
    assert.match(errRepo || '', /代码仓/);

    const errPipeline = validateExecutionSchemeForm(
      buildValidInput({
        scheme: { name: 's1', repository_id: 10, branchs: 'master', languages: 'Go' },
      }),
    );
    assert.match(errPipeline || '', /流水线组/);

    const errBranch = validateExecutionSchemeForm(
      buildValidInput({
        scheme: { name: 's1', repository_id: 10, group_id: 1, branchs: '  ', languages: 'Go' },
        mrTrigger: true,
      }),
    );
    assert.match(errBranch || '', /生效触发分支/);
  });

  it('校验构建类型非空与定时构建时间必填及 HH:MM 格式', () => {
    const errBuildTypes = validateExecutionSchemeForm(buildValidInput({ buildTypes: [] }));
    assert.match(errBuildTypes || '', /构建类型/);

    const errEmptyTime = validateExecutionSchemeForm(
      buildValidInput({ dailyBuild: true, dailyBuildTime: '' }),
    );
    assert.match(errEmptyTime || '', /每日构建时间/);

    const errInvalidFormat = validateExecutionSchemeForm(
      buildValidInput({ dailyBuild: true, dailyBuildTime: '25:99' }),
    );
    assert.match(errInvalidFormat || '', /格式不正确/);

    const errInvalidText = validateExecutionSchemeForm(
      buildValidInput({ dailyBuild: true, dailyBuildTime: '9:00' }),
    );
    assert.match(errInvalidText || '', /格式不正确/);

    assert.equal(
      validateExecutionSchemeForm(buildValidInput({ dailyBuild: true, dailyBuildTime: '00:00' })),
      null,
    );
    assert.equal(
      validateExecutionSchemeForm(buildValidInput({ dailyBuild: true, dailyBuildTime: '23:59' })),
      null,
    );
  });

  it('校验基线语言只增不减（大小写不敏感）与旧空语言方案放行', () => {
    // 尝试移除基线中的 C++ -> 拦截
    const errRemoved = validateExecutionSchemeForm(
      buildValidInput({
        scheme: {
          id: 12,
          name: 'edit_scheme',
          repository_id: 10,
          branchs: 'master',
          languages: 'Go,Python',
        },
        baselineLangs: ['Go', 'C++'],
      }),
    );
    assert.match(errRemoved || '', /不可移除.*C\+\+/);

    // 清空已有基线语言 -> 拦截
    const errCleared = validateExecutionSchemeForm(
      buildValidInput({
        scheme: {
          id: 12,
          name: 'edit_scheme',
          repository_id: 10,
          branchs: 'master',
          languages: '',
        },
        baselineLangs: ['Go'],
      }),
    );
    assert.match(errCleared || '', /不可移除.*Go/);

    // 大小写不同但包含全部基线并新增语言 -> 放行
    assert.equal(
      validateExecutionSchemeForm(
        buildValidInput({
          scheme: {
            id: 12,
            name: 'edit_scheme',
            repository_id: 10,
            branchs: 'master',
            languages: 'go,c++,Rust',
          },
          baselineLangs: ['Go', 'C++'],
        }),
      ),
      null,
    );

    // 历史无语言旧方案（baselineLangs 为空）允许保持空或自由勾选
    assert.equal(
      validateExecutionSchemeForm(
        buildValidInput({
          scheme: {
            id: 15,
            name: 'legacy_scheme',
            repository_id: 10,
            branchs: 'master',
            languages: '',
          },
          baselineLangs: [],
        }),
      ),
      null,
    );
  });

  it('校验构建参数不能包含保留字段与重复参数名', () => {
    const errReserved = validateExecutionSchemeForm(
      buildValidInput({
        customAttrs: [{ key: 'repository', value: 'abc' }],
      }),
    );
    assert.match(errReserved || '', /系统保留字段/);

    const errDup = validateExecutionSchemeForm(
      buildValidInput({
        customAttrs: [
          { key: 'TIMEOUT', value: '100' },
          { key: ' TIMEOUT ', value: '200' },
        ],
      }),
    );
    assert.match(errDup || '', /重复的参数名.*TIMEOUT/);
  });
});

describe('parseBatchPasteAttrs、mergeBatchPasteAttrs 与 formatAttrsForCopy', () => {
  it('解析 KEY=VALUE、KEY: VALUE、仅 KEY 行及 build_type 特殊处理', () => {
    const parsed = parseBatchPasteAttrs(
      [
        'TIMEOUT=300',
        'ENV: production',
        'URL=https://example.com:8080/api',
        'FLAG_ONLY',
        'build_type=SCH, LCH',
        'repository=ignored',
        '   ',
      ].join('\n'),
    );

    assert.deepEqual(parsed.pastedBuildTypes, ['SCH', 'LCH']);
    assert.deepEqual(parsed.attrs, [
      { key: 'TIMEOUT', value: '300' },
      { key: 'ENV', value: 'production' },
      { key: 'URL', value: 'https://example.com:8080/api' },
      { key: 'FLAG_ONLY', value: '' },
    ]);
  });

  it('批量合并时同名覆盖、新键追加，且不覆盖未指定的 buildTypes', () => {
    const merged = mergeBatchPasteAttrs(
      [
        { key: 'TIMEOUT', value: '100' },
        { key: 'KEEP', value: 'yes' },
      ],
      ['SCH'],
      'TIMEOUT=600\nNEW_KEY: val',
    );
    assert.equal(merged.hasBuildTypesOverride, false);
    assert.deepEqual(merged.buildTypes, ['SCH']);
    assert.deepEqual(merged.customAttrs, [
      { key: 'TIMEOUT', value: '600' },
      { key: 'KEEP', value: 'yes' },
      { key: 'NEW_KEY', value: 'val' },
    ]);
  });

  it('格式化复制文本时对非管理员自动脱敏敏感参数', () => {
    const attrs = [
      { key: 'TIMEOUT', value: '300' },
      { key: 'DB_PASSWORD', value: 's3cr3t' },
      { key: 'EMPTY_SECRET', value: '' },
      { key: '  ', value: '  ' },
    ];
    assert.equal(
      formatAttrsForCopy(attrs, true),
      'TIMEOUT=300\nDB_PASSWORD=s3cr3t\nEMPTY_SECRET=',
    );
    assert.equal(
      formatAttrsForCopy(attrs, false),
      'TIMEOUT=300\nDB_PASSWORD=******\nEMPTY_SECRET=',
    );
  });
});

describe('normalizeManualBranches、sortBranchOptions 与 computeFormSnapshot', () => {
  it('支持中英文逗号与换行清理分支字符串', () => {
    assert.equal(
      normalizeManualBranches(' master \n develop，feature/* , , release/1.0 '),
      'master,develop,feature/*,release/1.0',
    );
  });

  it('按 已勾选 -> master/main -> develop -> fea* -> 字典序 排列分支', () => {
    const sorted = sortBranchOptions(
      ['zeta', 'feature/login', 'develop', 'main', 'master', 'bugfix/1'],
      'zeta',
    );
    assert.deepEqual(sorted, ['zeta', 'main', 'master', 'develop', 'feature/login', 'bugfix/1']);
  });

  it('规范化生成表单快照（忽略参数与构建类型顺序及空白差异）', () => {
    const snapA = computeFormSnapshot({
      scheme: {
        name: ' demo ',
        repository_id: 1,
        pipeline_id: 2,
        branchs: 'master',
        languages: 'Go',
      },
      customAttrs: [
        { key: 'B', value: '2' },
        { key: 'A', value: '1' },
      ],
      buildTypes: ['LCH', 'SCH'],
      mrTrigger: true,
      dailyBuild: true,
      dailyBuildTime: '02:00',
      manualBranchText: 'master',
      isManualBranchMode: false,
    });

    const snapB = computeFormSnapshot({
      scheme: {
        name: 'demo',
        repository_id: 1,
        pipeline_id: 2,
        branchs: 'ignored-in-manual',
        languages: 'Go',
      },
      customAttrs: [
        { key: 'A', value: '1' },
        { key: 'B', value: '2' },
        { key: ' ', value: '' },
      ],
      buildTypes: ['SCH', 'LCH'],
      mrTrigger: true,
      dailyBuild: true,
      dailyBuildTime: '02:00',
      manualBranchText: ' master ',
      isManualBranchMode: true,
    });

    assert.equal(snapA, snapB);
    assert.equal(
      computeFormSnapshot({
        scheme: null,
        customAttrs: [],
        buildTypes: [],
        mrTrigger: true,
        dailyBuild: true,
        dailyBuildTime: '',
        manualBranchText: '',
        isManualBranchMode: false,
      }),
      '',
    );
  });
});
