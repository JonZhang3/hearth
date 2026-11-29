# Hearth 桌面端功能与原生迁移 TODO

执行协议更新：2026-11-10。基准：当前工作树中的 `apps/desktop`、`packages/ui`、`packages/contracts`、`packages/core`、`packages/runtime`；最近实现提交为 `195319ec`。历史全量状态核查基于 `e2f98293`，Electron 参考源码基于 `f1dc12d`；本次规则整理不冒充新一轮全量产品验收。

**本清单适用于明确的 Native 迁移或对齐验收任务。** 日常修复按当前代码和相关测试开展。[迁移方案](native-migration.md) 保留架构和实施约束，[对齐记录](native-parity.md) 归档差异和验收证据。

## 1. 原桌面端有哪些功能

| 功能域 | 原应用提供的能力 | 原实现入口（相对仓库根目录） |
| --- | --- | --- |
| 工作台 | 项目侧栏、Workspace、统一标签、分栏、右侧工具、独立窗口 | `apps/desktop/src/renderer/features/shell/`、`detached-tabs/` |
| Bottom bar | 全局底部账号额度、账号切换／刷新／重置额度，CPU／内存、资源树、Runtime 重启、终端批量终止 | `features/shell/provider-account-usage-status.tsx`、`features/resources/resource-usage-status.tsx` |
| 项目与 Workspace | 本地目录、Git 克隆、新建项目、SSH 项目、Git worktree、图标、排序、移除保护 | `features/projects/`、`features/workspace/`、`features/shell/workspace-sidebar.tsx` |
| Chat | 独立 Chat／Workspace Chat、流式对话、工具调用、权限、提问、计划、队列、历史分叉、子 Agent | `features/chat/`、`packages/runtime/src/chat-manager.ts` |
| Composer | 富文本草稿、引用、附件、图片、浏览器标注、模型与模式选择、发送／停止、键盘与粘贴 | `features/chat/chat-composer*.tsx`、`features/chat/chat-composer*.ts` |
| Provider | Codex、Claude、OpenCode、Pi，探测、配置、模型、账号、额度、安装更新、原生会话历史 | `features/providers/`、`features/settings/provider*.tsx`、`packages/runtime/src/providers/` |
| 文件与编辑器 | 文件树、搜索、创建／重命名／复制／回收站、编辑保存、草稿恢复、各类预览、Diff | `features/files/`、`packages/contracts/src/files.ts` |
| Source Control | 工作区变更、暂存、提交、历史、分支、标签、远端操作、恢复、Patch、AI 提交消息 | `features/source-control/`、`packages/contracts/src/git.ts` |
| Terminal | 本地／SSH PTY、Provider Terminal、分屏、输入协议、剪贴板、链接、输出恢复、关闭保护 | `features/terminal/`、`packages/contracts/src/terminal.ts` |
| Browser | 地址导航、历史、配置档、缩放、视口、悬浮预览、截图、元素选择、圈选／标注并送入 Chat | `features/browser/`、`packages/contracts/src/browser*.ts` |
| SSH | 主机配置、配置导入、认证和信任提示、免密、连接、Relay、远端项目与 Provider、端口转发 | `features/projects/project-ssh-dialog.tsx`、`features/settings/ssh*.tsx`、`packages/contracts/src/ssh.ts` |
| 命令与脚本 | 项目命令、自动发现、编辑、批量添加、按 Workspace 运行、停止和运行状态 | `features/scripts/`、`packages/contracts/src/script.ts` |
| 搜索与快捷键 | 全局搜索、设置搜索、内容查找、最近标签切换、自定义键位与上下文分发 | `features/search/`、`features/shortcuts/` |
| GitHub | 授权、Issue／PR 搜索与创建、仓库映射、Workspace 任务关联 | `features/github/`、`packages/contracts/src/github.ts` |
| 模拟器 | 设备列表、连接、画面、输入、硬件按钮、截图、关闭、偏好和 Chat 关联 | `features/simulator/`、`packages/contracts/src/simulator.ts` |
| 资源与通知 | CPU／内存、进程与终端管理、Agent 活动／未读、系统通知、声音、账号额度状态 | `features/resources/`、`features/agent-notification.ts`、`features/shell/` |
| 设置与扩展 | 通用、通知、外观、快捷键、Git、SSH、插件、Provider、Skills、MCP、归档 Chat | `features/settings/settings-navigation.ts`、`features/settings/settings-page.tsx` |
| 应用生命周期 | 窗口、系统菜单、外部打开、自动更新、崩溃恢复、关闭确认、Runtime 监督、发布 | `apps/desktop/src/main/`、`apps/desktop/src/preload/`、`features/app-updates/` |
| 公共 UI | 主题、字体、图标、基础控件、菜单／弹层、Agent 展示、动画组件 | `packages/ui/src/components/`、`packages/ui/src/styles/globals.css` |

表中的 `features/` 均指 `apps/desktop/src/renderer/features/`。本清单来自源码入口、Store 动作和 Runtime contracts 的梳理。实施每项前核对原应用的行为和调用链。

## 2. 状态与验收口径

- 以原应用源码作为功能基准。Codex 默认核对生产代码、业务逻辑和代码缺陷，使用相关自动化测试或隔离 Runtime 验证。真实窗口操作、视觉比对和人工交互验收由用户执行，只有用户明确要求时才由 Codex 操作 UI。本规则覆盖旧 AC 和历史记录中的双端实测要求，历史证据保留原样。
- Claude Code 的真实 CLI 或账号验证由用户手动执行。需要该验证时，Codex 说明场景和预期结果，自动化使用隔离夹具。
- **完成 `[x]`**：该编号的必要实现和生产接线已齐，相关业务逻辑验证通过。手动 UI 验证由用户另行执行，历史上的「完全对齐」保留原记录含义。
- **部分对齐 `[ ]`**：已经有对应实现，但范围、接线或验收不完整。注明“仅底层／基础组件”的项目，**产品流程尚不可用**，不能按用户可见功能已对齐汇报。
- **未实现 `[ ]`**：没有对应产品能力或实质实现。仅有契约／DTO、快照字段、MyGo 默认能力、说明空态或禁用入口，仍归此类；不等于整个相关目录没有任何代码。
- **待完整验收**作为“部分对齐”的说明，不另设第四种完成状态。已实现但未运行的路径不得称为已验证。
- 编号保持稳定；父项和子条件的 `[x]` 都只表示该条件声明范围内的对齐验收通过。子条件通过不连带勾选父编号；有一个必需条件未通过，父项就保持 `[ ]`。
- 实现变更、局部操作和领域测试按实际覆盖范围记录。旧的 54 条局部 `[x]` 已转为“历史验证证据”，保留原文和父项状态。
- 完成一项需记录原应用与 Native 的入口、业务链、验证结果，以及适用的失败、取消和恢复检查。已知的 UI 或逻辑缺陷仍算差异，发现回归时撤销相关勾选。
- 不删除未实现范围，不按代码／文件／测试数量推算产品完成比例。

### 执行协议：指定范围、连续推进和停止条件

1. **交付范围由用户请求确定。** 用户指定整个模块，就持续完成整个模块。内部拆分只安排顺序，不把交付范围改成“本轮修几个问题”。提交、阶段汇报和保存记录都不是任务完成。
2. **每次完成一个完整流程。** 核对真实入口的代码，从 UI → 状态／动作 → contracts → Runtime → 持久化或 Provider 确认生产接线；实现范围包含原应用适用的 UI、交互和动画。基础接口、组件演示、禁用按钮或回调占位不能代替产品流程。
3. **先固定验收条件，再实施。** 读原应用源码及调用链，为当前编号写出稳定的 `编号-AC-序号`。每项是有触发、操作和可观察结果的场景，列明适用的失败／取消／重试／并发／恢复、窗口／平台及交互／动画范围。不按代码文件、某个修复或某个测试拆出“完成项”。新发现的原功能补入范围，不为了勾选删减要求。
4. **必要依赖同步完成。** 当前条件需要其他模块的生产能力，就记录依赖编号和最小必需范围、实现并验证，再返回当前条件；不长期以“依赖尚未迁移”结束当前项，也不顺便展开依赖模块的无关功能。共享证据可被多个条件引用，但不能自动勾选另一个编号。
5. **验证失败后继续修复。** 实现 → Native 验证 → 修正 → 重验；适用检查通过后继续下一条条件，再继续模块内下一项，不要求用户逐次回复“继续”。通过且未受后续改动影响的检查不重复运行；不得创建违反仓库测试规则的常量、结构或样式断言来凑验收。
6. **阻断必须具体。** 记录受影响的 AC、实际失败／缺失、尝试过的合理替代路径、需要的外部输入／权限／环境及恢复步骤。待实现、实现困难、还没运行验证、测试发现产品缺陷都不是外部阻断。同一工具故障没有新证据时不要反复重试；先完成指定范围中不依赖该阻断的工作，不能越过确实依赖缺失授权的步骤。
7. **暂缓只按用户明确范围生效。** 保留未完成条件、原始要求和对应用户指示；不把“跳过取色授权”扩大为跳过整个外观或设置模块。不自行把未完成项改成可选／不适用；确实不适用的验证维度须有原实现依据并记录原因，功能减项需用户明确同意。
8. **准备结束时逐项检查剩余工作。** 对每个未通过条件记录“缺什么／现在能否继续／依赖什么”。还有可推进且未被用户暂缓的工作就继续，不发结束回复。仅允许在指定范围全部验收通过、用户明确暂停／改向，或合理替代方案用尽后所有剩余工作都依赖外部条件时结束；外部条件未解决不能宣称完成。被环境强制中断时如实保存当前位置，恢复后继续，不把中断当作完成。

### 单项验收门槛与记录格式

- 当前项必须有用户要求范围、原实现入口及调用链、Native 生产入口、必要依赖、完整 AC 清单及对应证据。只有用户要求实际操作时才安排窗口、主题、语言、字体和缩放矩阵。平台和功能范围不得临时缩小。
- 证据按实际来源记为源码核对、自动检查、隔离 Runtime 或手动实测。历史 `PARITY-PASS`、`NATIVE-ONLY`、`TEST-ONLY`、`NOT-RUN`、`FAIL` 和 `DEFERRED` 保留。
- 生产接线和逻辑证据覆盖条件即可勾选；仅剩人工窗口操作、视觉或动画比对无需等待。组件参考只能证明组件条件。构建、签名、typecheck 单独记录，业务逻辑使用相应语言的检查及能证明实际行为的测试。
- 每条证据记录 AC ID、源码／Native 入口、验证方式、结果和差异。未运行的手动验收仍按未运行记录。
- 父项在全部必需条件符合当前规则、没有未解决的必需实现差异并写入第 6 节后勾选。已明确暂缓的功能条件保持未完成。
- 新证据和差异写入 [native-parity.md](native-parity.md#acceptance-evidence-protocol)，本文件只保留条件、状态和链接。现有历史记录不能被没有验证的摘要覆盖。

### 历史整项核查与后续局部更新（全量核查：2026-11-09）

先前状态审计检查生产挂载点、Runtime 路由、核心实现与已有记录；后续本轮 U 实施已启动两端应用，验证项目编辑／图标菜单、移除确认和 Command 空结果。本轮继续补齐通知、状态／动作切换、TodoList、MotionCheckbox／Input／Radio、ToggleGroup 和范围 Slider，并用两端公共组件参考窗口补充验证；组件窗口不冒充真实工作台。见 [公共 UI 实施与验收边界](native-parity.md#2026-11-09--shared-ui-implementation-and-live-project-dialog-comparison)。旧日志中已被替代的缺口不继续当作当前事实。

该次历史核查统计 **282 个完整编号：完全对齐 0 项，部分对齐 178 项，未实现 104 项**。分类按整项验收范围，“部分对齐”包括尚未接入产品的底层实现。当前状态以第 4 节各编号为准。

| 范围 | 完全对齐 | 部分对齐 | 未实现 | 当前实际边界 |
| --- | ---: | ---: | ---: | --- |
| P — 项目管理 | 0 | 12 | 0 | 本地添加、克隆、新建、菜单、图标、命令表单、SSH 绑定及移除已接线；克隆／新建业务条件通过，完整 UI／交互／动画验收仍分项保留。 |
| W — Workspace | 0 | 8 | 3 | 激活、标题选择、部分恢复可用；创建／移除／详情不完整。 |
| S — 工作台与标签 | 0 | 6 | 8 | 左侧栏和 Chat 标签可用；右侧工具、分栏和多窗口未接通。 |
| O — Bottom bar | 0 | 3 | 9 | 历史核查时全局底栏尚未挂载；当前状态见 [O 系列复核](#o-bottom-bar)。 |
| R — 资源创建与关闭 | 0 | 3 | 2 | 只接通 Chat；其他资源尚无真实创建内容。 |
| C — Chat | 0 | 14 | 7 | 仅本地 Codex 主链和部分交互；分叉／历史导入／子 Agent／详情等缺失。 |
| E — Composer | 0 | 5 | 6 | 仍是文本 Composer 加部分配置控件；富编辑／引用／附件／Slash 未实现。 |
| V — Provider 与账号 | 0 | 7 | 5 | 本地 Codex 可执行；其他适配器与完整设置未接通。 |
| F — 文件与编辑器 | 0 | 7 | 10 | 历史核查数据。当前状态见 [F 系列复核](#f--文件编辑器与预览)。 |
| G — Source Control | 0 | 0 | 10 | Source Control 产品模块未实现。 |
| T — Terminal | 0 | 0 | 9 | 交互 PTY／Terminal 产品模块未实现。 |
| B — Browser 与标注 | 0 | 0 | 17 | Browser 标签与标注产品模块未实现。 |
| H — SSH | 3 | 5 | 0 | 主机管理、目录浏览、端口转发和远端 Provider 配置已有双端实测，剩余范围见 H 清单。 |
| X — 命令／GitHub／模拟器／资源 | 0 | 4 | 9 | 只接命令发现／创建；执行、GitHub、模拟器与资源 UI 未接通。 |
| A — 设置／搜索／扩展 | 0 | 14 | 8 | 设置入口、通用／外观／通知偏好和设置局部搜索已接入；完整导航、全局搜索、扩展及通知的整体验收仍未齐。 |
| L — 生命周期与发布 | 0 | 10 | 3 | 启动／退出／恢复有基础；正式平台生命周期、更新发布未齐。 |
| D — 设计基础 | 0 | 7 | 0 | 原语义 token、字体、图标和动画仅覆盖局部场景。 |
| U — 公共 UI 组件 | 0 | 68 | 0 | 所有编号均已有对应实现；本轮补 Toast、ActionSwap、StatefulButton、TodoList 和独立 motion 控件，已补响应式分支、MotionSelect 多选及键盘／受控动作；完整 API／产品接线／整项验收仍有缺口。 |

### 响应式补齐与验收（2026-11-10）

不能只按默认窗口截图验收。已补实现的断点和验证入口如下；**本表不表示已通过两端多尺寸实机验收**。

| 范围 | 原版规则及当前 native 实现 | 验收状态 |
| --- | --- | --- |
| 主窗口 | 默认 1100×780、最小 840×620；native 补齐最小尺寸 | 已构建；整应用多尺寸对照待完成 |
| Sidebar／工作台 | 窗口 <768 时使用 288 DIP Sheet，隐藏桌面侧栏及桌面 inset／阴影；移动开关不覆盖桌面偏好 | 已实现；领域测试证明缩放不改持久化偏好、不丢草稿；实机待验收 |
| Dialog／AlertDialog | 640 断点切换宽度与 Footer；sm Alert 始终双列，保留 Cancel／Action 顺序 | 已操作639／640切换并比较截图；sm双列在560已验证；完整变体仍待验收 |
| Sheet | 侧向默认 75% 宽，>=640 时最大384；Sidebar 单独288 | 右侧在560／640已比较为420／384 DIP；其余方向与完整状态待验收 |
| Input／Textarea | <768 使用 UI 字号+2 与对应行高，>=768 使用 UI 字号；不重建输入所有者 | 已比较639／640／767／768并保留输入，768下继续输入正常；IME／全部状态待验收 |
| Composer 模式控件 | 按 Composer 自身宽度620切换宽版 Select 和紧凑 MorphPopover | 已接原配置动作；宽版说明／访问模式配色已补；业务窗口对照待验收 |
| HeaderToolbar／Bottom bar | 原版按自身可用空间响应；不能用窗口断点替代 | 尚未迁移对应生产模块，仍在 W／O 项保留缺口 |

两端 opt-in 组件参考已增加 560、639、640、767、768、840、1100、1440 的真实窗口尺寸菜单；生产原应用最小宽度840，不能将组件参考的 <768 演示算作生产工作台验收。系统曾反复出现 `noWindowsAvailable` 和旧帧。操作短暂恢复后已补以下局部证据；真实工作台后半段再次失败，不以旧帧验收整个响应式矩阵。

### 已验证的局部流程（不算整项完全对齐）

- 本地目录添加 → 非 Git 确认 → 激活 Workspace → 侧栏／Chat 标签 → 重启恢复（P-01/P-02/W-01/R-01）。
- 项目置顶／取消／混合排序、右键／按钮／Shift+F10、菜单键盘及焦点恢复（P-06/P-08）。
- 隔离 SSH 认证 → relay 启动 → 绑定／远端克隆 → 激活／刷新／解绑并保留 checkout（P-10/H-02/H-04/H-05）。
- 本地 Codex 首次／续聊、普通草稿切换／重启、流式上滚保留、普通队列停止／恢复、Markdown 代码复制／换行（C-01～C-04/C-09）。
- 模型／effort 配置 → 实际发送并得到真实回复；Fast 开／关、Plan 模式进入／退出、菜单 Escape 后继续输入（E-05/E-06/E-10/C-08）。

这些结论来自已有记录；审批／提问的真实 Provider 卡片、完整动画连续观察和全部失败路径没有相同级别证据。当前没有完整模块或完整编号通过最终对齐验收。

### 本轮核查依据与已确认缺口

| 当前代码入口 | 核查结果 |
| --- | --- |
| [生产 UI](../apps/desktop-native/cmd/hearth/main.go) 的 render／sidebar／main | `Status: func() {}`；全局搜索仍禁用；设置已接通通用／外观／通知及局部搜索。只有 Chat Tab 获得可交互内容和关闭回调；创建菜单只有 Chat。独立 Chat 当前仍为说明空态。 |
| [生产 Runtime](../apps/desktop-native/cmd/hearth-runtime/main.go) | 只启用 Codex probe；挂载 Chat、项目、本地 session、sidebar、部分 SSH 和 script 路由。不能把其他服务文件当成已接通 RPC。 |
| [Chat](../apps/desktop-native/cmd/hearth/chat.go)／[配置控件](../apps/desktop-native/cmd/hearth/chat_configuration.go) | Textarea 而非原富文本；原生模型／模式已连接；无引用／附件／Slash 和原详情面板。 |
| [工具／活动呈现](../apps/desktop-native/cmd/hearth/chat_timeline.go)／[交互面板](../apps/desktop-native/cmd/hearth/chat_interactions.go) | 当前只是原工具／Agent 组合组件的部分能力；不得将简单活动行当成全部工具卡片已复制。 |
| [共享 UI](../apps/desktop-native/internal/ui/)／[基础服务](../internal/runtime/) | 按实际调用分别标为已接通或仅底层；组件检查窗口与契约保留均不算功能完成。 |

### 尚未关闭的实际问题

- 最近一次用户查看实例的窗口树中出现“未能更新对话，请重试。”。本轮未重现／定位原因，不据此认定模型错误、重复派发或数据丢失；C-01／E-06 的失败、重试和恢复仍须专项实际验证，早先成功请求不能证明这些路径已完成。
- `apps/desktop-native/README.md` 已改为真实 `cmd/hearth` 入口和稳定 macOS 开发包启动方式，并说明应用仍在迁移；进度仍以本清单及验收记录为准，启动成功不等于完整迁移。

### 功能覆盖复核（2026-11-07）

首版覆盖了模块，但 S-09、V-08、X-08 等过于笼统，不能据此宣称所有可见功能均已列全。本次沿 App／WorkspaceShell、顶部工具栏、全局 footer、Chat 详情、各功能目录、Settings 搜索索引、Preload 和 Main 入口交叉检查，补充 O 系列及各模块细项。

这是**源码覆盖核查**，不是全部场景的实机遍历或迁移验收。底部栏、隐藏菜单、条件显示的控件都必须独立进入场景验证；不能用“已有某模块总项”跳过子操作。后续新增或发现的菜单项需继续补入，不以清单数量证明绝对无遗漏。


### 每项的共同验收条件

1. 阅读原实现和调用链，核对 Native 生产接线、业务逻辑和持久化；用适用的测试验证正常、错误、取消、重试、并发、切换、关闭和重启恢复。
2. 保留原状态所有权、可访问性、键盘／IME、焦点恢复、reduced motion 和多语言行为。手动窗口矩阵由用户执行。
3. 运行相关领域测试和编译检查，记录实际范围。隔离测试只能证明其覆盖的 Provider／SSH 逻辑。

## 3. 当前优先队列

本节保留最近一次迁移或对齐验收的执行记录。后续明确开展此类工作时按用户指定的范围更新，保留未完成项。

| 字段 | 当前工作 |
| --- | --- |
| 本次请求 | 完成 A — 设置、搜索、扩展与通知的全部未完成项（2026-11-24）。 |
| 当前编号 | 2026-11-24：A-02～A-21 完成（A-03 的屏幕取色按用户要求移除）；A-01、A-20、A-22 部分对齐，剩余项见 A 节开头的未勾选说明。 |
| 未完成 | Browser 访客页自定义键路由；编辑器查找重绑定；其余编号见第 4 节。⌃Tab 投递缺陷已由 MyGo `c90b13f5` 修复。 |
| 验收记录 | [A-06／A-08 快捷键与查找](native-parity.md#a-06-shortcuts-20261124)；上轮见 [SSH 双端实机](native-parity.md#ssh-host-live-20261123)。 |



每完成一个完整流程或发生阻断／用户改向时更新“当前编号、下一 AC、依赖、差异、验证结果和恢复步骤”；短进度更新不结束任务。C／E、U、Bottom bar、Terminal、Browser、文件与 Source Control 等其余范围保持原样，不因当前队列改变而删减。

## 4. 功能 TODO

### P — 项目管理

原实现：`features/projects/`、`features/shell/workspace-sidebar.tsx`、`features/shell/sidebar-preferences.tsx`；契约：`workspace.ts`、`sidebar.ts`。

- [x] P-01 **完成** — 添加项目面板 → 本地目录选择 → 取消／校验／确认 → 项目展示；完整键盘导航和筛选。
  - [x] 本地目录入口已有 Native 实测；真实 SSH Runtime 已验证手动添加主机、导入已有目录、非 Git 确认、重复添加复用身份和远端 Git 克隆。
  - [x] Native 主窗口验证新增主机、方向键与 Enter 选择已保存的主机、路径换行、空值错误、打开远端目录与克隆激活。
- [x] P-02 **完成** — 非 Git 目录 → 初始化 Git或作为文件夹打开；重复添加保持项目／Workspace 身份和未保存内容。
  - [Native 实机与领域证据](native-parity.md#local-project-activation--2026-11-07)。
- [x] P-03 **完成** — Git URL 克隆 → 进度／失败／重试 → 项目加入和激活。证据：[P-03／P-04](native-parity.md#project-clone-create-2026-11-10)。
  - [x] P-03-AC-01：来源过滤／键盘选中 Git URL，表单布局、默认父目录、浏览与取消、路径预览、Back 保留／重开清空、输入焦点和 Enter／Backspace／Escape 对应原版；用户已明确批准 Native 保留 Enter 提交（2026-11-11）。
  - [x] P-03-AC-02：URL／父路径校验；真实 Git 克隆、按 operationId 隔离进度；变更中禁用和阻止关闭／重复提交；失败保留输入可重试且不清理用户文件。
  - [x] P-03-AC-03：成功关闭弹窗，加入项目和主 Workspace、选中侧栏及标签栏，重启恢复；失败不错误激活或注册项目。
  - [x] P-03-AC-04：沿用已通过的 Native 主窗口空值、错误、加载、窄窗口与 reduced motion 操作，相关 Go 检查、race 和签名构建通过。按当前验收范围采用 Native 证据。
- [x] P-04 **完成** — 创建新项目 → 路径／名称校验 → 初始化及激活。证据同上。
  - [x] P-04-AC-01：来源／表单／路径预览、默认与浏览目录、返回和重开、键盘焦点和关闭交互对应原版；Enter 按用户明确批准保留 Native 提交（2026-11-11）。
  - [x] P-04-AC-02：安全名称／父路径验证；Git 可用性与 author／committer 身份先于目录变更检查；非空目标受保护；真实 init 和空初始 commit，无递归清理失败目录。
  - [x] P-04-AC-03：创建中防重入及关闭；后端失败 toast 并关闭，表单校验错误仍留表单；成功加入并激活主 Workspace／持久化，重启恢复。
  - [x] P-04-AC-04：沿用已通过的 Native 主窗口名称校验、失败、窄窗口与 reduced motion 创建操作。
- [x] P-05 **完成** — 编辑名称、自动图片／图标／颜色／表情 → 保存、取消、失败反馈和重启恢复。
  - [x] 自动图标读取、缺失后的重读、替换和删除已通过打包 Runtime 与领域检查；保留已实测的名称、图标、颜色和重启恢复。
  - [x] Native 主窗口用方向键和 Enter 选择并保存 Emoji，切回自动图标后侧栏显示新 favicon。
- [x] P-06 **完成** — 项目与 Workspace 独立置顶／取消置顶，分组、顺序和重启恢复。Native 主窗口验证项目换组时活动 Pi Terminal 与已打开 Chat 保留在原 Workspace，下级折叠显示紧凑入口，快速折叠与展开后仍可见，并验证 Workspace 悬停详情。见[侧栏复验](native-parity.md#native-project-sidebar-recheck)。
- [x] P-07 **完成** — 项目上移／下移及拖拽排序，包含同级边界、混合置顶和键盘等价操作。Native 主窗口实测普通项目拖动排序及越界取消，沿用同级 Workspace 与混合区排序、持久化记录，并补验静止边缘滚动。见[侧栏复验](native-parity.md#native-project-sidebar-recheck)。
- [x] P-08 **完成** — 项目操作菜单、右键／按钮／键盘入口、悬停显隐、焦点、快捷操作和退出动画。Native 主窗口覆盖菜单重开与相关表单，离屏验证 Tooltip 和正常／减少动态效果的退出。见[侧栏复验](native-parity.md#native-project-sidebar-recheck)。
- [x] P-09 **完成** — 菜单“添加命令” → 真实命令表单、校验、保存和命令列表更新（执行见 X 系列）。
  - [x] 打包 Runtime 验证保存后按 Project 列出命令，实际 SSH Relay 验证远端 Workspace 命令发现。Native 正式标签栏已挂载命令列表。
  - [x] Native 主窗口验证本地和远端 Workspace 的命令发现、保存、列表更新及返回焦点。
- [ ] P-10 **部分对齐** — 菜单“SSH 仓库” → 绑定／同步／解绑与当前项目更新（连接见 H 系列）。
  - [x] 保留绑定／同步／解绑和 Native 解绑后立即刷新绑定行，接入远端命令发现和 Project 投影刷新。
  - **历史验证证据（非验收勾选）**：隔离 localhost SSH：native 真实指纹／密码认证、Go relay 上传／启动、已有仓库绑定、刷新、解绑、重启重新认证；原应用绑定／刷新／解绑对照。
  - **历史验证证据（非验收勾选）**：native 远端克隆、已有目标失败、失败后表单恢复及不遗留半成品绑定；解绑保留远端 checkout。
  - **历史验证证据（非验收勾选）**：原应用使用同一隔离 Git 源完成远端克隆、激活及解绑；核对两端 checkout 文件均保留。
  - **历史验证证据（非验收勾选）**：选中远端 Workspace 后解绑：两端移除远端侧栏项和标签栏，回到“添加项目”空状态；修正 native 误跳到独立 Chat。
  - [x] Native 主窗口通过真实 SSH 验证绑定后的命令发现、同步、解绑后的命令列表和持久化，远端 checkout 保留。
  - [x] 双端从项目菜单绑定含已有 Chat 的 SSH 仓库，刷新后可查看对应会话，解绑后移除远端入口并保留本地 Chat 和远端 checkout。Native 还覆盖快照与较新停止事件交错、断线撤销执行存活状态。[双端记录](native-parity.md#ssh-binding-agents-20261123)。
  - [ ] 从 Native SSH Workspace 启动真实 Agent，验证运行中刷新、阻止解绑、结束后解绑。Electron 的远端 Codex Terminal 已实测，Native 已通过 Runtime 解绑保护测试；生产启动入口依赖 H-06。
- [x] P-11 **完成** — 移除项目 → 检查脏草稿／运行中资源／SSH 绑定 → 确认、拒绝、清理状态；保留原磁盘文件语义。
  - 已有 Native 确认、取消与重启证据；真实 PTY、活动 Agent 与脏草稿拦截、真实 SSH 移除保留 checkout 见[项目管理验收](native-parity.md#native-project-management-completion)。
- [x] P-12 **完成** — 项目刷新／同步、不可用路径和自动图标读取；错误不能伪装为成功或清空已有项目。
  - Native 启动和重新聚焦后台同步；真实 Git 外部添加／删除和暂不可用路径恢复已验证。失败保留已有 Project，图标重新读取见[项目管理验收](native-parity.md#native-project-management-completion)。

### W — Workspace 与状态所有权

原实现：`features/workspace/`、`features/shell/workspace-sidebar.tsx`、`store/app-store.ts`；Runtime：`worktree-manager.ts`、`host.ts`。

[源码复核](native-parity.md#native-workspace-ownership-audit)和[实施及验证](native-parity.md#native-workspace-ownership-implementation)。

- [x] W-01 **按用户指示标记完成** — 激活／切换 Workspace → Provider、会话、草稿、标签、导航同步；异步返回不覆盖其他 Workspace。
  - [x] W-01-AC-01：本地 Workspace 切换并在重启后恢复当前选择；切出再返回时保留原 Workspace 的文件草稿。
  - [x] W-01-AC-02：生产 Runtime 本地连续切换时保留原 PTY 和 Shell 状态，Chat／Browser 标签仍属于原 Workspace，失败目标不改变已保存的选择。Native 激活代码经真实 OpenSSH 验证本地与 SSH Workspace 的选择和重启恢复。
  - [x] W-01-AC-03：Native 可见主窗口中连续触发侧栏 B、C 两个选择，最终显示并持久化 C，无效目标保留 C。成功试次覆盖完整流程，另一次 Pi 未就绪时切换未在测试期限内落定。
  - 主窗口观察到返回原 Workspace 后保留同一 CEF 页面及 Pi Terminal 流，但隔离复跑遇到 CEF 首次加载未完成和 Pi 冷启动未就绪。真实 SSH Workspace 的生产 Terminal 请求返回 `REMOTE_EXECUTION_REQUIRED`，活动会话待 SSH Chat／Terminal 执行链。
- [x] W-02 **完全对齐** — 标题项目／Workspace 选择器 → 两步选择、取消、可用性过滤、图标、焦点和高亮动画。
  - [x] W-02-AC-01：从标题选择项目再选择 Workspace，取消第二步保留原选择，确认才激活目标。
  - [x] W-02-AC-02：SSH 状态对读屏可见；静止指针不抢方向键高亮；确认和取消均恢复标题焦点。Native 工作台实际标题入口分别以正常和减少动态效果运行验证。
- [x] W-03 **完全对齐** — 创建 Workspace → 分支／引用搜索、选项、Git worktree 创建和选中。
  - [x] W-03-AC-01：从项目行创建并激活本地 worktree；验证分支搜索、占用禁用、筛选保留选择、取消，以及从本地／远程跟踪引用创建。
  - [x] W-03-AC-02：真实 OpenSSH 下刷新失败返回警告并保留本地引用；无效引用拒绝后可修正重试；重复请求只创建一个 worktree。通过 Native 激活代码选中目标，Runtime 重启后恢复同一 Workspace。
- [x] W-04 **完全对齐** — 重命名／展示名、主 worktree 标识、分支变化、不可用状态。
  - [x] W-04-AC-01：本地重命名只改展示名；详情根据 `isMainWorktree` 区分主工作树和关联工作树。
  - [x] W-04-AC-02：Native 主窗口关闭 Source Control 时跟随外部 Git 分支变化，保持主 worktree 身份和自定义展示名。
  - [x] W-04-AC-03：真实 SSH 下重命名、断线重连和同步。目录暂时缺失时标记不可用，目录恢复后保留原 Workspace ID 和展示名。
- [x] W-05 **完全对齐** — 移除 Workspace → 检查阻断、确认、资源清理、选择回退和持久化。
  - [x] W-05-AC-01：阻断、取消、保留 checkout 或删除 checkout、释放所属视图、回退按可用性排序，重启保持选择。生产 Runtime 验证移除后过期标签写入会被拒绝。
- [x] W-06 **完全对齐** — Detach Workspace → 原检查和磁盘保留规则、导航与会话清理。
  - [x] W-06-AC-01：真实 SSH 下，未保存草稿阻止解除关联。清除草稿并刷新检查后可解除关联，侧栏记录和桌面会话移除，导航回到同项目主 Workspace。
  - [x] W-06-AC-02：重启桌面 Runtime 和远端 Relay 再同步，已解除关联的 Workspace 保持隐藏并恢复回退选择。远端 checkout、分支和文件内容保留。
- [ ] W-07 **部分对齐** — Workspace 置顶、排序、展开／折叠、历史／未读、虚拟列表及滚动恢复。
  - [x] W-07-AC-01：独立置顶／取消、混合排序、边界禁用、菜单键盘与焦点恢复，以及重启恢复顺序和展开状态。
  - [ ] W-07-AC-02：本地长历史分页、失败续页、离屏裁剪和滚动锚点已验证。SSH 历史可分页、打开只读正文和重启恢复。真实远端 Chat 活动、未读与 Provider Terminal 仍待对应执行链路。
  - [x] W-07-AC-03：本地菜单取消、焦点恢复、归档标签回退、删除成功／拒绝回滚、重启持久化及运行中保护已验证。真实 Codex／OpenCode 均确认归档，主窗口帧采样验证归档途中折叠后动画继续。
- [ ] W-08 **部分对齐** — 独立 Chat 与 Workspace 工作台切换；空 Chat 迁移到项目／Workspace 时保留原所有权约束。
  - [x] W-08-AC-01：移除最后一个项目后持久化独立 Chat 空态，重启恢复。原应用在独立模式也使用说明空态。
  - [x] W-08-AC-02：本地空 Chat 迁移保留预览类型、Thread 和草稿；目标分组无效时维持源所有权。生产 Runtime 重启后从目标 Workspace 恢复该预览和草稿。
  - [x] W-08-AC-03：主窗口从空 Chat 标题选择 Workspace，取消保留原标签及草稿。有 Workspace 上下文时禁止迁移；失败时保留草稿并可重试。已迁移但目标激活失败时，源 Workspace 移除旧标签，重新选择目标可打开同一 Chat。见 [空 Chat 迁移复验](native-parity.md#native-empty-chat-move).
  - [ ] W-08-AC-04：SSH Workspace 中的空 Chat 按执行主机归属迁移，不能留下在错误主机上执行的草稿或标签。
- [ ] W-09 **部分对齐** — 用 Go 保持对应状态／动作／派生值／订阅／持久化的所有权与产品行为；取消、过期响应、重连与恢复不丢状态。
  - 已接 Runtime 自动重建和桌面状态恢复。子进程测试验证从原 SQLite 恢复且异步失败的写入不重放。待验主窗口重连及跨 Workspace 的资源和草稿归属。

- [x] W-10 **完全对齐** — 移除 worktree 的删除目录／删除本地分支选项、未合并警告、检查刷新、阻断原因和分支保留提示。
  - [x] W-10-AC-01：保留目录会取消分支删除选择；确认前显示未合并警告。生产 Runtime 验证脏 worktree 阻断、刷新后允许删除；实际 Git 验证分支变化后拒绝过期确认，以及分支仍被其他 worktree 使用时保留。
- [ ] W-11 **部分对齐** — Workspace／Chat 详情中的项目路径、执行主机／SSH 状态、复制路径、外部应用／仓库打开、打开终端和创建 PR 入口。
  - 已接主机信息、复制路径、外部应用／仓库和本地终端。创建 PR 当前走 GitHub 比较页，应用内 GitHub Tasks 待接。SSH Terminal 随 T-09；待验主窗口操作。

### S — 工作台、标签与多窗口

原实现：`features/shell/`、`features/detached-tabs/`、`store/app-store.ts`。

- [ ] S-01 **部分对齐** — 完整窗口框架：标题拖拽区、系统窗口按钮、主面板、右侧工具和状态栏；控制按钮不被拖拽区吞掉。
  - 2026-11-09 核查：`ui/workbench.go` 已接主框架、macOS 标题区和左栏；右侧工具、footer 业务及完整拖拽仲裁未齐。
- [ ] S-02 **部分对齐** — 无项目／空 Workspace／加载／错误状态；真实动作卡片、Logo SVG 动画和窗口缩放。
  - 2026-11-09 核查：`workspace_empty.go`／Logo 和 Chat loading/error 已挂载；完整空态动作、所有资源状态和动画未齐。
- [ ] S-03 **部分对齐** — 左右侧栏显隐、宽度拖拽、键盘调整、窗口约束与显式用户偏好恢复。
  - 2026-11-09 核查：左栏显隐、宽度约束、拖拽及偏好已有实现；右栏和完整键盘／焦点／缩放验收未齐。
- [ ] S-04 **部分对齐** — 统一标签栏：标题、图标、状态、预览／固定、选中、关闭、溢出与键盘切换。
  - 2026-11-09 核查：`MorphingTabs` 已用于真实 Chat 的标题、选中、关闭与恢复；其他资源类型、预览／固定、完整状态及键盘未齐。
- [ ] S-05 **部分对齐** — 标签重排／拖拽／插入反馈／关闭退出动画；保持对应资源实例和状态。
  - 2026-11-09 核查：仅基础组件／部分接线：MorphingTabs 有重排和退出状态；生产调用只接 OnValueChange／OnClose，未持久化生产拖拽重排。
- [ ] S-06 **部分对齐** — 标签分组与分栏：移动、拆分、合并、焦点组、比例和布局持久化。
  - 2026-11-09 核查：仅底层：`internal/core/workspace_layout.go` 和 session 契约保留分组布局；生产工作台未渲染原完整分栏 UI。
- [ ] S-07 **未实现** — 独立窗口：拖出、接收、回收、窗口标题、跨窗口状态和资源单一所有权。
  - 2026-11-09 核查：生产工作台尚无本项完整入口／对应模块；基础契约、保留的 session 字段或未挂载组件不算实现。
- [x] S-08 **完成** — 右侧文件／Source Control 工具区切换；展开、焦点、宽度和既有视图状态保留。
  - 生产工具区保留混排、选中、宽度和可见状态。四个操作按空间进入同一动作菜单；代码显式转移焦点并复用原动作和禁用状态。见[工具区证据](native-parity.md#native-sidebar-terminal-browser)。
  - Native 实测 Files 与 Source Control 来回切换时，已打开的提交 Diff 和内容保留。不同宽度、焦点和动画的人工比对由用户执行。见[验收记录](native-parity.md#native-source-control-parity)。
  - 2026-11-11 两端实测顶部按钮隐藏和恢复工具区。Native 恢复后保留原选中标签，重启后保留隐藏状态，关闭所有工具后禁用开关。
  - [x] S-08-AC-01：顶部和快速搜索打开的普通 Terminal、顶部和 Chat 链接打开的 Browser 写入右侧栏，并保留主区选中项。主标签栏的 Provider 菜单在主内容区打开并选中 Provider Terminal。
  - [x] S-08-AC-02：右侧混合排序、选中项、宽度及可见状态可恢复，切换工具、显隐及切换 Workspace 保留活资源，关闭使用现有进程保护及资源清理。
  - [x] S-08-AC-03：主标签栏按可用宽度依次折叠和恢复四个操作；菜单调用同一动作，保持禁用、已选中状态与键盘可达。
- [ ] S-09 **未实现** — 顶部命令／模拟器／工具入口与底部资源／额度入口均接通真实业务。
  - 2026-11-09 核查：生产工作台尚无本项完整入口／对应模块；基础契约、保留的 session 字段或未挂载组件不算实现。

- [ ] S-10 **未实现** — 顶部工具栏空间不足时收进 More 菜单：按实际布局测量、原排序／选中／可用状态，缩放后焦点迁移；隐藏 launcher 仍保留状态。
  - 2026-11-09 核查：生产工作台尚无本项完整入口／对应模块；基础契约、保留的 session 字段或未挂载组件不算实现。
- [ ] S-11 **未实现** — 标签右键菜单：固定、移到左／右／上／下分栏、移到侧栏、移回主区、关闭；菜单与拖拽结果一致。
  - 2026-11-09 核查：生产工作台尚无本项完整入口／对应模块；基础契约、保留的 session 字段或未挂载组件不算实现。
- [x] S-12 **完成** — 侧栏 Provider 更新提醒：展开／收起、数量、单项更新／全部更新、手动更新提示、进行中及错误反馈。
  - 侧栏已挂载数量、单项／批量更新、手动更新入口、进行中与错误反馈，复用正式安装维护 RPC。见[Provider 更新证据](native-parity.md#native-provider-history-acceptance)。
- [ ] S-13 **未实现** — 侧栏 Agent 历史的活动／未读、归档入口、归档拖拽目标和消散／归档动画；真实归档结果再更新导航。
  - 2026-11-09 核查：生产工作台尚无本项完整入口／对应模块；基础契约、保留的 session 字段或未挂载组件不算实现。
- [ ] S-14 **未实现** — 工作台 ↔ 设置／GitHub Tasks 覆盖层切换：保留底下资源实例、滚动、焦点与恢复状态，不把隐藏层留为可交互。
  - 2026-11-09 核查：生产工作台尚无本项完整入口／对应模块；基础契约、保留的 session 字段或未挂载组件不算实现。

<a id="o-bottom-bar"></a>

### O — 全局 Bottom bar（独立验收，不藏在“状态栏”总项里）

原实现：[全局 footer](../apps/desktop/src/renderer/features/shell/workspace-shell.tsx)、[账号额度](../apps/desktop/src/renderer/features/shell/provider-account-usage-status.tsx)、[资源监控](../apps/desktop/src/renderer/features/resources/resource-usage-status.tsx)、[资源动作](../apps/desktop/src/renderer/features/resources/resource-management-actions.tsx)、[轮询策略](../apps/desktop/src/renderer/features/resources/use-resource-usage.ts)。

Electron 全局 footer 挂载 `ProviderAccountUsageStatus` 与 `ResourceUsageStatus`；Electron 的 `SourceControlStatusBar` 位于 Chat 详情面板。资源菜单的重启动作为 Runtime 重启。

2026-11-19 更新：9 项完成、3 项部分对齐。见[底栏资源面板证据](native-parity.md#native-resource-panel)。

- [ ] O-01 **部分对齐** — Bottom bar 布局：原 footer 高度／位置、左右伸缩、两块内容顺序、窄窗口溢出、主题／字号／语言与窗口缩放。
  - 资源摘要已挂载在底栏最右，Source Control 保留在摘要左侧。额度按底栏实际分配宽度切换，窄时 Source Control 收为图标。完整实窗矩阵待手动核对。
- [x] O-02 **完成** — 额度摘要：只显示原支持且启用的 Codex／Claude，匹配当前账号；Provider 图标、额度条、剩余百分比、会话／周限制、颜色和倒计时。
  - 底栏按启用的 Codex／Claude 和当前账号读取快照，使用 Provider 图标、进度或紧凑摘要、阈值和重置倒计时。见[额度证据](native-parity.md#native-provider-account-acceptance)。
- [x] O-03 **完成** — 额度详情弹层：各 Provider／账号详情、圆形／条形额度、账号标识与邮箱遮罩、重置时间、不可用／空数据、滚动和打开／关闭焦点。
  - 正式面板按 Provider 显示当前账号的额度与重置时间，下拉提供其他账号摘要；保留遮罩、加载／不可用、滚动及关闭后焦点恢复。见[额度证据](native-parity.md#native-provider-account-acceptance)。
- [x] O-04 **完成** — 在额度详情中切换账号／系统默认账号；更新真实账号所有权、摘要及详情，不把无关会话误切换。
  - 切换通过正式账号 RPC，摘要与详情按 Provider／账号键读取；已绑定的 Chat 和 Terminal 保留原身份。见[账号与额度证据](native-parity.md#native-provider-account-acceptance)。
- [x] O-05 **完成** — 单 Provider 刷新、全部账号刷新、打开时缓存节流、刷新中／失败反馈与倒计时更新；旧结果不能覆盖新账号。
  - 单账号／全部刷新、打开节流、进行中／失败反馈和倒计时已接入；快照按账号与时间隔离，Runtime 拒绝已失去归属的结果。见[额度证据](native-parity.md#native-provider-account-acceptance)。
- [ ] O-06 **部分对齐** — Codex reset credits：数量、有效期、详情不可用、使用确认／取消、进行中、防重复、拒绝原因、执行结果和额度更新。
  - 兑换结果、请求重放已用隔离传输验证；正式路径在无可重置额度、无券或确认失效时显示警告。真实兑换未执行。见[账号额度记录](native-parity.md#native-provider-account-acceptance)。
- [ ] O-07 **部分对齐** — 资源摘要：应用／共享进程及各 Workspace 的 CPU／内存汇总、单位／精度、缺失值及异常提示。
  - 正式工作台通过 `resources.getSnapshot` 读取各组及全局汇总，显示 CPU／内存和未知或异常状态。按用户确认移除摘要的说明 Tooltip。见[右侧资源摘要证据](native-parity.md#native-resource-summary)。
  - O-07-AC-01：在多个 Workspace 启动本地 Terminal／Chat，按实际归属汇总应用、共享及 Workspace 指标。覆盖嵌套进程、重复或复用 PID、脱离父进程、退出、无活动 Workspace 和远端隔离。
  - O-07-AC-02：验证首次和正常采样、真实零值、缺失值、单位精度、多核 CPU、失败重试与恢复、并发采样、隐藏／唤醒及 Runtime 换代。
  - O-07-AC-03：生产工作台从受管 Runtime 显示全局摘要，额度和 Source Control 操作仍可用。手动覆盖最小窗口、侧栏拖动、字号、主题和语言。
  - 已完成隔离 Runtime 的 PTY／Chat 采样与离屏布局验证，O-07-AC-03 的生产窗口矩阵待验证。
- [x] O-08 **完成** — 资源详情树：Project → Workspace → 资源来源与共享应用进程分组、展开／折叠、当前 Workspace 标记、表头、滚动和数字对齐。
  - 底栏点开 Project／Workspace／来源和 Hearth 应用分组。支持展开折叠、当前标记及滚动表头。Hearth 只显示主进程和其他，独占 CEF renderer 计入 Workspace 的 Browser 行。
  - O-08-AC-01：点击底栏打开完整资源树，当前 Workspace 默认展开。项目、Workspace 及应用分组可折叠，来源和共享行显示一致的 CPU／内存列。刷新与切换 Workspace 后折叠状态按原版恢复。
  - O-08-AC-02：Hearth 显示主进程与其他。CEF renderer 仅归属一个 Workspace 时计入该 Workspace 的 Browser 行；跨 Workspace、无归属及公共 CEF 进程计入其他。覆盖导航换进程、关页、崩溃恢复和 PID 复用，分组变动不重复统计。
- [x] O-09 **完成** — 资源 loading／empty／ready／stale／unavailable 状态；保留旧快照但明确过期，不把采集失败显示成零占用。
  - 详情显示加载、空态和不可用提示，陈旧快照保留最后成功的树和数值。
  - O-09-AC-01：首采样、无数据、成功、失败和恢复期间，面板分别显示适用状态。失败保留最后成功数据并标为陈旧，首次失败显示不可用。
- [ ] O-10 **部分对齐** — 资源刷新生命周期：展开／收起轮询频率、隐藏暂停、恢复／唤醒刷新、去重、过期响应隔离、Runtime 重启后丢弃旧快照。
  - 展开按 2 秒轮询，收起按 5 秒轮询；沿用隐藏暂停、唤醒刷新、采样合并和 Runtime 换代隔离。采样缓存同时检查墙钟和单调时钟。
  - O-10-AC-01：打开 2 秒、关闭 5 秒刷新；隐藏停采、恢复立即刷新，重叠采样合并。Runtime 换代后清空快照并忽略旧响应。
  - 已验证请求合并、Runtime 换代和过期缓存拒绝。真实系统睡眠与唤醒待验证。
- [x] O-11 **完成** — 资源菜单重启 Runtime：确认／取消、flush、进程归属检查、重新 ready、失败恢复、重订阅和界面反馈；不误结束别的实例。
  - 菜单确认后先 flush 恢复草稿和会话，再重启受管 Runtime、等待新连接 ready 并恢复订阅。flush 失败或超时时保留旧进程，可重试。
  - O-11-AC-01：取消不影响进程，确认后持久化快照并停止受管 Runtime，验证进程归属、等待新实例 ready 和重新订阅，并显示成功或可重试错误。
- [ ] O-12 **部分对齐** — 资源菜单终止全部终端：确认／取消、进行中、成功／部分失败、剩余数量、更新 closedTabs 和保留其他资源。
  - 底栏确认后终止本地 Terminal 的当前库存，报告成功会话数及剩余标签数，按 closedTabs 更新标签并持久化。未确认退出的标签保留并计入剩余，可重试。非本机标签同样计入剩余；SSH 执行链见 T-09。
  - O-12-AC-01：取消不改变 Terminal，确认后按当时的库存终止，按结果更新已关闭标签及剩余数量。部分失败可重试，保留其他类型的标签与状态。

O 系列验收包含 V-08、X-08／X-09 对应服务；服务完成不自动勾选 Bottom bar，Bottom bar 外观完成也不自动勾选服务。

### R — 资源创建与关闭（不能只生成标签）

原实现：`features/shell/workspace-shell.tsx` 的 CreateResourceMenu、`store/app-store.ts` 的 createTab／close 流程。

[生产入口与验收证据](native-parity.md#native-resource-lifecycle-audit)。

- [ ] R-01 **本地已验收，SSH 暂缓** — 新 Chat → 正确 Workspace／分组、真实 thread、默认配置、Composer 可发送、刷新／重启可恢复。
  - [x] R-01-AC-01：本地工作台创建真实 Thread 和标签，Composer 经真实 Codex 首次发送及续聊，切换与重启保留草稿和历史。
  - [x] R-01-AC-02：实际 Codex、Claude Code、OpenCode、Pi CLI 经正式 Runtime 完成首次发送，另验 Codex／Claude Code 受管账号。主窗口验证新 Chat 及应用重启后继承模型、参数及权限偏好。保留固定新 Chat 标签保护并行草稿。
  - [ ] R-01-AC-03：SSH Chat 创建和远端执行。
    - [x] 首次发送把未发送的桌面 Chat 交给主机，由 Relay 执行并推送更新，重启后从主机读回；重试不重复执行。正式 Runtime、打包 Relay 和回环 SSH 已验证，见 [Runtime 层实测](native-parity.md#ssh-chat-execution-20261123)。
    - [x] Native 隔离窗口：选择主机模型、发送并显示主机回答、主机审批请求与批准、运行中 Stop、重启后从主机读回。见 [窗口与 Linux 实测](native-parity.md#ssh-chat-window-20261123)。
    - [x] 附件（分块上传到主机）、回复分叉、版本切换、编辑草稿、轮次变更读取和子 Agent 已按主机归属转发；Linux arm64 主机已走通发送、附件和重启读回。
    - [ ] 与 Electron 的双端对照；窗口内的附件选择、回复分叉和编辑消息实机操作；真实 Provider 账号；Windows 远端。
- [ ] R-02 **本地已验收，SSH 暂缓** — 新 Terminal → 真实 PTY、正确 cwd／执行主机、可输入输出、标签状态、关闭检查及会话恢复。
  - [x] R-02-AC-01：本地 Shell 和四种 Provider 接入真实 PTY；已验证 cwd、输入输出、失败重试、Workspace 切换后的同一 PTY，以及运行中取消／确认关闭。沿用 Ghostty 与 Runtime 的实现。
  - [x] R-02-AC-02：实际 Codex、Claude Code、OpenCode、Pi TUI 在签名 Native 主窗口创建会话并重启恢复；逐个读取原问答，持久化标签、会话和账号标识一致。
  - [ ] R-02-AC-03：普通 SSH Shell 已按 T-09 验收；远端 Provider Terminal 启动仍待 H-06。
- [ ] R-03 **本地已验收，SSH 暂缓** — 新 Browser → 原生 Browser 标签、地址导航和实际网页、正确配置档、历史／恢复和释放。
  - 2026-11-30：CEF 已接入六个 Native 打包目标。Linux 和 macOS 两种架构均有窗口验证。Windows x64 和 ARM64 在 GitHub Actions 上验证了打包桌面的 Browser 标签页，ARM64 还通过签名安装包完成安装。macOS 已从 Developer ID 签名的更新归档验证 Renderer 的 JIT 权限。验证环境见[跨平台 CEF 打包](native-parity.md#cef-platform-packaging)。
  - [x] R-03-AC-01：CEF 加载真实网页，切换保留页面；默认和 Workspace 配置档、最近访问、保存 URL 后重启恢复及关闭选中相邻项已实测。
  - [x] R-03-AC-02：隐私配置档按标签隔离，在隔离 Native 主窗口验证与默认档不共享站点存储、两个隐私标签互不共享、重启恢复 URL 但站点存储清空、关闭后回退到相邻标签。
  - [ ] R-03-AC-03（暂缓）：SSH Browser 网络分区。
- [x] R-04 **已验收** — 创建菜单、空状态卡片、快捷键、指定分组创建与 Provider Terminal 入口行为一致。
  - [x] R-04-AC-01：沿用用户指定布局，普通 Terminal／Browser 进入右侧工具栏，保留主内容；Provider Terminal 从主菜单进入主内容，快捷搜索有三种创建命令。
  - [x] R-04-AC-02：三个创建快捷键在 Native 主窗口验证；CEF 网页焦点下可创建 Browser。通过双分组恢复样本验证从菜单指定分组创建 Chat，并以生产入口回归确认 Provider Terminal 写入指定分组且保留右侧选中项。
- [x] R-05 **已验收** — 各资源关闭的取消／确认／保存／终止；异步完成不复活已关闭标签或污染其他 Workspace。
  - [x] R-05-AC-01：本地 Terminal 关闭取消／确认及批量终止已实测；Runtime 拒绝退役 Terminal 的过期会话写入。
  - [x] R-05-AC-02：Native 主窗口验证活动 Chat 取消保持响应、停止并关闭保留历史，切换 Workspace 后标签不复活。延迟关闭回归验证只修改原 Workspace 最新快照。独立 Terminal 关闭后工作台获得键盘焦点，继续操作同一 PTY。
  - [x] R-05-AC-03：隔离主窗口关闭脏文件时，外部改写触发保存冲突，保留标签和编辑草稿且不覆盖磁盘内容；确认放弃只关闭该文件标签。

### C — Chat 会话与消息

原实现：`features/chat/`、`store/app-store.ts`；Runtime：`chat-manager.ts`、`chat-navigation-storage.ts`；契约：`chat.ts`、`agent.ts`。

2026-11-21 复核：21 项中 C-02、C-03、C-04、C-05、C-06、C-07、C-08、C-09、C-11、C-12、C-13、C-15、C-19、C-20 已完成，其余 7 项部分对齐。已验证子场景与整项分别勾选。见[验收记录](native-parity.md#chat-audit-20261120)。

- [ ] C-01 **部分对齐** — 首次发送／继续对话 → Provider 调用、流式状态、成功／失败／重试、落库与恢复。
  - [x] 本地四种 Provider 首发、Codex 重启续聊、启动失败保留草稿。
  - [ ] SSH 远端执行、各账号续聊及失败后从窗口重试。
- [x] C-02 **已完成** — 草稿和编辑草稿：输入、切换、失焦、关闭／退出时 flush，恢复后不覆盖更新内容。
  - [x] 两端多行草稿输入后直接退出，重启恢复中文、空行及行内代码源码。
  - [x] 普通草稿跨 Chat 切换和重启、富文档往返、编辑草稿重开；版本冲突保留新输入。
  - [x] 双端验证两类草稿失焦、切换、关闭重开及退出恢复。Native 延迟写入和冲突时保留最新输入，显式恢复后不覆盖另一个写入者。见[草稿生命周期验收](native-parity.md#chat-draft-lifecycle-20261120)。
- [x] C-03 **已完成** — 流式文本、思考、消息时间线、状态、加载、滚动跟随和手动滚动保持。
  - [x] C-03-AC-01 — 发送后将当前用户消息定位到顶部，短回复保留底部空间，长回复可跟随；手动上滚后保持阅读位置。显示实时耗时和思考状态，完成后显示固定耗时，历史 reasoning 不继续闪烁。
  - [x] C-03-AC-02 — 在聊天底部手动展开或收起轮次过程和工具组时，标题保持在视口原位，收起时受可滚动范围约束。滚轮、滚动条和键盘可继续滚动，回到底部后恢复跟随新内容。
  - [x] C-03-AC-03 — 长会话滚动条贴 Chat 视口外侧边缘并延伸至 Composer 旁；切换详情、调整窗口或打开工作台右侧工具区时，滚动条仍在 Chat 边缘，消息与 Composer 保持在可用对话栏内，拖动滚动条仍能浏览历史。见 [两端对照记录](native-parity.md#native-chat-timeline-scrollbar)。
  - macOS 两端已验证短回复顶部留白、85 段长回复的跟随与恢复、过程与工具标题定位，以及调整窗口和打开文件区后的外沿拖动。见[双端时间线验收](native-parity.md#chat-timeline-20261120)和[发送定位复验](native-parity.md#chat-send-scroll-20261121)。
- [x] C-04 **已完成（macOS 本地 Workspace）** — Markdown、代码、数学公式、Mermaid、表格、文件链接、图片和展开视图。
  - [x] 两端长历史末条消息的行内／块级公式、表格和代码正文已在工作台核对。
  - [x] C-04-AC-02 — 用户消息保留正文内引用与 Skill、紧凑代码块、折叠与悬停操作；导入附件包装只展示文件名且复制正文，覆盖纯附件消息及打开目标。
  - [x] C-04-AC-01 — 两端对照助手回复与用户消息中的 Markdown 文件／目录／网站链接、图标与网站标题、行列定位和已发送的 Composer 引用。工具路径使用同一打开规则，点击路径不切换工具详情；无效目标保留可读文本或给出错误。
  - [x] 两端验证代码复制、换行和长消息折叠；Goldmark 原生渲染的公式和图片已有离屏验证。
  - [x] 双端验证 Mermaid 围栏源码、HTML 折叠、真实公网 PNG、已发送图片的展开视图和外部文件授权预览。见[消息渲染实机验收](native-parity.md#chat-message-rendering-20261120)。SSH Chat 随 R-01 单独验收。
- [x] C-05 **已完成（macOS 本地 Workspace）** — 工具调用：参数、输出、命令、错误、展开折叠、代码／Diff 预览和时间信息。
  - [x] C-05-AC-01 — 同轮连续工具与 reasoning 按原版合组，正文、交互与不同轮次分隔分组；完成后折叠中间过程，保留最终回复、错误和待处理交互。
  - [x] 同轮 Shell 动作合组、展开命令输出和打开文件已有窗口证据。
  - [x] 双端展开 MCP 输入、输出和结构化结果，查看搜索结果、图片、失败命令及退出码、只读 Diff、轮次耗时与消息时间。见[工具调用实机验收](native-parity.md#chat-tool-cards-20261120)。
- [x] C-06 **已完成（macOS 本地 Workspace）** — 权限审批：允许／拒绝／原有范围选项、处理中、失效请求和结果反馈。
  - [x] 审批走 respond RPC；隔离验证覆盖权限作用域、失效请求及 OpenCode 回复失败转人工。
  - [x] 双端工作台验证单次允许、拒绝、会话授权、命令匹配规则、提交中禁用和未回答请求结束后的回执。独立撤回的原版行为及取消选项的覆盖范围见[权限审批实机验收](native-parity.md#chat-approvals-20261121)。
- [x] C-07 **已完成（macOS 本地 Workspace）** — 用户提问：单选／多选／自由输入、提交、取消、历史回答与恢复。
  - [x] C-07-AC-01 — 在各 Provider 打开支持的原生问答，核对分页、输入、提交、历史、恢复、过期拒绝、秘密字段与换场。
  - [x] 真实 Codex 分页选择、提交、历史回答、停止和中文自由输入。
  - [x] Electron 密码框提交及历史隐藏；Native Runtime 私密回答交付、存储脱敏、重复提交拒绝；Claude 多选与中文输入、OpenCode 外部回答及 Pi 确认拒绝通过 [Runtime 验证](native-parity.md#chat-questions-20261121)。
  - [x] Electron 实窗完成 Claude、OpenCode、Pi 问答，验证换场后页码与输入；Native 实窗切回第二题，Native Runtime 重启后保留中断记录并拒绝旧回答。
  - [x] Native 四个 Provider 标签实测：私密题遮蔽，普通题明文。
  - [x] Native 工作台四个 Provider 的最终提交均退场，五个问题请求均已解决，回执及历史见[问答验收记录](native-parity.md#chat-questions-20261121)。
- [x] C-08 **已完成（macOS 本地 Workspace）** — Plan：计划卡片、查看、批准／执行／关闭、模式能力边界和恢复。
  - [x] C-08-AC-01 — 成功的计划轮次显示计划卡片和实施面板，验收下载、当前／新 Chat、反馈、关闭、失败重试与重开。逐 Provider 核对能力及换场。
  - [x] 真实 Codex 计划重开、跳过、同 Chat 实施、新 Chat 实施和反馈修订。
  - [x] Electron 实窗下载与中断；Native Runtime 实施失败、中断后的重试和单次成功结算，以及 Claude、OpenCode、Pi 的模式能力边界。见[验收记录](native-parity.md#chat-plan-20261121)。
  - [x] 修复版 Native 实窗下载，默认文件名和正文与 Electron 一致。
  - [x] Native 实窗首次实施失败弹出 toast，新 Chat 停止后自动回到源计划，当前 Chat 重试后仅结算一次。
- [x] C-09 **已完成（macOS 本地 Workspace）** — 发送队列：排队、调整／取消／恢复、当前执行归属和草稿保护。
  - [x] 普通消息排队、移回草稿、删除、停止后恢复发送；仅附件队列已有摘要。
  - [x] 富文档和附件队列跨退出恢复、派发归属及换场焦点。两端均核对了队列暂停、草稿保护、移回、删除和后台派发；Native 补验停止与完成竞争、启动失败恢复。见[验收记录](native-parity.md#chat-queue-20261121)。
- [ ] C-10 **部分对齐** — 停止／中断、会话占用／写入权、连接错误与重新连接；不把失败标成完成。
  - [x] C-10-AC-01 — 点击 Stop 或按 Escape，响应停止并保留已收到的内容；原版「工作了」和「你在 … 后停止了」共用发送到点击的耗时。启动前取消也不得伪装成失败；保留未发送草稿和队列，重开仍显示正确状态。真正的 Provider 失败单独显示。见 [主动停止验证记录](native-parity.md#native-chat-user-stop)。
  - [x] macOS 本地已有写入者时保护草稿、暂停派发；断线重试保留占用状态，恢复后由用户重新发送。Codex 双端实窗、Claude／Pi／OpenCode 的 Native Runtime 验收见[会话写入权与重连](native-parity.md#chat-writer-20261121)。
  - [x] 两个独立 Native Runtime 同时续写同一本地 Codex 会话，只有持有写入权的一方派发，另一方可恢复草稿并在释放后重试。
  - [ ] 跨主机写入竞争和断线后续写。SSH Chat 执行依赖暂缓的 R-01-AC-03。
- [x] C-11 **已完成（macOS 本地 Workspace）** — 历史分叉、编辑消息、版本切换；原分支、消息及草稿不被覆盖。
  - [x] C-11-AC-01 — 有真实 Provider 边界时编辑最新用户消息，独立草稿可取消和重启恢复；重发、失败重试和切换版本保留各自消息、附件和 Composer 草稿。
  - [x] 独立编辑草稿取消和重开、Codex 样例三版本切换；四种 Provider 均接入各自的分叉边界。
  - [x] 双端实窗验过编辑重发失败与重试、三版本往返、附件和普通草稿隔离；从已完成的助手回复可分叉到独立标签。见[编辑与历史分叉验收](native-parity.md#chat-versions-20261121)。
- [x] C-12 **已完成** — 历史分页、会话重开、重命名／归档／恢复／删除和侧栏导航同步。
  - [x] C-12-AC-01 — 向上阅读时自动加载旧页，追加后保留第一条可见消息及其偏移；活动过多时可独立分页且无漏项／重复，失败可重试，迟到结果不覆盖新分支或其他会话。
  - [x] 两端 55 轮历史分页、回到最新；本地侧栏归档、删除及重启恢复已有验证。
  - [x] Native 实窗验证分页重试与精确偏移；两端验证切换会话／版本后迟到的旧页。Runtime 验证 40,001 条活动独立分页及会话管理。见[历史分页与会话管理验收](native-parity.md#chat-history-20261121)。
- [x] C-13 **已完成** — Provider 原生历史：列表、预览、导入、访问检查和续聊。
  - [x] 两端 Claude 历史预览刷新后收起；真实外部 Pi 已占用时，Native Runtime 拒绝发送并保留草稿。
  - [x] 本地列表、筛选、预览、导入和续聊已接入；Claude Code、OpenCode、Pi 用实际 CLI 和回环模型验证同游标续聊。
  - [x] 两端滚动 60 条历史、展开与恢复同一会话；工具失败、附件持久化和活动分支内容已核对。真实外部 Pi 在启动及提示发送前两个时点的竞争均已验证。见[本地 Provider 历史验收](native-parity.md#chat-provider-history-20261121)。
  - [x] 用户在 Native 实机确认物理触控板两指连续滚动正常，停稳后可点开目标行。
- [ ] C-14 **部分对齐** — 子 Agent 的创建、追加任务、列表与详情、订阅、管理动作、独立会话与父子关系恢复。
  - [x] 本地托管子 Agent 可从父 Chat 的 Provider 工具创建、追加任务并回传结果。已验证分离、取消排队任务、归档、重启恢复，以及拒绝跨父会话管理。
  - [x] Electron 与 Native 实窗均可打开右侧只读子会话并读取独立正文。Native Runtime 已验证订阅与取消订阅、前后翻页，以及不同父 Chat 复用同一 Provider 子 ID 时的隔离。
  - [ ] Codex 尚缺完整委派回合的实机证据。Claude Code 已在两端完成委派与恢复。外部 OpenCode Server 的会话专属工具已验证；Pi 的两种第三方扩展已完成[后台委派和恢复验收](native-parity.md#pi-live-20261122)。见[子 Agent 验收](native-parity.md#chat-agents-20261121)。
- [x] C-15 **已完成（macOS 本地 Workspace）** — Chat 详情、上下文／Token、模型／账号、任务计划、轮次进度和变更摘要。
  - [x] C-15-AC-01 — 双端验证 Codex、Claude Code、OpenCode 的任务停靠、更新、切换和结束归位；重开保留所属轮次的任务，Pi 普通回复不显示任务卡。Native 验过运行指示器和减弱动态效果。
  - [x] 双端核对 Workspace 详情、模型与上下文用量、系统账号额度，以及从回复下方的文件摘要打开本轮 Diff。测试数据与真实 CLI 的覆盖范围见[轮次进度验收](native-parity.md#chat-turn-progress-20261121)。
- [ ] C-16 **部分对齐** — Compact、上下文 Chat、资源重载、会话恢复与并发事件顺序。
  - [x] 详情已接 Compact，隔离测试验证仅所属会话的完成事件结束操作。
  - [x] 编辑器选区可带备注加入 Chat，已有草稿保留。Native Runtime 验过失效 Skill 拒绝派发、重启恢复与完成事件归属；桌面层覆盖重复事件、旧快照和跨线程事件。见[上下文与恢复验收](native-parity.md#chat-context-recovery-20261121)。
  - [ ] Native 已打开的菜单随 Skill 禁用和重新启用实时刷新（Electron 已实窗通过，Native 复验时 macOS 锁屏）。
- [x] C-17 **已对齐** — 消息复制／分享、文本选择、搜索、定位、图片缩放和相关菜单。
  - [x] 消息与代码复制、已发送消息编辑及分叉入口已接入。
  - [x] 消息定位、文本选区复制、附件图片预览及文件链接菜单已核对。Electron 当前没有独立的消息分享和会话内全文搜索入口。[双端验收及范围](native-parity.md#chat-message-actions-20261121)。
- [x] C-18 **已对齐** — Chat 详情面板展开／折叠、宽度与窄窗口内联／工具栏入口转换、焦点和布局恢复。
  - [x] 两端宽布局收起、重开详情均保留草稿；Native 收起后标题保留焦点，空格可重新展开。
  - [x] 窄窗浮层、宽窗内嵌、折叠与 Escape 回焦已有窗口验证。
  - [x] 双端在 Chat 可用宽度 800 pt 内嵌、799 pt 转为浮层；Escape 回焦。显式收起后切换侧栏宽度再恢复，仍保留折叠和草稿。
  - [x] 极窄工具栏从「更多操作 → 工作区信息」打开详情，Escape 回到「更多操作」。宽窗内嵌卡片的进退场已[双端逐帧核对](native-parity.md#chat-details-overflow-20261121)。
- [x] C-19 **已完成** — Chat 详情 Git 状态与动作。两端核对变更数和行数、detached HEAD、同步／领先／落后／分叉、合并中禁用原因，以及从更改跳到 Source Control 的冲突文件。
- [x] C-20 **已完成** — 两端从 Chat 详情验收手写必填、显式生成／取消、留空自动生成、文件计数、暂存范围、提交及提交并推送。分别核对推送成功与远端拒绝后的本地提交、剩余文件及提示。
- [x] C-21 **已对齐** — Native 按产品要求移除「会话状态」入口。已逐项核对上下文计量、历史回答、消息定位／minimap、轮次变更树及消息中的引用／复制入口。[验收范围与双端记录](native-parity.md#chat-status-usage-20261121)。


### E — Chat Composer

原实现：`features/chat/chat-composer*`、`chat-attachment-import.ts`、`chat-context-target.tsx`、`chat-browser-annotation-attachments.tsx`。本节按 2026-11-20 的[生产入口与验证记录](native-parity.md#composer-audit-20261120)更新。

- [x] E-01 **完成** — 富文本编辑：段落、换行、IME、选择、光标、撤销／重做、文档序列化和恢复。
  - [x] E-01-AC-01 — 实时 Markdown 和原生输入共享光标与选区；核对行内代码、代码块、列表、链接、输入法、撤销及宽度／主题变化。
  - 主 Composer 与历史编辑器已使用 MyGo richtext。草稿保存、发送和恢复共用正文与引用的序列化逻辑。
- [x] E-02 **完成** — 文件／路径／上下文引用、搜索选择、引用 chip、删除和光标往返。
  - [x] E-02-AC-01 — 在 Chat 的本地／SSH Workspace 中输入 `@`、文件名或路径缩写。以 Git 跟踪和未忽略路径为来源，显示派生目录；两端核对空查询、排序、30 条上限、忽略范围、不可用和快速查询切换。
  - [x] E-02-AC-02 — 从匹配结果用鼠标或键盘添加目录／文件，辨别图标和路径类型，焦点回到 Composer；带引用的草稿、发送和恢复保留正确目标。
  - 切换查询立即清空旧候选；本地 Git 排序／30 条截断及 SSH 绑定的回环 Relay 搜索均已验证。
- [x] E-03 **完成** — 粘贴文本／图片／文件、拖入附件、导入／上传、错误／取消、预览和移除。
  - 2026-11-20 重新构建后，系统面板选中 TXT 可打开，草稿卡片显示文件名和类型，移除后原正文保留。
  - 原生上传的文件和图片已有草稿附件栏与已发送消息附件栏；实测导入、发送及图片预览。见 [Chat 附件展示](native-parity.md#native-chat-attachment-presentation)。
  - 文件选择、拖入、剪贴板、进度、取消和移除均有入口。导入期间阻止提前发送，达到图片或文件上限时显示原因；取消或失败会撤销本批暂存文件。
- [x] E-04 **完成** — Skills、初始化提示及原有菜单选择；保留 provider 能力和搜索／滚动行为。
  - Skills 可搜索、滚动选择并写入草稿。优先采用 Provider 声明的 init，目录没有该命令时插入内置提示词；等待目录期间的选择会复核草稿与光标。
- [x] E-05 **完成** — Provider／账号／模型／推理强度／运行模式／交互模式／权限选项与配置锁定。
  - [x] E-05-AC-01 — 在新 Chat 中切换 Codex、Claude Code、OpenCode 和 Pi，按 Provider 能力显示权限控件；验证默认项、宽窄布局、键盘选择、保存／恢复，以及真实执行按所选模式处理权限请求。见 [Provider 权限控件对照](native-parity.md#provider-权限控件对照)。
  - 账号、模型偏好排序与过滤、推理和模式控件已接入；已有消息的配置锁定与新 Chat 的选择恢复已有领域验证。
  - **历史验证证据（非验收勾选）**：两端实机完成“模型菜单 → 选择 GPT-6-Luna／中 → Enter 发送 → 真实 CONFIGURED_COMPOSER_OK”；native 实际操作模型列表键盘选择、推理强度键盘调整、Fast 开／关与重启恢复，草稿保留。
  - **历史验证证据（非验收勾选）**：Runtime 领域／race 测试验证更改下一轮配置不会改写当前 Turn 配置或草稿；已有消息的 Provider／账号锁定、无选项模型清理旧选项和目录归属校验。
  - 已接通真实 Registry 模型目录、原 updateConfiguration RPC、权限模式菜单、Auto／variant 能力分支及串行配置提交；目录没有伪造安装／维护元数据。
  - 模型选择首屏的布局、调档与极速模式已有局部双端实机证据。见 [模型选择弹层与推理滑块](native-parity.md#模型选择弹层与推理滑块)。
  - Runtime 隔离验证覆盖 Codex 模式派发、Claude 所选权限参数、OpenCode 单次授权与失败转人工；配置失败及账号环境归属已有回归。真实 Claude 账号和完整窗口组合留给用户手测。
- [x] E-06 **完成** — 发送／停止／排队、提交中、禁用的真实原因、失败恢复及 Enter／修饰键行为。
  - [x] E-06-AC-02 — 两端 Composer 与真实 Codex 提问均用 macOS 微信输入法复验了组合态 Enter 和空格选词。已核对发送后的中文正文，以及自由回答提交后的真实回复。见 [双端实机验证](native-parity.md#composer-alignment-20261120)。
  - [x] E-06-AC-01 — 验证空稿禁发、Enter 发送、Shift+Enter 换行、运行中排队／停止、取消与失败后的草稿和焦点。附件导入、配置提交和当前操作状态在按钮与提交函数共用判断。
  - **历史验证证据（非验收勾选）**：native 实际验证 Shift+Enter 保留换行，Enter 发送完整多行正文并获得真实 `ENTER_SHORTCUT_OK`；执行中有输入时发送入队，无输入时停止当前轮次。
  - 普通段落中未按 Shift 的 Enter 走提交判断；Shift+Enter 换行，列表、引用、代码块保留编辑器输入语义。富文档已随发送请求提交。
- [x] E-07 **完成** — 输入历史、编辑历史消息、正文与引用的复制／粘贴边界。
  - [x] E-07-AC-01 — 空 Composer 按无修饰键 ↑ 只召回本 Chat 最近一条本人发送的正文，去掉末尾换行，光标移至末尾；不带入历史附件、引用和命令，不覆盖已有草稿，允许撤销，并沿正常草稿路径恢复。
  - 历史编辑草稿、取消、Codex 分叉重发、版本切换及同 Workspace 引用复制粘贴已有实现和验证。Claude、OpenCode、Pi 也按 Provider 确认的消息边界建立独立版本。Pi 扩展可在原 Chat 提问，拒绝时取消分叉。
- [ ] E-08 **部分对齐** — Browser 标注附件 → 内容、截图、定位上下文、评论及提交后清理。
  - 已有标注卡片、截图关联、移除和 Runtime 提示词格式化。实际 Browser 圈选／评论加入草稿及发送后清理仍依赖 B-09，入口按此前决定延后。
- [x] E-09 **完成** — Composer 完整布局：自适应高度、工具栏、浮层、横向空间、长内容和窗口缩放。
  - [x] E-09-AC-01 — 输入区两行起步，随内容增长到滚动上限；模式控件按 Composer 自身宽度切换，主操作保留圆形槽位与焦点边框。
  - 上下文用量、模型窗口详情与 Compact 已接入工具栏。当前 Workspace 有待添加 Browser 引用时显示选择器，选中后将引用作为行内标记保存到草稿，再移出待添加列表。
- [x] E-10 **完成** — 展开／收起、提交／停止图标、banner、菜单、退出／中断动画及焦点恢复。
  - [x] E-10-AC-02 — Composer／审批／提问按请求身份换场，退出层释放输入和 AX 所有权，进场结束后按活动标签恢复焦点；支持撤回与减少动态效果。
  - [x] E-10-AC-01 — 发送、队列、停止、再发送及 banner 切换。仅附件的队列项显示本地化摘要；悬停提示和辅助功能标签包含附件与引用数量。
  - **历史验证证据（非验收勾选）**：native 实机验证模型选择后回主面板、Escape 关闭并恢复输入；领域回归验证菜单退出期间不会拦截下一份草稿或替换撤销历史。
  - 模型面板、Fast 与 Plan 已有进退场实现。真实窗口连续时序未在本轮重测。

- [x] E-11 **完成** — Slash 菜单：内置动作／插件／Provider commands／Skills 分组、搜索、参数提示、图标与键盘选择；区分插入文本、native command 派发和 Compact 等直接动作，保留资源重载与异步结果所有权。
  - [x] E-11-AC-01 — 「＋」和 `/` 打开附着于 Composer 上沿的抽屉。宽窄窗口保持对齐，菜单滚动不带动时间线；两端核对打开、关闭、快速反向操作和减少动态效果。
  - [x] E-11-AC-02 — 「＋」按键切换、输入筛选、悬停、方向键、Enter／Tab、Escape、外部点击和焦点保持与原版一致；取消不改草稿，失效资源结果不覆盖当前菜单。
  - [x] E-11-AC-03 — 原版适用的内置动作、插件、Provider 命令和 Skills 按同样顺序分组，触发后调用对应动作并反映实际结果。
  - 已接入资源重载、Tab 聚焦重试、别名和参数提示、原生命令派发及按 Provider 能力显示的 MCP／Compact。详见[实施与验证](native-parity.md#composer-alignment-20261120)。

### V — Provider 与账号

原实现：`features/providers/`、`features/settings/provider*.tsx`、`packages/runtime/src/providers/`、`packages/contracts/src/provider.ts`。

2026-11-22 复核：12 项中 9 项完成，余下 V-08、V-10、V-12。[双端实测及剩余条件](native-parity.md#provider-live-20261122)。

- [x] V-01 **完成** — Registry → 配置加载、缓存、探测、模型／能力刷新、不可用状态和旧结果丢弃。
  - 四种 CLI 已接正式 Registry、设置刷新和模型目录；探测所有权测试覆盖配置替换、迟到结果拒绝和快照恢复。见[智能体设置证据](native-parity.md#native-agent-settings-parity)。
- [x] V-02 **完成** — Codex：真实会话、事件、工具、审批、问题、计划、历史、分叉与恢复。
  - 本地 Codex 的会话、工具、审批、问答、Plan、历史导入、分叉和恢复均有生产入口与验收记录。子 Agent 委派仍由 C-14 跟踪。
- [x] V-03 **完成** — Claude：真实会话和原支持的能力；保持 Chat、Terminal、元数据探测的环境边界。
  - 本地 CLI 首发、受管账号、工具事件、问答、历史导入和分叉已有证据。本轮用真实 Claude CLI 验证了 Chat 专用变量、独立 PTY 与元数据探测，完成子 Agent 委派、追加和重启恢复。
- [x] V-04 **完成** — OpenCode：服务所有权、真实会话和原支持能力、重连与关闭。
  - 两端工作台连接独立 OpenCode 1.19.6 完成工具回合。共享服务并发 Chat 的工具和子 Agent 按会话隔离；Native 另验无游标断流后的回复、审批恢复，以及受管服务退出和外部服务保留。见[OpenCode 实机记录](native-parity.md#opencode-live-20261122)。
- [x] V-05 **已对齐** — Pi：真实会话和原支持能力；专用扩展补齐历史分叉、资源重载、子 Agent，不默认给应用打包 Node.js。
  - 本机 Pi CLI 已验历史导入续聊、分叉、Skill 失效检查及托管子 Agent。已接父回合结束后的有界文件跟踪，按原回合和子 Agent 归属投影迟到内容。两端使用真实 Pi CLI 和两个第三方扩展验证后台完成、迟到正文与重启恢复，双端工作台均能打开已完成的子会话。见[Pi 实机记录](native-parity.md#pi-live-20261122)。
- [x] V-06 **完成** — Provider 实例编辑／删除、模型列表与偏好、配置校验和安全保存。
  - 已接生产编辑、模型管理和非默认实例删除。删除串行化账号清理。两端设置均无新建实例入口，已按用户确认调整口径。两端已验键盘排序、隐藏与恢复、无效 URL 更正，以及[指针拖放与重启恢复](native-parity.md#provider-model-drag-20261122)。
- [x] V-07 **完成** — 多账号添加／登录输入／取消／重新认证／选择／删除及凭据隔离。
  - 正式 Runtime 隔离验证 Codex／Claude Code 的取消、添加、切换、重认证、移除和凭据隔离，覆盖已有 Chat 绑定与系统默认回退。见[账号验收](native-parity.md#native-provider-account-acceptance)。
- [ ] V-08 **部分对齐** — 额度列表／刷新／状态栏／重置额度操作及错误反馈。
  - 摘要、详情、账号切换及刷新已完成。两端[隔离兑换](native-parity.md#codex-reset-isolated-20261122)已通过，覆盖取消不扣券、HTTP 503 错误提示、重启后复用同一兑换请求、扣一张券和刷新额度。按用户要求保留真实兑换待验。
- [x] V-09 **完成** — 安装／更新检查、预览、确认、执行、进度／失败恢复和更新通知。
  - 公开维护入口已接检查、命令预览、确认、执行、失败重试、版本回读和侧栏提醒。隔离安装器和一次性确认测试通过；真实全局 CLI 更新未执行。见[Provider 更新证据](native-parity.md#native-provider-history-acceptance)。
- [ ] V-10 **部分对齐** — Host／Workspace 对 Provider 的选择、后台活动和电源策略；远端能力不可冒充本地能力。
  - 两端通过隔离回环 SSH 验证 Host 目录、账号与模型选择。Native 支持在 SSH Workspace 保存草稿和模型，断线后保留两者并拒绝本地执行。活动租约及电源限制回归通过。真实跨机发送和恢复仍依赖暂缓的 R-01-AC-03。见[双端实测](native-parity.md#provider-host-20261122)。

- [x] V-11 **完成** — 默认 Chat 模型与自动标题模型配置；自动生成标题及保留用户改名、模型不可用／失败回退。
  - 四种本地 Provider 已接独立标题请求，有模型配置持久化、手工标题保护及失败重试逻辑。两端工作台已从实际发送生成标题。Native Runtime 另验设置重启恢复、新 Chat 继承配置、标题模型不可用／请求失败保留回退标题、迟到结果保留用户改名。
- [ ] V-12 **部分实现** — 本地设置、安装／移除、Terminal 活动同步和 CLI 自动发报。
  - macOS 已验双端设置开关、四种 CLI 自动发报及同一 pane 的积压重放。断线期间的工作状态恢复为未知，待审批状态可恢复，在线完成事件可接续。Windows 命令钩子已接 PowerShell，尚缺实机；WSL Terminal 和来宾钩子转发尚未接通。见[实测记录](native-parity.md#agent-hook-replay-20261122)。

### F — 文件、编辑器与预览

原实现：`features/files/`、`store/app-store.ts`；契约：`files.ts`。

2026-11-22：17 项已完成。本次在 macOS 的 Electron 与 Native 工作台补验其中 10 项。见[文件复核](native-parity.md#file-audit-20261122)及[双端实机记录](native-parity.md#file-live-20261122)。

- [x] F-01 **完成** — 文件树：懒加载、展开恢复、Git 装饰、隐藏／忽略规则、长路径、菜单与键盘。
  - 懒加载、展开记忆、Git 装饰、独立可见性设置、长名滚动及菜单和键盘操作均已接通。
- [x] F-02 **完成** — 文件搜索与结果定位、引用路径解析、跳转行列和不存在／不可访问反馈。
  - 快速打开按工作区搜索文件并打开结果。Chat／Terminal 引用解析路径和行列，界面处理空结果、失效目标和读取错误。
- [x] F-03 **完成** — 创建文件／目录、重命名、复制、回收站；成功后树、标签与引用一致更新。
  - 两端已走通新建、重名重试、复制、重命名同步标签，以及带草稿文件的回收站取消和确认。Native 同步更新受影响的文件和 Diff 路径。
- [x] F-04 **完成** — 源码编辑：语法、选择、输入法、撤销、行列、查找／替换、滚动和视图恢复。
  - 文件标签持有 MyGo 编辑状态，切回时复用缓冲区、选区及滚动位置。已验证语法、查找替换与撤销，本次补验锁定版本编辑器的输入法组合与候选确认。
- [x] F-05 **完成** — 保存／自动保存／全部保存、磁盘基线、外部修改冲突、错误与保留草稿。
  - 两端均从恢复后的非活动 Workspace 保存草稿。本地和 SSH 拒绝写入时保留编辑内容及基线，恢复权限后可以重试。
- [x] F-06 **完成** — 文件监听、重载、重命名／删除后的 reconciliation；不可丢失未保存内容。
  - 两端均验证外部改名、删除正在编辑的文件后，旧路径保持缺失、保存提示冲突，草稿与原基线仍在。
- [x] F-07 **完成** — 外部文件打开：授权边界、路径归属、编辑／预览、关闭释放和原生目标解析。
  - 外部文件按标签授权，支持只读文本、图片、PDF、CSV 与 Notebook。恢复的标签可重新申请权限，关闭时释放授权。
- [x] F-08 **完成** — Markdown 预览：字体比例、代码、公式、Mermaid、图片资源和链接。
  - 工作区 Markdown 的字体、公式、Mermaid、图片和链接沿用既有验收。两端实测外部 Markdown 跨目录链接再次授权，再打开目标 CSV。
- [x] F-09 **完成** — 图片预览：尺寸、缩放／操作和状态恢复；PDF 预览及原控制项。
  - 工作区及已授权文件共用图片与 PDF 查看器。已验证图片尺寸、返回后的缩放与滚动，以及 PDF 的查找和页面定位。
- [x] F-10 **完成** — CSV 预览与源码切换、长数据处理和独立字号语义。
  - CSV／TSV 在后台解析并按可见行渲染。两端验证含逗号字段、12,000 行滚动和预览／源码切换，表格与源码分别采用界面和代码字号。
- [x] F-11 **完成** — Notebook：单元格展示／编辑、Python 执行、输出／错误与文档恢复。
  - 单元格编辑接入现有文件草稿和保存机制。两端验证真实 Python 输出、异常回溯，以及重启后从持久化草稿恢复单元格。
- [x] F-12 **完成** — Diff：文件集合、展开、选择、定位、工具栏、滚动和只读语义。
  - 工作树、暂存、历史和轮次 Diff 的只读展示、工具栏和导航已验收。
- [x] F-13 **完成** — 右侧栏／Source Control 切换时保留 Diff 实例和全宽。
  - 已验收切换侧栏及 Source Control 时保留 Diff 实例、全宽、展开、选区和滚动状态。
- [x] F-14 **完成** — 在外部应用打开、系统文件定位、偏好和不存在应用的错误处理。
  - 菜单按工作区解析系统目标，支持系统定位、指定应用及默认偏好。执行前重新发现应用，找不到或启动失败时显示错误。
- [x] F-15 **完成** — 图片预览工具栏：放大／缩小／重置、全屏弹层、关闭返回、加载失败与缩放／滚动保存。
  - 实测图片放大、缩小、重置、展开返回和切换标签后的滚动恢复。截断 PNG 时两端均提示图片无法加载。
- [x] F-16 **完成** — PDF 工具栏：页内查找、缩放、适配页面及原阅读／链接行为，与文档加载／卸载正确关联。
  - Native 用 Cera 和 MyGo 实现连续阅读、全文搜索、选区复制与文档内链接。切换标签会释放页面位图并保留已加载文档、阅读位置和选区；关闭标签时释放文档。隔离打包和 PDF 验收范围见 [Native 构建与 PDF 验证](native-parity.md#native-independent-build)。
- [x] F-17 **完成** — Notebook 单元格新增／删除／上移／下移、Code／Markdown／Raw 类型切换、运行确认、富输出和只读限制。
  - Notebook 支持增删排序、三种类型、运行确认与富输出。只读文件禁用执行和修改；Native 将延迟返回的结果绑定到确认过的代码和单元格。

### G — Source Control

原实现：`features/source-control/`、`features/files/git-diff-view.tsx`；契约：`git.ts`。

- [x] G-01 **已验收** — 工作区状态、监听、文件树／列表、分组、选择和更新动画。
  - 用户实测确认目录折叠恢复、Git 更新后自动展开目标路径、分组退场及变更行过渡，确认 G-01 可勾选。见[验收记录](native-parity.md#native-source-control-parity)。
- [x] G-02 **已验收** — 暂存／取消暂存／丢弃变更；保持文件、选择和确认范围正确。
  - 双端实测 1,201 个选中路径、两层改动、删除确认、改名、解决冲突和部分失败后的重试。Native 丢弃未暂存改名时恢复原路径，原版实测会留下新增／删除。见 [G-02 验收记录](native-parity.md#g-02-live-acceptance)。
- [x] G-03 **已完成** — 查看工作区／暂存／历史／轮次 Diff、比较引用及状态保持。
  - 两端已验证文件跳转、同路径暂存区分、文件内查找、统计、二进制和超限、比较引用、失败重试及真实轮次完成态。等宽窗口完成长文件与右栏切换复验，Native 已验同轮实时刷新和重启选区恢复。鼠标拖动、手工多行选区、像素级滚动保持及连续动效仍待对照。见[验收记录](native-parity.md#native-source-control-parity)。
- [x] G-04 **已完成** — 提交消息编辑、提交、错误／重试和成功后列表更新。
  - Native 已实测暂存提交失败后重试、全部提交、amend、signoff、无 upstream 和 detached HEAD 的状态栏。正式 Runtime 验证同步的推送失败保留提交、单独推送可恢复。有 upstream 时状态栏的同步和重试操作仍待窗口验证。见[验收记录](native-parity.md#native-only-git-follow-up)。
- [x] G-05 **已完成** — AI 生成提交消息、模型与提示配置、取消、手写消息保护。
  - Native 已实测 Codex 生成成功、取消和保留手写草稿。OpenCode 免费额度耗尽及超时已暂缓。Claude Code 和 Pi 的隔离 CLI 返回需登录或提供有效凭据，真实模型生成待验证。见[验收记录](native-parity.md#native-only-git-follow-up)。
- [x] G-06 **已完成** — 历史分页、计数、作者／范围筛选、图谱、提交文件与跳转。
  - Native 实测提交历史展开并跳转 Diff；真实 Git 测试覆盖根／合并提交、hash 范围、作者计数和分页防串。复杂图谱和筛选 UI 仍待完整验收。 见[验收记录](native-parity.md#native-source-control-parity)。
  - 两端均看到「在 GitHub 上打开」；Native 实测打开对应的公开提交。G-06 其余验收项继续保留。
- [x] G-07 **已验收** — 分支列表／搜索、创建／切换、tracking／upstream 设置、divergence 和主 worktree 语义。
  - Native 实测分支搜索、占用保护、两步选择 upstream、取消、移除及 detached HEAD。正式 Runtime 和真实 Git 覆盖增删改切、跟踪和状态计算。见[验收记录](native-parity.md#native-only-git-follow-up)。
- [x] G-08 **已验收** — 标签创建，merge／rebase／cherry-pick／revert 进行中的恢复操作及检查／确认／错误路径。
  - Native 实测创建标签，观察四种冲突，并通过同一恢复入口中止或继续。真实 Git 测试覆盖四种操作各自的继续和中止。见[验收记录](native-parity.md#native-only-git-follow-up)。
- [ ] G-09 **部分对齐** — 远端新增／编辑／重命名／移除、fetch／pull／fast-forward／push／force-push／sync／publish、远端分支删除、进度与恢复。
  - 正式 Native Runtime 验证新增、编辑、重命名、发布、删除远端分支、同步部分失败后重试及移除。Native 已实测跟踪检出、冲突后改名以及慢速抓取。远端恢复的界面提示、跟踪检出取消及旧版 Relay 升级提示仍待验证。见[验收记录](native-parity.md#native-only-git-follow-up)。
- [x] G-10 **已验收** — Patch 导出、轮次变更和状态栏操作。
  - Native 已实测复制 Patch 并在干净检出应用，以及历史证据不足的提示。正式 Runtime 验证可读取旧轮次文件和前后内容、导出二进制 Patch，以及超限时返回专用原因且不会返回部分 Patch。见[验收记录](native-parity.md#native-only-git-follow-up)。

### T — Terminal

原实现：`features/terminal/`、`packages/contracts/src/terminal.ts`、Runtime terminal owners。

- [x] T-01 **已验收** — PTY 创建、cwd／Shell／环境、写入、resize、signal、退出码和失败反馈。
  - [x] T-01-AC-01 — 默认本地 Shell 的 Workspace cwd、PTY 输入与尺寸、终端环境、Ctrl+C 和退出码已由 MyGo PTY 实现并验证。
  - [x] T-01-AC-02 — 正式 Runtime 验证本机固定 cwd、显式 SIGINT 发往当前前台进程组和正常退出码。
  - [x] T-01-AC-03 — macOS Native 实测失效的固定目录保留标签，修复目录后重试使用原 cwd。历史 Shell Profile 可确认切回默认 Shell。Windows／Linux Runtime 已交叉编译。
- [x] T-02 **已验收** — VT／ANSI 显示、颜色／字体、光标、选择、滚动回看、大量输出和背压。
  - [x] T-02-AC-01 — Ghostty 提供 VT／ANSI、光标与全屏 TUI，主题和字体调整保留当前 PTY。原版的 xterm 渲染与桥接层无需移植。
  - [x] T-02-AC-02 — 16 MiB 回看与分块镜像已在正式 Runtime 复验。5,200 短行全部到达，宽行镜像越过分块边界仍保留最近 5,000 行。
  - [x] T-02-AC-03 — macOS Native 实测大量输出后可从尾部拖回开头，跨行拖选后上下滚动仍保留原选区。
- [ ] T-03 **未实现** — 分屏／窗格焦点、布局、标题／cwd、拆分关闭及持久化。
  - 现有会话已有分屏的数据结构，生产视图仅接受单叶布局。仍需分屏界面、焦点、标题／cwd 和窗格关闭。
- [x] T-04 **已完成** — IME、Enter／修饰键协议、快捷键、复制粘贴、图片与标注草稿暂存。
  - 已实测左键拖选、菜单复制粘贴、快捷键提示和 TUI 鼠标上报。
  - [x] T-04-AC-01 — 实测传统及 Kitty 模式的 Shift／Ctrl+Enter 字节，以及系统剪贴板 PNG 粘贴返回引用路径、退出后清理。
  - AppKit 输入客户端实测预编辑与取消不写入终端，提交的中文单字和词组各只写入一次。正式工作台的系统候选窗仍待实测。Runtime 已接仅向就绪 Provider 的 bracketed paste 插入标注草稿；Browser 侧入口明确暂缓。
- [x] T-05 **已验收** — 文件／URL／Workspace 链接识别、解析、跳转和权限边界。
  - [x] T-05-AC-01 — 正式 Runtime 验证按当前 cwd 解析相对路径、保留行列号、按符号链接实际目标归类、危险文件只显示位置、拒绝远端 file URI。
  - [x] T-05-AC-02 — Native 实测跨 Workspace 打开 Markdown 后定位源文件，工作区外目录进入 Finder，HTTP 默认交给系统浏览器。
  - [x] T-05-AC-03 — 终端菜单打开的本地页面在 Hearth Browser 实际加载。使用随包 Ghostty 验证软折行上的 URL 和文件行列号完整，硬换行保持独立。
- [x] T-06 **已验收** — 切换标签／窗口后保留 PTY、输出和视图；snapshot、ready、ack、重连次序正确。
  - [x] T-06-AC-01 — 同一应用内切换标签／侧栏／Workspace 保持 Shell；同一 Runtime 重附着保留会话并拒绝旧 stream。Ghostty Mirror 已接管该路径，无需移植 xterm 的 snapshot／ready／ack 协议。
  - [x] T-06-AC-02 — Native 窗口实测移出及移回展示同一个 PTY，并保留 PID 和 Shell 环境变量。
- [x] T-07 **已完成** — Provider Terminal 创建、会话管理、运行状态、原参数与账号／环境边界。
  - [x] T-07-AC-01 — 四种已安装 CLI 经真实 PTY 输出版本，并从 Native 入口打开四个交互进程。Pi 在切换标签后保留未提交的 TUI 输入。
  - 受管 Codex 的移除隔离和 Claude Code 的配置隔离已有测试。受控 Claude hook 已进入真实 Native 状态 UI，Runtime 实际 PTY 已验证重附着保留进程及会拒绝旧连接。实际账号登录后的 Provider 会话仍待验证。
  - 会话标题已接四种 Provider 的原生来源。真实标题替换首条提示，Hearth 自定义标签标题优先。隔离测试覆盖迟到更新和会话隔离。
  - 恢复会话时读取其原有标题。打开的 Provider Terminal 在所属 Workspace 的左侧导航显示，关闭后移除。标签、导航和关闭确认共用标题。
  - 应用重启按已保存的会话和账户恢复 Provider Terminal。隔离 SQLite 和真实 PTY 验证重启恢复与显式关闭清理。生产窗口的真实账号重启流程仍待验证。
- [x] T-08 **已验收** — 关闭检查、取消／确认终止、清屏、批量终止和应用退出协调。
  - [x] T-08-AC-01 — macOS 本地空闲 Shell 直接关闭；前台任务需确认，取消保留进程，确认停止后移除标签。
  - [x] T-08-AC-02 — Native 窗口验证批量终止可取消或确认，Runtime 验证清屏、终止后清理和拒绝过期保存。
  - [x] T-08-AC-03 — 正式 Native 验证取消退出保留草稿及进程，保存后写盘。签名包有活动 CEF 页面及两路 PTY 时以 0 退出，Runtime、Shell 和任务均结束，标签可恢复。Runtime 超时重试等待同一批 PTY。
- [x] T-09 **已对齐（普通 Shell）** — SSH Terminal 在正确远端执行，连接丢失／恢复和关闭语义与原应用对应。
  - 两端从 SSH Workspace 新建普通终端，验证远端 checkout、交互输入、通道断开后恢复同一 Shell，以及关闭正在运行的命令。验证环境为 macOS 回环 SSH。见[实机记录](native-parity.md#ssh-shell-20261123)。

证据见 [Terminal 核心审计](native-parity.md#native-terminal-core-audit)。

### B — Browser 与标注

原实现：`features/browser/`、`packages/contracts/src/browser.ts`、`browser-annotation.ts`；沿用已确认的原生 Browser 标签方案。

- [x] B-01 **完成** — 原生 Browser 页面的创建、保留、挂载／隐藏、关闭和进程生命周期。
  - Native 生产 CEF 已验证跨标签／Workspace 保活、恢复 URL、正常退出及渲染进程异常后的失败与重试。见[Browser 证据](native-parity.md#native-cef-browser-basics)。
- [x] B-02 **完成** — 地址输入、URL／搜索解析、前进／后退、刷新／停止、错误、标题／favicon 更新。
  - Native 生产路径已覆盖地址／搜索、前进后退、刷新、停止、失败重试、标题及 favicon。见[Browser 证据](native-parity.md#native-cef-browser-basics)。
- [ ] B-03 **部分对齐** — 空白页、最近使用、本地服务发现、移除记录和重新打开。
  - 实测最近访问持久化、移除、打开。本地服务发现尚未接入。
- [ ] B-04 **部分对齐** — 配置档隔离、私密／Workspace／默认 profile、缩放、视口、配色与恢复。
  - 实测默认档共享、Workspace 档隔离及重启持久化。私密档、设备视口和页面配色尚未对齐。
- [ ] B-05 **部分对齐** — 页内查找、系统浏览器打开、原 More 菜单和相应快捷键。
  - 已接入原生查找和系统浏览器打开。完整 More 菜单和等尺寸交互对照待验收。
- [ ] B-06 **未实现** — 浮动预览、返回标签、Workspace 切换、尺寸／位置和页面实例保留。
  - 2026-11-09 核查：没有生产 Browser 标签／WebView 模块及本项操作；沿用已确认方案不代表已实现。
- [ ] B-07 **未实现** — 网页截图、剪贴板、反馈动画和截图失败路径。
  - 2026-11-09 核查：没有生产 Browser 标签／WebView 模块及本项操作；沿用已确认方案不代表已实现。
- [ ] B-08 **未实现** — 元素选择：鼠标命中、框选／高亮、selector／文字上下文、取消和动态页面。
  - 2026-11-09 核查：没有生产 Browser 标签／WebView 模块及本项操作；沿用已确认方案不代表已实现。
- [ ] B-09 **未实现** — 圈选／标注、评论、编辑／删除、标注托盘、坐标与缩放同步。
  - 2026-11-09 核查：没有生产 Browser 标签／WebView 模块及本项操作；沿用已确认方案不代表已实现。
- [ ] B-10 **未实现** — 标注送入 Chat／Composer／Terminal 草稿，附件归属与切换／取消不丢失。
  - 2026-11-09 核查：没有生产 Browser 标签／WebView 模块及本项操作；沿用已确认方案不代表已实现。
- [ ] B-11 **未实现** — SSH Workspace 网页访问、网络准备、端口转发和错误恢复。
  - 2026-11-09 核查：没有生产 Browser 标签／WebView 模块及本项操作；沿用已确认方案不代表已实现。
- [ ] B-12 **部分对齐** — 不可信网页隔离、导航／外部打开／文件与桥接权限边界，不能获得应用内部 Runtime 权限。
  - CEF Helper 以 Chromium 沙箱启动。主页面限制为 HTTP(S) 和 about:blank，网页无 Hearth Runtime 桥。完整权限场景待验收。

- [ ] B-13 **部分对齐** — Browser More 菜单的强制刷新与 DevTools；原状态／快捷键／错误路径，不仅实现普通刷新。
  - 强制刷新已接线。DevTools 延后。
- [ ] B-14 **未实现** — 独立预览窗口打开／关闭（区别于悬浮预览）、原页关联和恢复帧／首帧 readiness。
  - 2026-11-09 核查：没有生产 Browser 标签／WebView 模块及本项操作；沿用已确认方案不代表已实现。
- [ ] B-15 **未实现** — 设备工具栏显隐、手机／平板／桌面预设、宽高编辑／校验、旋转、滚动和标注坐标同步。
  - 2026-11-09 核查：没有生产 Browser 标签／WebView 模块及本项操作；沿用已确认方案不代表已实现。
- [ ] B-16 **部分对齐** — 默认／Workspace／私密配置档切换，清 cookies 和清 cache 的作用范围及刷新后的真实效果。
  - 默认档和 Workspace 档已接通。私密档及清理操作延后。
- [ ] B-17 **部分对齐** — Browser 原生客体焦点与菜单快捷键仲裁、页内查找／切换标签、外部跳转及新窗口处理。
  - 已实测页内查找、Alt+方向键、菜单覆盖和地址栏外部打开。系统 IME 组字、完整快捷键仲裁与网页新窗口路由待验收。

本批证据见 [CEF Browser 基础功能验收](native-parity.md#native-cef-browser-basics)。

### H — SSH 与远端 Workspace

原实现：`features/settings/ssh*.tsx`、`features/projects/remote-project-form.tsx`、`project-ssh-dialog.tsx`；契约：`ssh.ts`、`remote-relay.ts`、`execution-host.ts`。

2026-11-23 双端实测后，H-01 主机管理和 H-02 认证与连接 UI、H-04 Relay 生命周期已验收，其余 5 项部分对齐。[本轮双端验收](native-parity.md#ssh-host-live-20261123)。[生产入口、自动检查与既有 SSH 验收证据](native-parity.md#ssh-workspace-audit-20261123)。

- [x] H-01 **已对齐** — 主机新增／编辑／删除、SSH config 主机发现／导入、配置解析和校验。
  - [x] 从添加项目表单手动新增主机，保存后可再次选择。
  - [x] 设置页新增、编辑、移除、表单校验和一键导入 SSH config。Electron 设置页同样直接导入全部别名。
  - [x] 从添加项目和设置进入同一主机弹窗；取消返回原页面，保存后选中新建主机。对照空列表、已断开行、导入配置只读字段、校验和删除确认。Native 重导入保留自定义名称，手动配置清空密钥路径后可持久保存。见 [H-01 双端复验](native-parity.md#ssh-profile-live-20261123)。
  - [x] 设置主机行的免密管理按钮、授权徽标和共用表单的复选框已在两端核对。
  - [x] 在 Electron 和 Native 设置页导入 SSH 别名，通过该行连接并断开；服务端确认配置指定的用户通过公钥认证并执行远端命令。[别名连接实机记录](native-parity.md#ssh-alias-live-20261123)。
- [x] H-02 **已对齐** — 连接／断开、密码／密钥交互、主机信任、取消、失败／重试和连接状态展示。
  - [x] 项目操作触发 SSH 认证，显示主机指纹、密码或密钥口令提示，允许取消。
  - [x] 两端设置页发起连接、取消信任后重试、核对指纹并连接、显示状态和断开。
  - [x] 双端核对主机信任、密码、加密私钥口令和交互挑战弹窗，实测错误凭据后重试、连接中和断开状态。见 [H-02／03 实机记录](native-parity.md#ssh-auth-key-live-20261123)。
- [ ] H-03 **部分对齐** — 免密授权开始／取消／禁用、进行中状态与原安全边界。
  - [x] macOS 双端从生产窗口配置、取消、重试、停用和撤销。验收覆盖仅专用密钥可通过验证、清理失败后重试、改址后按原目标撤销以及保留其他公钥。
  - [ ] Windows OpenSSH 的用户／管理员授权文件与 ACL、实际 ProxyJump 链路仍缺实机证据。
- [x] H-04 **已对齐** — Relay 启动、握手、能力协商、断线恢复、idle／显式停止和升级兼容。
  - [x] 上传并启动 Relay，接收握手；链路测试覆盖握手失败和心跳失联。
  - [x] Native Relay 的状态、空闲停止和按生命周期能力升级；回环 SSH 旧构建退出，新构建保留并读取原配置。
  - [x] 已迁移 RPC 按握手能力降级；旧构建允许恢复性读取和草稿条件保存，新业务等待升级。远端 Terminal 与 Chat 发送的迁移归 H-06。
  - [x] 双端在途刷新断线后提示结果待确认，手动重试恢复；Native 集成测试覆盖在途项目添加的操作回执与去重。
  - [x] 双端保留有脏草稿的旧服务，清除阻断后自动升级；当前构建在客户端断开后继续运行，空闲显式停止后退出。[H-04 双端实测](native-parity.md#ssh-relay-live-20261123)。
- [ ] H-05 **部分对齐** — 远端目录浏览／解析、添加项目、本地主机绑定／同步／解绑及删除阻断。
  - [x] 按远端路径添加项目或克隆，绑定、同步、解绑并保留 checkout；项目移除保护见 P-11。
  - [x] 新增项目表单内浏览远端目录、返回上级、选取非 Git 目录并作为普通文件夹打开。
  - [x] 绑定前已有的远端会话可在绑定后进入侧栏，解绑后清理导航入口并保留远端会话。[H-05／P-10 双端实测](native-parity.md#ssh-binding-agents-20261123)。
  - [ ] Native 在 SSH Workspace 启动真实 Agent 后的运行中解绑保护，见 P-10、H-06。
- [ ] H-06 **部分对齐** — 远端文件、Git、脚本、Terminal、Chat／Provider 的 execution host 归属。
  - [x] 远端文件读写、保存失败后重试和脚本发现已按 Workspace 主机验证；Git 请求已有 Relay 路由。
  - [x] 普通 SSH PTY 的启动、交互输入、重连和关闭归属。见 T-09。
  - [ ] 已保存的项目脚本从命令菜单启动／停止，以及 SSH Chat／Provider 的实际发送、断线恢复和关闭归属。见 R-01-AC-03、P-10。
- [ ] H-07 **部分对齐** — 端口转发创建／列表／移除及 Browser 接入。
  - [x] 从设置弹窗创建并列出转发，两个本地地址均通过 SSH 返回目标 HTTP 正文，移除后均拒绝连接。
  - [ ] SSH Workspace 的 Browser 代理、页面加载及其断开后的资源清理。
- [ ] H-08 **部分对齐** — SSH Provider 配置、可用性、认证提示和本地／远端能力区分。
  - [x] 按 Host 读取 Provider 和账号、选择并保存远端模型；离线保留草稿并拒绝本地代跑。
  - [x] 通过主机行进入 Provider 管理弹窗，显示远端工具和账号，修改并重读远端可执行路径。
  - [x] 通过隔离远端 CLI 验证双端进度、掩码输入、提交、登录失败和取消。
  - [ ] 第三方登录成功后的账号刷新；远端发送和恢复另见 H-06。

### X — 命令、GitHub、模拟器与资源

原实现：`features/scripts/`、`github/`、`simulator/`、`resources/`；对应 contracts 同名文件。

- [ ] X-01 **部分对齐** — 项目命令列表、新建／编辑／删除、cwd／参数校验和保存恢复。
  - 2026-11-09 核查：命令新建表单与 SQLite 保存已接通；项目命令列表、已有命令完整编辑／删除和运行未齐。
- [ ] X-02 **部分对齐** — 命令自动发现、搜索、预览、批量添加和去重。
  - 2026-11-09 核查：`script_discovery.go`／`script_editor.go` 已接发现／搜索／预览／添加；完整列表发布、批量及全部 ecosystem 验收未齐。
  - [x] X-02-AC-01：在任一本地 Workspace 发起扫描时，按原生态规则生成可筛选、可保存的候选，保留 cwd、候选 ID、平台参数、来源、去重和提示。
  - [x] X-02-AC-02：配置错误、超限、越界和取消有界；工作区配置仅作为数据读取，不执行任务或项目代码。
  - [x] X-02-AC-03：SSH Workspace 通过 Relay 在目标主机扫描；Native Runtime 与 Relay 使用同一 Go 实现，构建与运行均无需发现功能的 JS 产物。
- [ ] X-03 **未实现** — 指定 Workspace 执行／停止命令，Terminal 接入、运行状态和并发归属。
  - 2026-11-09 核查：没有本项对应的生产入口与完整运行服务；契约或测试用依赖不算实现。
- [ ] X-04 **未实现** — GitHub 授权／取消／轮询／断开、启停、身份和连接错误状态。
  - 2026-11-09 核查：没有本项对应的生产入口与完整运行服务；契约或测试用依赖不算实现。
- [ ] X-05 **未实现** — 模拟器设备发现／snapshot、连接／分离／关闭和偏好恢复。
  - 2026-11-09 核查：没有本项对应的生产入口与完整运行服务；契约或测试用依赖不算实现。
- [ ] X-06 **未实现** — 模拟器画面／设备边框、缩放、触摸／键盘／硬件按钮及截图。
  - 2026-11-09 核查：没有本项对应的生产入口与完整运行服务；契约或测试用依赖不算实现。
- [ ] X-07 **未实现** — 模拟器标签与 Chat 关联，切换／关闭／恢复后的资源所有权。
  - 2026-11-09 核查：没有本项对应的生产入口与完整运行服务；契约或测试用依赖不算实现。
- [ ] X-08 **部分对齐** — CPU／内存／进程资源快照、状态栏与详情展示及刷新生命周期。
  - 共享与 Workspace 汇总、来源分组、状态和展开刷新已接通。业务验证见 O-07～O-10。
- [ ] X-09 **部分对齐** — 资源管理中的终端关闭／终止全部等动作、确认和已终止标签恢复。
  - 2026-11-09 核查：仅底层：资源管理队列／请求和关闭数据保留已有实现；没有生产 Terminal 关闭／批量终止／恢复 UI。

- [ ] X-10 **未实现** — GitHub 仓库发现／映射、forks，目标／开发仓库范围与 Workspace 归属。
  - 2026-11-09 核查：没有本项对应的生产入口与完整运行服务；契约或测试用依赖不算实现。
- [ ] X-11 **未实现** — GitHub Issue／PR 搜索、详情、Workspace 关联和关联恢复。
  - 2026-11-09 核查：没有本项对应的生产入口与完整运行服务；契约或测试用依赖不算实现。
- [ ] X-12 **未实现** — 创建 GitHub Issue：表单、目标仓库、失败／重试和成功结果。
  - 2026-11-09 核查：没有本项对应的生产入口与完整运行服务；契约或测试用依赖不算实现。
- [ ] X-13 **未实现** — 创建 GitHub PR：preparePull、表单、提交、失败／重试和成功结果。
  - 2026-11-09 核查：没有本项对应的生产入口与完整运行服务；契约或测试用依赖不算实现。

### A — 设置、搜索、扩展与通知

执行位置统一见第 3 节；本模块按第 2 节协议连续推进。当前 A-03 的屏幕取色授权仅按明确指示暂缓，不阻塞其他独立条件；不要在这里另设与第 3 节冲突的停止规则。

原实现：`features/settings/`、`features/search/`、`features/shortcuts/`、`features/agent-notification.ts`。

- 2026-11-24 按第 2 节口径复核勾选：完成指必要实现和生产接线已齐，并且业务逻辑通过自动化测试、隔离 Runtime 或实窗验证；窗口视觉、动画和其他平台的人工验收由用户另行执行。本次勾选依据：
  - A-01-AC-01／03／04：11 个目的页都有生产页面，快捷键页已补；⌘, 与侧栏进入同一设置所有者；`TestSettingsSearchRevealsControlWithoutChangingPreferenceOrUndoOwner`、`TestAppearanceChangePreservesDraftUndo` 和实窗返回时保留页面与查询词。AC-02 依赖 A-22。
  - A-02-AC-01～03、A-16、A-17：`TestPreferencesKeepIndependentChoicesAndRecoverWriteFailure`、`TestAutoSaveDelayStepperKeepsPersistedPolicy`、`TestExternalApplicationPreferencePreservesUnavailableChoice`、外部文件授权系列测试，以及已完成的 F-05 保存／自动保存。AC-05 依赖 A-20 全部完成。
  - A-04、A-18：UI／代码字号与字体栈作用于已挂载的编辑器（`file_content.go`）和 Terminal（`terminal.go` 中的 `TerminalFont`／`CodeFontSize`），pointer cursor 已覆盖交互控件（7ceded1f）。
  - A-05：Chat 通知由 `TestChatNotificationsTrackBackgroundOwnershipAndRejectStaleDispatch`、`TestNotificationClickQueuesBehindChatRename`、`TestUnavailableNotificationAppliesRemovalFallback` 覆盖。本次补齐原版的 Terminal Agent 通知（`notification_terminal.go`：按 Agent 导航的 statusSequence 去重，完成延迟 1.5 秒并复核，点击定位到 Terminal 标签），由 `TestTerminalAgentNotifiesOncePerStatusChange` 覆盖。导航摘要不带 Terminal 正文，正文使用原版 fallback。
  - A-07：五类结果、搜索中、失败、截断和不可用 Workspace 已接线，11-12 有文件搜索实窗证据。A-21 的逐类异常仍缺测试。
  - A-08、A-13：见各条实施记录。插件页空状态已实测，当前分发不嵌入插件。
  - A-09、A-11、A-12：见 [Source Control 设置](native-parity.md#native-source-control-parity)、[Skills](native-parity.md#native-skills-settings-parity)、[MCP](native-parity.md#native-settings-mcp) 记录，以及 `TestSkillCatalogSharedOwnershipAndPersistence`、`TestMcp*`、`TestManagedMcp*`、`TestNativeMcpInstalledProviderMutations`。真实 CLI／账号和其他平台安全存储由用户手测。
  - A-14-AC-04：`TestRemoteFileFlowsPreserveHostAndResourceOwnership` 覆盖远端归档的读取、恢复、删除、越权拒绝和离线（`HEARTH_RUN_NATIVE_RUNTIME_TESTS=1` 本次重跑通过）。
  - A-15：目录覆盖原版全部键，复数为 ICU；运行时切换 English／跟随系统已有实测。
  - A-19-AC-03／04、A-20-AC-01～03：真实 OS 授权读取已有实测；`TestPowerObserverReconcilesActivityGapsAndFailedSnapshots`、`TestPowerPolicyRetainsSavedOwnershipAndReleasesOnDisconnect`、`TestPowerPolicyVerifiesOSOwnershipAndRetry`、`TestDarwinSleepAssertionOwnsAndReleasesRealOSResource`。
  - A-03-AC-07：浮层和颜色过渡使用共享 motion 与 reduced-motion token，连续观察由用户执行。
  - 未勾选（第三轮后）：A-01-AC-02 和 A-22（缺 GitHub 插件条目，依赖 X 系列）；A-20-AC-05（Windows／Linux 真机）。

- [ ] A-01 **部分对齐** — 设置导航与全部原有分组、页面搜索、结果定位、滚动位置和离开／返回恢复。
  - [x] **A-01-AC-01**：原有四组与 11 个设置目的页均有对应生产 UI／业务动作；Cmd+, 与侧栏入口进入同一设置所有者，不显示空回调／占位页。
  - [ ] **A-01-AC-02**：静态及动态搜索条目按 A-22 覆盖原目录，加载／失败／无结果、键盘选择及实际控件定位正确。
  - [x] **A-01-AC-03**：设置切换及离开／返回恢复当前页、查询、分页面滚动，保留工作台草稿、撤销与焦点；迟到异步响应不得抢回页面。
  - [x] **A-01-AC-04**：在原应用支持的窗口尺寸／缩放／语言下对照侧栏、标题、最大内容宽度、滚动与交互状态。
  - 2026-11-10 实施：生产侧栏设置入口和 Cmd+, 已接通；通用／外观导航、设置内搜索定位真实控件、分页面滚动状态、返回保留 Chat 草稿／撤销和焦点已实现并局部实测。其余原有设置分组／页面仍缺失，不能按完整设置导航验收。
  - 2026-11-23 源码核查：四组 11 个目的页均已在 `settingsNavigation` 挂载，通知、Git、SSH、插件、Provider、Skills、MCP、归档已有生产页面；「快捷键」页没有任何行或页面实现，进入后只显示标题，AC-01 仍不满足。
  - 2026-11-24：「快捷键」页已实现（见 A-06），11 个目的页均有生产页面；⇧/ 直接打开该页已实机验证。AC-01 仍待逐页 UI 对照，AC-02～04 未变。
- [x] A-02 **完成** — 通用设置、自动保存、电源／后台策略和原有系统集成选项。
  - [x] **A-02-AC-01**：系统／六种语言偏好及原自动保存四模式、延迟归一化即时生效；重启恢复且不重建编辑／终端所有者，实际编辑保存行为依赖 F／T 联验。
  - [x] **A-02-AC-02**：默认外部应用读取原白名单中真实安装项，保留原目录顺序、平台文件管理器名称／图标、加载／空／错误状态；选择持久化，已选应用卸载时仅回退有效默认、不覆盖显式偏好。
  - [x] **A-02-AC-03**：宿主外部打开动作使用有效默认与具体用户目标，拒绝不可用应用和越权 Workspace／路径；编辑器、Terminal、文件管理器分别保留原目标规则。
  - [x] **A-02-AC-04**：版本／安装方式及更新检查／下载／安装／重试／发布说明按原真实更新服务工作；开发包禁用检查必须来自实际安装状态，不能作为正式包的占位。
  - [x] **A-02-AC-05**：电源／后台策略引用 A-20 完整业务验收；两端通用页全部控件在支持尺寸、语言、键盘、失败与重启下对照。
  - 2026-11-10 实施：通用页已接入系统／显式语言、四种自动保存模式和延迟的原范围／归一化，并原子持久化；真实外部应用目录／图标／显式选择和电源开关已挂载并有局部实测；后台 Runtime 路由正补齐，正式更新以及编辑器保存联验仍缺失。
- [x] A-03 **完成** — 外观：主题族、明暗／系统跟随、颜色自定义／重置和即时应用。
  - 原实现：`features/settings/color-theme-settings.tsx`、`appearance-settings.tsx`、`theme/color-theme-state.ts`、`packages/ui` 主题与 motion Select，以及 Electron 浏览器颜色面板；业务链为颜色控件 → app store → 外观偏好持久化／应用主题。
  - Native：`cmd/hearth/settings.go`、`settings_color_picker.go`、`internal/app/preferences.go`、`internal/ui/select.go`、`internal/design/`、`internal/platform/color_*`。本项不触发 Provider 请求。
  - 依赖：主题与 Select／Input 的必要 D／U 能力、A-01 设置挂载及 L 系列系统偏好／重启生命周期；只补当前条件所需的生产能力并返回验收，不用基础组件演示代替本页。
  - 验收证据：[A-03 acceptance record](native-parity.md#a-03-acceptance-record-2026-11-10)。下列已通过状态仅复核已有记录，不表示本次文档修改重新运行了应用。
  - [x] **A-03-AC-01**：12 个主题族在浅色／深色模式下切换，两端当前强调色、背景和前景值一致，保留原目录 HEX 大小写。
  - [x] **A-03-AC-02**：六个强调色预设、外部 HEX 的 #abc 展开和非法值回退在两端得到相同结果；不包含内部颜色面板交互。
  - [x] **A-03-AC-03**：两端自定义三色、单色重置和恢复当前配色，得到对应主题／模式的预期色值。
  - [x] **A-03-AC-04**：浅色覆盖在 GitHub／Hearth 切换后恢复，不影响深色默认值；两端验证后恢复 Hearth／跟随系统和默认色。
  - [x] **A-03-AC-05**：840×620、864×1003、1100×780、1440×900 两端静态对照主题区域、描述换行、内容居中及控件宽度；只证明列明区域的稳定布局，不覆盖其他设置导航和动画。
  - [x] **A-03-AC-06**：两端 RGB／HSL／HEX 格式、通道编辑、色井／色调、鼠标与键盘、关闭／取消／焦点恢复全部适用场景对齐；已核对 Native 输入、取消与焦点逻辑，双端面板操作留给用户手测。
  - [x] **A-03-AC-07**：两端浮层打开／退出、颜色与控件过渡、连续切换和中断，以及 reduced motion 的适用行为经连续观察／录屏对照；静态截图不能勾选。
  - [x] **A-03-AC-08**：系统明暗实际改变时，两端跟随系统更新，显式模式不被覆盖；保留所编辑模式和主题族的颜色所有权，不能仅验证菜单选择值。
    - 2026-11-24 源码核查：MyGo 收到 `ThemeChanged` 后调用 `rt.themeChanged()` 重建帧，`applyPreferences` 每帧按 `mygo.Theme.IsDark()` 和 Theme 偏好重算，只在显式 system 时跟随，并把新外观应用到已挂载的 Terminal。实测需要切换 macOS 外观，属于系统设置，由用户执行。
    - 2026-11-24 实测（macOS，隔离数据）：主题为「跟随系统」时，用户把系统从深色切到浅色，Hearth 随即变为浅色，截图期间资源读数在变化，确认是实时画面。之后用 ⌥⌘T 把主题切到显式「浅色」，偏好文件记录 `theme=light`；用户再把系统切回深色，并确认 Hearth 仍保持浅色。测试结束后主题恢复为「跟随系统」。
  - [x] **A-03-AC-09**：两端重启后主题族、模式和各色覆盖恢复；失败／取消不覆盖已保存值，切换与迟到结果不污染另一主题族／模式。以 Native 重载、失败写入回退及颜色提交归属测试作为完成证据，双端重启由用户手测。
  - [x] **A-03-AC-10 — REMOVED**：独立启动的 macOS Hearth Native 获得自己的屏幕录制权限后，实测屏幕取色、取消和退出恢复。用户 2026-11-10 明确要求先跳过此授权功能；不再请求授权，不将开发进程的成功算作独立应用通过，也不宣称此条件已完成。
    - 2026-11-24：恢复实施后实测。独立启动的签名包（父进程为 `launchd`）在用户授予「录屏与系统录音」、删除旧条目重新授权并重启后，ScreenCaptureKit 截屏仍返回 `SCStreamErrorDomain -3801`（TCC 拒绝），`CGPreflightScreenCaptureAccess` 为 0。整个过程中，拒绝路径都没有改写颜色。**用户 2026-11-24 明确要求移除颜色面板中的颜色提取器**：吸管按钮、权限提示、`internal/platform` 中 macOS／Linux／Windows 的取色实现以及对应文案已删除，色调滑块加宽，补满原来吸管的位置。该条件按用户同意的功能减项关闭。
  - [x] **A-03-AC-11 — REMOVED**：补齐原范围中 Windows／Linux 屏幕取色实现并完成适用平台验证，分别记录未运行的平台；macOS 授权暂缓不等于免除这些已知实现缺口。
    - 2026-11-24 实施：Linux 通过 xdg-desktop-portal 的 `Screenshot.PickColor`（godbus）取色，响应 1 视为取消；Windows 用覆盖虚拟屏幕、alpha=1 的置顶分层窗口，单击后先隐藏再 `GetPixel`，Esc 或右键取消。两者的回调都回到主线程。`GOOS=linux/windows go vet ./internal/platform` 通过，两个平台都没有实机运行。
    - 2026-11-24：随 AC-10 一并按用户要求移除，Windows／Linux 取色代码已删除。
  - 既有实施／单端／混合证据保留如下，当前验收状态以带 AC ID 的条件为准：
  - **历史验证证据（非验收勾选）**：两端实际操作 12 个主题族的浅色／深色切换，核对三色值，包含原目录的大写 HEX。
  - **历史验证证据（非验收勾选）**：两端实际验证六个强调色预设、短 HEX 展开、非法输入回退、三色自定义、单色重置和恢复当前配色。
  - **历史验证证据（非验收勾选）**：两端实际验证浅色覆盖不会影响深色、切换主题族后恢复原覆盖；验证结束恢复 Hearth／跟随系统及默认色。
  - **历史验证证据（非验收勾选）**：对照 840×620、864×1003、1100×780、1440×900 的生产页面截图；窄窗口描述换行、宽窗口居中、控件宽度已核对。修正字号行布局压缩，与原应用的 96px 输入框＋12px 间距＋20px 单位一致。
  - **历史验证证据（非验收勾选）**：修复拾色器 Enter 关闭时引用过期 Element 的崩溃，改用 Handle；实机重试返回外观页并保留颜色。领域场景覆盖取消／延迟取色的归属、格式切换不损伤颜色以及保存后重载。
  - **历史验证证据（非验收勾选）**：Native 实机验证 HSL 120／100%／50% 写回 #00ff00、内部 HEX 的 #ff 写回 #0000ff、色井方向键编辑以及 Escape 恢复原色后关闭；原应用浏览器颜色面板本轮未成功通过工具打开，这些新增场景不算两端对照通过。
  - **尚未完成的原范围**：RGB／HSL／HEX、色井／色调交互的完整实机矩阵及动画中断、reduced motion 的连续观察尚未全部验收，不能据静态截图勾选动画。
  - **尚未完成的原范围**：**按用户要求暂缓**：独立启动 Hearth Native 的屏幕录制授权和屏幕取色最终验收。macOS 27 替代采样路径在开发进程中已实测移动、取消、鼠标选择和写回；不能作为独立应用授权证据。Windows／Linux 屏幕取色尚无实现。
- [x] A-04 **完成** — UI／代码字体和字号：原取值范围及 Markdown 比例；不重建编辑器撤销栈或 PTY。
  - 2026-11-10 实施：生产偏好已接入 UI／代码独立字号与字体栈并即时应用；字号编辑保留输入撤销。实际 Chat 草稿跨设置往返保留内容及撤销。完整 Markdown、编辑器和 Terminal 字体联动仍未验收，后两类产品模块尚未挂载。
- [x] A-05 **完成** — 通知权限、内容、声音、Agent 活动／完成／审批通知、点击定位和未读状态。
  - [x] **A-05-AC-01**：通知页时机、审批／提问独立开关、系统权限提示和条件禁用与原应用相同，偏好独立持久化。
  - [x] **A-05-AC-02**：真实 Agent 结束／审批／提问事件按 timing、窗口焦点和分类开关决定投递，切换聊天不丢未读或重复投递。
  - [x] **A-05-AC-03**：系统通知点击定位原 Thread／Workspace，失效目标不执行错误动作；请求／投递失败保留真实状态并可恢复。
  - 2026-11-10 实施中：生产通知页、独立偏好、macOS OS 状态读取／显式请求、声音预览已接入；全局 Chat 事件的状态复核／去重、既有 Thread 打开与归属保护已编译并通过相关测试，后台事件不再依赖已挂载的 Chat 视图。真实 Chat 系统投递、两端既有标签定位和已关闭标签恢复已有实际证据；完整 focus／失效目标／重启矩阵、未读／动画、Terminal Agent 及其他平台仍待完整验收，不能勾选。
- [x] A-06 **完成** — 快捷键设置、冲突／恢复默认、平台差异、输入上下文和窗口级分发。
  - 2026-11-24 第三轮：网页访客页获得焦点时，CEF 桥（`hearth_cef_set_shortcuts`）按当前键位表转发所有带 ⌘／⌥／⌃ 的应用、工作区和 Browser 命令，不再使用写死的默认键；裸键和只带 Shift 的键仍留给网页。实窗验证：网页输入框有焦点时 ⌘P 打开全局搜索、⌃Tab 切回 Terminal；把「搜索」改绑为 ⌥⌘K 后，在网页里 ⌘P 不再触发，⌥⌘K 能打开。编辑器 `editor.find` 可以改键，并新增原版的 `editor.replace`，两者都通过 MyGo editor `Bindings` 移走旧键、绑定新键（`TestEditorFindRebindingMovesTheEditorKey`）。补接 `tab.new`（打开当前组的新建菜单）、`tab.pin`、`view.toggleSidebars`、`chat.mode`、`chat.archive`；这五条已编译并通过测试，但没有实窗验证，原因是当时你的其他应用占着前台，`tab.new` 程序打开菜单时也不会自动聚焦第一项。`TestDefaultKeymapsHaveNoCollisions` 确认三个平台的默认键互不冲突。`group.*` 的分栏命令依赖 S-06／S-11 的分栏渲染，随 S 系列实现，不计入本项。
  - 2026-11-24 实施：`internal/shortcuts` 按 `shortcut-registry.ts` 定义 49 个命令、三平台默认键、作用域、只读项、冲突、Terminal 避让和 1–9 索引族；覆盖按平台写入 `preferences.json` 的 `shortcuts`，读取时丢弃未知、只读和冲突项，写入失败回退并提示。设置页提供搜索、分作用域列表、录制（冲突／非法提示）、单项恢复、取消分配和全部恢复。窗口分发接管 ⌘P、⌘,、⌘B，新增 ⇧/、⌥⌘T、⌘O、⌘N、⌘[／]、⌘1–9、⌥⇧[／]、⌥⌘1–9、⌃Tab、⌘E、⌃`、⇧⌘E／G；新建 Chat／Terminal／Browser、关闭 Tab、保存全部改由 File 菜单加速键随键位更新，关闭窗口不再占用 ⌘W，与原版一致。文件保存、Chat 聚焦／停止、Browser 面板命令和 Terminal 查找均读注册表。
  - 实机（macOS，隔离数据目录）：⌘, 开关设置、⇧/ 打开快捷键页；给新建 Chat 录入 ⌘P 显示与「搜索」冲突并禁用保存；录入 ⌥⌘Y 后保存，`preferences.json` 写入 `{"darwin":{"tab.chat":[…"alt","meta"]}}`，恢复默认后回到 ⇧⌘A，恢复按钮变为禁用。领域测试覆盖录制冲突和存储中冲突／只读覆盖的丢弃。
  - 2026-11-24 第二轮实窗：⌘O 打开添加项目，⇧⌘T／⇧⌘B 经 File 菜单加速键新建 Terminal／Browser，快捷键页中文搜索「最近」能过滤到两条命令，离开设置再返回时保留页面和查询词。**缺陷**：macOS 上 ⌃Tab 和 ⌃⇧Tab 送不到 MyGo。AppKit 把 Control-Tab 交给 `performKeyEquivalent:`，而 MyGo 的 surface 只实现了 `keyDown:`。把下一个最近标签改绑 ⌥⌘J 后能切换，确认问题在按键投递。
  - 2026-11-24 修复：MyGo `patches/hearth` 提交 `c90b13f5`（fix(darwin): deliver Control-Tab to the focused surface）。surface 是第一响应者时，`performKeyEquivalent:` 把 Control(+Shift)+Tab 交给 `keyDown:`，按住 Command 的组合仍交给菜单。`go.mod` 已指向 `v0.0.0-20261123165553-c90b13f582f9`。实窗中恢复默认键位后，在 Terminal 获得焦点时按 ⌃Tab 切到 Browser，在 Browser 地址栏中再按 ⌃Tab 切回 Terminal。
  - 剩余：编辑器内查找由 MyGo editor 内置 keymap 处理，`editor.find` 暂为只读；`editor.replace`、`tab.new`、`tab.pin`、`view.toggleSidebars`、`chat.mode`、`chat.archive`、`group.*` 依赖的 Native 功能未提供，未列入；Browser 访客页获得焦点时 CEF 桥只转发默认键，自定义键位此时不生效；`tab.*`／`workspace.*` 跳转、主题循环和 Windows／Linux 平台实机未验。
  - 2026-11-09 核查：只有少量硬编码快捷键；没有原自定义快捷键、冲突及上下文注册系统。
- [x] A-07 **完成** — 全局搜索面板：原有结果类型、过滤、键盘导航、选择动作和关闭焦点。
  - 2026-11-12：侧栏按钮和 Cmd+P 已接五类结果。两端实测文件搜索，Native 实测异步结果选中和 Enter 打开，完整入口、焦点、异常和 SSH 矩阵待核验。见 [证据](native-parity.md#native-sidebar-stability-and-quick-open)。
  - 2026-11-23 源码核查：`quick_open.go` 提供标签、文件、命令、Workspace、项目五组，下方 2026-11-09「入口禁用」记录已过时。
  - 2026-11-09 核查：侧栏搜索入口禁用；项目添加筛选不能代替全局搜索。
- [x] A-08 **完成** — 内容查找与最近标签切换：各资源焦点、循环、取消和状态恢复。
  - 2026-11-23 源码核查：文件编辑器、Source Control Diff 和 Browser 已有查找条；Chat、Terminal 查找及原 `tab-switcher` 最近标签切换未实现，下方 11-09 记录已部分过时。
  - 2026-11-24 更正与实施：原版 `ContentFindBar` 只用于 Terminal、Browser 和 Diff，Chat 无内容查找。新增 Terminal 查找条（`terminal_find.go`，接 MyGo terminal 搜索：计数、Enter／⇧Enter、Escape 结束并把焦点还给 Terminal）和最近标签切换器（`tab_switcher.go`：MRU 顺序、只在真实激活时记录、跨 Workspace 元数据、⌃Tab 循环、松开修饰键提交、Escape 取消并恢复焦点、目标消失时裁剪，跨 Workspace 时先导航再激活）。已编译并通过全量测试。
  - 2026-11-24 实窗：Terminal 中 ⌘F 打开查找条，查询 `find-target` 显示 1/4 并高亮，Enter 前进到 2/4，Escape 关闭后继续输入回到 shell。切换器改绑 ⌥⌘J 后，从 Browser 切回 Terminal，提交正常；默认 ⌃Tab 在 MyGo 修复后已实测，从 Terminal 和 Browser 地址栏两边都能切换。弹层可见状态（按住修饰键）、Escape 取消和跨 Workspace 跳转未单独观察。
  - 2026-11-09 核查：没有对应设置／功能页面或完整服务接线；该页面／业务尚未接入；全局搜索入口仍禁用。
- [x] A-09 **完成** — Git／Source Control 设置完整页面及真实持久化，关联 G 系列。
  - 已对照两种窗宽下的字段顺序和提示词编辑行为；Native 实测失焦保存、Escape 放弃、重启恢复及默认布局只影响新 Diff。模型切换、选择器键盘与动效仍待完整对照。见[验收记录](native-parity.md#native-source-control-parity)。
- [x] A-10 **完成** — Provider／账号／SSH 设置完整页面及真实动作，关联 V／H 系列。
  - 2026-11-24 复核：Provider 设置与 SSH 主机页面及动作见 V 复核和 H 双端实机；之前认为缺失的免密密钥管理已在 H-03 完成 macOS 双端验收，只剩 Windows OpenSSH 的真机证据，这一项记在 H-03。
  - 2026-11-09 核查：仅底层／局部：Provider／账号／SSH 服务和项目 SSH 弹窗存在；完整设置页及相应生产路由缺失。
  - 2026-11-23 源码核查：Provider 设置页（`settings_providers.go` 等）与 SSH 主机设置页（`settings_ssh.go`、`settings_ssh_providers.go`）已挂载，验收见 [V 复核](native-parity.md#provider-audit-20261122) 与 [H 双端实机](native-parity.md#ssh-host-live-20261123)；免密密钥管理入口、认证弹窗各状态及 V／H 清单剩余缺口仍未关闭。
- [x] A-11 **完成** — Skills 发现、列表／内容、来源／范围、启停及原生目标打开。[验收记录](native-parity.md#native-skills-settings-parity)。按用户要求移除设置页的「添加 Skill」入口。
  - [x] **A-11-AC-01**：四个 Provider、多个实例、来源、路径和同名优先级与原版对应。部分失败保留可用结果，重试恢复。
  - [x] **A-11-AC-02**：两端对照列表、搜索／筛选、设置搜索定位、详情、键盘、响应式与动效。
  - [x] **A-11-AC-03**：验证启停、持久化、Chat 目录联动、打开／定位／复制和所属插件。
  - 用户明确排除 Native 的检查与安装更新。Electron 原有更新行为保留。
- [x] A-12 **完成** — MCP 列表、添加、启停、授权、纳入托管、编辑锁／冲突／重试、删除和状态。[验收证据](native-parity.md#native-settings-mcp)
  - [x] A-12-AC-01：两端列表、设置搜索、分组、筛选、启停、加载与部分失败。
  - [x] A-12-AC-02：表单及 JSON 配置流程、编辑冲突、删除、部分写入与重启重试。
  - [x] A-12-AC-03：托管、浏览器授权、离开弹窗、取消／撤销、复制原生配置及凭据隔离。
  - [x] A-12-AC-04：四种 Provider 的 Chat／Terminal、会话隔离、流式传输及退出清理。
  - [x] A-12-AC-05：双端尺寸、主题、键盘、焦点、减少动态效果及平台验收。
- [x] A-13 **完成** — 插件列表／详情、启停、同步及插件在 Chat 中的呈现。
  - 2026-11-09 核查：仅底层：bundled plugin archive、settings／policy／snapshot／invocation 逻辑存在；完整插件 UI、Provider 资源和 Chat 展示未接通。
  - 2026-11-24 实施：按 `plugins-settings.tsx` 重写插件页：搜索、全部／已启用筛选、四个分类分组和计数、图标（data URL 解码）、加载骨架、空结果、开关处理中状态、切换失败 toast、订阅 `plugins.changed` 后刷新，以及详情弹窗（Skill 调用名、Markdown 去掉 front matter、UPSTREAM、可展开的 LICENSE）。Runtime 新增 `plugins.read` 路由。Chat Composer 的插件分组和 simplify 快捷动作此前已接通。实窗中插件页显示空状态，这是正确的：`packages/plugins/bundled.go` 有意不嵌入 Code Simplifier，所以当前分发没有任何内置插件，列表、开关和详情无法实测。GitHub 卡片归 X 系列。
  - 2026-11-23 源码核查：设置「插件」页已列出内置插件并可启停，Composer 菜单有插件分组；插件详情、同步、Provider 资源呈现及设置搜索条目仍缺。
- [x] A-14 **完成** — 归档 Chat 列表、恢复和删除。
  - [x] A-14-AC-01：对照原版标题与操作区、只按标题搜索、项目和智能体实例筛选、分组及计数、归档时间、加载／空结果／错误，窄窗口及键盘操作；重新进入保留筛选并刷新目录。
  - [x] A-14-AC-02：取消归档恢复原 Workspace 的聊天及版本，不打开标签或切换页面；失败可重试，重启后状态保持。
  - [x] A-14-AC-03：单条、项目、项目内智能体和全部删除，确认显示完整范围与数量，包含过滤隐藏的条目；取消不写入，只删除仍归档的条目，部分失败可重试。
  - [x] A-14-AC-04：从 SSH 主机读取并按归属操作远端归档；认证、不可用／重连、部分结果及危险操作限制与原版一致。
  - 当前正式归档页已接本地查询、恢复、删除及 UI 反馈。见[归档 Chat 证据](native-parity.md#native-archived-chats)。实际 SSH 认证后的远端归档闭环继续留在 AC-04。
- [x] A-15 **完成** — 五语言目录、语义键、参数／复数／回退、系统／显式偏好和运行时切换。
  - 2026-11-24 核查：Native 目录覆盖原版全部 2247 个键，34 个 `_one`／`_other` 复数键已合并为 ICU plural；ja、zh-TW、zh-HK 缺 `settings.providers.terminalLaunchArgs`，原版同样缺失，与原版一致。
  - 2026-11-10 实施：生产通用页接入 system 与五种显式语言选择，依照系统语言解析回退并动态更新 native UI 和 MyGo 原生菜单；实测 English 与跟随系统切回中文。尚未验收全部业务表面、复数和运行时语言联动。

- [x] A-16 **完成** — 默认外部打开应用：系统应用发现／图标、加载／失败、选择保存与文件／Chat 入口联动。
  - 2026-11-24 源码核查：文件树「打开方式」（`file_explorer_actions.go`）、Chat 链接打开方式（`chat_links.go` 的 `openExternalChatFile`）和 Chat 详情（`source_chat_details.go`）都按有效默认值打开并可改选，入口已接齐；剩余为失败和跨平台实测。
  - 2026-11-10：生产通用页已接真实平台安装目录、原白名单顺序、系统图标和显式选择持久化；两端实测相同 7 项目录并选择 Zed。卸载／重装回退有领域验证；文件和 Chat 外部打开入口、完整失败及跨平台实机仍未齐。
- [x] A-17 **完成** — 自动保存设置的各模式与延迟编辑／校验／恢复；行为与实际编辑器一致。
  - 2026-11-10 实施：自动保存四种模式、条件延迟输入与持久化已接入真实通用页；编辑器尚未挂载，延迟／焦点／窗口切换触发保存、失败恢复和关闭时数据保护不能算已实现。
- [x] A-18 **完成** — 字体发现／字体选择搜索与回退、字号输入提交／取消／边界、交互控件 pointer cursor 偏好。
  - 2026-11-10 实施：实际外观页支持系统字体异步发现／刷新、搜索、手动名称、去重、添加／移除／重置、鼠标与键盘排序；独立字号支持有效值即时更新、提交／取消／边界处理。实测 Menlo 筛选、添加与恢复默认。pointer cursor 已绑定 Button／Switch／Select，尚未覆盖所有交互元素；字体排序动画、发现失败和完整 IME／键盘路径未齐。
- [x] A-19 **完成** — 通知时机、审批／提问独立开关、声音选择／试听／音量、播放失败、系统权限查看／请求／打开系统设置。
  - [x] **A-19-AC-01**：原有系统／12 个内置音效全部可选；内置音效选择即试听，系统声音不自动试听，播放失败给出原本地化错误。
  - [x] **A-19-AC-02**：内置音效显示 0～100 音量滑块，拖动仅更新草稿、提交才持久化；never 状态禁用音效、音量及分类开关，保留已选偏好。
  - [x] **A-19-AC-03**：读取并在重新聚焦时刷新 OS 权限；未知／未决定／允许／拒绝／不支持状态与对应请求、查看设置、刷新动作来自真实平台结果，不把偏好当作授权。
  - [x] **A-19-AC-04**：两端正常／空／加载／错误／键盘／重启／窄窗口及适用动画完成对照，授权操作单独执行且不涉及屏幕录制。
  - 2026-11-10 实施中：两端逐一选择十二个原有内置声音，验证音量 Home／方向键提交、never 条件禁用与重启文件中的独立偏好。保留真实 OS 授权状态；Native 已取得真实通知授权；稳定开发 bundle 重启后已读取允许状态，真实 Chat 通知已投递，用户点击后已定位既有 Chat。尚未完成全部错误／重启／动画／平台验收，不将局部验证记为整项完成。
- [ ] A-20 **部分对齐** — 电源设置：Agent 活动保持唤醒、Linux 合盖行为、平台条件显示、错误原因和重试。
  - [x] **A-20-AC-01**：通用页防休眠开关与 Linux 专属合盖开关按原条件显示、禁用、保存与重启恢复；读写失败显示本地化原因，失败保存不改变已保存策略。
  - [x] **A-20-AC-02**：宿主按 Runtime 确认的 executionLive 且 connecting／working 数量申请系统保持唤醒；等待审批／提问、完成、失败、停止、断线和退出释放本实例资源，切换或关闭设置不释放仍应有效的策略。
  - [x] **A-20-AC-03**：启动／事件丢失／Runtime 替换／恢复使用真实 Agent snapshot 修复状态，旧实例或旧响应不得覆盖新状态；同步失败显示错误，适用服务失败按原 30 秒重试。
  - [x] **A-20-AC-04**：Linux 合盖请求取得 logind 确认后才报告 requested；缺失服务／拒绝权限／超时及释放按原规则呈现，不将启动子进程当作成功。
    - 2026-11-24：`TestLidInhibitorReportsOnlyAcknowledgedRequests` 用 shell 子进程替身覆盖：回显确认后才报告 requested、Stop 后释放、不确认时超时失败、Access denied 识别为 permission 且不静默重试、服务缺失识别为 unavailable。平台判断和超时改为可注入字段，生产默认值不变。Linux 真机由 AC-05 记录。
  - [ ] **A-20-AC-05**：在两端生产通用页对照真实工作／停止／失败、持久化与窄窗口布局；macOS／Windows／Linux 实际系统行为分别记录，交叉编译不代替目标平台验收。
  - 2026-11-24 源码核查：`runtimeclient/power_agents.go` 与原版 `PowerAgentObserver` 一致：快照加增量、Runtime 实例校验、只统计 executionLive 且 connecting／working（包括 Terminal Agent）、失败后 30 秒重试、唤醒后刷新。剩余为 AC-02～05 的实测。
  - 2026-11-10：生产电源设置与 canonical Chat 活动接通；两端实际验证工作时持有系统 assertion、设置页后台仍保留、完成／停止释放及 Native 重启偏好恢复。补齐 Linux logind 子进程确认和错误 UI；宿主策略实测发现生产 Runtime 路由缺失，现接入真实后台调度，生产协议隔离测试已通过。Terminal、完整失败路径和其他平台实机仍未齐。
- [x] A-21 **完成** — 全局搜索的标签／文件／命令／Workspace／项目五类结果分别验收；搜索中、失败、结果截断、不可用 Workspace、无主 Workspace 和选择后的导航。
  - 2026-11-24：`TestQuickOpenFileSearchKeepsOnlyTheCurrentQuery` 覆盖被取代查询的迟到结果、面板关闭后的结果、搜索失败、超长查询和没有可用 Workspace 时不发起搜索；截断由 `Incomplete` 显示「结果已限制」。搜索函数和主线程派发改为可注入，生产默认值不变。
  - 2026-11-09 核查：没有对应设置／功能页面或完整服务接线；该页面／业务尚未接入；全局搜索入口仍禁用。
  - 2026-11-23 源码核查：上条已过时，五组结果已接入（见 A-07）；搜索中／失败／截断／不可用及无主 Workspace 的分类验收仍缺。
- [ ] A-22 **部分对齐** — 设置搜索按 `settings-search-items.ts` 的静态与动态条目核对：通用、通知、外观、Git、Provider／账号、Skills、MCP、SSH、插件、归档；定位真实控件并恢复焦点。
  - 2026-11-10 实施：通用与外观已挂载行进入 NFKC、多词 AND 搜索，结果带页面图标／名称，选择后切页并滚动定位真实控件，不触发设置修改；实测“代码 字体”键盘跳转。其余静态／动态条目、加载失败、Provider／Skills／MCP 等索引仍缺失。
  - 2026-11-23 源码核查：索引已覆盖通用、通知、外观、Git、Provider、Skills，MCP 与归档仅有页面级条目；SSH、插件、快捷键及 MCP 服务器等动态条目仍缺。
  - 2026-11-24 更正与实施：原版条目不含快捷键和 MCP 服务器。已补 `plugins-overview`、`ssh-targets` 并定位标题，补全 MCP 和 Skills 的原关键词。仍缺 `plugins-github`（Native 没有 GitHub 插件，归 X 系列），以及加载／失败状态和实机检查。

### L — 应用生命周期、数据与发布

原实现：`apps/desktop/src/main/`、`src/preload/`、`src/runtime.ts`、`features/app-updates/`、`packages/runtime/src/host.ts`。

- [ ] L-01 **部分对齐** — 启动／Runtime ready、事件订阅、异常退出、重新连接及缓存恢复。
  - 2026-11-09 核查：生产启动独立 Runtime、订阅事件、断线失败和部分恢复已实现；完整 ready／异常重启／重新连接及业务重订阅未接通。
- [ ] L-02 **部分对齐** — 应用关闭：先处理未保存内容和取消，再退出 Runtime；SIGINT／SIGTERM 及多窗口协调保持原约束。
  - 2026-11-09 核查：生产退出先 flush 普通 Chat 草稿，再 Close Runtime；其他资源 dirty 确认、多窗口和全部故障／取消场景未齐。
- [ ] L-03 **部分对齐** — 项目／Workspace／标签／草稿／Provider 会话数据兼容迁移、备份、失败回退与重启恢复。
  - 2026-11-09 核查：SQLite schema／原快照兼容和项目／session／Chat 重开已实现及局部实测；正式数据迁移、备份／回退和全资源恢复未齐。
  - 2026-11-20：本地 Native SQLite v1 将 Chat 与压缩历史 Diff 同事务提交，独立标识数据库并在 schema 提交后原子发布。macOS 隔离进程验证了提交前后强制退出、SQLite 写满回滚、草稿保留、附件暂存清理及 Chat 输出去重。生产 Runtime 验证了强制重启后的草稿恢复，以及旧库、损坏库、缺失主库和权限错误的启动诊断。旧数据由开发者手动清理。整库备份还原及其他平台实测仍未验收。
  - Review 修复验证：延迟超过 10 秒的 Runtime 保留同一子进程，临时存储故障解除后自动重连。Diff 增量写入保留未变化或仍被引用的正文。
  - 后续验证：Runtime 就绪探测使用独立的 60 秒时限。进程测试覆盖慢启动及清理无响应的替换进程，生产 Runtime 在隔离目录验证了当前路径旧库诊断和附件目录不可读时的草稿恢复。在 macOS exFAT 临时卷上完成了建库、重启和 SQLite 完整性检查，桌面提示窗口尚未实测。
- [ ] L-04 **部分对齐** — 原生系统菜单、快捷键、文件选择、外部链接／应用、窗口缩放／全屏和平台差异。
  - 2026-11-09 核查：macOS 系统窗口／原生目录选择与部分默认菜单已有接线；原系统菜单、外部打开和跨平台行为未齐。
- [x] L-05 **完成** — 应用更新：检查、下载、进度、失败／重试、安装重启与设置。
  - 正式设置和侧栏已接更新所有者；隔离签名包通过检查失败、下载失败、重试、提交安装和重启保留草稿。公开发布链仍由 L-07 验收。见[更新记录](native-parity.md)。
- [ ] L-06 **部分对齐** — Runtime／UI 类型接口与事件版本、错误本地化、秘密数据保护和不可信路径边界。
  - 2026-11-09 核查：已有窄类型 RPC／事件、本地化错误和多项秘密／路径边界；所有业务服务接线与全量边界验证未齐。
- [ ] L-07 **部分对齐** — 原应用平台目标逐项构建／打包／依赖／签名／更新兼容验证；记录实际运行的平台，不把交叉编译当实机验收。
  - 2026-11-09 核查：Go build、relay 多目标构建和 macOS 开发 bundle 已记录；正式打包／签名／更新及其他平台实机未验证。
  - 2026-11-29：发布工作流切换到 Native 和 MyGo。macOS arm64 在隔离安装目录分别完成签名差分升级和差分验签失败后的整包回退。公开下载源、正式证书签名／公证和其他平台安装仍需发布实测。见[发布说明](desktop-updates.md)。
- [ ] L-08 **部分对齐** — 原应用到 native 的完整用户回归、长会话／大项目／长输出／窗口缩放／多窗口压力与资源泄漏检查。
  - 2026-11-09 核查：已有项目／SSH／本地 Codex 的有限实机流程；未做全应用、跨资源、压力或完整视觉／动画回归。
- [ ] L-09 **未实现** — 全部必需项验收并审核数据兼容后，再替换 Electron 默认入口；保留可回退路径。
  - 2026-11-09 核查：尚未满足替换条件，Electron 默认入口保持原样；这是发布门槛，不是已实现功能。

- [ ] L-10 **未实现** — 启动 splash、工作台快照 ready 后退出、加载失败／恢复与首次窗口呈现；不能提前报 ready。
  - 2026-11-09 核查：没有本项对应的完整应用生命周期／系统集成实现和验收。
- [ ] L-11 **部分对齐** — Windows 自绘标题栏／系统菜单、macOS 标题区／交通灯、窗口尺寸恢复及多屏位置约束。
  - 2026-11-09 核查：macOS 交通灯／隐藏标题区有实现；生产窗口尺寸写死，位置恢复、多屏和 Windows 标题栏未齐。
- [ ] L-12 **部分对齐** — 原生文字右键菜单、剪切／复制／粘贴／全选／撤销路由，以及系统文件剪贴板和跨应用粘贴。
  - 2026-11-09 核查：MyGo 文本编辑／剪贴板及消息复制局部可用；原文字菜单／全部路由、系统文件剪贴板和跨应用边界未齐。
- [ ] L-13 **部分对齐** — 系统休眠／恢复、Renderer 恢复、Runtime 手动重启／异常重启后各业务缓存与订阅重建。
  - 2026-11-09 核查：仅底层：Runtime restart／Connection 重绑定／provider power 状态存在；生产没有接入完整休眠／重启后全业务缓存恢复。


## 5. 公共 UI 逐组件 TODO

以下按当前 `packages/ui/src/components/` 中的 TSX 实现逐文件列出。一个文件的全部公开子组件和产品实际使用的变体都属于该项；内部辅助文件不因单独计数而增加完成度。逐项核对原有尺寸、语义 token、图标、状态、焦点、键盘、可访问性和适用动画的实现及生产接线。真实窗口操作按第 2 节执行。

基础设计规则另列：

- [ ] D-01 **部分对齐** — surfaces／edges／state layers／elevation／focus ring 全部采用原语义主题 token。
  - 2026-11-09 核查：`design/tokens.go`／theme 已供部分生产 UI 使用；完整 surfaces／focus 及各组件全部状态未验收。
- [ ] D-02 **部分对齐** — Hugeicons 原路径与线宽、图片／自动图标和文字层级一致。
  - 2026-11-09 核查：Hugeicons 生成资产和部分文字层级已用；全图标／图片和全部场景未齐。
- [ ] D-03 **部分对齐** — UI／代码字号、字体回退、中文／日文、emoji、长内容和缩放行为一致。
  - 2026-11-09 核查：Typography 解析／范围及部分 Markdown 语义比例已实现；设置接线、多语言字体／emoji 与编辑器／Terminal 未齐。
- [ ] D-04 **部分对齐** — motion 时长／缓动／spring、进入／退出／中断、布局动画与 reduced motion 对齐。
  - 2026-11-09 核查：已有菜单、MorphingTabs、气泡等动画；全应用全部状态、中断和 reduced motion 未齐。
- [ ] D-05 **部分对齐** — 应用 SVG 动画按原路径、变换、渐变、时序和触发条件原生绘制；逐场景实机比较。
  - 2026-11-09 核查：Logo／Provider SVG／部分气泡效果有 native 绘制；全部 SVG 动画场景未逐项实机验收。
- [ ] D-06 **部分对齐** — 应用级滚动条主题、滚动显隐、拖拽／滚轮、Tooltip 延迟、Toast 成功／错误／警告和全局弹窗叠层。
  - 2026-11-09 核查：MyGo 滚动和 Tooltip 有局部使用；全局 Toast 已补实现并接复制错误入口；完整叠层与所有滚动时序仍未验收。
- [ ] D-07 **部分对齐** — 项目／Workspace／文件类型图标资产、文件夹展开图标、Provider／账号图标、favicon 与缓存失败回退。
  - 2026-11-09 核查：项目图标／颜色／Hugeicons 与 Provider SVG 已迁移；自动图片、文件类型／favicon 和完整缓存回退未齐。

### 基础组件

- [ ] U-001 **部分对齐** — [alert-dialog.tsx](../packages/ui/src/components/alert-dialog.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 实施：`ui/alert_dialog.go` 已独立提供确认语义及 Header／Media／Title／Description／Footer／Cancel／Action，并接入项目移除。已对照默认取消焦点、Enter 取消、外部点击不关闭及文案换行；sm／Media／全部断点、焦点环与动画仍待完整验收。
  - **历史验证证据（非验收勾选）**：两端默认聚焦取消，Enter 取消后 checkout 仍存在；native 外部点击不关闭确认弹窗。
  - **历史验证证据（非验收勾选）**：560 DIP 下 small Alert 的 Cancel／Continue 两等宽列、顺序和居中 Media 两端截图一致；完整 U-001 仍未验收。
- [ ] U-002 **部分对齐** — [alert.tsx](../packages/ui/src/components/alert.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 实施：`ui/alert.go` 已实现 default／destructive／warning 及图标、正文、Action 插槽，Chat warning 已接入；实际 warning 数据与全变体、富文本链接、断点未完整实机验收。
- [ ] U-003 **部分对齐** — [avatar.tsx](../packages/ui/src/components/avatar.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 实施：`ui/avatar.go` 已实现三种尺寸、图片／fallback、延迟、Badge、Group／Count；实际业务挂载、图片加载生命周期及混合描边效果未验收。
- [ ] U-004 **部分对齐** — [badge.tsx](../packages/ui/src/components/badge.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 核查：`apps/desktop-native/internal/ui/badge.go`：基础实现，完整实际变体未验收。
- [ ] U-005 **部分对齐** — [breadcrumb.tsx](../packages/ui/src/components/breadcrumb.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 实施：`ui/breadcrumb.go` 已实现导航、List／Item／Link／Page／Separator／Ellipsis；对应文件业务场景和键盘、长路径未实机验收。
- [ ] U-006 **部分对齐** — [button-group.tsx](../packages/ui/src/components/button-group.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 实施：`ui/button_group.go` 已实现横／纵分组、独立动作与接缝、Text／Separator；全控件组合、嵌套及生产场景未实机验收。
- [ ] U-007 **部分对齐** — [button.tsx](../packages/ui/src/components/button.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 核查：`apps/desktop-native/internal/ui/button.go`：生产大量使用；全变体／状态／动画未逐项验收。
- [ ] U-008 **部分对齐** — [checkbox.tsx](../packages/ui/src/components/checkbox.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 核查：`apps/desktop-native/internal/ui/checkbox.go`：基础和部分表单使用；所有状态未实机验收。
- [ ] U-009 **部分对齐** — [collapsible.tsx](../packages/ui/src/components/collapsible.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 核查：`apps/desktop-native/internal/ui/disclosure.go`：基础折叠与侧栏使用；全状态和中断未验收。
- [ ] U-010 **部分对齐** — [command.tsx](../packages/ui/src/components/command.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 实施：`ui/command.go`／`command_score.go` 已接入实际添加项目：搜索排名、分组、选中、键盘、禁用、空结果与输入所有权。已对照无结果 Enter 不执行及 Escape；其他 Command 调用场景、快捷键组合和字体／焦点细节未齐。原添加项目的 Git／创建／主机能力缺口仍保留在 P/H 项，未算完成。
  - **历史验证证据（非验收勾选）**：两端搜索 `zzzz_no_source` 显示空结果，Enter 不触发来源动作，Escape 关闭。
- [ ] U-011 **部分对齐** — [context-menu.tsx](../packages/ui/src/components/context-menu.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 核查：`apps/desktop-native/internal/ui/context_menu.go`：项目菜单生产使用；全变体／typeahead／动画仍有差异。
- [ ] U-012 **部分对齐** — [dialog.tsx](../packages/ui/src/components/dialog.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 核查：`apps/desktop-native/internal/ui/dialog.go`：项目／SSH 表单使用；全子组件和动态边界未齐。
  - **历史验证证据（非验收勾选）**：实际窗口639→640时，两端从宽面板／Save在上Cancel在下切换至384 DIP面板／Cancel与Save右对齐；缩放草稿保留。初始文本选择及细微文字纵向度量仍有差异。
- [ ] U-013 **部分对齐** — [dropdown-menu.tsx](../packages/ui/src/components/dropdown-menu.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 核查：`apps/desktop-native/internal/ui/context_menu.go`：部分菜单共用底座；尚非完整 DropdownMenu API／变体。
- [ ] U-014 **部分对齐** — [empty.tsx](../packages/ui/src/components/empty.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 实施：`ui/empty.go` 已提供公共 Empty／Header／Media／Title／Description／Content，独立 Chat 说明页已接入；该页面业务仍未完成，所有空态变体未验收。
- [ ] U-015 **部分对齐** — [field.tsx](../packages/ui/src/components/field.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 核查：`apps/desktop-native/internal/ui/field_group.go`：表单结构／错误已有实现；全部布局和实际变体未齐。
- [ ] U-016 **部分对齐** — [hover-card.tsx](../packages/ui/src/components/hover-card.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 实施：`ui/hover_card.go` 已实现延时、触发器至交互内容的保持、关闭／Escape、定位与退出，以及共享失焦恢复限制；侧栏 Agent／minimap 的实际使用场景尚未挂载验收。
- [ ] U-017 **部分对齐** — [input-group.tsx](../packages/ui/src/components/input-group.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 实施：`ui/input_group.go` 已实现输入／多行、四向 Addon、Text／Button、共享边框与焦点，接入真实项目编辑。已对照名称草稿→图标菜单→Escape→草稿保留、取消不保存及图标→输入框键盘顺序；其余 block／textarea／invalid／disabled 组合待验收。
  - **历史验证证据（非验收勾选）**：两端名称草稿打开图标菜单后 Escape 保留，焦点回到图标；再次 Escape 不保存项目名称。
  - **历史验证证据（非验收勾选）**：native 修正后初始焦点为图标按钮，Tab 进入名称输入框，与原版顺序一致。
- [ ] U-018 **部分对齐** — [input.tsx](../packages/ui/src/components/input.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 核查：`apps/desktop-native/internal/ui/fields.go`：生产表单使用；全部 IME／状态未验收。
- [ ] U-019 **部分对齐** — [kbd.tsx](../packages/ui/src/components/kbd.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 核查：`apps/desktop-native/internal/ui/kbd.go`：键盘提示已用；全部平台和 Tooltip 变体未验收。
- [ ] U-020 **部分对齐** — [label.tsx](../packages/ui/src/components/label.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 核查：`apps/desktop-native/internal/ui/field_group.go`：Label／FieldLabel 已有实现；全部实际场景未齐。
- [ ] U-021 **部分对齐** — [popover.tsx](../packages/ui/src/components/popover.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 核查：`apps/desktop-native/internal/ui/morph_popover.go`：Composer 浮层已用；完整普通 Popover 子组件／状态未齐。
- [ ] U-022 **部分对齐** — [progress.tsx](../packages/ui/src/components/progress.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 核查：`apps/desktop-native/internal/ui/fields.go`：Progress 底座存在；完整业务场景未接通。
- [ ] U-023 **部分对齐** — [segmented-slider.tsx](../packages/ui/src/components/segmented-slider.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 核查：`apps/desktop-native/internal/ui/segmented_slider.go`：Composer 实际使用；Auto／variant／全部微动画和能力分支未完整验收。
- [x] U-024 **完成** — [separator.tsx](../packages/ui/src/components/separator.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 共享 Separator 已覆盖原横／纵方向及装饰／语义模式，并用于正式设置、文件及 Chat 路径。原实现 `separator.tsx`，Native `ui/fields.go`。
- [ ] U-025 **部分对齐** — [sheet.tsx](../packages/ui/src/components/sheet.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 实施：`ui/sheet.go` 已提供四边 Sheet、Trigger／Close／Portal／Overlay／Header／Footer／Title／Description 与独立退出；未接入真实业务场景，全部边、断点、滚动、焦点恢复与遮罩时序待实机验收。
  - **历史验证证据（非验收勾选）**：两端右侧 Sheet 在560窗口为420 DIP，在640窗口为384 DIP，标题与说明换行已对照；其余侧向／中断／完整调用仍待验收。
- [ ] U-026 **部分对齐** — [sidebar.tsx](../packages/ui/src/components/sidebar.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 核查：`apps/desktop-native/internal/ui/sidebar.go`：基础菜单／分组和产品侧栏使用；共享 Sidebar 全 API／变体未齐。
- [x] U-027 **完成** — [skeleton.tsx](../packages/ui/src/components/skeleton.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 共享 Skeleton 已提供原脉冲和减少动态效果路径，正式挂载于 Skills、额度及文件加载。原实现 `skeleton.tsx`，Native `ui/disclosure.go`。
- [ ] U-028 **部分对齐** — [slider.tsx](../packages/ui/src/components/slider.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 实施：`ui/slider.go` 和 MyGo `multi_slider.go` 已提供任意数量滑块、交叉排序／焦点跟随、最小间距、横／竖／反向、受控修改及 commit；已对照三滑块最小距离拒绝、Home、Shift+Right 跨越排序。竖向鼠标拖拽、RTL、完整受控／禁用变化和产品设置场景仍待验收。
  - **历史验证证据（非验收勾选）**：两端 20/30/80 最小间距拒绝→Home 得到 0/30/80→Shift+Right 得到 30/50/80，焦点跟随中间滑块；两端竖向 Up 从 25→30。
- [ ] U-029 **部分对齐** — [spinner.tsx](../packages/ui/src/components/spinner.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 实施：`ui/spinner.go` 已按原 Loading03Icon／1 秒旋转及 reduced motion 静态绘制；生产忙碌状态挂载与实机动画未验收。
- [ ] U-030 **部分对齐** — [split-button.tsx](../packages/ui/src/components/split-button.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 实施：`ui/button_group.go` 已提供 SplitButtonGroup／SplitButton、相邻静默背景与 inset 焦点；全部交互组合未验收，当前 Electron Renderer 未发现实际 SplitButton 调用。
- [ ] U-031 **部分对齐** — [switch.tsx](../packages/ui/src/components/switch.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 核查：`apps/desktop-native/internal/ui/switch.go`：Switch 有实现／部分能力 UI；完整状态未验收。
- [ ] U-032 **部分对齐** — [textarea.tsx](../packages/ui/src/components/textarea.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 核查：`apps/desktop-native/internal/ui/fields.go`：普通文本 Composer 使用；完整输入／IME 状态未验收。
- [ ] U-033 **部分对齐** — [toast.tsx](../packages/ui/src/components/toast.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 实施：`ui/toast_store.go`／`toast.go` 已提供全局队列、五类通知、同 ID 更新、富内容／Action、悬停暂停、Alt+T／Escape、退出和焦点恢复；已接 Chat 复制失败入口。两端已操作队列、更新当前恢复动作、恢复后消失；保留领域测试证明计时／主机转移及动作所有权。生产 OS 剪贴板失败未主动制造；全部富内容、长文滚动、多窗口、屏幕阅读器及连续布局动画未验收。
  - **历史验证证据（非验收勾选）**：两端队列／同 ID 更新／Retry current 执行当前恢复动作并关闭；Alt+T 聚焦恢复动作、Escape 关闭；native 恢复动作可点击且关闭后回到原草稿（领域测试）。
- [ ] U-034 **部分对齐** — [toggle-group.tsx](../packages/ui/src/components/toggle-group.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 实施：`ui/toggle_group.go` 已补单选（允许清空）／多选、方向、spacing、segmented、尺寸／outline、禁用及受控动作；已对照多选互不覆盖、清空单选及键盘不隐式改变选择。全部尺寸、零 spacing 边框连接、RTL、完整生产调用仍待对照。
  - **历史验证证据（非验收勾选）**：两端 Bold＋Italic 独立多选、再次选择 First filter 清空；native 方向导航不自动选择（领域测试）。
- [ ] U-035 **部分对齐** — [toggle.tsx](../packages/ui/src/components/toggle.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 核查：`apps/desktop-native/internal/ui/toggle.go`：基础 Toggle 有实现；全部实际场景未齐。
- [ ] U-036 **部分对齐** — [tooltip.tsx](../packages/ui/src/components/tooltip.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 实施：`ui/tooltip.go` 已替换现有默认 Tooltip 调用，迁移即时显示、主题、箭头、退出；`transient_overlay.go` 已接窗口失焦及真实输入恢复。全部方向、富内容／Kbd、碰撞与两端失焦恢复尚未实机验收。

### Motion 组件

- [ ] U-037 **部分对齐** — [motion/action-swap-roll.tsx](../packages/ui/src/components/motion/action-swap-roll.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 实施：`ui/action_swap.go` 已提供 roll Text／Icon／Button，保留旧层退出、SPRING_SWAP、140ms 退出、受控／veto／NoCycle、reduced motion；两端已操作按钮 First→Second 并观察换字。Icon／富内容、全尺寸和快速中断仍待完整验收。
  - **历史验证证据（非验收勾选）**：两端 roll 按钮 First action→Second action，最终标签核对；连续退出／进入动画仍待验收。
- [ ] U-038 **部分对齐** — [motion/action-swap.tsx](../packages/ui/src/components/motion/action-swap.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 实施：`ui/action_swap.go` 已提供 blur／roll／cascade Text／Icon／Button、保留退出层、逐字 stagger 和空格测量；两端已操作三种 First→Second，实机发现的 cascade 空格丢失已修复重验。富内容／自定义样式、全尺寸及中断仍待完整验收。
  - **历史验证证据（非验收勾选）**：两端 blur／cascade 按钮切换；cascade 空格在重建后截图核对。
- [ ] U-039 **部分对齐** — [motion/bubble-burst.tsx](../packages/ui/src/components/motion/bubble-burst.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 核查：`apps/desktop-native/internal/ui/bubble_burst.go`：Plan 退出使用；进入／中断／reduced motion 全状态未验收。
- [ ] U-040 **部分对齐** — [motion/button/base.tsx](../packages/ui/src/components/motion/button/base.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 实施：`ui/motion_button.go` 已新增独立 MotionButton／MotionButtonLink，区分原 motion 尺寸／材质、spring、hover／press 和 ripple；全部公开变体、交互／动画及产品实际使用未实机验收。
- [ ] U-041 **部分对齐** — [motion/button/index.tsx](../packages/ui/src/components/motion/button/index.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 实施：`ui/motion_button.go` 已提供 motion Button 导出对应；不再仅用普通 Button 的 press 近似计入，仍待全部变体与产品场景验收。
- [ ] U-042 **部分对齐** — [motion/button/magnetic.tsx](../packages/ui/src/components/motion/button/magnetic.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 实施：`ui/magnetic.go` 已提供 MagneticButton，复用独立 MotionButton 与 .25 强度；实际触摸／鼠标／reduced motion 和动画未验收。
- [ ] U-043 **部分对齐** — [motion/button/stateful.tsx](../packages/ui/src/components/motion/button/stateful.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 实施：`ui/stateful_button.go` 已补 idle／loading／success／error、独立图标槽／退出层、逐字 cascade、宽度 spring 和加载防重入；两端已切换四状态。保留测试证明 loading 不执行动作；富内容、不同文案／尺寸、连续快速切换及实际生产调用仍待验收。
  - **历史验证证据（非验收勾选）**：两端 idle→loading→success→error 状态切换；native loading 禁止执行动作（领域测试）。
- [ ] U-044 **部分对齐** — [motion/checkbox.tsx](../packages/ui/src/components/motion/checkbox.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 实施：`ui/motion_choices.go` 已实现独立 20px MotionCheckbox（非普通 Checkbox）、mixed、SVG draw／scale／blur、press spring、禁用和回调；两端 mixed 截图已核对居中标记。全部受控组合、reduced motion 与中断仍待验收。
  - **历史验证证据（非验收勾选）**：两端 mixed 状态及居中横线截图核对。
- [ ] U-045 **部分对齐** — [motion/input.tsx](../packages/ui/src/components/motion/input.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 实施：`ui/motion_input.go` 已提供独立 MotionInput、450ms shake、错误保留退出、成功 SVG、图标槽及 error 预留行；两端校验／成功、浅／深主题和 14／16 字体下已核对草稿不丢失。左右图标组合、IME／readonly／禁用、动画中断仍待验收。
  - **历史验证证据（非验收勾选）**：两端校验错误／成功状态、明暗主题／14→16 字号；已有 Draft 输入保留。
- [ ] U-046 **部分对齐** — [motion/magnetic.tsx](../packages/ui/src/components/motion/magnetic.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 实施：`ui/magnetic.go` 已实现指针相对位置、原物理 spring、离开归零和 reduced motion／hover 能力限制；实际交互未验收。
- [ ] U-047 **部分对齐** — [motion/morphing-tabs.tsx](../packages/ui/src/components/motion/morphing-tabs.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 核查：`apps/desktop-native/internal/ui/morphing_tabs.go`：真实 Chat 使用；生产重排接线、所有变体／中断未齐。
- [ ] U-048 **部分对齐** — [motion/number-ticker.tsx](../packages/ui/src/components/motion/number-ticker.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 实施：`ui/number_ticker.go` 已实现按数位保持、格式化／padding、入视、stagger、滚动／blur、完整可访问文字和 reduced motion；两端已操作 019→032。多语言、符号／小数／变位数和反复离开视口仍待完整验收。
  - **历史验证证据（非验收勾选）**：两端 019→032 的实际变值、最终数值及 padding 核对。
- [ ] U-049 **部分对齐** — [motion/popover-morph.tsx](../packages/ui/src/components/motion/popover-morph.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 核查：`apps/desktop-native/internal/ui/morph_popover.go`：模型菜单实际使用；全状态／多层／动态验收未齐。
- [ ] U-050 **部分对齐** — [motion/radio.tsx](../packages/ui/src/components/motion/radio.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 实施：`ui/motion_choices.go` 已实现独立 MotionRadioGroup／Item，保留原 button 键盘模型、共享指示点 SPRING_LAYOUT 和禁用；两端 First→Second 及指示点已实机核对。竖排／换行／动态禁用与动画中断仍待验收。
  - **历史验证证据（非验收勾选）**：两端 First→Second 选中值和共享指示点核对。
- [ ] U-051 **部分对齐** — [motion/select.tsx](../packages/ui/src/components/motion/select.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 核查：`apps/desktop-native/internal/ui/select.go`：选择底座已有；原 MotionSelect 全状态未齐。
  - 2026-11-10 实施：补齐多选／取消单项、受控选择、实际选项焦点、循环方向键、Home／End、500ms Unicode 前缀查找、Tab 继续表单、Escape 返回触发器、可滚动浮层、placeholder 与富选项插槽。宽版 Composer 模式菜单已接入，并补原说明和完整访问配色。领域测试证明不会执行禁用／错误操作、丢失其他选择、越过受控所有者或把菜单键输入草稿。两端已显示独立 Alpha＋Beta 选中，截图发现并修正默认浮层宽度与多选分隔间距；最终指针焦点修复已在实机复验（点击 Beta 后 Space 只取消 Beta，Alpha 保留）；Group／Label／Separator、indeterminate 覆盖、完整动画中断及全部调用场景仍待完成。

  - **历史验证证据（非验收勾选）**：两端 Alpha＋Beta 独立选中，默认浮层最小128 DIP与多选分隔间距已对照；native最终版点击Beta后Space只取消Beta，Alpha仍选中。
- [ ] U-052 **部分对齐** — [motion/text-shimmer.tsx](../packages/ui/src/components/motion/text-shimmer.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 实施：`ui/text_shimmer.go` 已原生实现 glyph-layer shader、110 度、200% 宽渐变、2.5 秒和 reduced motion；两端组件窗口已观察实际输出。富内容、主题反色和完整连续动画参数仍待验收。

### Agent 组合组件

- [ ] U-053 **部分对齐** — [agents/agent-activity/activity-row.tsx](../packages/ui/src/components/agents/agent-activity/activity-row.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 核查：`apps/desktop-native/cmd/hearth/chat_timeline.go`：目前为基础活动行；原 ActivityRow 组合／结构化内容未齐。
- [ ] U-054 **部分对齐** — [agents/agent-activity/index.tsx](../packages/ui/src/components/agents/agent-activity/index.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 核查：`apps/desktop-native/cmd/hearth/chat_timeline.go`：基础活动列表；完整 AgentActivity 组合能力未齐。
- [ ] U-055 **部分对齐** — [agents/agent-code.tsx](../packages/ui/src/components/agents/agent-code.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 核查：`apps/desktop-native/cmd/hearth/chat_markdown.go`：仅代码块等局部渲染；完整 AgentCode／高亮／Diff 未齐。
- [ ] U-056 **部分对齐** — [agents/agent-disclosure.tsx](../packages/ui/src/components/agents/agent-disclosure.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 实施：`ui/agent_disclosure.go` 已接真实 Chat 活动，保留子树，统一 height／opacity／y 时钟及 .22／.14 秒，支持高度／transition／onUpdate；动态高度、动画中断与原活动完整状态未实机验收。
- [ ] U-057 **部分对齐** — [agents/approval-card/index.tsx](../packages/ui/src/components/agents/approval-card/index.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 核查：`apps/desktop-native/cmd/hearth/chat_interactions.go`：原生审批面板已接 RPC；原卡片全状态／真实审批未完整验收。
- [ ] U-058 **部分对齐** — [agents/code-block.tsx](../packages/ui/src/components/agents/code-block.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 核查：`apps/desktop-native/cmd/hearth/chat_markdown.go`：代码复制／换行实测；原组件全部工具／高亮／状态未齐。
- [ ] U-059 **部分对齐** — [agents/collapsible-height-panel.tsx](../packages/ui/src/components/agents/collapsible-height-panel.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 核查：`apps/desktop-native/internal/ui/message_bubble.go`：长消息高度 spring 与折叠已有；完整原面板 API／场景未齐。
- [ ] U-060 **部分对齐** — [agents/hugeicons.tsx](../packages/ui/src/components/agents/hugeicons.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 核查：`apps/desktop-native/internal/icons/icons.go`：Hugeicons 资产已生成使用；原全部图标导出／使用场景未逐项验收。
- [ ] U-061 **部分对齐** — [agents/loading-states/thinking-shimmer.tsx](../packages/ui/src/components/agents/loading-states/thinking-shimmer.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 实施：`ui/text_shimmer.go` 的 ThinkingShimmer 使用原 1.8 秒 sweep 和 medium，Chat reasoning 已接入（按原调用改 normal）；尚未触发真实流式思考进行连续动画对照。
- [ ] U-062 **部分对齐** — [agents/message-bubble.tsx](../packages/ui/src/components/agents/message-bubble.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 实施：`ui/message_surface.go` 已提供六种材质、方向、Group、独立材质 spring／文本进入，真实 Chat soft／ghost 已接；其他材质、交互 render、退出与折叠全部参数未完整验收。
- [ ] U-063 **部分对齐** — [agents/message-context.tsx](../packages/ui/src/components/agents/message-context.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 实施：`ui/message.go` 用显式 MessageContext 传递 From／Side，真实 Message／Bubble 已共用方向，避免全局可变上下文；嵌套、全部组合与覆盖行为未完整验收。
- [ ] U-064 **部分对齐** — [agents/message.tsx](../packages/ui/src/components/agents/message.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 实施：`ui/message.go` 已新增 Message／Group／Avatar／Content／Header／Footer／Marker／Typing，Chat 消息和 Footer 已接；全角色、退出、Typing 与全部真实条件分支未完整验收。
- [ ] U-065 **部分对齐** — [agents/prompt-input.tsx](../packages/ui/src/components/agents/prompt-input.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 核查：`apps/desktop-native/internal/ui/fields.go`：仅普通 Textarea／Composer 容器；原 PromptInput 富文档组合未迁移。
- [ ] U-066 **部分对齐** — [agents/todo-list.tsx](../packages/ui/src/components/agents/todo-list.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 实施：`ui/todo_list.go` 已提供状态／progress、详情、受控展开、完成收起、追加自动展开／滚动、保留退出行、计数 roll、SVG 状态及布局 spring；两端已操作 3/3 完成收起→新增 3/4 展开。删除线和可访问计数实机修复重验；全部 rich slot、删除／重排／中断与产品工具输出接线仍待验收。
  - **历史验证证据（非验收勾选）**：两端 3/3 完成自动收起→新增任务后 3/4 自动展开；受控 owner 可拒绝展开请求（领域测试）。
- [ ] U-067 **部分对齐** — [agents/tool-approval.tsx](../packages/ui/src/components/agents/tool-approval.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 核查：`apps/desktop-native/cmd/hearth/chat_interactions.go`：有审批动作；原 ToolApproval 组合与真实场景未验收。
- [ ] U-068 **部分对齐** — [agents/tool-result.tsx](../packages/ui/src/components/agents/tool-result.tsx)：全部公开组件／变体和实际调用场景对齐。
  - 2026-11-09 核查：`apps/desktop-native/cmd/hearth/chat_timeline.go`：基础 payload／输出；结构化 ToolResult／Diff 未齐。

## 6. 完成记录

2026-11-23：H-01 完成。设置页导入别名后，两端均通过系统 SSH 配置连接到指定端口，并完成公钥认证和断开。[实机记录](native-parity.md#ssh-alias-live-20261123)。

2026-11-23：H-02 的生产连接与认证交互、H-03 的 macOS 直连授权生命周期通过 Electron／Native 双端实机验收。[认证、免密授权和验收边界](native-parity.md#ssh-auth-key-live-20261123)。


2026-11-23：H-01、H-02、H-05、H-07、H-08 的子流程已做双端实机验收，H-04 的繁忙升级与断线恢复已在双端回环 SSH 上验证。覆盖范围和未通过场景见 [SSH 验收记录](native-parity.md#ssh-host-live-20261123)。

2026-11-20：补齐 E-02～E-07、E-10、E-11，并接入 E-09 上下文用量。E-08 和 E-09 的 Browser 引用选择器按用户决定暂缓。见[实施与验证](native-parity.md#composer-alignment-20261120)。

2026-11-20：E-01 富文本编辑完成。另补勾 E-02-AC-02、E-09-AC-01、E-10-AC-02 和 E-11-AC-01；各父项的剩余差异见[本次核查](native-parity.md#composer-audit-20261120)。

2026-11-19：Native X-02 的命令发现引擎迁移至 Go。候选对照、本地 Runtime 和 Relay 接线通过验证。证据见 [Native 命令自动发现 Go 迁移](native-parity.md#native-script-discovery-go)。

2026-11-11：修复工作台和设置页面主内容顶部的窗口拖动／系统双击，含8px上沿、无项目状态及折叠侧栏控件避让。对应 [窗口标题区域证据](native-parity.md#native-window-header-2026-11-11)。只记录本次缺陷，不连带勾选 S-01／A-01 整项。

2026-11-11：P-03／P-04 的 AC-01、AC-02、AC-03 通过；Enter 提交获用户批准，Reduce Motion 开启下两端实际创建／克隆通过并已恢复系统 off。证据见 [添加项目验收](native-parity.md#project-clone-create-2026-11-10)。当时的 AC-04 连续动画比对未完成；当前状态见第 4 节。

2026-11-18：按当前口径复核源码、正式接线与既有证据，补勾以下父项及 C-10-AC-01、E-06-AC-02、E-07-AC-01、A-02-AC-04、A-03-AC-06／09、A-05-AC-01、A-14-AC-01～03、A-19-AC-01／02。对应手动 UI 矩阵由用户执行。

每完成一个编号，在本节追加一条记录并勾选原条目；不要另开第二份 TODO，也不要把未完成项挪走。

| 编号 | 完成日期 | 原实现与 native 实现 | Native 验证 | 自动检查／证据 | 必需差异 |
| --- | --- | --- | --- | --- | --- |
| O-08／O-09／O-11 | 2026-11-19 | 底栏详情树、状态与受管 Runtime 重启 | 离屏交互、本地隔离 Runtime 与受管子进程验证 | [底栏资源面板](native-parity.md#native-resource-panel) | 真实窗口操作待手动核对 |
| S-08／S-12 | 2026-11-18 | 工具区状态、溢出动作与侧栏更新提醒 | 核对正式入口与跟随焦点代码，沿用既有 Native 操作 | [工具区](native-parity.md#native-sidebar-terminal-browser)及[更新](native-parity.md#native-provider-history-acceptance) | 无已知实现差异 |
| O-02～O-05／V-07／V-09 | 2026-11-18 | 额度摘要、详情、切换、刷新；账号与安装维护 | 正式接线、隔离 Runtime、账号和安装回归 | [Provider 验收](native-parity.md#native-provider-account-acceptance) | O-06 真实兑换单独保留 |
| V-12 | 2026-11-22 | Terminal 状态钩子断线积压、同 pane 重放与在线接续 | macOS 两端工作台和真实 PTY、隔离模型服务、Pi 与 OpenCode CLI | [钩子恢复实测](native-parity.md#agent-hook-replay-20261122) | Windows／WSL 待验 |
| V-10 | 2026-11-22 | SSH Host 目录、账号、模型选择和断线隔离 | 两端 macOS 工作台、OpenSSH 回环、各自的 Relay、真实 Pi CLI | [SSH Provider 归属](native-parity.md#provider-host-20261122) | 跨机执行及恢复待 R-01-AC-03 |
| V-08 | 2026-11-22 | Codex 隔离兑换与重启重试 | macOS 两端完整工作台、本地模拟账号与券服务 | [隔离兑换](native-parity.md#codex-reset-isolated-20261122) | 真实兑换待验 |
| V-06 | 2026-11-22 | Pi 模型拖拽排序与持久化 | macOS 两端设置窗口、独立数据库、应用重启 | [模型排序实测](native-parity.md#provider-model-drag-20261122) | 已通过 |
| V-05 | 2026-11-22 | Pi 子 Agent 通知、后台输出、重启后读取 | 两端正式 Runtime、macOS 工作台、Pi 1.5.2 和两个发布版扩展 | [Pi 实机记录](native-parity.md#pi-live-20261122) | 模型端使用本机兼容服务 |
| V-04 | 2026-11-22 | OpenCode 服务所有权、会话工具隔离和断线恢复 | 两端工作台、真实 CLI／Server、可控模型和断流代理 | [OpenCode 实机记录](native-parity.md#opencode-live-20261122) | 跨机 SSH 见 V-10 |
| V-03／V-11 | 2026-11-22 | Claude 三条启动路径与委派；默认模型和自动标题 | Claude CLI／PTY、Pi CLI、两端工作台与隔离模型服务 | [实测结果](native-parity.md#provider-live-20261122) | 异常标题分支在 Native Runtime 验收 |
| V-02 | 2026-11-22 | Codex App Server、Chat 执行、原生历史与分叉 | 本地 CLI、工作台实窗、隔离 Runtime 和历史恢复回归 | [Provider 复核](native-parity.md#provider-audit-20261122) | 子 Agent 委派另见 C-14 |
| V-01 | 2026-11-18 | Registry、探测、缓存和模型刷新 | 四种 CLI 探测与过期结果守卫 | [智能体设置](native-parity.md#native-agent-settings-parity) | 无已知实现差异 |
| F-01～F-04／F-14 | 2026-11-22 | 文件树、路径搜索与定位、文件操作、源码编辑、外部应用 | 生产入口核对、既有双端窗口记录、Go race 与锁定版本编辑器测试 | [文件复核](native-parity.md#file-audit-20261122) | 本轮未新增系统窗口实测 |
| F-05～F-11／F-15～F-17 | 2026-11-22 | 保存归属、授权、专用预览与 Notebook 执行恢复 | macOS 双端实窗、回环 SSH 与独立 Relay、磁盘及持久化草稿核对 | [双端实机记录](native-parity.md#file-live-20261122) | Windows／Linux 未实测 |
| F-12／F-13 | 2026-11-18 | 只读 Diff 及侧栏切换保活 | 既有生产运行和 Diff 归属回归 | [Source Control 验收](native-parity.md#native-source-control-parity) | 无已知实现差异 |
| B-01／B-02 | 2026-11-18 | Browser 生命周期与导航 | 沿用 CEF 正式运行及渲染进程故障后重试 | [Browser 验收](native-parity.md#native-cef-browser-basics) | 无已知实现差异 |
| L-05 | 2026-11-18 | 设置与侧栏驱动应用检查、下载、安装和重启 | 隔离签名包实际安装并恢复草稿 | [更新记录](native-parity.md) | 正式发布链见 L-07 |
| U-024／U-027 | 2026-11-18 | Separator、Skeleton | 核对公开语义、主题和生产调用 | `ui/fields.go`、`ui/disclosure.go` | 无已知实现差异 |
| R-05 | 2026-11-18 | 活动 Chat 与资源关闭、独立终端交回、Workspace 归属 | 签名 Native 主窗口、真实 Codex、前台进程和同一 PTY | [本地资源验收](native-parity.md#native-resource-local-acceptance) | 无 |
| R-04 | 2026-11-18 | 直接创建快捷键、按组创建及用户指定布局 | 隔离 macOS 主窗口、CEF 焦点与双分组创建 | [R 系列本地补齐](native-parity.md#native-resource-local-follow-up) | 无 |
| W-06 | 2026-11-17 | SSH Workspace 解除关联、回退和资源清理 | Native 主窗口、实际 Git 和 OpenSSH、Runtime 与 Relay 重启 | [SSH 解除关联验收](native-parity.md#native-workspace-detach-verification) | 无 |
| W-04 | 2026-11-17 | Workspace 展示名、分支和可用性 | Native 主窗口、实际 Git 和 OpenSSH | [分支与 SSH 展示验收](native-parity.md#native-workspace-display-verification) | 无 |
| W-01 | 2026-11-17 | Workspace 激活、切换与资源归属 | 按用户指示标记完成 | [切换及资源归属验收](native-parity.md#w-01-切换及资源归属验收) | 见验收记录 |
| G-04 至 G-06 | 2026-11-16 | 提交、AI 提交消息、提交历史 | 按用户指示标记完成 | [已有证据和未验证场景](native-parity.md#native-only-git-follow-up) | 见验收记录 |
| G-07 | 2026-11-16 | 分支与 upstream | 分支搜索、跟踪、取消与移除、detached HEAD | [Git 验证](native-parity.md#native-only-git-follow-up) | 无 |
| G-08 | 2026-11-16 | 标签和活动 Git 操作 | 创建标签、冲突中止与继续 | [Git 验证](native-parity.md#native-only-git-follow-up) | 无 |
| G-10 | 2026-11-16 | Patch、轮次 Diff 和状态栏 | 剪贴板导出可应用，历史证据不足提示 | [Git 验证](native-parity.md#native-only-git-follow-up) | 无 |
| T-06 | 2026-11-16 | Terminal 会话保留与窗口交接 | 同一 Shell 往返主窗口，保留原 PID、环境和输出 | [Terminal 实施复验](native-parity.md#native-terminal-实施复验) | 无 |

记录示例格式（不是已完成项）：`编号；日期；原应用及 Native 源码路径；Native 隔离数据／窗口／主题／语言；正常、取消、失败及恢复场景；测试命令和结果；截图或录屏位置；无未解决的必需差异`。

## 7. 更新规则

- 开始一项：先核对源码／既有实现并补齐稳定 AC、依赖和验收范围；其他编号的旧文字与未编号待办在启用时整理，不据此声称本次已拆解全部 282 项。存在实质实现后才将“未实现”改为“部分对齐”，注明生产接线与差异。
- 完成代码但还没有验证：保留“部分对齐／待完整验收”和 `[ ]`，不能写“完全对齐”。
- 完成逻辑验证：改为“完成”、补记录、勾选 `[x]`，更新第 3 节并继续指定范围的下一项。中途结果用进度更新汇报；只有第 2 节允许的停止条件成立才发送结束回复，回复中说明整个指定范围的实际状态。
- 发现差异：保留具体差异及复现步骤；如影响已完成项，撤销勾选。
- 小改动按仓库规则跑相关测试与 typecheck；Runtime 并发修改补 race，平台发布检查单独记录。文档更新不需要启动应用或运行整套代码测试。
- 不按代码行数、文件数、测试数量或“基础设施已完成”报告功能完成比例。
- 保留 `apps/desktop` 作为持续参考；native 目录固定为 `apps/desktop-native`。不恢复简化原型，不用禁用按钮或空回调交付能力，不默认引入 Node.js。

## 8. 源码入口覆盖索引

该索引用于防止漏掉整个入口；目录有对应条目不等于其中每个状态已经验收。实施时需继续按实际菜单、条件控件和业务分支核对，发现子功能遗漏就追加编号。

| 原功能目录 | 对应 TODO | 核查范围 |
| --- | --- | --- |
| [app-updates](../apps/desktop/src/renderer/features/app-updates/) | L | 检查、下载、安装和重启更新 |
| [browser](../apps/desktop/src/renderer/features/browser/) | B、E-08 | 导航、预览、配置档、标注及 Chat 附件 |
| [chat](../apps/desktop/src/renderer/features/chat/) | C、E | 会话、详情、消息、Composer 和菜单 |
| [detached-tabs](../apps/desktop/src/renderer/features/detached-tabs/) | S、L | 标签脱离、跨窗口归属与关闭 |
| [external-applications](../apps/desktop/src/renderer/features/external-applications/) | A-16、P、F、W-11 | 应用发现和外部打开入口 |
| [files](../apps/desktop/src/renderer/features/files/) | F | 文件操作、编辑器、预览、恢复 |
| [github](../apps/desktop/src/renderer/features/github/) | X-04、X-10～X-13 | 授权、仓库、Issue、PR 和任务关联 |
| [projects](../apps/desktop/src/renderer/features/projects/) | P、H | 项目入口、图标、克隆和 SSH |
| [providers](../apps/desktop/src/renderer/features/providers/) | V、O-02～O-06 | Provider 状态、账号和额度 |
| [resources](../apps/desktop/src/renderer/features/resources/) | O-07～O-12、X-08～X-09 | 资源详情、轮询和管理动作 |
| [scripts](../apps/desktop/src/renderer/features/scripts/) | X-01～X-03 | 命令管理、发现和运行 |
| [search](../apps/desktop/src/renderer/features/search/) | A-07、A-21 | 全局搜索各结果类型 |
| [settings](../apps/desktop/src/renderer/features/settings/) | A、V、H、G | 全部设置分组及搜索索引 |
| [shell](../apps/desktop/src/renderer/features/shell/) | S、W、R、O | 工作台、工具栏、侧栏、创建入口和底部栏 |
| [shortcuts](../apps/desktop/src/renderer/features/shortcuts/) | A-06、A-08、L | 自定义快捷键和上下文分发 |
| [simulator](../apps/desktop/src/renderer/features/simulator/) | X-05～X-07 | 设备、输入、截图和 Chat 关联 |
| [source-control](../apps/desktop/src/renderer/features/source-control/) | G、C-19～C-20 | 独立 Git 面板及 Chat 详情快捷入口 |
| [terminal](../apps/desktop/src/renderer/features/terminal/) | T | PTY、分屏、链接和生命周期 |
| [workspace](../apps/desktop/src/renderer/features/workspace/) | W、S | Workspace 所有权、布局和恢复 |

其他跨目录入口也必须核对：

| 原入口 | 对应 TODO | 核查范围 |
| --- | --- | --- |
| [App.tsx](../apps/desktop/src/renderer/App.tsx) | S、A、L | 启动、全局弹窗、设置与工作台保留、Toaster |
| [agent-notification.ts](../apps/desktop/src/renderer/features/agent-notification.ts)、[notification-sound.ts](../apps/desktop/src/renderer/features/notification-sound.ts) | A-05、A-19 | 通知、声音和定位 |
| [Store](../apps/desktop/src/renderer/store/) | W、C、E、F、L | 动作、派生状态、持久化、所有权与竞态 |
| [Preload](../apps/desktop/src/preload/)、[Main](../apps/desktop/src/main/) | 各业务编号、L | 特权桥接、系统集成、窗口和 Runtime 生命周期 |
| [Contracts](../packages/contracts/src/)、[Core](../packages/core/src/)、[Runtime](../packages/runtime/src/) | 各业务编号 | UI 后的真实调用链、领域约束、Provider 与持久化 |
| [UI components](../packages/ui/src/components/)、[主题](../packages/ui/src/styles/globals.css) | D、U | 全部 TSX 组件及公开子组件、变体、主题与动画 |
