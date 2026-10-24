# 测试盘点与精简（2026-10-24）

本次检查覆盖仓库测试文件清单、执行入口，以及源码断言、小型展示测试和部分同名跨运行时测试。不是逐条审阅全部用例；删除仅限已核对的低价值断言。

## 测试种类

修改前按文件后缀统计，排除依赖目录；文件数不等于用例数，Electron 启动器和浏览器 fixture 可能组成同一套测试。

| 形式                    | 文件数 | 内容与处理原则                                                                                     |
| ----------------------- | -----: | -------------------------------------------------------------------------------------------------- |
| `*.test.ts/tsx`         |    336 | Bun 执行。包含纯函数、Schema、状态机、mock 服务、文件系统操作和 React 静态渲染，并非全部是单元测试 |
| `*.node-test.ts/mjs`    |     19 | Node 执行。包含 SQLite、Git、SSH、PTY 和进程集成；保留运行时边界                                   |
| `*.browser-test.ts/tsx` |     45 | 浏览器内真实 DOM、事件、布局和 React 生命周期；独立运行                                            |
| `*.electron.cjs`        |     36 | Electron 原生测试及浏览器 fixture 启动器；独立运行                                                 |
| `*.integration.ts`      |      2 | SSH 远程 Workspace、Linux 电源管理专项集成；依赖指定环境                                           |

常规测试分布：Desktop 206、Runtime 115、Core 10、Contracts 5。

`bun run test` 包含 UI token 检查、Bun 测试、Node 测试，以及单独打包运行的 Chat 队列和分支测试。它不自动执行上述浏览器、Electron 和专项集成测试。`scripts/test-*` 中还有手动验证入口，不计入上表。

## 本次删除

共删除 15 个用例，另移除启动顺序测试中的 logo 和动画字符串断言。

| 文件                               | 删除内容           | 原因                                                               |
| ---------------------------------- | ------------------ | ------------------------------------------------------------------ |
| `scrollbar-state.test.ts`          | 2 个用例；删除文件 | 重复固定尺寸及 CSS/源码字符串，不能验证滚动行为                    |
| `settings-navigation.test.ts`      | 1 个用例；删除文件 | 原样复制导航配置，不验证导航能否工作                               |
| `pointer-cursor-state.test.ts`     | 1 个用例           | CSS 选择器存在不等于鼠标行为正确；保留偏好读取和应用               |
| `chat-markdown-code-block.test.ts` | 1 个用例           | 锁定 Tailwind 字符串；保留解析与实际静态渲染分支                   |
| `terminal-theme.test.ts`           | 3 个用例           | 固定选区比例、滚动条外观和 class；保留颜色兼容、转换和执行身份     |
| `workspace-tab-surfaces.test.ts`   | 3 个用例           | 锁定 JSX、布局 class、空状态文案与按钮实现；保留几何和挂载策略     |
| `startup-shell.test.ts`            | 1 个用例           | CSS 文本结构检查；保留启动脚本实际执行、损坏快照和加载顺序         |
| `provider-presentation.test.ts`    | 1 个用例           | 重复 Provider 名称映射；保留标题优先级和 fallback                  |
| `badged-icon.test.tsx`             | 2 个用例           | 静态 HTML 的 mask/class 不证明图标视觉正确；保留 SSH 状态 fallback |

## 本次合并

行为断言原样保留，不把文件减少误报为覆盖减少：

- `provider-model-description.test.ts` → `provider-presentation.test.ts`。
- `power-settings-search.test.ts` → `settings-search.test.ts`。
- `theme-provider.test.ts` → `color-theme-state.test.ts`。

常规测试文件从 336 减为 331。未修改产品代码。

## 应保留的覆盖与后续边界

- 保留持久化/迁移、损坏数据恢复、并发队列、取消与过期事件、权限和路径校验、Provider 协议、跨平台命令行为。
- 不按文件长度删测试：Windows 路径、日期区间、分页 cursor 去重等很短，但有独立失败模式。
- 不机械合并同名 Bun/Node 测试。例如 Agent 标题的解析与 SQLite WAL 读取不同；SSH 脚本与完整授权管理流程也不同。
- 不把 SSR 与浏览器测试一概视为重复。前者可快速覆盖内容分支，后者才能验证实际点击、焦点、尺寸和挂载；只删除相同输入、相同结果且没有额外集成价值的重复场景。
- 暂留 Workspace surface 根节点作用域的源码检查：涉及 detached window 隔离，现有首次挂载 fixture 不能完整替代它。后续修改该功能时应转为多根节点行为验证，而不是声称源码检查已证明隔离。
- 只合并运行协议相同的 Electron DOM 启动器；不同 Vite 地址、原生窗口要求或性能测量条件的测试保持独立。
- 小型样式、文案和静态映射修改默认复用现有检查；新增测试必须对应可说明的风险。规则已写入根 `AGENTS.md`。

## 发现的过时预期

全量基线中 `project-hosts.node-test.ts` 的远程脚本转发用例失败：存储会将省略的 `workingDirectory` 规范化为 `.`，旧预期未包含该字段。本次只更新预期，保留整个对象的严格比较。

## 验证结果

- `bun run test`：通过。Bun 2454 通过、35 跳过；Node 215、Chat 队列 55、Chat 分支 90 全部通过；UI token 检查通过。
- `bun run typecheck`：全部 workspace 通过。
- `git diff --check`：通过。
- 未执行独立浏览器、Electron、SSH Workspace 和 Linux 电源集成测试；本次不宣称视觉或原生交互已验证。

## 后续 UI 测试精简

- 将 Chat 滚动、Workspace 保留、工具布局和 favicon 的 4 个启动器合并为 `browser-fixture.electron.cjs`，原有浏览器行为断言不变。
- 使用 `bun run test:ui <fixture>` 按需运行单项，默认隐藏窗口；不提供自动全跑，不接入默认 `test`。可见检查需显式设置 `HEARTH_RUN_WINDOW_TESTS=1`。
- 原生焦点、拖动、Spaces 和性能测试独立保留；日常小改动不运行 UI 自动化。运行说明见 `apps/desktop/test/README.md`。
- 启动器通过 12 项一次性 Node VM 检查，覆盖参数、隐藏/可见选项、PASS/FAIL、超时、关闭、进程崩溃、加载失败、截图及清理；未新增永久测试文件。语法、格式和 diff 检查通过。
- 此轮没有启动 Electron，也没有重复运行全量测试；隐藏窗口中的真实 DOM 执行仍未验证。

## 运行入口进一步精简

- 22 个可见窗口入口统一调用 `scripts/require-window-tests.cjs`，包括 Terminal 启动器和 Diff fixtures。没有 `HEARTH_RUN_WINDOW_TESTS=1` 时，在构建、创建临时文件或加载 Electron 之前输出 `SKIPPED` 并退出；跳过不算验证通过。
- detached-tabs 的特殊交互改为 7 个具名场景，保留 Chat 编辑后再次分离再撤销的顺序。`test:tabs:ui` 不再运行多余重复循环；`test:tabs:stress` 执行关键场景并额外运行 40 次身份保留和返回循环。后续跨 Workspace 移动、关闭和 PTY 检查保留。
- 两个相同的 Chat Node 启动脚本合并为 `scripts/test-bundled-node.cjs`；保留 queue/branching 独立命令及默认全量测试中的执行。
- 流式展示入口更名为 `chat-streaming.manual.electron.cjs`，页面代码更名为 `chat-streaming.demo.tsx`，通过 `demo:chat-streaming` 启动，明确没有自动 PASS/FAIL。
- 实际执行了 22 个入口的未授权开关路径，全部安全跳过；一次性检查确认具名场景和压力模式分别调度 7/47 次，以及共用 Node 启动器的失败退出与清理。未新增永久测试文件。
- 共用启动器实际运行 queue 55 项、branching 90 项，全部通过；workspace typecheck、修改脚本语法、格式和 diff 检查通过。未运行真实窗口交互或压力测试，也未重复运行整个测试集。
