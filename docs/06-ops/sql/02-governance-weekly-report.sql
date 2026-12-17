-- R6 第一阶段：代码仓治理部门周报 SQL（PostgreSQL）
-- 输出部门维度四项核心指标：架构绑定率、僵尸分支占比、合规平均分、B 级以上占比，并附 7 天周环比变化。

WITH repo_norm AS (
    SELECT
        m.id,
        COALESCE(m.department_id, 0) AS department_id,
        COALESCE(d.name, '未归属部门') AS department_name,
        m.branch_count,
        m.stale_unmerged_count,
        m.stale_merged_count,
        LOWER(REGEXP_REPLACE(REGEXP_REPLACE(REGEXP_REPLACE(COALESCE(m.ssh_url, ''), '^ssh://[^@]+@[^/]+/', ''), '^git@[^:]+:', ''), '\.git$', '')) AS norm_ssh_path,
        LOWER(REGEXP_REPLACE(REGEXP_REPLACE(COALESCE(m.http_url, ''), '^https?://[^/]+/', ''), '\.git$', '')) AS norm_http_path
    FROM managed_repositories m
    LEFT JOIN departments d ON d.id = m.department_id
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
    ORDER BY rn.id,
      CASE WHEN bn.project_id = CAST(rn.id AS TEXT) THEN 0 ELSE 1 END,
      bn.bench_repo_id
),
arch_bound_repos AS (
    SELECT DISTINCT repo_id
    FROM architecture_elements
    WHERE repo_id IS NOT NULL AND repo_id > 0
),
latest_reports AS (
    SELECT managed_repository_id, score, grade
    FROM repo_compliance_reports
    WHERE is_latest = TRUE
),
dept_current AS (
    SELECT
        rn.department_id,
        MAX(rn.department_name) AS department_name,
        COUNT(*) AS total_repos,
        COUNT(*) FILTER (WHERE abr.repo_id IS NOT NULL) AS arch_bound_repos,
        COALESCE(SUM(rn.branch_count), 0) AS total_branches,
        COALESCE(SUM(rn.stale_unmerged_count + rn.stale_merged_count), 0) AS stale_branches,
        COUNT(lr.managed_repository_id) AS report_count,
        COALESCE(AVG(lr.score), 0) AS avg_score,
        COUNT(*) FILTER (WHERE lr.grade IN ('A', 'B')) AS ab_count
    FROM repo_norm rn
    LEFT JOIN repo_bench_match rbm ON rbm.managed_repo_id = rn.id
    LEFT JOIN arch_bound_repos abr ON abr.repo_id = rbm.bench_repo_id
    LEFT JOIN latest_reports lr ON lr.managed_repository_id = rn.id
    GROUP BY rn.department_id
),
prev_week_snap AS (
    SELECT DISTINCT ON (scope_id)
        scope_id AS department_id,
        snapshot_date,
        CASE WHEN total_repos > 0 THEN arch_bound_repos * 100.0 / total_repos ELSE 0 END AS prev_arch_bind_rate,
        CASE WHEN total_branches > 0 THEN (stale_unmerged_branches + stale_merged_branches) * 100.0 / total_branches ELSE 0 END AS prev_stale_rate,
        compliance_avg_score AS prev_avg_score,
        CASE WHEN compliance_report_count > 0 THEN compliance_ab_count * 100.0 / compliance_report_count ELSE 0 END AS prev_ab_rate
    FROM pipeline_governance_daily_snapshots
    WHERE scope_type = 'department'
      AND snapshot_date <= TO_CHAR(CURRENT_DATE - INTERVAL '7 days', 'YYYY-MM-DD')
    ORDER BY scope_id, snapshot_date DESC
)
SELECT
    dc.department_id,
    dc.department_name,
    dc.total_repos,
    ROUND(CASE WHEN dc.total_repos > 0 THEN dc.arch_bound_repos * 100.0 / dc.total_repos ELSE 0 END, 2) AS arch_bind_rate_pct,
    ROUND(CASE WHEN dc.total_branches > 0 THEN dc.stale_branches * 100.0 / dc.total_branches ELSE 0 END, 2) AS stale_branch_rate_pct,
    ROUND(dc.avg_score, 2) AS compliance_avg_score,
    ROUND(CASE WHEN dc.report_count > 0 THEN dc.ab_count * 100.0 / dc.report_count ELSE 0 END, 2) AS grade_ab_rate_pct,
    ROUND((CASE WHEN dc.total_repos > 0 THEN dc.arch_bound_repos * 100.0 / dc.total_repos ELSE 0 END) - p.prev_arch_bind_rate, 2) AS arch_bind_rate_delta_pct,
    ROUND((CASE WHEN dc.total_branches > 0 THEN dc.stale_branches * 100.0 / dc.total_branches ELSE 0 END) - p.prev_stale_rate, 2) AS stale_rate_delta_pct,
    ROUND(dc.avg_score - p.prev_avg_score, 2) AS compliance_avg_score_delta,
    ROUND((CASE WHEN dc.report_count > 0 THEN dc.ab_count * 100.0 / dc.report_count ELSE 0 END) - p.prev_ab_rate, 2) AS grade_ab_rate_delta_pct,
    p.snapshot_date AS baseline_snapshot_date
FROM dept_current dc
LEFT JOIN prev_week_snap p ON p.department_id = dc.department_id
ORDER BY dc.total_repos DESC, dc.department_name;
