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
- <a id="native-cef-browser-basics"></a>[CEF Browser 基础能力与实机验收](native-parity-archive.md#native-cef-browser-basics)
- <a id="native-browser-footprint-review"></a>[Browser 隐私档与内存采样回归](native-parity-archive.md#native-browser-footprint-review)
- <a id="native-browser-startup-review"></a>[Browser 延迟启动回归](native-parity-archive.md#native-browser-startup-review)
- <a id="native-browser-quit-review"></a>[Browser 退出和恢复回归](native-parity-archive.md#native-browser-quit-review)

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
