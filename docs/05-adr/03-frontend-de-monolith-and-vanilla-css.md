# ADR-03：前端巨石组件拆解、路由规范化与 100% Vanilla CSS 治理策略

- **状态**：已采纳 (Accepted)
- **日期**：2026-12-02
- **关联文档**：[03-frontend-architecture-and-css.md](../02-design/03-frontend-architecture-and-css.md) · [AGENTS.md](../../../AGENTS.md)

---

## 1. 背景

前端工程（约 17,110 行）存在严重的“堆砌式演化”问题：
1. **超巨型组件失控**：`ManagedRepos.tsx` 高达 3,925 行且含 82 个 `useState`；`ExecutionSchemeModal.tsx` 2,249 行；另有 4 个文件超过 800 行；`App.tsx` 913 行手写 `location.pathname` 分支并透传 24 个状态。
2. **门禁与运行隐患**：`App.tsx` 未引入 `./index.css`（微前端加载 `./App` 时破坏 CSS `@layer` 基准顺序）；`index.css` 存在外网 Google Fonts 引用与 CSS 变量自引用 Bug；`ExecutionSchemeModal.tsx` 存在 6 处 `check-overlay-guard.mjs` 违规和裸 `className="btn"`；`package.json` 缺少 `eslint` 实体依赖。
3. **海量样式与编码债**：全仓存在 1,620 处内联 `style={{}}`、317 处硬编码色值、89 处散落 `fetch()`、47 处 `any`、44 处 JS 模拟 hover、32 处原生 `alert/confirm`。

---

## 2. 决策

1. **分三步推进前端治理（M4 -> M5 -> M6）**：
   - **M4（底座与门禁）**：先修 `App.tsx` 首行引入 `./index.css` 与 `index.css` 缺陷；清零 `check-overlay-guard.mjs` 违规、裸 `btn`、`any`、`alert/confirm` 与散落 `fetch()`（统一至 `src/api/`）；将 `App.tsx` 改为声明式 React Router `<Routes>`；统一分页默认 `25`。
   - **M5（去巨石化）**：将 6 个 800 行以上文件按“主容器 + 子组件 + 领域 Hook + 同级 CSS”拆细，拆分同时迁移其自身内联样式。
   - **M6（100% Vanilla CSS 清零）**：将其余中小型页面所有静态内联 `style`、硬编码十六进制色值与 JS hover 全部等价迁入 Vanilla CSS + `@code/common` 双模语义 Token（仅白名单保留运行时动态计算样式如树缩进像素、百分比宽度）。
2. **视觉与交互零改版铁律**：
   - 迁移样式时严格做属性等价映射（例如把 `style={{ display: 'flex', gap: 8, color: '#94a3b8' }}` 等价映射为对应 `.css` 规则与 `var(--color-text-muted)`），不得改变布局结构、间距比例、交互逻辑或按钮文案。
   - 严禁引入 Tailwind/CSS-in-JS，遵循工作区 Vanilla CSS + 扁平 BEM 规范，严禁生成 `package-lock.json`。

---

## 3. 备选方案与权衡

| 方案 | 优点 | 缺点 | 结论 |
| :--- | :--- | :--- | :--- |
| **A. 只拆组件与 API 层，保留 1,620 处内联 `style` 与 317 处色值** | 短期工期短 | 违背工作区 `AGENTS.md` 双模主题与样式复用红线；暗/亮模式切换错色问题持续存在 | 放弃 |
| **B. 先底座(M4) -> 再拆巨石(M5) -> 再全量 CSS 清零(M6)** | 风险可控，每阶段均可独立运行 `tsc + eslint + overlay-guard + build` 验证且视觉等价 | M5/M6 样式搬运工作量较大，需按逐文件清单耐心核对 | **采纳** |
