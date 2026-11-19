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
