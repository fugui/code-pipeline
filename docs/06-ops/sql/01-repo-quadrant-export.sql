-- R1 第一阶段：代码仓四象限价值打标与候选清单导出（PostgreSQL）
-- 口径说明（SSOT）：
--   1. 架构绑定以 architecture_elements.repo_id 为准（经 repositories 关联，支持 project_id 文本匹配与 URL 规范化路径兜底），禁止仅看 managed_repositories.subsystem_id。
--   2. CI 接入以 execution_schemes 为准（repositories.id = execution_schemes.repository_id）。
--   3. 区分空仓（branch_count = 0 且 last_commit_time IS NULL）与待复采（branch_count > 0 且 last_commit_time IS NULL）。
--   4. 导出字段含：仓库ID、仓库名、被管组路径、部门、Owner、活跃度、最后提交时间、CI状态、CI方案数、架构绑定状态、绑定模块数、标签、四象限结论、建议动作、数据截止时间水印。

WITH branch_cutoff AS (
    SELECT MAX(updated_at) AS data_cutoff_at
    FROM managed_branch_monitors
),
repo_norm AS (
    SELECT
        m.id,
        m.name,
        mg.full_path AS group_path,
        COALESCE(d.name, '未归属部门') AS department_name,
        COALESCE(NULLIF(u.name, ''), NULLIF(u.username, ''), u.email, '未分配') AS owner_name,
        u.email AS owner_email,
        m.branch_count,
        m.stale_unmerged_count,
        m.stale_merged_count,
        m.last_commit_time,
        COALESCE(m.tags, '') AS tags,
        LOWER(REGEXP_REPLACE(REGEXP_REPLACE(REGEXP_REPLACE(COALESCE(m.ssh_url, ''), '^ssh://[^@]+@[^/]+/', ''), '^git@[^:]+:', ''), '\.git$', '')) AS norm_ssh_path,
        LOWER(REGEXP_REPLACE(REGEXP_REPLACE(COALESCE(m.http_url, ''), '^https?://[^/]+/', ''), '\.git$', '')) AS norm_http_path
    FROM managed_repositories m
    LEFT JOIN managed_groups mg ON mg.id = m.managed_group_id
    LEFT JOIN departments d ON d.id = m.department_id
    LEFT JOIN users u ON u.id = m.owner_id
    WHERE m.is_archived = FALSE
      AND m.is_hidden = FALSE
),
bench_norm AS (
    SELECT
        r.id AS bench_repo_id,
        TRIM(COALESCE(r.project_id, '')) AS project_id,
        LOWER(REGEXP_REPLACE(REGEXP_REPLACE(REGEXP_REPLACE(COALESCE(r.url, ''), '^ssh://[^@]+@[^/]+/', ''), '^git@[^:]+:', ''), '\.git$', '')) AS norm_url,
        LOWER(REGEXP_REPLACE(REGEXP_REPLACE(COALESCE(r.http_url, ''), '^https?://[^/]+/', ''), '\.git$', '')) AS norm_http_url
    FROM repositories r
),
repo_bench_match AS (
    SELECT DISTINCT ON (rn.id)
        rn.id AS managed_repo_id,
        bn.bench_repo_id
    FROM repo_norm rn
    LEFT JOIN bench_norm bn
      ON bn.project_id = CAST(rn.id AS TEXT)
      OR (rn.norm_ssh_path <> '' AND bn.norm_url = rn.norm_ssh_path)
      OR (rn.norm_http_path <> '' AND bn.norm_http_url = rn.norm_http_path)
      OR (rn.norm_ssh_path <> '' AND bn.norm_http_url = rn.norm_ssh_path)
      OR (rn.norm_http_path <> '' AND bn.norm_url = rn.norm_http_path)
    ORDER BY rn.id,
      CASE WHEN bn.project_id = CAST(rn.id AS TEXT) THEN 0 ELSE 1 END,
      bn.bench_repo_id
),
ci_stats AS (
    SELECT repository_id, COUNT(*) AS scheme_count
    FROM execution_schemes
    GROUP BY repository_id
),
arch_stats AS (
    SELECT repo_id, COUNT(*) AS module_count
    FROM architecture_elements
    WHERE repo_id IS NOT NULL AND repo_id > 0
    GROUP BY repo_id
),
evaluated AS (
    SELECT
        rn.id,
        rn.name,
        rn.group_path,
        rn.department_name,
        rn.owner_name,
        rn.owner_email,
        rn.branch_count,
        rn.stale_unmerged_count,
        rn.stale_merged_count,
        rn.last_commit_time,
        rn.tags,
        COALESCE(cs.scheme_count, 0) AS ci_scheme_count,
        (COALESCE(cs.scheme_count, 0) > 0) AS ci_connected,
        COALESCE(ar.module_count, 0) AS arch_module_count,
        (COALESCE(ar.module_count, 0) > 0) AS arch_bound,
        (
            rn.tags ~* '(^|[,\s"，\[])(tool|verify|validation|demo|sandbox|工具仓|验证仓)($|[,\s"，\]])'
        ) AS is_exempt_tag,
        CASE
            WHEN rn.last_commit_time IS NULL AND rn.branch_count = 0 THEN 'empty'
            WHEN rn.last_commit_time IS NULL AND rn.branch_count > 0 THEN 'unknown'
            WHEN rn.last_commit_time >= NOW() - INTERVAL '90 days' THEN 'active'
            WHEN rn.last_commit_time >= NOW() - INTERVAL '365 days' THEN 'semi_active'
            ELSE 'dormant'
        END AS activity_tier
    FROM repo_norm rn
    LEFT JOIN repo_bench_match rbm ON rbm.managed_repo_id = rn.id
    LEFT JOIN ci_stats cs ON cs.repository_id = rbm.bench_repo_id
    LEFT JOIN arch_stats ar ON ar.repo_id = rbm.bench_repo_id
)
SELECT
    e.id AS repo_id,
    e.name AS repo_name,
    e.group_path,
    e.department_name,
    e.owner_name,
    e.owner_email,
    e.activity_tier,
    e.last_commit_time,
    e.ci_connected,
    e.ci_scheme_count,
    e.arch_bound,
    e.arch_module_count,
    e.tags,
    CASE
        WHEN e.is_exempt_tag THEN 'exempt'
        WHEN e.activity_tier = 'unknown' THEN 'pending_refresh'
        WHEN e.arch_bound AND (e.activity_tier IN ('active', 'semi_active') OR e.ci_connected) THEN 'retain'
        WHEN e.arch_bound AND e.activity_tier IN ('dormant', 'empty') AND NOT e.ci_connected THEN 'archive_candidate'
        WHEN NOT e.arch_bound AND (e.activity_tier IN ('active', 'semi_active') OR e.ci_connected) THEN 'bind_required'
        ELSE 'archive_candidate'
    END AS quadrant,
    CASE
        WHEN e.is_exempt_tag THEN '豁免打标：保留工具/验证仓，维持基础安全基线'
        WHEN e.activity_tier = 'unknown' THEN '待复采：等待 R0 每日巡检刷新提交时间后再裁决'
        WHEN e.arch_bound AND (e.activity_tier IN ('active', 'semi_active') OR e.ci_connected) THEN '保留：纳入常态化合规与僵尸分支清理'
        WHEN e.arch_bound AND e.activity_tier IN ('dormant', 'empty') AND NOT e.ci_connected THEN '归档候选：建议核实后发起 R2 归档审批'
        WHEN NOT e.arch_bound AND (e.activity_tier IN ('active', 'semi_active') OR e.ci_connected) THEN '补绑架构：请发起 arch_bind 审批绑定架构模块'
        ELSE '归档候选：无主沉睡仓，建议发起 R2 归档审批'
    END AS suggested_action,
    NOW() AS generated_at,
    bc.data_cutoff_at
FROM evaluated e
CROSS JOIN branch_cutoff bc
ORDER BY quadrant, e.department_name, e.group_path, e.name;
