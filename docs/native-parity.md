# Native 迁移验收索引

[迁移清单](native-todo.md)记录当前状态和未完成项。[完整验收档案](native-parity-archive.md)保留原始验证过程、历史结论和已知差异。

## 验收口径

<a id="acceptance-rules"></a>
<a id="acceptance-evidence-protocol"></a>

明确开展迁移或对齐验收时，按清单中的条目核对生产入口，记录实际验证结果和剩余差异。需要追溯历史时，查阅相关条目和[验收证据规则](native-parity-archive.md#acceptance-evidence-protocol)。

- <a id="product-feature-inventory"></a>[原应用功能与 Native 入口清单](native-parity-archive.md#product-feature-inventory)
- <a id="shared-ui-source-inventory"></a>[公共 UI 源码清单](native-parity-archive.md#shared-ui-source-inventory)

## 工作台与资源优化

- <a id="native-workbench-performance"></a>[CPU、内存、渲染和 CEF 按需启动基线](native-parity-archive.md#native-workbench-performance)
- <a id="native-bottom-bar-audit"></a>[全局底栏验收](native-parity-archive.md#native-bottom-bar-audit)
- <a id="native-resource-summary"></a>[资源摘要](native-parity-archive.md#native-resource-summary)
- <a id="native-resource-panel"></a>[资源面板与 Runtime 重启](native-parity-archive.md#native-resource-panel)
- <a id="native-async-workbench"></a>[工作台异步操作](native-parity-archive.md#native-async-workbench)
- <a id="native-window-header-2026-11-11"></a>[窗口标题区域交互](native-parity-archive.md#native-window-header-2026-11-11)
- <a id="native-sidebar-live-width-2026-11-11"></a>[侧栏宽度与拖动](native-parity-archive.md#native-sidebar-live-width-2026-11-11)
- <a id="native-sidebar-stability-and-quick-open"></a>[侧栏切换与快速打开](native-parity-archive.md#native-sidebar-stability-and-quick-open)
- <a id="native-sidebar-terminal-browser"></a>[侧栏工具、Terminal 和 Browser](native-parity-archive.md#native-sidebar-terminal-browser)

### Chat 时间线滚动（2026-11-21）

macOS 隔离窗口挂载 Native 的 Chat 时间线，窗口 1080 × 720，加载 1,600 条合成消息并显示小地图。两秒内注入 120 次双向像素滚动，再静置一秒。关闭帧追踪，按旧版、新版、新版、旧版顺序运行，两版每次经过的消息行和结束位置一致。

| 三秒采样区间 | 优化前（两次） | 优化后（两次） |
| --- | --- | --- |
| 进程 CPU 时间 | 788–1,491 ms | 234–357 ms |
| Go 堆累计分配 | 539–1,138 MB | 12–20 MB |
| 进程物理内存峰值（滚动时采样） | 127–138 MiB | 102–111 MiB |
| 时间线根视图构建次数 | 120–254 | 120–204 |

另开帧追踪，测得小地图跳转后的 800 ms 高亮在一次对照中由 97 次根视图构建降至 1 次，其余帧只重绘。离屏交互核对了小地图点击、跨可见边界的连续 Tab 导航、End 和拖动释放。以上为 Chat 窗口样本，不含完整工作台和运行中的 Provider。

随后在 macOS 完整 Hearth Native 工作台中，用当前开发数据库的 SQLite 一致性副本恢复实际活动 Chat。Runtime 首批返回 74 条消息和 534 条活动，组成 80 行时间线。旧版采样中，一帧 481 ms 有 440 ms 用于布局，折叠的工作记录仍然挂载并测量工具输出。改为首次展开时才挂载详情，已展开过的内容继续保留交互状态。

每次从相同数据库副本启动，向真实 AppKit 消息区按每秒 120 次的目标频率注入 360 次双向像素滚动。开启 MyGo 帧追踪，两轮不带 CPU profiler 的对照中，发生重建的帧 P95 从 321–352 ms 降至 11.0–11.3 ms，最大帧从 465–487 ms 降至 17.5–23.5 ms。慢帧会合并输入，两版实际显示的帧数和结束位置因此有差异。实机点击同一工作记录展开、收起、重新展开均成功。此轮覆盖记录回看，未测 Provider 流式输出或物理触控板。

**惯性滚动复测。** 同一真实会话，直接向 macOS Native 窗口发送带 AppKit 手势及惯性阶段的像素滚动事件，未使用物理触控板。短距离往返两次未出现超过 16.7 ms 的帧。长距离每轮 9 秒、12 次甩动，每连续三次后反向，1,080 个事件中有 948 个经 AppKit 确认为惯性事件。测试跨过历史分页，各次均停在第 154 行、相同偏移。

长距离最终交替对照各三轮，统计滚动区间 MyGo 记录的全部帧。提前在后台解析视口附近已完成的 Markdown 回复，并复用原有按条数及字节限制的缓存。超过 16.7 ms 的帧从 9/2,660 降到 6/2,648，其中布局主导的慢帧从 4 帧降到 1 帧。分轮布局 P95 从 2.8–3.0 ms 降到 2.3 ms。合并样本的整帧 P95 从 6.1 ms 变为 7.0 ms，最慢帧从 25.2 ms 变为 24.0 ms。优化后六个慢帧中，绘制占主导的有四帧，布局和提交各一帧。本次使用 MyGo 帧追踪，结果描述窗口处理帧的时间。

## 项目、Workspace 与资源生命周期

- <a id="local-project-activation--2026-11-07"></a>[本地项目激活](native-parity-archive.md#local-project-activation--2026-11-07)
- <a id="project-clone-create-2026-11-10"></a>[克隆和创建项目](native-parity-archive.md#project-clone-create-2026-11-10)
- <a id="native-project-sidebar-parity"></a>[项目列表与混合置顶](native-parity-archive.md#native-project-sidebar-parity)
- <a id="native-project-management-completion"></a>[项目管理验收](native-parity-archive.md#native-project-management-completion)
- <a id="native-project-sidebar-recheck"></a>[项目侧栏与 SSH 复验](native-parity-archive.md#native-project-sidebar-recheck)
- <a id="native-workspace-ownership-audit"></a>[Workspace 状态归属](native-parity-archive.md#native-workspace-ownership-audit)
- <a id="native-workspace-ownership-implementation"></a>[Workspace 状态归属验证](native-parity-archive.md#native-workspace-ownership-implementation)
- <a id="w-01-切换及资源归属验收"></a>[Workspace 切换与资源归属](native-parity-archive.md#w-01-切换及资源归属验收)
- <a id="native-workspace-display-verification"></a>[Workspace 分支与 SSH 展示](native-parity-archive.md#native-workspace-display-verification)
- <a id="native-workspace-detach-verification"></a>[解除 SSH 关联](native-parity-archive.md#native-workspace-detach-verification)
- <a id="native-sidebar-history-recheck"></a>[侧栏历史](native-parity-archive.md#native-sidebar-history-recheck)
- <a id="native-empty-chat-move"></a>[迁移空 Chat](native-parity-archive.md#native-empty-chat-move)
- <a id="native-resource-lifecycle-audit"></a>[创建与关闭资源的复核](native-parity-archive.md#native-resource-lifecycle-audit)
- <a id="native-resource-local-follow-up"></a>[本地资源补齐](native-parity-archive.md#native-resource-local-follow-up)
- <a id="native-resource-local-acceptance"></a>[本地资源生命周期验收](native-parity-archive.md#native-resource-local-acceptance)

## Chat 与 Composer

<a id="chat-audit-20261120"></a>

### 2026-11-20 · Chat 会话与消息复核

本次按 C-01～C-21 核对现有生产入口与验收档案。历史编辑、原生历史导入和详情面板均已有 Native 入口。子 Agent 有 Hook 活动事件，尚缺可操作的会话管理流程。

- 发送、草稿、队列、编辑与 Compact 的最新证据见[Composer 复核](#composer-audit-20261120)及下列编辑与主动停止记录。
- 原生历史列表、预览和导入由 `chat_provider_history.go` 接入。真实 OpenCode 占用检查通过；Pi 真实占用曾漏判，修复后的进程夹具和真实 Pi 复验见下文。见[原生历史验收](native-parity-archive.md#native-provider-history-acceptance)。
- 计划、分页问答和轮次任务已有真实 Codex 窗口证据。详情、滚动条和 Git 动作的实机范围见[计划与任务](#native-chat-plan-questions-and-tasks)、[时间线滚动条](#native-chat-timeline-scrollbar)和[Source Control 对照](#native-source-control-parity)。


#### macOS 双端窗口补验（2026-11-20）

- C-02：两端在 Composer 粘贴含反引号、空行和中文的多行草稿，直接按 ⌘Q，重启后同一 Chat 显示原文。Native SQLite 的 draft 保留反引号与换行。未制造并发编辑冲突。
- C-03／C-04／C-12／C-21：两端加载相同的 120 条编号消息，末条含行内和块级公式、表格与围栏代码，工作台可访问性树均有对应内容。两端向上滚动后仍保留草稿并出现返回底部按钮。Native 从概览跳至先前消息，提问数从 25 增至 61。连续滚动时操作工具重置，未测量像素偏移或滚动条拖动。
- C-13：两端使用相同内容的隔离 Claude JSONL，展开可见相同的首条提示与最近回答。刷新后两端均收起预览，保留会话行。Native 取消旧列表和预览请求，按请求身份拒绝迟到响应。点击恢复后两端显示错误，退出弹窗仍保留原稿；Electron 日志报告没有可用模型，该样例未完成导入续聊。
- C-13 外部占用：通过临时 Go test overlay 用本机 Pi RPC 替代原来的进程夹具，get_state 确认其打开测试 JSONL。Runtime StartTurn 拒绝第二次写入，保留草稿且无消息或回执落库。未测两个进程同时启动。
- C-18：Electron 内嵌卡片退场期间保留列宽。Native 改为定宽卡片平移与渐隐，点击折叠后焦点留在标题按钮。双端实窗验证收起、重开及草稿保留，Native 再以空格从标题重开。打开右侧文件区时本次 Electron 转为浮层，Native 仍内嵌，未取得等宽临界点与逐帧动效证据。

<a id="chat-message-actions-20261121"></a>

### 2026-11-21 — C-17 消息操作与附件预览

- macOS 两端分别从隔离会话的消息缩略图打开同一张 1500 × 1000 图片。点击图片保持预览，点击放大从 100% 变为 125%，点击百分比回到 100%，点击遮罩关闭。Native 的滚轮缩放以指针为中心，并按图片与可用区域的尺寸限制平移。物理触控板捏合未实测。
- 双端在消息内右击同一 Workspace 文件链接，菜单均显示「打开」「使用 VS Code 打开」「打开方式」「复制相对路径」「复制完整路径」。本次核对菜单项，未逐个启动外部应用。
- 消息与代码复制、[消息定位](native-parity-archive.md#native-chat-timeline-minimap)沿用已有验收。Native 的 MyGo 测试通过实际选区和剪贴板核对整段与局部公式复制。核对 Electron 消息操作及快捷键，并在消息区按 ⌘F，未发现独立的消息分享或会话内全文搜索入口。

<a id="chat-details-overflow-20261121"></a>

### 2026-11-21 — C-18 详情入口收纳与内嵌卡片动效

- 在 macOS 两端的隔离工作台中打开一个 Chat 和三个文件标签。窄窗口（设置宽度 680）下，详情独立按钮收进「更多操作」。双端点击菜单首项「工作区信息」打开浮层，按 Escape 关闭并返回「更多操作」。Native 再加宽窗口，焦点回到恢复显示的详情按钮，连续点击可折叠及展开内嵌卡片。
- 宽窗口（设置宽度 1500）下，对同一组折叠、展开动作逐帧采样。Electron 读取渲染器的透明度、水平变换和边界，内嵌卡片宽度保持 280，平移约 12 px，采到透明度终点约为退场 154 ms、入场 204 ms。Native 在布局构建中采集驱动透明度及 12 pt 平移的进度，退场 152 ms、入场 201 ms。两端均保留 150／200 ms 的退场／入场配置。Native 样本记录布局进度，未测量 GPU 呈现延迟。
- 800／799 pt 分界、显式折叠与草稿恢复沿用已有记录。本次仅调整工作台工具栏详情入口的收纳与焦点。

<a id="chat-status-usage-20261121"></a>

### 2026-11-21 — C-21 会话状态与上下文用量

- macOS 简体中文，Electron 与 Native 完整工作台分别加载隔离 SQLite 会话。Electron 通过悬停计量环和输入 `/status` 打开两个入口；Native 通过计量环和功能菜单的「会话状态」打开。弹层中的会话 ID 与各自的数据库记录一致。
- 已用 1,250、上限 10,000、累计 24,000 时，两端显示 `1.3k / 10k · 13%` 和独立的 `24k`。Electron progressbar 和 Native AXProgressIndicator 均报告 13。去掉上限并重新加载后，双端状态弹层与计量详情均只显示已用和累计值，进度条随之隐藏。
- 其余入口沿用已有操作证据：[历史回答](#chat-questions-20261121)、[长会话定位](#chat-audit-20261120)与[概览拖动和键盘导航](native-parity-archive.md#native-chat-timeline-minimap)、[轮次文件树与 Diff](#chat-turn-progress-20261121)、[消息引用与复制](#chat-message-rendering-20261120)。本次清单覆盖生产入口；既有记录中的滚动性能和辅助技术专项不计作本次新增实测。

<a id="chat-context-recovery-20261121"></a>
### 2026-11-21 — C-16 上下文 Chat、资源重载和恢复

- Electron 在隔离的 macOS 工作台从编辑器右键添加上下文，填写备注并新建 Chat。核对保存的草稿，文件路径、1–4 行选区、原文和备注均已写入，新旧 Chat 草稿独立。Native 从文件右键追加到已有 Chat，保留原草稿和光标所在行的引用。另在 Native 编辑器跨两行拖选后新建 Chat，保存的选区逐字对应拖选范围，行号为 1–2，备注也已保存。
- Native Composer 在切换模型、Provider 或账号后重新加载资源，丢弃旧请求的迟到结果。同一配置刷新失败时保留上次成功的列表。使用本机 Pi CLI 验证工作区 Skill 可被发现，移除文件后旧指令在派发前被拒绝。Electron 实窗保持 Composer 建议菜单打开，通过设置接口禁用、重新启用隔离测试 Skill，两次均在当前菜单看到对应条目消失、重现。Native 的设置接口已成功切换测试 Skill；实窗复验时 macOS 会话已锁屏，未观察到菜单项的最终变化。
- Claude Code 和 OpenCode 的 Compact 归属、启动失败后的草稿恢复、Runtime 重启后的轮次归属均通过定向运行验证。桌面层回归覆盖完成事件先于旧快照返回、重复序号和其他线程的高序号更新。恢复竞态由可控回归覆盖。

<a id="chat-turn-progress-20261121"></a>
### 2026-11-21 — C-15 任务进度与轮次变更

- macOS 隔离 Electron 和 Native 窗口使用可暂停的 Provider 协议样例，在 Codex、Claude Code、OpenCode 各观察到 Composer 上方的任务从 0/2 到 1/2。切到文件再返回保留进度，完成后停靠卡退场，所属轮次显示 2/2。Native 将已结束的任务与 Agent 摘要移到本轮末尾，变更摘要跟在其后。
- Claude Code、OpenCode 和 Pi 的实际 CLI 另接本机回环模型。Native Runtime 收到了 Claude 的 TaskCreate 和 OpenCode 的 todowrite 中间态。两端窗口重开同一份已保存的任务记录、切换 Chat，分别显示 Claude 待办和 OpenCode 进行中；Pi 普通回复没有任务卡。
- Native 任务卡的标题栏保留整行按钮、键盘焦点和展开状态。悬停时标题与箭头加深，计数保持次要颜色。MyGo 离屏渲染比对悬停前后的标题和背景；运行指示器在普通模式随时间变化，开启减弱动态效果时保持静止。
- 变更摘要通过已有的 `git.turnChanges` 查询持久化证据，展示文件树和增删行数。Native 从最终回复的「查看变更」打开 `check.txt`，核对旧文 `before` 与新文 `after`；Electron 在隔离仓库实际新增一行后，从相同入口打开对应文件，显示 +1。
- 文件变更卡视觉复核：按 Electron 卡片重做标题栏、分隔线、目录与文件类型图标、行缩进和红绿统计。用图中相同的 7 个文件在 MyGo 离屏渲染得到 +218／−2；点击验证卡片开合、全部目录折叠与展开、单文件及整轮 Diff 的目标。Codex Diff 事件仅刷新所属轮次的卡片。
- 两端实窗核对本机、项目和 Git 详情，Composer 的模型和上下文用量（Claude 样例为 5 Token），以及系统默认账号的额度面板。相同 Codex 协议样例在两端显示 5 小时剩余 76%、每周剩余 89%。本次使用测试额度，未发起商业模型请求或兑换。

<a id="chat-agents-20261121"></a>

### C-14 子 Agent（2026-11-21）

- **双端窗口。** 在隔离的 Electron 与 Native 数据目录写入同一条 Provider 子会话记录。在 Electron 点击父时间线的创建记录，在 Native 用 Computer Use 点击工作区信息中的子 Agent。两端均打开右侧标签并显示 `C14 independent transcript`；Native 同时显示「只读」，父 Chat 保留在主区域。此窗口对照使用预置记录。
- **创建与续聊。** 本机 Pi 和由 Hearth 启动的 OpenCode 连接回环测试模型。父回合实际调用 `create_agent`，子回合收到任务并生成独立回复。通过 Runtime 追加提示后，同一子会话收到第二次回复。重启 Runtime 后，原父 ID 能找回同一子 ID；用子 ID 反向管理父 Chat 被拒绝。Pi 验证还核对了父会话收到结果、分离后子会话保留、取消后排队提示消失，以及归档后从活动列表移除。
- **详情与订阅。** 正式 Runtime 针对 231 条独立记录验证双向游标，向前翻页完整读取且无重复。挂载订阅后收到专属更新，取消后相同的父会话更新不再投递。Go 回归验证不同父 Chat 的同名 Provider 子 ID 隔离，拒绝对 Provider 子 Agent 执行托管动作。Pi 文件回归验证忽略其他子 Agent 的记录、避免重复读取，以及拒绝被替换成符号链接的输出文件。
- **Provider 边界。** 真实 Codex App Server 和 Claude Code CLI 均发现四个 MCP 工具。两者均尝试调用 `create_agent`。Codex 的自动审批未收到有效的 JSON 评估，拒绝执行；Claude Code 报告当前回环模型不支持自动权限检查，也拒绝执行。外部 OpenCode Server 无法继承按回合启动的工具。Pi 的第三方扩展未安装，父进程结束后继续写入的后台记录尚无跟踪与实机验收。完整编号保留未勾选。
- **构建与回归。** `go test -race ./...`、`go build ./...`、`go vet ./...` 和 `git diff --check` 均通过。Native 开发包已重建，通过 macOS 严格签名验证。本轮 Electron 与 Native 测试窗口已关闭。

<a id="chat-provider-history-20261121"></a>

### C-13 本地 Provider 历史（2026-11-21）

- **列表与恢复。** Electron 和 Native 各自读取隔离目录下的 60 个 Claude 会话。Electron 的列表在 520 px 视口内滚动了 1,300 px。Native 用 Computer Use 在历史列表向下滚动四页，可访问性树报告的起始项由 0 变为 16。两端均展开并恢复 `C13 history 30`，首条提示、末条回复和 68 字节的 PNG 附件一致。用户随后在 Native 实机用物理触控板两指上下滑动，确认连续滚动和停稳后点开目标行均正常。
- **导入内容。** 使用正式 Go Runtime 重读同一历史，工具请求和失败回执合为一条活动，保留调用 ID、输入、结果和失败状态，与 Electron 落库结果一致。Codex 集成测试删除原图后重启并重复导入，仍能读取同一份图片。OpenCode 回环测试覆盖工具失败和独立的 diff、todo。Claude 分叉夹具覆盖废弃回复；Pi 分叉导入核对了活动分支的摘要、模型、纯图片消息和工具错误，未混入废弃分支。
- **续聊和写入占用。** 独立 Pi CLI 通过回环模型生成真实会话文件。Native 导入后用原文件续聊，第二次模型请求包含原提示，回复写回同一文件。在真实外部 Pi 启动后立即提交，连续五次均保留草稿并拒绝发送。另用受控 RPC 将竞争安排在 Hearth 已打开会话、将要发送提示时，再启动真实外部 Pi，五次均在写入提示前中止。外部进程发现依赖操作系统的进程快照，独立 CLI 在最后一次检查后才开始写入的情况没有跨进程互斥保证。
- 此前验过的四种 Provider 筛选、账号与 Workspace 隔离、重复恢复、错误重试及实际 CLI 续聊见[既有验收记录](native-parity-archive.md#native-provider-history-acceptance)。

<a id="chat-history-20261121"></a>

### C-12 历史分页与会话管理（2026-11-21）

- 在隔离的 Electron、Native 实窗各打开两组 70 轮 Chat。在分页读取完成后注入一次失败，重试同一页可继续向前阅读。Native 测试构建从 MyGo 列表读取消息相对视口的位置。首条消息 A46 在加载前后均为 51 DIP，分页从 50 条消息增至 100 条，未自动再读一页。另一次测量在 64 DIP 处保持位置。
- Electron 普通翻页保留了 B46，但测得其顶部从 14 px 变为 24 px。失败重试时也观察到滚动至其他消息。Native 以 C-12-AC-01 的稳定偏移为验收标准。
- 两端分别延迟 A 的分页响应，再切换到另一个 Chat 或同一标签中的另一个历史版本。释放响应后，两种场景下窗口均继续显示 B 的消息。Electron 通过实际标签和版本按钮操作；Native 测试构建调用相应的工作台动作，使用真实窗口和 Runtime。
- 通过 Native Runtime 的 `chat.thread.get` 读取 140 条消息和同序号、同时间戳的 40,001 条活动。活动按 40,000＋1 分页，继续向前翻页后收齐 140 个消息 ID 和 40,001 个活动 ID，活动页之间无交集。
- 隔离 Runtime 通过 `chat.manage` 完成重命名、归档、恢复和删除，核对恢复后的草稿及删除后的存储。侧栏导航与标签生命周期由既有实窗记录和 `TestSidebarChatArchiveKeepsDraftAndRemovalDoesNotLeaveTabs` 覆盖。

<a id="chat-versions-20261121"></a>

#### C-11 · 历史编辑、版本切换与回复分叉（2026-11-21）

- Electron 与 Native 的隔离窗口均从已保存的编辑草稿发起重发。Codex 协议程序校验请求中的源会话和编辑轮次，并拒绝第一次子会话启动。Native 在原标签保留编辑器、修订附件和普通草稿，点击发送即可重试。Electron 首次失败后窗口曾停在失败版本，重新加载恢复原编辑器后重试成功。两端各收到一次成功的修订消息。
- 在成功版本另写一份普通草稿，再依次查看失败版本、原版本并切回。原消息保留原回答和 `source.txt`，失败版本保留失败消息，成功版本显示修订回答、`revised.txt` 和自己的普通草稿。检查两端 SQLite 投影和对应附件文件，两个文件的内容均与各自版本一致。Native Runtime 的独立补验还重放了成功的操作 ID，Provider 未重复收到请求。
- 两端在已完成的助手回复上点击「分叉到新聊天」，得到独立标签、所选历史和空 Composer，源标签保留草稿。Electron 另从较早回复分叉，只有前两条消息。Native 通过正式 Runtime 入口分别核对 Codex、Claude、Pi、OpenCode 的较早回复分叉，均排除后续问答；OpenCode 服务故意返回超出选择范围的历史时，拒绝创建本地 Chat。
- 双端窗口使用可控 Codex 协议程序。Provider 专项中，Pi 运行本机 CLI，覆盖在下一条用户消息前分叉、克隆当前末条回复及源文件保护。Claude 使用隔离 JSONL 核对首次续写所绑定的 assistant UUID；OpenCode 使用本地 HTTP 服务。此轮未在四种 Provider 上分别发起线上模型请求。

<a id="chat-writer-20261121"></a>

#### C-10 · macOS 本地会话写入权与重连（2026-11-21）

- 在隔离的 Electron 和 Native 实窗，使用可控制写入冲突和断线的 Codex 协议测试程序。首次发送成功后，第二条被 Provider 拒绝。Native 用占用提示替换输入框。终止该窗口的 Runtime 后，监督进程重新启动 Runtime；此时令 Provider 在恢复会话时断开，点击重试显示错误 toast，草稿和占用状态均保留。连接恢复后，点击重试还原原草稿，再点击发送才产生回执。两端协议日志各有两次成功接收，受保护的草稿均只收到一次。重新编译并重开 Native 后，时间线只有两条用户消息及对应的两条回执。
- Electron 在复用现有 Provider 连接时，首次重试曾提前显示输入框，再发送仍被拒绝。退出重开后，占用期间重试仍保持占用，断线后重试失败，恢复后可重新编辑并显式发送。Native 对已知冲突重新确认原 Codex 会话身份。
- 用独立的已打包 Native Runtime 验证其他 Provider。Claude、Pi 通过带指定会话参数的独立测试进程占用会话，OpenCode 通过本地 HTTP 服务报告目标会话忙碌。三者均拒绝直接发送，占用解除后重试保留原草稿和消息。OpenCode 还覆盖状态服务不可用、恢复后同一服务上的另一会话仍忙碌。此组验证使用进程与协议夹具。
- 将同一 Codex 会话放入两份独立数据目录，启动两个 Native Runtime，同时通过正式发送入口续写。两个 Runtime 通过操作系统文件锁协调对同一 Provider 会话的写入。协议端只接收一次；另一端显示写入冲突，使用正常草稿恢复入口取回原文，持有方结束前重试保持占用，结束后重试成功。
- 离线 SSH Workspace 的发送入口拒绝本地执行，测试核对草稿、消息和提交记录。跨机远端派发与恢复等待 R-01-AC-03。Stop 与 Escape 见[主动停止记录](#native-chat-user-stop)。

<a id="chat-queue-20261121"></a>

#### C-09 · macOS 本地 Chat 发送队列（2026-11-21）

- 在隔离工作台通过两端生产 Runtime 的发送入口，使用可控制完成时机的本地 Codex 协议程序保持首轮运行，再提交三条待发送消息。其中两条含文件上下文与已导入的 `note.txt` 附件，另存一份未发送草稿。Electron 退出重开后、Native Runtime 重启和 Native 应用正常退出重开后，均保留队列顺序、附件与草稿，等待显式继续。
- 两端实窗中，有草稿时「移回输入框修改」禁用。清空后移回第一条，输入框恢复 `C09 rich @check.txt`、行内引用和附件。Electron 焦点位于编辑器，Native 通过直接追加文字验证可继续编辑。删除第二条、继续第三条后，两端 Provider 均收到一次该条消息的文本、文件上下文及上传文件路径。两端 SQLite 均保留先前移回的草稿、一个文件附件和一个行内引用。Electron 首次恢复时因模型尚未完成检查而暂停；刷新测试 Provider 后继续成功。
- 单独验证后台完成。Electron 在前一轮等待时排队，切到文件标签后让 Provider 完成，两轮依序结束，文件仍被选中。Native 在重开后点击「继续发送」并切到文件标签，队列三项按原顺序各产生一个独立逻辑轮次。末条回执与其用户消息同属一个轮次。完成后仍选中文件，切回 Chat 可见回执和原草稿。
- Native 的队列移回操作按当前显示的标签决定焦点。派发时即记录消息的逻辑轮次，保留提交来源和原始 Composer 草稿供启动失败时恢复。新发起的普通轮次清除空队列遗留的暂停状态；停止与 Provider 成功事件竞争时，队列继续暂停。定向 Go race 回归覆盖停止竞争、旧草稿修订拒绝、失败回收和子会话完成归属。Electron 队列套件使用工作树内置插件资源运行，29 项通过。本轮协议程序控制模型回复时机；此前真实 Codex 的普通队列验收见[归档记录](native-parity-archive.md)。

<a id="chat-plan-20261121"></a>

#### C-08 · macOS 计划实施与恢复（2026-11-21）

- [先前的真实 Codex 验收](native-parity-archive.md#native-chat-plan-questions-and-tasks)覆盖生成后实时切换面板、跳过、重开、反馈修订和当前／新 Chat 实施。本轮使用隔离工作台和可控制失败、中断与成功的 Provider 协议程序。
- Electron 实窗下载 Markdown，建议文件名为 `C08-Export-中文.md`，正文 64 字节，末尾含换行。同 Chat 的派发已被 Provider 接受、随后执行失败时，原版保留失败记录并消费计划。在新 Chat 停止执行后，原版停留在目标 Chat。
- Native 开发包的 Runtime 通过生产 IPC 连续执行三次操作：同 Chat 实施失败、在新 Chat 中断、回到源计划重试成功。前两次均保留源计划，最终只记录一次成功实施。该恢复行为满足 C-08 对失败重试的要求，与上面两项 Electron 行为有差异。
- Native Runtime 能力核对：Claude 以 plan 权限模式启动，ExitPlanMode 生成可实施计划；OpenCode 使用服务端公布的 plan agent，缺少该 agent 时拒绝派发；Pi 将不支持的 plan 模式归一为 default。上述为协议验收，未连接三个 Provider 的真实模型。
- Native 实窗首次下载时用户遇到内联的通用错误；重试实施也暴露测试 Codex 缺少 thread/resume 回执。已调整保存窗口和导出目录、使用 Chat toast，并修复测试程序的恢复应答。修复版实窗使用默认文件名保存成功，原版和 Native 的 Markdown 经 cmp 逐字节一致。用户确认当前 Chat 第一次实施失败时弹出 toast，在新 Chat 点停止后自动回到源计划。随后在源 Chat 重试成功。Native 测试库中，源 Chat 为 idle，已实施记录恰好一条，待处理请求已清除，子 Chat 状态为 interrupted。

<a id="chat-questions-20261121"></a>

#### C-07 · macOS 用户提问（2026-11-21）

- Electron 在隔离工作台中从 Composer 发起一轮 Codex 协议问答，选择 Blue 后进入密码输入框，回车提交。测试 Provider 收到两题的回答。展开「询问了 2 个问题」，普通题显示 Blue 和选项说明 Ocean，私密题显示「答案已隐藏」。
- 使用相同协议程序，从开发包的 Native Runtime 发起另一轮问答。带首尾空格的私密输入成功提交，再次提交同一请求被拒绝。普通答案进入历史，Electron 和 Native 测试数据库的逻辑导出均未检出虚构的私密答案。后续 Native 窗口步骤由用户操作。
- Native Claude 流式协议夹具收到了按题目对应的两个选择和中文自由输入。OpenCode 本地 SSE 服务推送另一客户端的回复，Runtime 保留选项顺序并结束请求；另有回归覆盖拒绝过期提交和外部回复中的秘密字段脱敏。本机 Pi CLI 的扩展通过确认框收到拒绝，取消 fork 后原会话记录完整。
- 后续 Electron 实窗分别提交 Claude 和 OpenCode 的两项选择及中文补充，也通过本机 Pi 扩展先选 Blue 再输入中文。OpenCode 在第二题切到文件再返回，页码和未提交输入均保留；Pi 切换后也保留输入。本地协议服务或模型端均收到对应答案。三组题也从打包的 Native Runtime 发起并结束为 idle。MyGo 无窗口测试使用这三组实际活动快照展开历史，并验证 Claude 和 OpenCode 从问答草稿重建第二题及中文输入。
- Native 实窗第一次验证时，切回 Chat 后仍在第二题，Provider 收到单次回答，但私密输入明文可见。MyGo 的多行文本框忽略 Password，现已改用单行密码控件。回归验证了屏幕阅读器读不到明文、复制不会传出答案、草稿不含私密值，且实时回答仍保留供提交。修复后用户在四个 Native 标签实测，Codex 的私密题显示圆点，Claude、OpenCode 和 Pi 的普通题显示明文，与四组请求的 secret 标记一致。
- 在修复后的 Native 工作台，用户在四个标签里分别作答、提交，并确认提交按钮退场。四个会话均回到 idle。五个请求均为 resolved（Pi 连续两次扩展提问），Claude、OpenCode 的回执与历史逐题一致，本机 Pi 的模型端收到选项和补充文字，Codex 回执包含两题，历史及回答详情均排除私密字段。此次 Codex、Claude 和 OpenCode 使用本地协议夹具，Pi 使用本机 CLI 及本地模型服务。
- 中断恢复：Codex 问答待回复时终止隔离 Native Runtime，再用原数据库重新启动。正常终止及强制结束进程两种情况下，历史均保留已结束的未回答请求，待回复列表为空，再次提交被拒绝。Electron 的 Pi 扩展在第一题停止后，重启仍显示轮次已停止及待回答卡片；这是该原版场景的实测限制。

<a id="chat-approvals-20261121"></a>

#### C-06 · macOS 双端权限审批（2026-11-21）

- Electron 和 Native 分别从本地 Workspace 的 Composer 发起请求，使用隔离的 Codex 协议程序生成实时审批并记录响应。首张卡片只有「允许本次」与「拒绝」，后续请求提供会话授权、命令匹配规则和取消。Native 从 Runtime 的请求选项构建按钮，并在卡片内显示待授权的规则内容。审批仅由 Composer 接受输入。
- 双端分别点击单次允许、拒绝、命令匹配规则和会话授权。程序收到各请求对应的 `accept`、`decline`、原始规则对象和 `acceptForSession`。暂停隔离 Runtime 后，两端卡片均显示「提交中」，恢复后进入下一张卡；每个已回答请求只有一条回执。程序只记录决定，没有执行命令。
- 撤回未回答的第四个请求并结束轮次后，两端恢复 Composer，数据库中的请求均为 resolved，协议日志均没有第四条决定。另行拆开发送撤回与轮次结束时，Electron 在轮次结束前仍显示卡片。过期请求的 Runtime 拒绝、无重复发送和换场后的键盘失效由回归覆盖。
- Electron 还实点「取消」并收到 `cancel`。Native 已核对该按钮，第二轮窗口控制超时，因此未取得 Native 单独点击取消的协议回执。OpenCode 的单次允许、匹配授权、拒绝和自动回复失败转人工通过本地协议回归；本次未逐家连接外部 Provider。

<a id="chat-tool-cards-20261120"></a>

#### C-05 · macOS 双端工具调用（2026-11-20）

- Electron 和 Native 从各自隔离的 SQLite 历史打开相同的两轮 Chat。默认显示耗时、最终回复和独立错误。展开第一轮后，reasoning 和相邻工具共用一组，中间正文分隔后续修改文件组。第二轮单独展开，显示失败的命令、输出及退出码 7。两端均显示轮次耗时和消息时间。
- 在同轮插入状态为 running 的审批记录后，两端在耗时标题收起时仍显示关联的两个工具组，Native 另显示「需要确认」。领域回归覆盖 pending 提问及其解决后恢复折叠。此处验收的是分组边界，审批的实际提交按 C-06 跟踪。
- 两端分别展开 MCP 工具，对照 JSON 查询、原样输出和结构化计数 42。搜索工具显示查询、来源及摘要，MCP 结果解码同一张内嵌 PNG。文件变更卡显示同一文件的新增和删除各一行，展开可查看旧行与新行。Native 使用只读代码和 Diff 控件，支持直接从文件路径打开目标。
- 本次走两端生产工作台的历史回放入口。实时 Shell 复合动作、命令输出切换与路径打开沿用[此前双端验收](native-parity-archive.md)。本次未逐家调用外部 Provider。

<a id="chat-message-rendering-20261120"></a>

#### C-04 · macOS 双端消息渲染（2026-11-20）

- **正文链接**。Electron 和 Native 在隔离的本地 Workspace 打开用户与助手消息中的文件。对同一条 `C04/check.txt#L3C2` 链接，Electron 的光标位于第三个 21 px 行框、偏移一个字符，Native 开发包的临时只读采样读到编辑器光标为第 3 行第 2 列。目录和已确认缺失的文件仍显示标签，打开操作禁用。裸网址在两端解析为 Example Domain 并打开工作台浏览器。两端从读取工具的路径进入文件，返回后工具输出仍收起。
- **已发送引用与附件**。两端分别从 Composer 发送带文件引用和 Skill 的草稿，由本机 Pi 接收并完成回复。消息中的短文件名可打开原文件，Skill 保留在正文原位置。另用导入包装的纯附件消息和附带正文消息核对文件名及复制入口，双端复制得到的都是完整请求正文，缺失附件的本机路径没有出现在消息里。紧凑围栏没有工具栏，长消息折叠及悬停操作沿用既有工作台证据。
- **富内容与展开**。两端的 Chat 将 Mermaid 围栏呈现为可复制源码。HTML 粗体与跨段落的 `details/summary` 均在实际消息中展示，展开后才出现正文，脚本内容不显示。两端实际解码同一张 100 × 100 的公网 PNG。另从已发送的图片附件打开独立预览，看到缩放操作并按 Escape 返回消息。在使用保留地址模拟 DNS 的网络下，Native 拒绝该地址并保留替代文字，公网图片验证使用实际公网地址。
- **本地外部文件**。从 Chat 点击 Workspace 外的测试文件，两端提示授权目录，确认后在工作台打开只读标签。Native 实窗验证取消后仍留在原 Chat。Runtime 回归覆盖文件在确认期间被替换、取消后的凭据重放，以及确认后读取同一文件。SSH Chat 仍按 R-01 跟踪。

<a id="chat-timeline-20261120"></a>

#### C-03 · macOS 双端时间线（2026-11-20）

使用隔离的 Electron 和 Native 工作台，从 Composer 通过本机 Pi 发送消息。本地模型端点分别返回短回复和分批到达的 85 段文本。历史轮次使用预置消息、reasoning 和六条工具记录。

- **AC-01**。两端发送后用户消息距视口顶部约 24 pt，短回复完成后下方保留空间。Native 从“正在思考”切换到固定耗时，短回复样例为 1.2s；历史 reasoning 展示“已思考”。长回复越过首屏时两端继续跟随。上滚后，Electron 的滚动偏移保持 5453，Native 继续显示同一组历史行。回到底部后两端都跟到第 85 段。
- **AC-02**。在底部展开和收起耗时标题及六条工具记录，两端的标题均保持在原位置。Electron 展开工具组前后，工具组标题距视口顶部均为 502 pt。双端复验滚轮、拖动滑块及键盘接管，Native 的 Page Up 翻到更早的编号消息，Electron 的 End 回到底部。
- **AC-03**。两端切换工作区信息、打开右侧文件区并改变窗口尺寸，消息与 Composer 保持在对话栏内。Electron 在 1048、729 和 1392 pt 宽的 Chat 视口从外沿拖回历史；缩放后实测从底部偏移 3834 拖至 1574.5。Native 在 800 pt 对话栏及宽窗口文件区旁拖到历史消息，窄至 480 pt 时查看了 Composer 布局。最终 Native 开发包复验了短回复和工具区分隔线旁的滑块拖动。

<a id="chat-send-scroll-20261121"></a>

**2026-11-21 发送定位复验。** 对照 Electron 的约 300 ms 减速定位，在完整 Native 工作台通过本机 Pi 和可控流式端点复验。使用隔离的 50 条历史消息，从底部及向上约 3300 pt 的位置发送，短回复结束后用户气泡均稳定在视口顶部下方 24 pt。在动画开始约 85 ms 时上滚，气泡随后保持在 720.4 pt 直到运行结束。85 段回复在留白耗尽后继续跟随，手动上滚可阅读历史，回到底部后跟至结束。四次发送动画的 MyGo 单帧处理耗时最大值分别为 10.1、10.8、10.8 和 8.5 ms。该计时范围为发送动画，未测量物理触控板到屏幕显示的延迟。

<a id="chat-draft-lifecycle-20261120"></a>

#### C-02 · 普通草稿与消息编辑草稿（2026-11-20）

- **双端工作台**。在各自独立的 macOS 测试数据中，恢复同一 Chat 的 Composer 和最后一条用户消息的编辑框，分别输入不同的中文标记。切换输入焦点、关闭标签并从侧栏重开、修改后按 ⌘Q 并冷启动，两端均恢复各自的内容。切到新 Chat 时输入框为空，返回原标签仍有两份草稿。复核了两端 SQLite 中独立保存的普通草稿与编辑草稿。
- **延迟保存与退出**。暂停测试用 Native Runtime，在窗口修改普通草稿，再把编辑草稿连续改为 A、B，随即按 ⌘Q。Runtime 暂停期间桌面进程仍在，SQLite 仍为旧值。恢复 Runtime 后应用自行退出，冷启动看到最新普通草稿和 B。Native 在编辑器和窗口失焦时提前保存普通草稿，标签关闭等待所属 Chat 的两份草稿，退出等待连续编辑的最后一次写入。
- **冲突恢复**。在隔离数据库中写入更新版本，保留窗口中的旧版本。Native 在普通草稿保存或退出遇到冲突时保留输入和窗口；点击「重新加载」后仅普通草稿更新。编辑草稿的过期保存被拒绝，窗口仍显示本地输入；主动取消后恢复另一写入者的内容。SQLite 回归另验过期取消不能删除较新编辑草稿。
- **与原版的差异**。同样注入较新普通草稿时，Electron 首次保存返回 `CHAT_DRAFT_REVISION_CONFLICT`，当时 SQLite 仍为较新值。随后按 ⌘Q，退出后 SQLite 变为窗口中的旧草稿。Native 按 C-02「恢复后不覆盖更新内容」保留冲突保护。

#### Chat 详情与快捷提交双端实测（2026-11-20）

- **C-03／C-18**：以 Chat 可用宽度为准，两端在 800 pt 显示内嵌详情，在 799 pt 从标题按钮打开浮层，Escape 返回按钮。主动折叠后切换侧栏，使窗口经历宽、窄、再宽，折叠状态和草稿均保留。Native 在 800 pt 拖动外沿滚动条，历史从第 115～122 条移动至第 84～97 条，并出现返回底部按钮。Electron 同次拖动未观察到历史移动。极窄工具栏收纳及逐帧动画仍待核对。
- **详情项目行**：Native 补充主机行、SSH 状态和不可用项目说明，保留路径尾段和完整可访问名称。双端本机项目显示「本机」和完整项目路径；本轮未连接 SSH 验证断线界面。
- **C-19**：两端各用独立工作树和本地 bare remote。工作树有改动时显示一项、+2 −0 和提交入口；干净且领先时显示 ↑1 并允许推送。detached HEAD 显示短 SHA，分叉显示 ↑1 ↓1，仅落后显示 ↓1，同步不显示箭头。制造真实的 add/add 合并冲突后，两端禁用提交并提示「正在进行 merge」。点击更改后均在 Source Control 看到冲突文件，原聊天草稿保留。
- **C-20**：从 Chat 详情打开快捷提交，关闭「包含未暂存的更改」后，两端选中数从 2 降到 1。提交并推送至拒绝接收的测试远端，两端均提示「提交成功，但推送失败：远程仓库策略拒绝了推送。」Git 核对本地领先 1 次提交，仅包含选定文件，未暂存文件仍在工作树。
- **C-20 模型与冷启动**：修复 Native 首次从详情打开弹窗时未加载提交模型设置。两端使用真实 Pi CLI 和本机回环模型，显式生成得到约定标题，取消延迟生成后可继续编辑，Git 未新增提交。留空提交与留空提交并推送均得到约定标题；推送成功后本地和测试远端指向同一提交。关闭所有测试 Provider 后，两端空消息时禁用生成与提交，填写消息后可提交；Git 历史均出现手写标题。未接入公网模型服务。

- <a id="native-chat-composer-primary-flow"></a>[发消息、流式响应和草稿恢复](native-parity-archive.md#native-chat-composer-primary-flow)
- <a id="native-chat-user-stop"></a>[主动停止响应](native-parity-archive.md#native-chat-user-stop)
- <a id="native-chat-plan-questions-and-tasks"></a>[计划、问答与任务列表](native-parity-archive.md#native-chat-plan-questions-and-tasks)
- <a id="native-chat-timeline-scrollbar"></a>[时间线滚动条](native-parity-archive.md#native-chat-timeline-scrollbar)
- <a id="native-chat-timeline-minimap"></a>[时间线概览](native-parity-archive.md#native-chat-timeline-minimap)
- <a id="native-composer-action-drawer"></a>[Composer 操作抽屉](native-parity-archive.md#native-composer-action-drawer)
- <a id="native-chat-attachment-presentation"></a>[附件展示](native-parity-archive.md#native-chat-attachment-presentation)
- <a id="native-composer-and-user-message-edit"></a>[编辑 Composer 与已发送消息](native-parity-archive.md#native-composer-and-user-message-edit)
- <a id="native-richtext-composer-20261114"></a>[富文本 Composer](native-parity-archive.md#native-richtext-composer-20261114)
- <a id="composer-reference-search-and-pointer-selection"></a>[引用搜索与选择](native-parity-archive.md#composer-reference-search-and-pointer-selection)
- <a id="native-composer-definition-directory-globstar"></a>[引用定义与目录忽略](native-parity-archive.md#native-composer-definition-directory-globstar)
- <a id="native-multiline-image-copy-retry"></a>[多行引用复制与图片重试](native-parity-archive.md#native-multiline-image-copy-retry)
- <a id="native-chat-markdown-go"></a>[Markdown 的 Go 解析](native-parity-archive.md#native-chat-markdown-go)
- <a id="native-chat-markdown-direct"></a>[Markdown 直接渲染](native-parity-archive.md#native-chat-markdown-direct)
- <a id="native-archived-chats"></a>[归档 Chat](native-parity-archive.md#native-archived-chats)

<a id="composer-audit-20261120"></a>

### 2026-11-20 · E — Chat Composer 实施前核查

对照本工作树 Electron 的 `features/chat/chat-composer*.tsx`、`chat-view.tsx` 与 Native 的 `cmd/hearth/chat_composer*.go`。本轮核对生产源码并运行离屏测试；窗口操作沿用上方链接中的历史记录。本轮未操作真实窗口、SSH 或 Provider 账号。

| 验收范围 | 生产链、证据与差异 |
| --- | --- |
| E-01、E-01-AC-01 | 原版 Lexical 输入与文档恢复对应 Native 的 `rt.EditorBase`、`composerEditorText`、`composerEditorSnapshot` 和 `sendChat`。宽度、主题更新沿用同一份 Document；正文、引用和媒体源语法随草稿及发送请求保存。锁定版 MyGo richtext 套件覆盖 Markdown、链接、输入法组合、撤销和布局重算；桌面回归覆盖富草稿往返及媒体源语法。当前输入路径的微信输入法未重新手测。 |
| E-02-AC-01／02 | 原版文件搜索切换查询时清空候选；Native 的 `loadComposerPaths` 取消旧请求，但等新结果返回才替换可选行。点选和键盘确认共用 `replaceComposerSuggestion`，写入相对路径、类型、独立 ID 与选区。既有实测覆盖文件发送、目录插入、重启和光标位置；本轮 Git 搜索与富文档回归通过。 |
| E-03、E-06-AC-01／02 | Electron 的 `canSend` 检查 uploading；Native 的 `importComposerAttachments` 在后台导入，按钮与 `sendChat` 的阻断条件均未检查 importing。已有正文时可先发出，稍后返回的附件才合入草稿。Native 对普通段落的修饰键 Enter 分支也与原版有差异。附件归属、落盘失败和发送启动失败的草稿恢复回归通过。 |
| E-06 发送反馈 | 普通发送立即清空可见草稿，并按同一消息 ID 在时间线显示待确认消息。排队发送不预插时间线。提交期间可调整当前 Provider 的模型和 Plan 模式，配置写入在本次提交确认后执行。SQLite 回归核对确认快照、启动失败恢复及暂停队列的顺序。2026-11-20 已启动 Electron Dev 和重新编译的 Native，应用列表确认二者同时运行。Computer Use 未获两个窗口的访问权限，本次尚无控件、焦点、响应时间或发送结果的双端观察。 |
| E-04、E-11-AC-01～03 | 对照原版 `buildSlashItems` 与 Native 的 `composerActions`、`chatComposerActionDrawer`。抽屉按 Composer 左右边界定位，独立滚动，打开与关闭共用可反向过渡，减少动态效果时直接到目标位置。历史实测覆盖打开、关闭和键盘选择。原版优先原生 init，去掉重复命令，并允许搜索命令别名；Native 固定插入提示词。Native 对搜索失败时的 Tab 也没有聚焦重试按钮。 |
| E-05-AC-01 | `chat_configuration.go` 将账号、模型偏好与权限控件接到配置请求。Runtime 回归验证已有轮次及草稿所有权，历史实测覆盖四种 Provider 的控件差异。跨账号实际权限处理和配置保存失败恢复仍缺完整证据。 |
| E-07 | 原版 Runtime 的 `chat-manager.ts` 识别四种 Provider 的编辑边界；Native 的 `chat_message_edit.go` 接到 `chat.branch.create`，但 `chat_edit_version.go` 只接受 Codex 会话。历史隔离验证覆盖编辑、取消、重发、切换版本及引用恢复。 |
| E-08、E-09-AC-01 | Native 的 `chat_attachments.go` 可显示标注并处理关联截图，Runtime 测试验证提示词保留评论、过滤页面 URL。B-09 尚缺 Browser 生产标注入口。原版 `chat-view.tsx` 的上下文用量控件和待添加 Browser 引用选择器在 Native 工具栏中缺失。两行最小高度、长输入上限、按 Composer 宽度 620 切换模式控件和焦点边框均已接线，历史窗口覆盖输入增长与模式切换的部分场景。 |
| E-10-AC-01／02 | `chat_composer_surface.go` 按请求身份控制进出场、快速撤回、活动标签焦点与减少动态效果。离屏测试确认退场审批无法响应 Enter，新提问获得输入权。原版 `chat-message-queue.tsx` 为仅附件的消息提供提示和数量，Native 的 `chat_queue.go` 仅展示正文。 |

本轮运行桌面及 Runtime 的 Composer、引用、附件、队列、配置、历史和标注定向 race 测试，另运行 `go test -race -count=1 ./internal/core -run ChatInlineDocumentPreservesReferenceOwnership` 和 `go test -race -count=1 github.com/egoist/mygo/ui/richtext`，均通过。`go build ./...` 通过。


<a id="composer-alignment-20261120"></a>

### 2026-11-20 · Chat Composer 实施与验证

**E-06 提交失败与重试。** 在 Electron 和重新编译的 Native 各自的测试数据库中，仅让带指定标记的消息写入失败。两端从 Composer 按 Enter 后均显示短 Toast，原文恢复，发送按钮可用，键盘焦点回到文本输入区。Native 直接续写后换成短标记重发，收到 `PARITY_RECOVERED`。Electron 重发的用户消息已落库，但这次测试实例将其记为 failed；既有正常发送、排队和停止实测见下文。

**E-09 待添加 Browser 引用。** 在两端的隔离 Workspace 中预置相同的页面元素引用，再从真实 Composer 工具栏打开选择器。选中后引用进入草稿。Native 持久化数据包含 selector、页面 URL、元素正文和行内范围，原待添加列表清空，重启后草稿中的引用仍可见。Runtime 回归验证传给 Provider 的页面 URL 已移除凭据、查询参数和片段。E-08／B-09 的页面圈选、截图和评论继续暂缓。

**文件选择和计划模式修复后复验。** Native 打开附件面板前激活应用。最终开发包中单击 18 字节的 `parity-note.txt` 后，「打开」可用；确认后草稿出现文件名和 TXT 类型，点击移除后正文保留。前一次对照中 Electron 已完成同一 TXT 的添加与移除。双端测试时，后台窗口截图可能停留在旧画面，Native 附件卡片回前台后再次拍摄确认。

两端均在非空草稿上用 Shift+Tab 切入计划模式，保留草稿并显示可用的发送箭头。Native 在配置保存期间接受提交，等该配置保存成功才启动对应 Turn；配置保存失败则保留草稿。两端都复验了切换后 Enter 提交同一条纯文本标记并收到 PARITY_OK。空草稿按 ↑ 召回最近正文，撤销后两端均回到空草稿、发送按钮禁用。

宽栏权限 Select 在两端都实拍到三个选项、说明和选中勾号。Native 的完全访问勾号已改为橙色，复拍确认。Native 继续使用 Context Menu 的投影和动效；两端静态截图中 Native 投影更浅。对两个开发窗口的菜单区域分别以 60 Hz 请求录制，按截图中相对收起态的像素差统计可见变化。以 3% 和 98% 为阈值，Electron Select 展开约 300 ms、关闭约 180 ms，Native Select 展开约 181 ms、关闭约 72 ms。这是本次屏幕观测的可见区间，Native 按已确认的设计复用 Context Menu 的 300 ms 展开和 100 ms 关闭配置。进入最近一条消息的编辑态，两端主 Composer 均保留正文且禁止发送；Native 的行内发送按钮改用前景色、取消按钮改为透明底，已重新构建并复拍。

**状态与 MCP 面板。** 双端实际输入 `/status` 和 `/mcp` 并确认。Native 原先只提供辅助功能标题，首行内容与关闭按钮共占一行；补加可见标题后重编复拍。状态面板的会话 ID 改用等宽字，Token 数量改为与 Electron 相同的 k/m 格式。MCP 对照发现 Native 将工具清单当作连接信号。改为读取 Provider 报告的连接状态，重编后两端共有服务均显示「已断开」，列表行补齐边框。服务清单来自各自运行环境。

**微信输入法、真实提问与提交。** 在两个测试聊天的主编辑器与真实 Codex 提问中，用微信简体拼音输入 ni，空格选中「你」，组字时按 Enter 只上屏。主编辑器提交后的两端时间线保留完整中文正文并收到 PARITY_OK。提问卡自由回答包含「PARITY_IME 你 ni」，提交后两端收到 PARITY_OK。依照 Electron 实拍调整 Native 提问卡的选项编号、文字对齐、导航和停止按钮位置，以及输入与提交按钮的同行布局；重新编译后再次发起真实提问、录入并提交。

**超长纯文本提交。** 两端分别粘贴超过 256 Ki 字符的合成测试稿并提交。Native 短暂显示待确认正文，随后显示「未能更新对话，请重试。」并恢复草稿和可用的发送按钮。点回编辑器后换成短标记 PARITY_RECOVERY，时间线收到 PARITY_OK。Electron 出现待发送正文及「正在思考」，超过两分钟仍显示停止按钮，点击停止并关闭、重开测试标签后仍可见该状态。只读核对两个本地数据库，均未发现以 PARITY_SIZE 开头的持久消息。当时未能确认键盘焦点。后续用可重复的写入失败补验，结果见本节 E-06。

**Native 长粘贴与超限提示。** 普通纯文本一次粘贴超过 1,000 个字符时，Composer 保留独立可移除的「粘贴的文本」卡片，可继续输入说明。超过发送上限时使用 Toast「消息太长了，请缩短后发送。」。原先的行内提示已移除。开发包实测 269,748 字符的粘贴，输入框保持空白，Toast 位于全局通知层。点击卡片自动展开右侧工作区并打开文本 Editor，主聊天仍可输入；重复点击复用同一右侧标签。实机确认右侧编辑后主栏卡片预览同步更新。替换全文、保存并切回聊天后卡片显示新的预览；仅发送该卡片，Codex 收到修改后的正文并返回 PARITY_CARD_OK。另实测单独移除测试卡、重启后从聊天恢复另一张 1,320 字符的卡片，以及从活动 Editor 退出并重启后恢复该标签及正文。草稿保存文本及卡片 ID，Editor 按所属 Chat 和 ID 更新，提交时按卡片顺序附在正文之后；SQLite 重启与清理回归覆盖未发送的草稿。

**修复前的双端窗口逐态复验（Codex）。** 两端「＋」抽屉的八个可见入口顺序一致，首行高亮。搜索 `@chat_composer` 后按 Enter，两端都显示蓝色 Go 文件图标和行内文件引用。输入无匹配的斜杠命令时，Electron 的提示在抽屉中居中，Native 原先靠左且抽屉偏矮。改用共用空结果视图并重编后，Native 复拍确认提示居中；两端窗口宽度不同。Shift+Enter 输入相同两行正文，两端均在原高度显示两行，发送按钮可用。Shift+Tab 进入计划模式时两端均保留两行正文并出现计划图标，Native 首次采样的发送按钮呈禁用态，Electron 仍可用。尚待核对配置保存后的状态。

**修复前的文件选择复验。** Electron 从系统面板导入同一份 18 字节测试 TXT，Composer 显示文件名和 TXT 类型，移除后回到空草稿。Native 在重启前后分别通过完整路径和进入目录双击文件复验，面板报告文件已选中，但「打开」仍禁用。取消后可回到 Composer。当前构建的文件选择至草稿卡片路径仍待查明并复验。

**待发送面板视觉复验。** 在 Electron 与重新构建的 Native 中，分别于 Codex 输出期间将同一条 `ALIGN_QUEUE` 入队，截取单行队列与 Composer 同时可见的工作台画面。两端队列均相对 Composer 左右各内缩约 44 个截图像素（22 个逻辑单位），底角由 Composer 遮住，编辑和删除图标都在面板内。Native 截图覆盖主栏较窄的布局。复验后停止输出并清除测试队列。

本轮在 Electron Dev 与重新构建的 Native 主窗口分别打开 hearth/native 的新 Chat。两端搜索 `@chat_composer` 均返回相同顺序的 10 项，首项为 `apps/desktop-native/cmd/hearth/chat_composer.go`。Native 按 Enter 插入文件引用并回焦编辑器，删除引用后发送按钮禁用，Workspace 选择恢复。两端「＋」菜单首项均为上传附件，Escape 后焦点回到编辑器。权限 Select 都显示默认权限、自动审查和完全访问权限，Escape 后焦点回到触发按钮。Electron 截图能看到面板；Native 的窗口截图未捕获面板，辅助功能树显示三行选项。阴影和开关动画仍待可见画面复核。

随后在同一 Workspace 的两个独立 Codex 测试聊天中发送纯文本标记。两端时间线均收到 `PARITY_OK`。Enter 后首次采样时，两端编辑器均为空且持有焦点，模型及访问模式可用，主按钮显示「停止响应」。Electron 的「＋」在该采样点禁用，Native 已可用。Electron 在此期间立即粘贴的第二条标记未进入时间线，稍后在可编辑状态粘贴则成功。两端均在长回复期间确认第二条正文已进入输入框，再按 Enter，观察到一条待发送消息；点击停止后队列暂停且保留该正文，点击继续后均收到 `PARITY_QUEUE_OK`。Native 继续发送后需点击「滚动到底部」才在当前视口看到该次回复。两端所选模型不同，窗口采样未测首帧或主线程耗时。本次基础流程之后的失败恢复和输入法实测见上方 2026-11-20 记录。

| 验收项 | Native 生产入口与验证结果 |
| --- | --- |
| E-02-AC-01／02 | `chat_composer_menu.go` 在查询变化时清空可选行、取消旧请求，在编辑器处理确认键前复核当前位置。Runtime 的 `chat.files.search` 回归覆盖 Git 跟踪／忽略范围、目录派生和 35 个匹配取前 30 个。SSH 绑定经回环 Relay 返回远端文件，同名本地目录中的私有文件未进入结果。 |
| E-03、E-06-AC-01／02 | 选择、粘贴和拖放文件共用按 Chat 暂存的批量导入。取消、超限或写入失败后保留原稿；提交、排队和导入共用状态判断。桌面回归覆盖已有正文时禁止提前发送；Runtime 回归覆盖暂存期间不可预览、取消清理、成功发布、跨 Chat 隔离和启动失败后的草稿恢复。普通段落按原版区分 Enter 和 Shift+Enter；输入法实机证据见前次核查。 |
| E-04、E-11-AC-01～03 | `composerActions`、`chat.skills.list` 与 Provider 适配器共用当前 Chat 的资源归属。内置 init 优先派发已声明的同名命令，筛选包括别名、描述与参数提示。资源变更或账号切换会丢弃旧结果；发送前重新检查命令可用性。隔离验证覆盖已禁用 Skill、Claude 原生命令／MCP 状态、OpenCode 原生命令等待权限回复，以及只由本会话的完成事件结束 Compact。 |
| E-05-AC-01 | Codex 的 Turn 测试核对权限策略与沙箱参数；Claude 隔离 CLI 核对 `acceptEdits`；OpenCode 回环服务核对手动、单次自动允许及回复失败转人工，其他会话的请求不会获准。账号环境和配置测试覆盖锁定归属、配置失败和新建 Chat 的默认值。Pi 按原能力保留扩展提问。 |
| E-07、E-07-AC-01 | `chat.branch.create` 复核原消息、Workspace、账号和 Provider 会话。Claude 使用已确认的上一条 assistant UUID；OpenCode 在指定用户消息前分叉；Pi 复制源会话并在指定条目前分叉。隔离本机 OpenCode 服务保留源会话两条离线消息，子会话只有第一条；本机 Pi 验证原会话文件逐字节不变、子会话前缀正确，扩展拒绝后不提交新版本。Claude 的子会话与权限参数由协议夹具验证。 |
| E-09-AC-01、E-10-AC-01／02 | 工具栏按当前模型用量显示上下文控件，详情提供 Compact。用量关联执行时冻结的模型。仅附件的队列行显示本地化摘要，并在提示和辅助功能标签中列出附件／引用数。队列编辑保护当前草稿，退场视图的输入归属和草稿恢复沿用已有回归。 |
| E-08、E-09 余项 | 用户保留 B-09 的暂缓决定。待恢复 Browser 圈选、截图和评论入口后，串验待添加引用选择器、加入 Composer 和提交后的清理。 |

`go build ./...`、`go test -race ./...` 和 `golangci-lint run ./...` 均通过。另以 `HEARTH_RUN_NATIVE_RUNTIME_TESTS=1` 运行 Composer、账号归属、附件及 Relay 的定向 race 测试。验证覆盖隔离 SQLite、回环 Relay／Provider，以及无模型请求的本机 Pi 和 OpenCode。Claude 使用隔离协议夹具。生产窗口、真实 SSH 主机和真实账号未在本轮操作。Claude 手测可在所选账号开启接受编辑模式，触发一次编辑，再修改最近一条消息重发，核对权限交互和原会话历史。

## 文件、Source Control、Terminal 与 Browser

- <a id="native-file-explorer-2026-11-11"></a>[文件浏览器](native-parity-archive.md#native-file-explorer-2026-11-11)
- <a id="native-file-editor-2026-11-11"></a>[文件编辑器与预览](native-parity-archive.md#native-file-editor-2026-11-11)
- <a id="native-file-saving-2026-11-11"></a>[文件保存与冲突恢复](native-parity-archive.md#native-file-saving-2026-11-11)
- <a id="native-source-control-parity"></a>[Source Control 与 Diff Viewer](native-parity-archive.md#native-source-control-parity)
- <a id="g-02-live-acceptance"></a>[G-02 Source Control 实机验收](native-parity-archive.md#g-02-live-acceptance)
- <a id="native-only-git-follow-up"></a>[Git 操作复验](native-parity-archive.md#native-only-git-follow-up)
- <a id="native-local-terminal-2026-11-11"></a>[本地 Terminal、Ghostty 和 PTY](native-parity-archive.md#native-local-terminal-2026-11-11)
- <a id="native-terminal-core-audit"></a>[Terminal 核心审计](native-parity-archive.md#native-terminal-core-audit)
- <a id="native-terminal-实施复验"></a>[Terminal 实施复验](native-parity-archive.md#native-terminal-实施复验)
- [跨平台 CEF 打包与窗口验证](#cef-platform-packaging)
- <a id="native-cef-browser-basics"></a>[CEF Browser 基础能力与实机验收](native-parity-archive.md#native-cef-browser-basics)
- <a id="native-browser-footprint-review"></a>[Browser 隐私档与内存采样回归](native-parity-archive.md#native-browser-footprint-review)
- <a id="native-browser-startup-review"></a>[Browser 延迟启动回归](native-parity-archive.md#native-browser-startup-review)
- <a id="native-browser-quit-review"></a>[Browser 退出和恢复回归](native-parity-archive.md#native-browser-quit-review)

<a id="cef-platform-packaging"></a>

### CEF 跨平台打包与窗口验证（2026-11-29）

开发包与发布包共用固定版本的 CEF SDK 和 SHA-256 校验。macOS 使用 AppKit 子视图，Windows 和 Linux 使用独立沙箱宿主，将 CEF 离屏渲染结果绘入 MyGo 标签页。发布矩阵用包内的 CEF 打开本机 HTTP 页面，验证 JavaScript、页内查找、隐私档存储隔离和关闭。

| 目标 | 本次验证环境和结果 |
| --- | --- |
| macOS arm64 | Apple Silicon 实机。用 Developer ID 对演练包签名后，从完整更新归档解压应用，通过严格的递归签名校验。Renderer 带有 Hardened Runtime、时间戳及布尔权限 `com.apple.security.cs.allow-jit=true`。启动解压后的桌面，恢复的可见 Browser 标签页成功执行 JavaScript 并实例化 WebAssembly。此次未提交公证。 |
| macOS Intel | Apple Silicon 上的 Rosetta 执行 x86_64 开发包与发布演练包。已校验包签名并跑通窗口检查。未使用 Intel 硬件或正式发布证书。 |
| Linux arm64 | OrbStack 的 Ubuntu arm64 虚拟环境。Xvfb 和 Weston 无头 Wayland 均打开网页并核对 MyGo 窗口像素。X11 另用系统输入事件填写网页输入框。已安装生成的 Debian 包，并验证桌面与 Runtime 启动。 |
| Linux x64 | Apple Silicon 上的 Ubuntu x86_64 仿真环境。已从生成的 Debian 包提取并执行 x86_64 CEF，在 Xvfb 窗口验证页面像素、脚本、搜索、隐私档及关闭。 |
| Windows x64 | GitHub Actions 的 `windows-2022` x64 runner 构建 Native 开发包。包内 `hearth.exe` 恢复 Browser 标签页，可见页面通过 JavaScript 向本机 HTTP 服务回传结果。独立窗口检查验证了合成像素、页内查找、隐私存储隔离和访客关闭。此次未测试安装器和 Authenticode 签名。[Windows 验证日志](https://github.com/JonZhang3/hearth/actions/runs/46276050287) |
| Windows arm64 | GitHub Actions 的 `windows-11-arm` runner 使用官方 ARM64 SDK 和临时 Authenticode 证书，生成安装器、完整更新包和更新清单。运行安装器后，检查桌面、Runtime、CEF 宿主及 DLL 的 PE 架构均为 ARM64。启动安装目录中的桌面，恢复的可见 Browser 标签页执行 JavaScript 并回传结果。另验证了合成像素、页内查找、隐私存储隔离和关闭。临时证书只在验证 runner 上受信任。[Windows ARM64 验证日志](https://github.com/JonZhang3/hearth/actions/runs/46283189966) |

两个 Linux 发布目标均生成了 DEB、RPM、完整更新归档和更新清单，通过 SHA256SUMS 校验。AppArmor 配置通过解析检查；受限内核上的策略加载仍待对应机器验证。

<a id="file-audit-20261122"></a>

### F — 文件、编辑器与预览复核（2026-11-22）

下表记录实施前的复核。后续实现与验收见[同日双端实机记录](#file-live-20261122)。

| 编号 | 生产入口与验证结果 |
| --- | --- |
| F-01、F-03 | 对照 Electron 的文件树与 `app-store.ts`。Native 的 `file_explorer.go` 按 Workspace 保留展开与加载状态，`file_explorer_actions.go` 在操作成功后刷新目录并协调文件标签、Diff 路径和复制来源。既有双端实测覆盖 2,000 个文件、键盘展开与重命名、隐藏规则、复制、重名重试及带草稿移入回收站。Native 另验证长文件名横向滚动。本次重跑目录读取、数据归属、重名保护与关闭期间的变更互斥回归。[文件树实测](#native-file-explorer-2026-11-11) |
| F-02 | `quick_open.go` 调用 Runtime 的 `files.search`，展示失败／空结果并打开选中文件。Chat 与 Terminal 各自解析引用，编辑器将 UTF-16 列转换为缓冲区位置。失效的 Chat 目标禁用打开，读文件失败显示错误。已有双端搜索、Native 回车打开和引用定位实测，本次 Runtime 回归验证搜索排除越界路径。[快速打开](#native-sidebar-stability-and-quick-open) · [Chat 引用](#chat-message-rendering-20261120) · [Terminal 链接](#native-local-terminal-2026-11-11) |
| F-04 | `file_content.go` 按标签复用含 MyGo `editor.State` 的视图，保留缓冲区、选区及滚动位置。`file_editor_ui.go` 挂载编辑器与查找替换。既有实窗验证多语言高亮、替换与一次撤销。本次在项目锁定的 MyGo 上运行组合输入、选词 Enter 和查找测试。系统输入法候选窗未重测。[编辑器实测](#native-file-editor-2026-11-11) |
| F-14 | 从文件树菜单追踪至 Runtime 的 `FileTarget`、系统定位与 `platform.OpenFileWith`。后者执行前重新发现已安装应用，应用消失返回 `os.ErrNotExist`，桌面菜单呈现错误。已重跑不可用默认应用偏好及文件目标边界回归。[文件菜单实测](#native-file-explorer-2026-11-11) |
| F-05、F-06 | `file_autosave.go`、`file_conflict.go` 与 watcher 已接线。已有本地自动保存、冲突比较／覆盖／还原、切换后保留草稿及退出保存记录。本次草稿归属、关闭与文件操作竞态、Relay 文件归属回归通过。真实 SSH 写入失败、恢复后的非活动 Workspace 批量保存，以及外部改名／删除脏文件后的标签和基线仍缺完整证据。[保存与冲突](#native-file-saving-2026-11-11) |
| F-07、F-08 | 对照 Electron 的 `external-file-editor.tsx` 和 `markdown-preview.tsx`。Native 的 Chat／Terminal 授权只读打开、标签关闭释放与基础图片显示已接通。工作区 Markdown 已实测预览、公式、Mermaid、图片和相对链接。外部 Markdown 的 `fileMarkdownLink` 对相对路径直接返回，尚缺原版的目标授权流程。外部专用格式查看器亦未齐。[外部文件授权](#chat-message-rendering-20261120) · [Markdown 实测](#native-file-editor-2026-11-11) |
| F-09～F-11、F-15～F-17 | 对照 Electron 文件编辑器的图片、PDF、CSV 和 Notebook 分支。Native 的 `fileBinaryContent` 仅为已授权的外部图片显示位图，工作区图片和 PDF 没有阅读视图。`fileEditorToolbar` 只对 Markdown 提供模式切换；CSV 与 Notebook 仍走源码编辑路径。对应工具栏、状态恢复及单元格执行均缺生产入口。 |
| F-12、F-13 | 沿用已验收的只读 Diff 和侧栏切换保活记录。[Source Control 验收](#native-source-control-parity) |

本轮执行定向 Go race 回归及 MyGo 编辑器测试。窗口行为引用既有实测，本轮未启动窗口或连接真实 SSH。

<a id="file-live-20261122"></a>

### 文件、编辑器与预览双端实机验收（2026-11-22）

在同一台 macOS 上启动 Electron 工作台和 MyGo 工作台，分别使用独立的数据目录、Runtime 和工作区会话。文件操作经过桌面入口，另以磁盘内容、SQLite 中的草稿与基线、窗口可访问性树和实际窗口画面核对结果。

| 验收项 | 触发、操作与可观察结果 |
| --- | --- |
| F-05-AC-01 | 从持久化会话恢复两个 Workspace，保持待保存文件所在的 Workspace 非活动。在两端执行“全部保存”，分别读回该工作区文件，内容与各自的恢复草稿一致。 |
| F-05-AC-02 | 两端桌面通过本机回环 SSH 分别连接原版 Relay 和 Native Relay。编辑并保存远端文件，检查远端内容及本地同名对照文件。随后移除远端写权限，两端编辑器保留草稿，远端内容保持上次成功保存值，本地同名文件始终未变。恢复权限后从桌面重试并读回。 |
| F-06-AC-01 | 在两端编辑打开的文本，再从磁盘改名或删除。保存触发冲突，旧文件未被重新创建。核对改名后的原文、编辑器内容、持久化草稿及原有磁盘基线。 |
| F-07-AC-01、F-08-AC-01 | 打开恢复的外部 Markdown 标签，在系统授权弹窗中确认测试目录。点击指向另一目录的相对链接，两端均再次显示目标目录，确认后打开只读 CSV 并显示目标行。外部图片、PDF 和 Notebook 分别进入对应查看器。标签与文件身份的授权释放另由 Runtime 回归覆盖。 |
| F-09-AC-01、F-15-AC-01 | 两端打开 192 × 96 PNG，操作缩放、重置、展开和返回。放大后滚动并切换标签，返回后保留位置。截断 PNG 后两端均显示加载失败。Native 另验证 GIF 通过系统图像解码器进入内联与展开视图。 |
| F-10-AC-01 | 两端打开含 12,000 行数据及带引号逗号字段的 CSV，滚动至最后一行，切换源码再返回。分别设置界面字号 16、代码字号 22。Electron 实测表格与源码为 16px／22px，Native 核对设置值及 MyGo 表格和编辑器的字号接线。 |
| F-16-AC-01 | 在真实窗口打开两页 PDF，通过文档内链接跳到第二页，查找第二页独有的词并核对高亮，操作缩放、适配和关闭标签。原 WebView 的窗口记录保留为历史对照。当前 Cera 阅读器的验证见 [Native 构建与 PDF 验证](#native-independent-build)。 |
| F-11-AC-01、F-17-AC-01 | 两端运行测试 Notebook，确认后真实 Python 返回 42；运行抛出异常的代码，界面展示 ValueError 回溯。操作单元格增删及移动，从持久化快照重启，两端均恢复各自修改后的单元格。Native 实测类型切换、Markdown 编辑保存和富输出，外部 Notebook 在两端均禁用运行、删除、排序和新增。 |

Native 使用 MyGo 虚拟表格和标签持有的滚动状态。PDF 预览通过内置 Go 引擎读取、查找和跳页。Notebook 每次运行均需确认，Runtime 按工作区、文件版本和单元格 ID 读取已保存的代码。替换已确认版本后不得执行新内容的场景有独立回归。CSV 表格预览限制为 4,096 列、200 万个字段，超过上限时仍可查看源码。实机范围为 macOS，SSH 通过本机独立服务端验证。

本轮修复后在 macOS Native 实窗恢复旧 SVG 文本草稿，保存后读回磁盘内容并确认标签回到图片预览。在同一 Notebook 标签内，将焦点从已修改的单元格移到“添加”按钮，读回磁盘确认失焦保存生效。打开 3,361,012 字节的 PDF，从实际窗口画面核对第一页独有文字。Windows amd64 桌面交叉编译通过，WebView2 实机验收仍待补充。通过本机回环 SSH 打开远端 Notebook，窗口显示本地运行限制且执行按钮禁用。编辑单元格并保存后，从远端目录读回新源码，本地同名路径未生成文件。另在 Native 打开含 40 个不同 1800 × 1800 PNG 输出的 Notebook，从首个单元格滚至第 40 个再返回。

Notebook 审查回归（macOS Native）。在两个单元格使用相同 ID 的文件中，修改第二格并立即保存，读回磁盘确认第一格保留原文。运行确认期间从磁盘替换前置代码，通过工作区测试文件核对，只有再次发起并确认运行后才执行新代码。另在含 12 MiB 输出的 Notebook 中连续编辑 15 次再立即保存，读回最后一次输入及完整输出。Runtime 回归覆盖恰好达到输出上限和随后超限的情况，并通过子进程延迟写文件验证取消执行。Windows 使用系统 taskkill 回收进程树，通过 amd64 交叉编译，尚待 Windows 实机验证。

后续审查的七项回归。通过真实 Client 和 Runtime 帧协议占满 32 个执行槽，取消排队的 Notebook 请求后释放槽位，处理器没有启动该单元格。在 macOS Native 实窗运行 Python 至超时，从磁盘读回本次 stdout、stderr 和 TimeoutError。对带有 6 MiB 附加数据的 Notebook 连续输入 45 次，输入期间从 SQLite 读到多个递增版本的恢复草稿。冲突比较的右侧文本及覆盖后的磁盘文件均包含刚输入的单元格内容；立即切源码和关闭时选择保存也保留了最后一次输入。离开单元格再返回，Cmd+Z 撤回了离开前的输入。3.36 MB PDF 加载期间放大按钮禁用，阅读器就绪后启用，点击后实窗倍率由 132% 变为 166%。

最终工作树通过 `go test -race ./...`、`go build ./...`、`golangci-lint run ./...`（0 项）和 `git diff --check`。

## 设置、Provider 与公共 UI

- <a id="a-03-acceptance-record-2026-11-10"></a>[A-03 外观验收](native-parity-archive.md#a-03-acceptance-record-2026-11-10)
- <a id="2026-11-09--shared-ui-implementation-and-live-project-dialog-comparison"></a>[公共 UI 和项目弹窗对照](native-parity-archive.md#2026-11-09--shared-ui-implementation-and-live-project-dialog-comparison)
- <a id="native-agent-settings-parity"></a>[智能体设置](native-parity-archive.md#native-agent-settings-parity)
- <a id="模型选择弹层与推理滑块"></a>[模型选择与推理滑块](native-parity-archive.md#模型选择弹层与推理滑块)
- <a id="provider-权限控件对照"></a>[Provider 权限控件](native-parity-archive.md#provider-权限控件对照)
- <a id="native-provider-account-acceptance"></a>[Provider 账号与额度](native-parity-archive.md#native-provider-account-acceptance)
- <a id="native-provider-history-acceptance"></a>[Provider 历史、安装与更新](native-parity-archive.md#native-provider-history-acceptance)
- <a id="native-skills-settings-parity"></a>[Skills 设置](native-parity-archive.md#native-skills-settings-parity)
- <a id="native-settings-mcp"></a>[MCP 设置](native-parity-archive.md#native-settings-mcp)

<a id="provider-audit-20261122"></a>

### V — Provider 与账号复核（2026-11-22）

- **V-02 完成。** 从 Native Runtime 的 `chat_execution.go` 到 Codex App Server，既有本地 CLI 记录覆盖首发、重启续聊和计划实施。工作台与隔离 Runtime 分别验证了[工具事件](#chat-tool-cards-20261120)、[审批](#chat-approvals-20261121)、[问答](#chat-questions-20261121)、[计划](#chat-plan-20261121)、[历史导入](#chat-provider-history-20261121)和[按所选回复分叉](#chat-versions-20261121)。分叉实窗使用可控协议程序。本次重跑 Codex 历史导入、同步及恢复同一会话的回归通过。[子 Agent 委派](#chat-agents-20261121)仍按 C-14 单列。
- **V-01、V-07、V-09** 沿用四种 CLI 的 [Registry 探测](#native-agent-settings-parity)、[账号隔离](#native-provider-account-acceptance)和[安装维护](#native-provider-history-acceptance)验收。
- **V-03～V-05** 的历史和分叉已有 C-11、C-13 证据。Claude 的 `runClaude` 在 Chat 启动路径追加环境和权限参数，三条启动路径仍需完整交叉验证。OpenCode 的 `startOpenCodeWorkspace` 仅为受管服务登记子进程清理，`runOpenCode` 在未结算的事件流断开时返回错误。Pi 的托管子 Agent 已验证创建、追加和恢复，第三方扩展在父进程退出后的输出仍缺跟踪。见[子 Agent](#chat-agents-20261121)和[会话占用与重连](#chat-writer-20261121)。
- **V-06、V-08、V-10** 分别保留生产设置缺新建实例入口、`consumeProviderReset` 对无券／无需重置显示成功、SSH 远端派发与恢复三项缺口。本地 `mountHostActivity` 已从主窗口上报焦点、可见性、锁屏、休眠和电源约束，由 Runtime 的 `ProviderBackgroundPolicy` 控制周期探测。
- **V-11、V-12** 的设置和 Runtime 入口已接通。`scheduleNativeChatTitle` 在异步写回时重查会话绑定和手工标题，失败后允许后续成功轮次再试一次。模型不可用、用户改名与重启恢复的组合流程仍缺验收。[钩子既有验证](#native-agent-settings-parity)覆盖本地注册和 Codex CLI 自动发报，积压恢复、其他三个 CLI 自动发报及 Windows／WSL 仍待验证。
- **本次验证。** 11 个 Runtime 定向 Go 顶层测试在 `-race -count=1` 下通过，覆盖 Codex／Claude／OpenCode 历史、Claude 分叉和权限配置、OpenCode 独立标题会话、Terminal 会话归属及后台策略。OpenCode 的两项回环测试显式启用了 `HEARTH_RUN_NATIVE_RUNTIME_TESTS=1`。本轮未启动窗口、调用线上模型或消耗额度。

<a id="provider-live-20261122"></a>

### Provider 双端实机验收（2026-11-22）

在 macOS 上分别启动 Electron 与签名 Native 开发包，使用独立 HOME 和数据库。两端实际打开智能体设置、核对 Claude 的 Chat／Terminal 参数及环境绑定、关闭并重新开启状态钩子。随后在两端工作台使用相同的模型偏好发起新对话。下表区分窗口操作、生产 Runtime 和回环协议验收。

| 编号 | 本轮实测与结果 | 剩余范围 |
| --- | --- | --- |
| V-03 | Native 启动真实 Claude Code，观测 Chat、真实 PTY 和元数据探测的进程环境。仅 Chat 得到三项 Chat 专用变量。通过正常审批委派给独立子 Agent、收到回复、追加指令；重启后恢复相同子 Agent，错误父会话读取被拒绝。模型响应由本机服务提供。 | 另在 Electron 正式 UtilityProcess 完成同一真实 CLI 委派、追加、重启和错误归属拒绝。三条启动路径的环境采样来自 Native。 |
| V-04 | 真实 OpenCode 1.19.6 无游标断线恢复、两端会话工具及服务所有权已验通。 | 见[本轮实机记录](#opencode-live-20261122)。 |
| V-05 | Runtime 在父回合结束后继续读取已绑定的 Pi 子会话文件，保留原回合，归属回归覆盖另一子会话、后续父回合、先通知文件后宣告归属及文件替换。两端正式 Runtime 均用真实 Pi CLI 加隔离 Agent 扩展，分别在 Native 父回合 idle、Electron 父回复完成后追加记录，子会话可读取迟到内容。 | 已用两种发布版扩展补验，见[Pi 实机记录](#pi-live-20261122)。 |
| V-06 | Electron 与 Native 设置均管理已有实例，新增操作针对账号。按用户确认移除新建实例要求。Native 既有实窗覆盖改名自动保存，本轮在实窗隐藏 v-chat 并恢复，确认排在 v-title 之后；另通过实例修改、删除及账号隔离回归。 | 两端均验键盘移动、隐藏／恢复及无效 URL 的错误与清除。两端指针拖拽及应用重启复验均通过，见[模型排序实测](#provider-model-drag-20261122)。 |
| V-08 | Native 将无券、无需重置、拒绝或过期的确认显示为警告。系统及受管账号回归验证重启重放与失效确认；两端工作台已通过[隔离兑换实测](#codex-reset-isolated-20261122)。 | 真实兑换按用户要求待验，本轮只消耗模拟券。 |
| V-10 | 两端通过回环 SSH 读取 Host 目录、账号并保存远端 Pi 模型选择。Native 离线拒绝改用本地 Provider。见[Host 验收](#provider-host-20261122)。 | 跨机 Chat 执行与恢复待 R-01-AC-03。 |
| V-11 | 两端工作台使用真实 Pi CLI 和本机模型服务，正文显示 `V11 workbench reply`，标题显示 `V11 verified title`。Native 经设置 RPC 保存并重启后创建 Chat，修正默认模型未继承；标题模型返回 HTTP 400 或从目录移除时保留回退标题，生成期间用户改名后迟到结果未覆盖。Electron 标题及模型偏好 8 项回归通过。 | 双端窗口覆盖正常发送；异常分支经 Native Runtime 验证。 |
| V-12 | 两端安装的钩子在真实 Pi、OpenCode 和 Claude Code 执行本地模型请求时分别向隔离接收端自动发报。Pi 报告 session_start／agent_settled，OpenCode 报告 session.status／session.idle，Claude 报告 SessionStart、UserPromptSubmit、Stop 和 SessionEnd。 | macOS 两端已通过[Terminal 积压恢复实测](#agent-hook-replay-20261122)。Windows／WSL 待验。 |

<a id="agent-hook-replay-20261122"></a>

### V-12 · Terminal 钩子积压恢复（2026-11-22）

在 macOS 使用独立 HOME 和数据库启动两端工作台。真实 shell pane 调用各自安装的 Claude 命令钩子，临时将该次投递指向拒绝连接的回环端口。重启应用时保留 Workspace、Tab 和 pane 的身份。

| 场景 | 实测结果 |
| --- | --- |
| 积压与重放 | 两端均写出积压，重新创建 PTY 后均消费队列。Electron 渲染进程收到依次标记为重放的 `idle`、`unknown`、`waiting-permission`；后续在线事件为 `idle`、`done`。Electron 的临时 preload 观察器只记录 Terminal 事件。 |
| Native 展示和接续 | 重启工作台后，标签和侧栏显示待审批标记；正式 Runtime 的 Terminal 帧报告 `claude / waiting-permission`，随后在同一 PTY 投递在线 `Stop`，下一帧报告 `done`。归属回归覆盖另一 pane、另一账号、过期或损坏的记录、关闭再开启及历史状态不能授权向 PTY 写入。 |
| CLI 自动积压 | 真实 Pi 和 OpenCode 使用两端安装的扩展及隔离模型服务完成请求。投递失败时，两端都捕获到 Pi 的 `session_start`、`agent_settled` 及 OpenCode 的 `session.created`、`session.status`。上述 Claude 重放场景直接调用已安装脚本；Claude 和 Codex 的 CLI 自动发报沿用先前实测。 |
| 平台范围 | Native 的 Windows Codex／Claude 命令钩子使用 PowerShell。Windows amd64 Runtime 和回归测试二进制交叉编译通过。Windows 安装、信任、执行及重放尚缺实机。Native Terminal 目前只接受本地 target，WSL 来宾钩子的安装与转发仍待接入。 |

<a id="provider-host-20261122"></a>

### V-10 · SSH Workspace 的 Provider 归属（2026-11-22）

macOS 上分别启动 Electron 和 Native 工作台。通过临时密钥连接只监听回环地址的 SSH 服务，各端部署自己的 Relay。本地和 SSH Host 分别配置仅一侧存在的 Provider，只有 SSH Host 的 Pi CLI 提供两个测试模型。

| 场景 | 实测结果 |
| --- | --- |
| Host 目录与账号 | 两端的本地 RPC 读到 `desktop-only`；指定 SSH Host 的 Provider 与账号 RPC 均读到 `relay-only`，未出现 `desktop-only`。不存在的 Host 返回错误。Electron 的「SSH 主机 → 主机智能体与账号」窗口也显示了 Relay 的实例。 |
| Workspace 模型 | Electron 经工作台的 Chat 接口创建对话并把模型改为 `relay/host-alternate`。Native 在 SSH Workspace 新建空白 Chat，拒绝选择仅本地存在的实例；从工作台模型选择器切换两个远端 Pi 模型，重启后仍能读取选中的模型和草稿。 |
| SSH 中断 | 停止 SSH 服务后，Electron 的 Host 查询报告连接被拒绝；Native 模型选择器提示检查 SSH 并提供重试。Native 重启后修改模型仍失败，原草稿和模型可读。恢复同一 SSH 目标后，再次查询命中 Relay 目录，原草稿可以重新选择模型。Native 的远端发送请求在写入消息前返回 `REMOTE_EXECUTION_REQUIRED`。 |
| 后台活动与电源 | 两端正式 Runtime 接受可见、聚焦与后台活动报告，以及受限和恢复后的电源报告。两端策略分别验证了租约到期、锁屏、挂起、低功耗、严重热状态及恢复。电源状态由测试输入提供。 |

跨机发送、远端回合中断后继续执行及恢复属于暂缓的 R-01-AC-03，V-10 保留部分对齐。

<a id="codex-reset-isolated-20261122"></a>

### Codex 重置券隔离兑换（2026-11-22）

macOS 分别启动 Electron 和 Native 完整工作台，两端使用不同的临时 HOME、数据库和模拟 Codex 账号。测试构建将兑换地址指向本机回环 HTTP 服务，由模拟 Codex App Server 提供额度。Electron 通过 Playwright、Native 通过 MyGo 窗口测试接口操作状态栏的「账户额度」。正式服务地址及用户账号配置保持原样。

| 操作 | 两端观察结果 |
| --- | --- |
| 查看并取消 | 5 小时额度剩余 12%，有 1 张券。确认框说明会消耗当前账号的一张券。取消后返回额度面板，服务收到 0 次 POST。Native 修复了取消时额度面板随确认框收起的问题。 |
| 确认后服务返回 HTTP 503 | 两端均显示「未能重置 Codex 额度」，保留可重试的确认框，模拟券余额仍为 1。 |
| 退出应用，使用原数据库重启并重新确认 | 每端的两次 POST 使用同一个 `redeem_request_id`。每个账号只扣 1 张模拟券，5 小时额度刷新为 100%，面板中的用券入口消失。 |

本轮通过隔离兑换。使用真实账号在正式服务消费重置券仍待验。

<a id="provider-model-drag-20261122"></a>

### Provider 模型拖拽排序（2026-11-22）

macOS 上的两个工作台各用独立数据目录。在「设置 → 智能体 → Pi」中，两端初始顺序都是 `v-chat`、`v-title`。从第一行的排序手柄按下指针，移动到第二行并释放，两端均显示 `v-title` 第一、`v-chat` 第二。

- Electron 通过 Playwright 向实际窗口发送鼠标按下、移动与释放事件。退出并重新打开设置后顺序保留；退出 Electron 再启动，设置页仍显示相同顺序。
- Native 使用临时启用 MyGo 窗口测试接口的完整应用，向可见手柄发送指针事件。重新启动 Native，再次打开 Pi 设置，模型行仍分别为第 1、2 项。测试接口仅加入临时验收构建。

<a id="pi-live-20261122"></a>

### Pi 子 Agent（2026-11-22）

- **独立后台进程。** macOS 的 Electron UtilityProcess 和 Native Runtime 分别使用本机 Pi 1.5.2、隔离配置及 npm 发布的 `pi-subagents@0.89.2`。通过 Chat 发起异步 `delegate`，父模型先回复，子模型延迟约八秒返回。扩展随后在运行目录中发布子会话文件和终态，两端均从原子 Agent 读到 `V05 child verified`。
- **父 CLI 内的后台任务。** 两端另用 `@gotgenes/pi-subagents@25.0.5` 的 `run_in_background` 发起任务。父会话日志收到带子 Agent ID、输出路径及结果预览的完成通知。Native 通过该扩展的会话服务等待子任务结束，读取其声明的 Pi 日志；两端均保存完成状态和独立子会话正文。
- **恢复与工作台。** 两种扩展均在任务完成后退出、重启各自的正式 Runtime，再按原父会话和子 Agent ID 读取正文。另用第一种扩展的持久化记录分别启动两个完整工作台。Native 从工作区信息中的 `delegate`、Electron 从父回复下的「子智能体」打开详情，两端均显示「已完成」和相同的子任务回复。模型输出来自本机兼容服务。未测试在子任务运行中强制结束整个 Runtime 后接管仍在执行的任务。
- **资源与分叉。** 在隔离的 Pi 目录中添加、移除再恢复一个 Skill。Native 当前 Chat 的命令目录和 Electron 的 Provider Skill 目录刷新后都依次出现、消失、再出现该项。历史导入续聊、分叉和失效指令拒绝派发沿用既有验收。扩展由外部 Pi CLI 执行，Native 开发包未引入 Node.js。

<a id="opencode-live-20261122"></a>

### OpenCode 服务与会话（2026-11-22）

- **工作台。** macOS 分别启动 Electron 与 Native，在各自隔离数据库的 Chat 点击发送。两个工作台都经独立运行的 OpenCode 1.19.6 调用 Hearth Agent 工具，并在时间线显示 `RESULT TURN-UI`。模型响应由本机兼容服务提供。
- **共享服务。** 两端分别让两个 Chat 同时在同一个外部服务运行。模型收到的两套工具名互不相交。A 调用 `create_agent` 创建独立子 Agent，B 调用 `list_agents` 返回空列表；通过 Runtime 按父会话查询，再次核对该子 Agent 只属于 A。Native 同时核对 MCP 调用、正在运行的工具记录、原会话及用户消息，回归覆盖错误回合、同名调用歧义、重放及解绑后调用。外部服务需要能回连桌面的回环监听地址才能使用这些本地工具；跨机网络未验。
- **断线。** 故障代理只切断 Native 的事件订阅。真实服务在断线期间完成回复，重新订阅没有 SSE 游标可供回放。Native 从原会话历史按原始用户消息恢复正文及终态。单回合单独验证时服务只收到一次提示。另在 `permission.asked` 尚未送达时断线，从待办接口找回请求，在正常审批接口允许一次后，原回合完成。
- **退出。** 本轮记录了受管 OpenCode 的实际进程 PID，回合与探测结束后确认均已退出。两端分别退出正式 Runtime 后，独立启动的外部服务仍通过健康检查。历史导入、分叉和占用解除后重试沿用既有验收。

## Runtime、工具与跨模块复验

- <a id="native-runtime-consolidation"></a>[Runtime 架构整理](native-parity-archive.md#native-runtime-consolidation)
- <a id="native-go-modules"></a>[Go 依赖迁移](native-parity-archive.md#native-go-modules)
- <a id="native-go-tooling"></a>[工具迁移至 Go](native-parity-archive.md#native-go-tooling)
- <a id="native-script-discovery-go"></a>[命令自动发现](native-parity-archive.md#native-script-discovery-go)
- <a id="native-editor-assets"></a>[编辑器资源](native-parity-archive.md#native-editor-assets)
- <a id="native-file-icons"></a>[文件类型图标](native-parity-archive.md#native-file-icons)
- <a id="native-bundled-plugins-direct"></a>[内置插件嵌入](native-parity-archive.md#native-bundled-plugins-direct)
- <a id="native-review-regressions"></a>[第一轮审查回归](native-parity-archive.md#native-review-regressions)
- <a id="second-review-regressions"></a>[第二轮审查回归](native-parity-archive.md#second-review-regressions)
- <a id="native-review-live-acceptance"></a>[真实窗口复验](native-parity-archive.md#native-review-live-acceptance)
- <a id="native-preview-markdown-discovery-regressions"></a>[图片取消、Markdown 与命令发现回归](native-parity-archive.md#native-preview-markdown-discovery-regressions)

<a id="ssh-workspace-audit-20261123"></a>
### H · SSH 与远端 Workspace 复核（2026-11-23）

对照 Electron 的 `features/settings/ssh-settings.tsx`、`ssh-provider-settings.tsx`、`features/projects/remote-project-form.tsx` 与 `project-ssh-dialog.tsx`，逐项追踪当前 Native 的桌面、Runtime 和 Relay 入口。

| 编号 | 已有证据和仍缺的生产路径 |
| --- | --- |
| H-01、H-02 | `project_add_ssh.go` 支持新增和选择主机。`ssh_auth.go` 处理指纹、密码、密钥口令、交互挑战及取消。`cmd/hearth-runtime/requests.go` 接入目标新增／列表、连接列表／断开以及认证问答。配置发现、选择导入、更新和删除有独立服务；桌面仍缺原版的主机管理和连接操作页。 |
| H-03、H-07 | 免密授权在 Native 可见事件类型和删除前的保护接口，未找到部署、验证或撤销授权的生产操作。原版主机设置包含端口转发管理，Native 未找到对应服务、窗口操作或 Browser 转发入口。 |
| H-04 | `native_relay_installer.go` 按构建标识部署并比较版本，`remote_relay_link.go` 处理握手、心跳与失联。Relay 声明能力；`sshRelay.stopIfIdle` 出现在请求分类中，生产 Relay 未提供对应处理。尚缺完整能力降级、升级和断线后业务恢复证据。 |
| H-05 | 已有真实 SSH 的新增、克隆、绑定、同步、解绑和移除保护记录，见迁移清单 P-01、P-10、P-11。原版表单可枚举远端目录、向上导航并选取，Native 的 `projectAddSSHForm` 提供路径输入，Relay 的目录解析并未补齐这个交互。 |
| H-06 | 生产 Relay 路由文件、Git 和脚本发现。F-05-AC-02 已记录远端文件拒写和恢复重试。脚本发现不能证明远端命令已执行。SSH Terminal 见 T-09，SSH Chat 发送与恢复见 R-01-AC-03。 |
| H-08 | [Provider Host 实测](#provider-host-20261122)覆盖远端实例、账号列表、模型持久化、离线重试和拒绝本地代跑。当前生产 Relay 提供 Provider 和账号读取，Native 缺 Electron 的 Host 配置修改、账号登录提示、登录输入和进度入口。 |

本轮运行了以下定向 Go 检查，54 个顶层测试通过，无跳过。涵盖 SSH 配置导入、主机信任、提示取消、连接所有权、Relay 握手与失联、远端项目／文件及 Provider 读取归属。回环 SSH 与双端窗口结果引用既有记录，本轮未启动桌面或连接外部主机。

```sh
HEARTH_RUN_NATIVE_RUNTIME_TESTS=1 go test -count=1 \
  ./apps/desktop-native/internal/{app,runtime,runtimeclient} ./apps/desktop-native/cmd/hearth \
  -run 'Test(SSH|OpenSSH|RemoteRelay|RemoteFileFlows|NativeRemoteService|.*RemoteProject|.*RemoteProvider|.*SSHWorkspace)'
```

<a id="a-06-shortcuts-20261124"></a>

### A-06／A-08 · 快捷键系统、Terminal 查找与最近标签（2026-11-24，macOS arm64）

对照 `features/shortcuts/` 的 registry、preferences、dispatch、settings 和 tab-switcher，Native 新增 `internal/shortcuts`、`cmd/hearth/shortcuts.go`、`tab_switcher.go`、`terminal_find.go`。

| 范围 | 结果 |
| --- | --- |
| 实窗（隔离 `--data-root`） | ⌘, 开关设置；⇧/ 打开快捷键页；录入 ⌘P 时提示与「搜索」冲突，保存被禁用；录入 ⌥⌘Y 保存后写入 `preferences.json` 的 darwin 覆盖；单项恢复默认后显示 ⇧⌘A，恢复按钮禁用。File 菜单项为 新建 Chat／Terminal／Browser、关闭当前 Tab、保存全部修改、关闭窗口。 |
| 自动化 | `go test -race ./apps/desktop-native/...` 全部通过；新增领域测试覆盖录制冲突和存储中冲突／只读覆盖的丢弃。`golangci-lint` 0 issues。 |
| 第二轮实窗 | ⌘O 添加项目；⇧⌘T／⇧⌘B 新建 Terminal／Browser；Terminal ⌘F 查找显示 1/4，Enter 前进到 2/4，Escape 关闭后焦点回到 shell；切换器改绑 ⌥⌘J 后从 Browser 切回 Terminal。设置离开再返回时保留快捷键页和查询词。插件页显示空状态，因为当前分发不嵌入任何插件。 |
| 缺陷与修复 | macOS 上 ⌃Tab／⌃⇧Tab 送不到 MyGo：AppKit 走 `performKeyEquivalent:`，而 surface 只实现了 `keyDown:`。已由 MyGo `c90b13f5` 修复并更新 pin；实窗中 ⌃Tab 从 Terminal 切到 Browser，再从 Browser 地址栏切回 Terminal。MyGo 根包、darwin 和字体检查、`go test -race ./...`、lint 及 `dev --build-only` 通过。 |
| 未验 | Tab／Workspace 跳转、主题循环、跨 Workspace 切换、插件列表和详情、Linux／Windows 取色及平台快捷键。 |

<a id="ssh-host-live-20261123"></a>

### H — SSH 主机双端实机（2026-11-23，macOS arm64）

Electron 和 MyGo Native 工作台使用独立数据目录、测试 SSH 身份和回环 SSH 服务。两个工作台分别部署了自己的 Relay。测试从产品设置和添加项目窗口发起。

| 编号 | 实际操作和结果 |
| --- | --- |
| H-01、H-02 | 新增手动主机、改名、移除；提交空表单，两端均给出名称、地址、用户名及端口的校验提示。点击导入后两端均显示测试 config 别名。通过手动主机连接，取消信任后重新连接，在两端核对相同指纹、信任并断开。导入的测试别名来自隔离 HOME，系统 OpenSSH 没有通过该别名连接成功。 |
| H-04 | 隔离 Native Relay 回报 buildId、incarnation、阻断项和活动请求数。空闲时响应停止后关闭通道。启动带不同构建标识、支持生命周期协议的旧服务，随后从 Native 工作台进入主机 Provider；旧 PID 退出，新服务使用打包的 buildId，原先修改的远端配置仍可读取。定向 race 测试重复 10 次，覆盖有脏草稿时拒绝退役、仍可服务、清除阻断后拒绝新请求。 |
| H-05 | 两端选取同一 SSH 主机，浏览到 demo-parent/demo-child，返回上级、再次进入并选择。两端均对非 Git 目录要求确认，随后在工作台打开该目录。Native 的来源选择改为与 Electron 相同的三个纵向选项，并复验了浏览与选择。 |
| H-07 | 两端弹窗各建立到同一个 HTTP 服务的端口转发。通过两个分配的本地端口分别读取到同一正文 `forward-pass`，在弹窗移除后两个端口均拒绝连接。再次建立后，Native 断开 SSH 即停止监听。远端 Workspace Browser 页面加载未通过双端验收。 |
| H-08 | 两端均显示 Codex、Claude Code、OpenCode、Pi，以及各自可用的账号操作或 Terminal 认证提示。两个隔离的远端配置分别修改 Codex 可执行路径，重新读取均显示新值。远端测试 CLI 发出验证码提示，两个工作台均从掩码输入提交，测试目录收到两次输入标记。CLI 返回失败后可再试；再次启动后两端均取消并恢复操作。未使用真实第三方账号完成登录。 |

在相同的 1728 × 1003 逻辑视口对照了 Provider 弹窗，Native 已按原版采用 640 宽度上限和 60% 视口高度的滚动区。专用免密密钥的管理按钮和表单选项仍缺；认证弹窗、窄窗、键盘交互及各状态尚未全部验收。H-03、H-04 和 H-06 的生命周期缺口继续保留于清单。

<a id="ssh-profile-live-20261123"></a>

### H-01 · 主机资料与项目入口（2026-11-23，macOS arm64）

两端使用独立的本地数据目录，测试只修改隔离配置。设置和添加项目共用主机资料弹窗。两端均验证了从项目选择器新增、空表单报错、取消返回、保存后自动选中新主机，以及从主机列表取消删除、确认删除和回到空列表。在克隆表单填入 Git URL 后打开并取消新增主机，两端均保留原主机和未提交的 URL。导入 SSH config 后，主机编辑弹窗只允许改名；地址、用户名、端口及密钥路径由配置提供。已在 1728 × 1003 逻辑视口对照断开状态的主机列表。

Native 保留两处交互改进。Electron 重导入会把手动改过的显示名称恢复为别名，Native 刷新连接配置并保留显示名称和原主机 ID。手动配置删除密钥路径并保存后，已从隔离数据库确认身份文件字段被移除。配置发现、Include 和系统 OpenSSH 解析另有定向 Go 检查。免密管理入口、授权状态和复选框仍依赖 H-03。

<a id="ssh-auth-key-live-20261123"></a>

### H-02、H-03 · SSH 认证与免密授权（2026-11-23，macOS arm64）

通过 Electron 和重新编译的 Native 设置窗口操作独立数据目录中的主机资料。三个回环 SSH 服务分别用于密码／加密私钥、交互挑战和变更目的地。直接读取两个测试账户的 `authorized_keys` 核对远端副作用。生产入口为 Electron 的 `ssh-settings.tsx`、`ssh-passwordless-manager.ts` 和 Native 的 `settings_ssh.go`、`ssh_auth.go`、`ssh_profile.go`、Runtime 的 `ssh_passwordless*.go`。

| 验收条件 | 双端实机结果 |
| --- | --- |
| H-02-AC-01 主机信任和连接状态 | 弹窗展示主机提示、算法、相同的 SHA256 指纹及取消／信任操作。两端均实际显示连接中、已连接及断开。Native 使用系统 OpenSSH 的提示原文，保留别名、跳板主机和额外信任说明。 |
| H-02-AC-02 凭据、取消和重试 | 错误密码后可以输入正确密码连接。Native 在同一 SSH 进程再次询问时接受更正。加密私钥口令和 keyboard-interactive 验证码都通过各自带掩码的输入框完成。Native 的独立 OpenSSH 通道可再次要求验证码；验证码不缓存。 |
| H-03-AC-01 配置和定向验证 | 两端从主机管理弹窗安装不同的 Ed25519 公钥，显示授权状态和指纹。让目标继续接受密码但拒绝公钥，二者均显示配置失败、保留远端可能已有公钥的警告。恢复公钥认证后可以重试成功。 |
| H-03-AC-02 阶段、取消与停用 | 在认证阶段暂停回环服务，从两端的免密弹窗点击取消，操作退出，远端没有新增公钥；恢复服务后重新保存成功。取消勾选并保存时均显示专用密钥已停用，远端仍保留原行。 |
| H-03-AC-03 撤销和清理失败 | 两端分别撤销时只移除自己的公钥。改变已安装公钥的归属标记后，撤销失败，其他公钥和被改动的行均保留。恢复原标记后重试成功，本地私钥也已删除。 |
| H-03-AC-04 同一资料变更目的地 | 保留原主机授权，将端口改到第二个 SSH 服务并保存。两端管理页分别显示旧目的地和新目的地的指纹、状态和操作。撤销旧目的地的授权后，第二个远端文件中的两行均保留。 |

源代码和定向 Go 测试另覆盖 Runtime 在安装后被中断时恢复公钥、原路径和未完成状态，以及拒绝使用其他授权 ID 撤销。Native 还实测了本地专用私钥缺失时连接失败，随后用密码重新认证并撤销原公钥。定向测试确认重试从私钥派生公钥，损坏的公钥副本无法改变授权归属。免密管理弹窗和密钥口令弹窗均对照了真实窗口截图。以上远端均为 macOS 测试账户，Windows OpenSSH 的两类 ACL 及 ProxyJump 多跳链路没有实机验收。

<a id="ssh-alias-live-20261123"></a>

### H-01 · 导入别名后连接（2026-11-23，macOS arm64）

两端从各自的设置页点击「导入 SSH config」，随后从新出现的别名行连接、断开。随机别名指向回环地址的非默认端口，配置指定独立用户名、测试私钥和已固定的主机公钥。服务端只接受该用户和测试公钥。Electron 和 Native 均先显示「已连接」，断开后显示「已断开」。分开操作两端时，服务端分别记录到认证成功和远端探测命令。

上次隔离测试中，应用从临时 HOME 导入配置，系统 OpenSSH 却从登录账户读取配置。本次在两处提供同一个仅匹配测试别名的配置段，用系统 `ssh -G` 核对用户名、地址和端口后再操作窗口。结束后已移除临时配置段，逐字节确认登录账户的配置恢复原状，并关闭两端测试实例及回环 SSH 服务。

<a id="ssh-relay-live-20261123"></a>

### H-04 · Relay 能力、断线与升级（2026-11-23，macOS arm64）

| 场景 | 观察结果 |
| --- | --- |
| 繁忙旧构建 | 从 Electron 和 Native 的 SSH 主机设置连接同一个回环 SSH 测试账户。两个独立数据目录各有一份未保存的文件草稿；此时打开主机 Provider 得到等待升级，两个旧进程仍存活。清除测试草稿后，两端无需手动重连即启动打包版本；再次打开 Provider 均读回原来保存的远端可执行文件路径。Native 最终包再次走通该流程。 |
| 在途请求断线 | 从两个实际窗口点击 Provider 刷新，在回复前切断各自的 Relay 通道。两个窗口均提示「暂时无法确认操作结果，请先检查是否已完成，再决定是否重试」。手动刷新后两端均读回远端配置。另用 Native 真实 TCP 服务和 SQLite 回执库验证：断开发起项目添加的通道后，第二条通道仍能看见活动请求并拒绝退役；原操作完成后以相同 ID 取回已添加的项目。 |
| 空闲与显式停止 | 双端设置页断开后均显示「已断开」。分别重新附着两个服务，读取到原构建的状态，调用 `sshRelay.stop` 得到成功响应，随后两个通道都收到 EOF。自动退役仅针对待升级的旧构建，当前构建可以跨客户端断开继续工作。 |
| 能力降级 | Native 请求在发送前检查握手中的方法族和 Git 细分能力。协议测试覆盖能力缺失、脚本发现的升级提示、旧构建阻断新操作，以及从旧服务读取文件并按磁盘基线保存草稿。Terminal／Chat 在 H-06 下尚待迁移的业务继续单独验收。 |

窗口验收使用隔离配置与回环 SSH。脏草稿由测试夹具准备和清除；条件保存另由文件路由集成测试验证。Electron 的 Relay 安装与生命周期测试共 23 项通过。

<a id="ssh-binding-agents-20261123"></a>

### H-05／P-10 · SSH 仓库绑定与 Agent 导航（2026-11-23，macOS arm64）

- 两个完整工作台各用隔离数据目录，从「项目操作 → SSH 仓库」绑定回环 SSH 主机上的同一 Git 路径。两端的远端数据库各预置一个有消息、有打开标签的空闲 Chat，桌面有一个独立的本地 Chat。绑定后查看远端 Workspace，两个窗口均显示远端标题；Native 在绑定前已发生的导航事件也能从 Relay 快照恢复。
- 两端从绑定行刷新并解绑。选中的远端 Workspace、远端 Chat 入口和标签从工作台消失，本地 Chat 仍在，桌面库只剩本地 Workspace，远端 checkout 仍可读。Native 解绑后弹窗中的绑定行也随即移除。
- Electron 另从远端 Workspace 的「创建资源 → Codex」打开 Provider Terminal，解绑得到 `PROJECT_HOST_REMOVE_BLOCKED`。关闭终端后再次解绑，桌面绑定记录被移除。使用的是隔离测试配置，未向模型发送消息。
- Native 的 Relay 与桌面 Runtime 测试覆盖按主机筛选、快照读取期间收到较新的移除事件、断线后取消存活标记、运行中阻止解绑以及成功解绑后清理导航。测试中的运行状态由资源管理器登记。双端窗口实测的 Chat 为已有空闲会话，Native 从 SSH Workspace 启动实际 Agent 到结束的验证仍依赖 H-06。

<a id="ssh-shell-20261123"></a>

### H-06／T-09 · 普通 SSH Terminal（2026-11-23）

在 macOS 上分别启动 Electron 和 Native，使用隔离数据目录、同一回环 SSH 仓库和各自的 Relay，从远端 Workspace 的“新终端”进入。

| 场景 | Electron | Native |
| --- | --- | --- |
| 执行位置与交互 | 在终端输入命令，记录的 cwd 为远端 checkout，HOME 为 SSH 测试账号目录，stdin 为 PTY。 | 相同的 cwd 和 HOME，独立 PTY。键盘输入到达前台程序，粘贴执行 `echo H06-keyboard` 后在窗口中读回输出。 |
| 断开与恢复 | 中断当前 Relay 的 SSH 桥接进程，原 Shell 保留；恢复输入后再次记录的 Shell PID 为 54279。 | 切断当前 SSH 通道后窗口显示连接中断。点击“重试”恢复原终端，Shell PID 55661 及前台 sleep PID 55666 均保留。 |
| 关闭归属 | 有前台命令时提示“停止正在运行的命令？”，确认后 Shell 和 sleep 均退出。 | 同一关闭提示。取消时两个 PID 继续运行，确认后两个 PID 均消失。 |

Native 由 Relay 持有 MyGo PTY 和终端屏幕，桌面按保存的 Workspace／主机／Pane 重新附加。带真实 PTY 的回归验证重新附加后 Shell 变量和 PID 保留，并拒绝旧输入流。Linux、Windows 远端没有实机验证。已保存项目脚本、Provider Terminal 和 SSH Chat 另行跟踪。

<a id="ssh-chat-execution-20261123"></a>

### R-01-AC-03 · SSH Chat 远端执行（2026-11-23，macOS arm64，Runtime 层）

归属模型与原版一致：SSH Workspace 的 Chat 由 Relay 拥有记录和执行，桌面只保留标签位置。Native 保留一项改进：未发送的 Chat 先留在桌面，主机离线时也能保存草稿和模型；首次发送时由 `chat.thread.adopt` 交给主机，桌面删除本地副本，再把这一轮转发过去。生产入口为 `cmd/hearth-runtime/requests.go` → `RemoteChatExecution`（`internal/runtime/chat_remote_execution.go`）和 `cmd/hearth-relay/main.go`。Relay 用自己的 Provider Registry 执行，并在事件流上转发 `chat.updated`；桌面只接受该主机拥有、且本地没有同 ID 的 Chat 的更新。

使用正式构建的 `hearth-runtime`、`hearth-ssh-askpass` 和打包 Relay，连接回环 sshd。sshd 用 `ForceCommand` 把远端 HOME 指向隔离目录，PATH 上的 `codex` 是脚本化 app-server，因此没有向真实模型发送消息。请求顺序与窗口一致：

| 步骤 | 结果 |
| --- | --- |
| 连接、添加远端仓库、新建 Chat，从主机目录选择 `codex/fixture`，保存草稿 | Chat 在桌面创建，配置来自主机目录 |
| `chat.turn.start` | 主机接收这一轮（`preparing`），返回的序号 5 大于窗口已显示的 3，窗口不会丢弃主机快照 |
| Provider 进程 | cwd 为远端 checkout，HOME 为远端账号目录 |
| 事件 | 主机的回答 “Answer from the SSH host” 通过 Relay 事件流到达桌面 |
| 重启 Runtime 后按标签读取（不带 Workspace） | 从主机读回 `idle`、用户消息和回答，标记为主机执行而非只读历史 |
| SSH 登录 | 两次 Runtime 启动共 2 次（ControlMaster 复用） |

`TestSSHChatRunsOnItsHostAfterFirstSend` 用进程内 Relay 和同类 Codex 夹具验证：首次发送后桌面不保留副本；在主机完成回答；回复丢失后用相同标识重试，不会产生第二条用户消息或第二次 Provider 调用；其他主机的更新、以及对桌面持有 Chat 的更新都会被拒绝。去掉首次发送的转交后，该测试以 `REMOTE_EXECUTION_REQUIRED` 失败。

尚未覆盖：

- 窗口层：从 Composer 发送、流式显示、Stop、审批和提问回答，以及与 Electron 的双端对照。中断、审批、提问、队列、草稿、配置和会话重试已按 Thread 归属转发到主机，但没有实机运行。
- 发送后主机离线时的草稿保存；离线期间 `chat.draft.update` 会失败。
- SSH Chat 暂不支持附件；Composer 隐藏了附件入口，转交前也会拒绝带附件的草稿。消息编辑、分支、轮次变更、Provider 历史导入和子 Agent 在 SSH Chat 中不可用。
- Linux、Windows 远端，以及真实 Provider 账号。

<a id="ssh-chat-window-20261123"></a>

### R-01-AC-03 · SSH Chat 窗口与 Linux 实测（2026-11-23）

**Native 窗口（macOS arm64）**。用 `--data-root` 构建隔离开发包，正式 Runtime 预置回环 SSH 主机和远端仓库后，通过 computer-use 操作窗口。远端 PATH 上的 `codex` 是脚本化 app-server，按提示词立即回答、发起命令审批或持续运行，未向真实模型发送消息。

| 操作 | 结果 |
| --- | --- |
| 新建 Chat，从 Provider 列表选择主机的 Codex → Fixture | 列表来自主机目录 |
| 输入并发送 | 标签和侧栏改为消息标题，显示用户消息和 “Answer from the SSH host (cwd …/remote-home/repo)” |
| 权限模式改为“请求批准”后发送 | 窗口显示主机的审批卡（`touch approved.txt`）；点击“允许本次”后主机收到 `accept`，回答 “Host ran the approved command: accept” |
| 长时间运行时点击 Stop | 主机收到 `turn/interrupt`，窗口显示“你在 5.4s 后停止了” |
| 退出并重新打开应用 | 三轮对话、审批结果和停止标记都从主机读回；桌面数据库只保留另一个未发送的 Chat |

**Linux arm64 主机**。在 OrbStack 临时 Ubuntu 机器上用正式 Runtime 和打包 Relay 实测：发送后主机回答（cwd `/home/jon/repo`），5 MiB 附件分两块上传到主机，重启 Runtime 后读回 2 条消息。此前 Relay 在非 macOS 平台启动即退出（“native Provider collation is not implemented on this platform”），现改用 `golang.org/x/text/collate`；Provider 排序测试改为全平台运行，并在 Linux 上通过。实测结束后已删除该机器。

**本轮新增的主机转发**：附件按 4 MiB 分块上传，由主机按原导入逻辑落盘；添加附件时即把 Chat 交给主机。回复分叉、版本切换和编辑草稿在主机执行，桌面同步调整自己的标签；子 Agent 的读取、订阅、操作及 `chat.agent.updated` 事件按父 Chat 的主机归属转发；SSH Chat 恢复轮次变更读取（经 Relay 的 `git.turnChanges`）。交接时主机把该 Chat 标记为 `placedElsewhere`：主机不为它保存标签，版本操作只改 Thread，由桌面放置标签；主机清理“无标签空 Chat”时也会跳过它，否则只带附件、草稿文字为空的未发送 Chat 会被删除。`TestSSHChatRunsOnItsHostAfterFirstSend` 覆盖跨帧附件、回复分叉、子 Agent 读取和这一清理场景；去掉清理豁免后，测试在清理断言处失败。

**草稿离线行为**：Chat 交给主机后，主机离线时草稿保存失败会显示错误，退出流程也会拦下并提示，不会静默丢失。这与原版由 Relay 拥有草稿的行为一致，本轮不再增加离线缓存。

**窗口观察**：模型菜单在未选择 Provider 时，标题显示“没有可用模型”，需要点开才看到主机的 Provider 列表。本地 Workspace 也是同样的交互，不属于 SSH 问题。

尚未覆盖：与 Electron 的双端对照；窗口内的附件选择器、回复分叉和编辑消息实机操作（Runtime 层已测）；真实 Provider 账号；Windows 远端。

<a id="native-independent-build"></a>

### Native 独立构建与 PDF 验证（2026-11-29）

- 从仅含 Native、共享 Go 代码及模块文件的临时源码副本构建。删除派生资源后离线生成两遍，输出逐字节一致。224 个图标（含 5 个 Hearth 自绘图标）、5 种语言各 2,333 条有效消息以及两份主题 JSON 的设计值均与迁移前一致。
- macOS arm64 在隔离副本运行 `go test -race ./...`、`go build ./...` 和开发打包。CEF 从校验摘要的 SDK 归档重新解包编译。独立数据目录中的桌面及 Runtime 均来自新包，版本为 0.2.0，应用图标与 Native 源文件一致。窗口检查使用日语和深色主题。
- 本地 Runtime 预览读取多页中英文、旋转、纯图片和损坏 PDF。Cera 检查了渲染像素、旋转后文字与搜索区域、跨页文本和链接目标。通过回环 OpenSSH 和打包的 Relay 打开、读取和关闭旋转 PDF，校验全部字节并渲染第二页。
- MyGo 无窗口回归在宽页窄视口验证三个操作：搜索定位到横向视口外的词；切换标签后保留文档、缩放、双轴滚动、搜索和选区；从辅助功能树读取正文，并用 Tab 聚焦命名链接、用 Enter 跳到目标页。
- 四页未嵌入字体的 PDF 分别覆盖 Japan1、GB1、CNS1 和 Korea1。逐字检查渲染像素，并核对 Cera 的缺字报告。MyGo 无窗口验证了混合页尺寸的适宽和适页、XYZ 与 FitR 链接的双轴位置及缩放、同一行重复词的当前命中高亮。另用临时计数器验证 50 次单纯移动指针未读取页面指针位置，放大从 400% 到 500% 时复用已达上限的页面渲染任务。
- macOS 窗口打开四类样本并切换文件、搜索和调整缩放。MyGo 无窗口交互检查覆盖搜索高亮、跨页拖选所得文本、链接滚动以及关闭时取消任务并释放文档和位图引用。Windows amd64 和 arm64 检查 ICO 到 COFF 的资源和重定位；Windows 窗口启动留待实机验证。

### Native 签名差分更新（2026-11-29）

- macOS arm64 使用同一份源码构建隔离的 Hearth 0.2.0 和 0.2.1，使用临时 Ed25519 密钥签名。MyGo 读取旧版签名归档，生成 103,150 字节的差分包和 312,949,930 字节的完整包。这次差异主要来自版本号与构建元数据。
- 第一次安装仅请求差分包。第二次将差分包的首字节翻转，客户端验签失败，随后请求完整包。两次都从原安装位置运行出 0.2.1，通过应用签名检查，并验证了安装包内六个平台的 SSH Relay 摘要。复现命令见[发布指南](desktop-updates.md)。
- 五个平台目标通过 Go 编译。公开下载、Developer ID 公证、Windows 正式签名及其他系统实机升级仍待有凭据的发布运行验证。
