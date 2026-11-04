# 产品假设测试清理（2026-11-04）

本轮按“宁可错删也不保留实现细节测试”的要求重新审核，替代 2026-10-24 的保守清理方案。没有修改产品实现。

## 保留标准

只有当假设被破坏会导致数据丢失或串线、执行错误/重复动作、越权、错误宣告成功、破坏恢复或退出边界时，测试才保留。断言应检查这些结果；测试标题写成“安全”“恢复”并不足以保留。用于正确构建、打包、签名、更新和发布的兼容性检查另行保留。

删除普通转换/解析/格式化示例、默认值与枚举复制、源码与 CSS 字符串扫描、组件标记和固定文案、布局/动画/焦点/截图测试，以及重复证明同一假设的底层 helper 测试。也删除只核对 mock 调用次数、内部计数或生成脚本文字，却没有证明所声称产品结果的用例。保留必要的隔离 mock；所有权、拒绝越权执行、失败恢复等结果不要求启动整个 Electron 才能证明。

## 范围与数量

| 项目                                                             | 清理前 | 清理后 |
| ---------------------------------------------------------------- | -----: | -----: |
| 测试源文件（test / node-test / browser-test / integration 命名） |    412 |    136 |
| 静态用例定义（test / it / windowsTest）                          |   2635 |    651 |

删除 276 个测试源文件、1984 个静态用例定义（约 75.3%），另移除 113 个无用配置、HTML、UI 启动器与辅助文件。参数化用例未展开；子进程隔离入口也计入定义，故这里不是运行器的实际执行次数。无 test() 定义的原生 smoke 检查与手工 demo 不计入这两行。流式聊天手工 demo 保留，依赖改为独立 fixture。

移除空壳 lint、未使用的 ESLint 配置、UI-token 扫描和 format:check；手工 format 保留。六个 TypeScript 项目各有编译范围，继续保留。TypeScript 7.0.2 移至根开发依赖，消除重复声明，并让原先找不到 tsc 的四个工作区获得同一编译器；锁文件只同步相应工作区元数据，不升级依赖。

默认命令仍保留 Bun、原生 Node、SQLite/打包 Node 三种执行边界。可选原生检查、平台前提及发布验证见 [当前运行说明](../apps/desktop/test/README.md)。没有保留通用 UI 自动化启动器或可见窗口 stress 套件。

## 每个保留文件所证明的假设

同一文件中的其余实现细节用例已删除；下表数量是保留的静态定义。

| 文件                                                                                                                                    | 定义数 | 必须成立的假设 / 发布契约                                          |
| --------------------------------------------------------------------------------------------------------------------------------------- | -----: | ------------------------------------------------------------------ |
| [apps/desktop/test/agent-navigation.test.ts](../apps/desktop/test/agent-navigation.test.ts)                                             |      6 | 异步历史不能被旧请求或旧事件覆盖                                   |
| [apps/desktop/test/agent-notification-lifecycle.test.ts](../apps/desktop/test/agent-notification-lifecycle.test.ts)                     |      3 | 恢复或删除的聊天不能再发过期通知                                   |
| [apps/desktop/test/app-store.test.ts](../apps/desktop/test/app-store.test.ts)                                                           |     38 | 发送与草稿所有权、关闭确认及文件冲突不能丢数据或重复执行           |
| [apps/desktop/test/app-update-client.test.ts](../apps/desktop/test/app-update-client.test.ts)                                           |      1 | 发布版更新适配器正确完成检查、下载和安装                           |
| [apps/desktop/test/app-update-service.test.ts](../apps/desktop/test/app-update-service.test.ts)                                         |     11 | 更新失败可重试；旧结果不能触发安装或伪造成功                       |
| [apps/desktop/test/application-menu.test.ts](../apps/desktop/test/application-menu.test.ts)                                             |      5 | 发布版禁用开发命令；原生菜单必须验证来源、作用域与关闭握手         |
| [apps/desktop/test/browser-guest-policy.test.ts](../apps/desktop/test/browser-guest-policy.test.ts)                                     |      2 | 网页访客不能使用特权协议或非产品分区                               |
| [apps/desktop/test/chat-web-search-rendering.test.tsx](../apps/desktop/test/chat-web-search-rendering.test.tsx)                         |      2 | 网页搜索结果不能注入 HTML 或可执行链接                             |
| [apps/desktop/test/desktop-build-scripts.test.ts](../apps/desktop/test/desktop-build-scripts.test.ts)                                   |      2 | 构建签名与开发启动使用经过验证的原生包                             |
| [apps/desktop/test/detached-tab-manager.test.ts](../apps/desktop/test/detached-tab-manager.test.ts)                                     |      5 | 原生宿主返回失败不能销毁未保存内容                                 |
| [apps/desktop/test/detached-tab-state.test.ts](../apps/desktop/test/detached-tab-state.test.ts)                                         |      8 | 后台窗口写入只能改变其所属工作区；异步写入不能回滚版本             |
| [apps/desktop/test/device-video.test.ts](../apps/desktop/test/device-video.test.ts)                                                     |      2 | 设备视频消息必须来自持有令牌的窗口                                 |
| [apps/desktop/test/external-file-access.test.ts](../apps/desktop/test/external-file-access.test.ts)                                     |      6 | 外部文件授权必须限于窗口、工作区、确认对象与有效生命周期           |
| [apps/desktop/test/monaco-paste.test.ts](../apps/desktop/test/monaco-paste.test.ts)                                                     |      2 | 粘贴不能写入替换后的编辑器或失去焦点的编辑目标                     |
| [apps/desktop/test/notebook-document.test.ts](../apps/desktop/test/notebook-document.test.ts)                                           |      2 | 迟到的 Notebook 输出不能覆盖新编辑或复活已删除单元                 |
| [apps/desktop/test/notification-service.test.ts](../apps/desktop/test/notification-service.test.ts)                                     |      5 | 通知身份不能影响其他应用；不可用权限不得宣称授权；并发不可重复投递 |
| [apps/desktop/test/power-agent-observer.test.ts](../apps/desktop/test/power-agent-observer.test.ts)                                     |      2 | 只有当前确认执行中的任务能阻止系统休眠                             |
| [apps/desktop/test/power-service.test.ts](../apps/desktop/test/power-service.test.ts)                                                   |      3 | 电源锁按活动任务与成功保存的偏好持有，失败释放仍保留所有权         |
| [apps/desktop/test/privileged-navigation.test.ts](../apps/desktop/test/privileged-navigation.test.ts)                                   |      3 | 不可信页面不能导航或打开特权地址                                   |
| [apps/desktop/test/provider-model-preferences.test.ts](../apps/desktop/test/provider-model-preferences.test.ts)                         |      2 | 模型响应不能覆盖更新的用户选择，也不能跨 Provider 混用             |
| [apps/desktop/test/provider-updates.test.ts](../apps/desktop/test/provider-updates.test.ts)                                             |      3 | Provider 更新互斥，且执行前重新验证目标                            |
| [apps/desktop/test/release-artifacts.test.ts](../apps/desktop/test/release-artifacts.test.ts)                                           |      4 | 发布必须包含所有架构且版本、哈希、长度一致                         |
| [apps/desktop/test/runtime-client-git.test.ts](../apps/desktop/test/runtime-client-git.test.ts)                                         |      2 | 长 Git 操作不能被过短 RPC 超时截断，断线仍须结束等待               |
| [apps/desktop/test/runtime-module-search-path.test.ts](../apps/desktop/test/runtime-module-search-path.test.ts)                         |      2 | 发布包能找到打包的原生模块                                         |
| [apps/desktop/test/runtime-process-tree.test.ts](../apps/desktop/test/runtime-process-tree.test.ts)                                     |      4 | 关闭只能终止仍属于 Hearth 的进程，不能误杀复用 PID                 |
| [apps/desktop/test/runtime-restart.test.ts](../apps/desktop/test/runtime-restart.test.ts)                                               |      4 | 旧 Runtime 未确认退出或应用正在关闭时不能启动替代进程              |
| [apps/desktop/test/runtime-shell-path.test.ts](../apps/desktop/test/runtime-shell-path.test.ts)                                         |      3 | 登录 shell 探测失败不能破坏启动环境                                |
| [apps/desktop/test/runtime-signals.test.ts](../apps/desktop/test/runtime-signals.test.ts)                                               |      2 | SIGINT 不提前拆除 Runtime，SIGTERM 执行 Main 主导的关闭            |
| [apps/desktop/test/simulator-handlers.test.ts](../apps/desktop/test/simulator-handlers.test.ts)                                         |      2 | 设备订阅按窗口令牌隔离，撤销不能影响其他窗口                       |
| [apps/desktop/test/source-control-actions.test.ts](../apps/desktop/test/source-control-actions.test.ts)                                 |      3 | 提交失败保留草稿且不推送；远端失败不得抹掉已完成本地写入           |
| [apps/desktop/test/source-control-session-state.test.ts](../apps/desktop/test/source-control-session-state.test.ts)                     |      1 | 生成提交消息期间用户的新编辑不能被覆盖                             |
| [apps/desktop/test/ssh-passwordless-operation.test.ts](../apps/desktop/test/ssh-passwordless-operation.test.ts)                         |      4 | SSH 操作授权必须释放且不能被旧请求撤销新授权                       |
| [apps/desktop/test/ssh-workspace-state.test.ts](../apps/desktop/test/ssh-workspace-state.test.ts)                                       |      4 | SSH 认证授权只覆盖明确请求的主机和操作生命周期                     |
| [apps/desktop/test/terminal-arguments.test.ts](../apps/desktop/test/terminal-arguments.test.ts)                                         |      1 | 终端参数按 argv 解析而不进行 shell 展开                            |
| [apps/desktop/test/terminal-clipboard.test.ts](../apps/desktop/test/terminal-clipboard.test.ts)                                         |      3 | 终端回放不能读写系统剪贴板，活跃写入也必须校验有效载荷             |
| [apps/desktop/test/terminal-input.test.ts](../apps/desktop/test/terminal-input.test.ts)                                                 |      3 | 终端输入不能跨会话或不确定重试而重复执行                           |
| [apps/desktop/test/terminal-link-access.test.ts](../apps/desktop/test/terminal-link-access.test.ts)                                     |      7 | 终端打开外部路径或程序需要会话授权并防止确认后的对象替换           |
| [apps/desktop/test/terminal-output-lifecycle.test.ts](../apps/desktop/test/terminal-output-lifecycle.test.ts)                           |      3 | 清屏之后不能复活旧快照与旧输出                                     |
| [apps/desktop/test/terminal-shortcuts.test.ts](../apps/desktop/test/terminal-shortcuts.test.ts)                                         |      1 | 复制选择内容不能误发终端取消字符                                   |
| [apps/desktop/test/terminal-workspace-link.test.ts](../apps/desktop/test/terminal-workspace-link.test.ts)                               |      2 | 迟到的终端链接不能导航到另一个工作区或覆盖后续点击                 |
| [apps/desktop/test/window-close-decision.test.ts](../apps/desktop/test/window-close-decision.test.ts)                                   |      4 | 退出和更新安装必须经过当前 Renderer 的有效关闭确认                 |
| [apps/desktop/test/workspace-navigation.test.ts](../apps/desktop/test/workspace-navigation.test.ts)                                     |      4 | 异步导航不能把动作发到后来选中的工作区                             |
| [packages/contracts/src/contracts.test.ts](../packages/contracts/src/contracts.test.ts)                                                 |      6 | 传输契约不能泄露凭据、接受危险命令或授予只读 Diff 写权限           |
| [packages/contracts/src/git-remote.test.ts](../packages/contracts/src/git-remote.test.ts)                                               |      2 | Push 目标需显式指定；远端配置不能注入命令                          |
| [packages/core/src/chat-plan.test.ts](../packages/core/src/chat-plan.test.ts)                                                           |      3 | 普通讨论和未完成计划不能成为可执行计划                             |
| [packages/core/src/github-query.test.ts](../packages/core/src/github-query.test.ts)                                                     |      2 | GitHub 查询不能扩大到项目之外                                      |
| [packages/core/src/reducer.test.ts](../packages/core/src/reducer.test.ts)                                                               |      3 | 一个会话只能有一个活动轮次，重复和迟到事件无效                     |
| [packages/core/src/simulator.test.ts](../packages/core/src/simulator.test.ts)                                                           |      2 | 设备占用不能跨聊天抢占，歧义目标必须显式选择                       |
| [packages/core/src/workspace.test.ts](../packages/core/src/workspace.test.ts)                                                           |      3 | 预览替换不能覆盖固定页签；旧 Diff 草稿需迁移为可恢复文件           |
| [packages/runtime/src/agent-session-bridge.test.ts](../packages/runtime/src/agent-session-bridge.test.ts)                               |      9 | Hook 需鉴权且不能污染用户配置或完成错误的父子任务                  |
| [packages/runtime/src/agent-session-title.node-test.ts](../packages/runtime/src/agent-session-title.node-test.ts)                       |      2 | 原生 Codex 数据库与旧模式兼容，保留实际会话标题                    |
| [packages/runtime/src/browser-annotation-contexts.test.ts](../packages/runtime/src/browser-annotation-contexts.test.ts)                 |      1 | Browser 上下文不能泄露 URL 查询凭据                                |
| [packages/runtime/src/chat-agent-mcp-server.test.ts](../packages/runtime/src/chat-agent-mcp-server.test.ts)                             |      1 | Agent 工具只能作用于端点绑定的父聊天                               |
| [packages/runtime/src/chat-archive.test.ts](../packages/runtime/src/chat-archive.test.ts)                                               |      6 | 归档和删除失败不能丢会话；重试不重复原生操作                       |
| [packages/runtime/src/chat-attachments.node-test.ts](../packages/runtime/src/chat-attachments.node-test.ts)                             |      5 | 附件按聊天隔离；分支复制和清理不能丢资产                           |
| [packages/runtime/src/chat-branching.node-test.ts](../packages/runtime/src/chat-branching.node-test.ts)                                 |     18 | 分支与编辑需保留原历史、准确边界和失败恢复，不能重复原生执行       |
| [packages/runtime/src/chat-history-images.test.ts](../packages/runtime/src/chat-history-images.test.ts)                                 |      2 | 导入图片必须保存自有副本并拒绝不可信源                             |
| [packages/runtime/src/chat-manager.test.ts](../packages/runtime/src/chat-manager.test.ts)                                               |     12 | 聊天子任务、计划执行及退出必须遵守持久化与真实完成边界             |
| [packages/runtime/src/chat-message-queue.node-test.ts](../packages/runtime/src/chat-message-queue.node-test.ts)                         |     25 | 队列须持久、FIFO、幂等；停止、故障与权限变化不能触发未授权执行     |
| [packages/runtime/src/chat-plugins.test.ts](../packages/runtime/src/chat-plugins.test.ts)                                               |      6 | 插件发现失败不能重发消息，禁用或取消后禁止分发                     |
| [packages/runtime/src/chat-response.test.ts](../packages/runtime/src/chat-response.test.ts)                                             |     12 | 聊天结果只属于当前轮次与账号；失败保留内容且不能伪造完成           |
| [packages/runtime/src/chat-title-generator.test.ts](../packages/runtime/src/chat-title-generator.test.ts)                               |      2 | 标题生成不能偷偷切换明确选择的模型或启用写工具                     |
| [packages/runtime/src/chat-title.test.ts](../packages/runtime/src/chat-title.test.ts)                                                   |      2 | 手工改名优先，迟到的自动结果不能覆盖                               |
| [packages/runtime/src/chat-turn-diff.test.ts](../packages/runtime/src/chat-turn-diff.test.ts)                                           |      4 | 历史 Diff 不能凭空补造基线或错用另一个物理轮次                     |
| [packages/runtime/src/closed-chat-session.test.ts](../packages/runtime/src/closed-chat-session.test.ts)                                 |      5 | 空闲回收不能中断仍被引用或执行的会话，失败须可恢复                 |
| [packages/runtime/src/commit-message-text-generator.test.ts](../packages/runtime/src/commit-message-text-generator.test.ts)             |      1 | 取消辅助生成必须等所属进程退出                                     |
| [packages/runtime/src/file-manager-windows-watch.test.ts](../packages/runtime/src/file-manager-windows-watch.test.ts)                   |      2 | Windows 文件监视不得弹出 Watchman 控制台，原生依赖可启动           |
| [packages/runtime/src/file-manager.test.ts](../packages/runtime/src/file-manager.test.ts)                                               |     14 | 文件读写必须限于授权根且不覆盖外部修改或并发创建                   |
| [packages/runtime/src/git-manager.node-test.ts](../packages/runtime/src/git-manager.node-test.ts)                                       |      7 | 真实 Git 操作保留索引、锁、冲突和显式远端意图                      |
| [packages/runtime/src/git-patch-export.node-test.ts](../packages/runtime/src/git-patch-export.node-test.ts)                             |      4 | 导出的补丁必须完整可应用，不能静默遗漏变更                         |
| [packages/runtime/src/github-service.test.ts](../packages/runtime/src/github-service.test.ts)                                           |      9 | PR 与凭据操作必须针对显式仓库、分支与账号                          |
| [packages/runtime/src/managed-mcp.test.ts](../packages/runtime/src/managed-mcp.test.ts)                                                 |      9 | MCP 凭据加密、鉴权、会话隔离与不重放副作用                         |
| [packages/runtime/src/mcp-edit.test.ts](../packages/runtime/src/mcp-edit.test.ts)                                                       |      9 | MCP 部分同步失败可恢复且不能覆盖外部配置变化                       |
| [packages/runtime/src/mcp-service.test.ts](../packages/runtime/src/mcp-service.test.ts)                                                 |      6 | 原生 MCP 配置写入不能覆盖用户设置、泄露密钥或破坏符号链接          |
| [packages/runtime/src/plugin-registry.test.ts](../packages/runtime/src/plugin-registry.test.ts)                                         |      5 | 插件只能显式启用，隔离桌面策略并验证不可变资源                     |
| [packages/runtime/src/project-hosts.node-test.ts](../packages/runtime/src/project-hosts.node-test.ts)                                   |     13 | 远程工作区不能落到本地或其他主机，断线和版本兼容仍保持所有权       |
| [packages/runtime/src/provider-account-service.node-test.ts](../packages/runtime/src/provider-account-service.node-test.ts)             |      7 | 账号删除与凭据目录严格限于所属实例                                 |
| [packages/runtime/src/provider-account-usage-service.test.ts](../packages/runtime/src/provider-account-usage-service.test.ts)           |      6 | 额度与重置只归属绑定账号，未知结果重试沿用同一重置 ID              |
| [packages/runtime/src/provider-maintenance.test.ts](../packages/runtime/src/provider-maintenance.test.ts)                               |      5 | Provider 更新仅执行已知方法且需重验安装所有权                      |
| [packages/runtime/src/provider-registry.test.ts](../packages/runtime/src/provider-registry.test.ts)                                     |      7 | Provider 状态不得泄露密钥、信任旧探测或擅改用户模型                |
| [packages/runtime/src/providers/agent-lifecycle.test.ts](../packages/runtime/src/providers/agent-lifecycle.test.ts)                     |      7 | 子任务状态不能提前完成父任务、抹除失败或被迟到事件复活             |
| [packages/runtime/src/providers/claude-content-stream.test.ts](../packages/runtime/src/providers/claude-content-stream.test.ts)         |      4 | 流式快照与增量合并不能重复、丢失或串接不同内容块                   |
| [packages/runtime/src/providers/claude-session-title.node-test.ts](../packages/runtime/src/providers/claude-session-title.node-test.ts) |      1 | Claude 会话读写限定于选中账号                                      |
| [packages/runtime/src/providers/codex/client-process.test.ts](../packages/runtime/src/providers/codex/client-process.test.ts)           |      2 | Provider 退出必须结算等待中的请求且只报告一次                      |
| [packages/runtime/src/providers/codex/executable.test.ts](../packages/runtime/src/providers/codex/executable.test.ts)                   |      1 | Windows 包装命令必须解析到原生 CLI 并按数据传递参数                |
| [packages/runtime/src/providers/managed-mcp-native.test.ts](../packages/runtime/src/providers/managed-mcp-native.test.ts)               |      1 | 真实 Provider 通过受限 MCP 代理且不改用户原生配置                  |
| [packages/runtime/src/providers/opencode-events.test.ts](../packages/runtime/src/providers/opencode-events.test.ts)                     |      3 | 用户回声不能作为助理回复；跨会话事件不能串线                       |
| [packages/runtime/src/providers/pi-bridge.test.ts](../packages/runtime/src/providers/pi-bridge.test.ts)                                 |      2 | 本地 Pi 桥需鉴权且分块结果不能错序                                 |
| [packages/runtime/src/providers/pi-installation.test.ts](../packages/runtime/src/providers/pi-installation.test.ts)                     |      1 | Pi 依赖解析跟随所选 CLI 与升级后的安装                             |
| [packages/runtime/src/providers/pi-mcp.test.ts](../packages/runtime/src/providers/pi-mcp.test.ts)                                       |      1 | 真实 Pi CLI 与 MCP、图像、独立分支保持兼容                         |
| [packages/runtime/src/providers/pi-rpc.test.ts](../packages/runtime/src/providers/pi-rpc.test.ts)                                       |      2 | Pi 取消和崩溃需结束等待且不得延迟写入已取消请求                    |
| [packages/runtime/src/providers/pi-subagents.test.ts](../packages/runtime/src/providers/pi-subagents.test.ts)                           |      2 | 子 Agent 通知与侧链只能绑定已声明任务且不能读逃逸路径              |
| [packages/runtime/src/providers/pi-turn-cancellation.test.ts](../packages/runtime/src/providers/pi-turn-cancellation.test.ts)           |      2 | Pi 停止或退出后待发送任务不能继续执行                              |
| [packages/runtime/src/providers/provider-environment.test.ts](../packages/runtime/src/providers/provider-environment.test.ts)           |      1 | 真实 Provider 进程只能接收所属实例的凭据配置                       |
| [packages/runtime/src/providers/provider-regressions.test.ts](../packages/runtime/src/providers/provider-regressions.test.ts)           |     22 | Provider 真实协议与失败状态不能导致重复、越权或错误完成            |
| [packages/runtime/src/providers/provider-title.test.ts](../packages/runtime/src/providers/provider-title.test.ts)                       |      4 | 辅助标题生成必须无写权限且结束时释放会话                           |
| [packages/runtime/src/remote-frame.test.ts](../packages/runtime/src/remote-frame.test.ts)                                               |      3 | 远程帧边界与长度验证不能接受损坏流                                 |
| [packages/runtime/src/remote-node-resolution.test.ts](../packages/runtime/src/remote-node-resolution.test.ts)                           |      5 | 远程部署只接受可运行 SQLite 的 Node 工具链                         |
| [packages/runtime/src/remote-relay-installer.test.ts](../packages/runtime/src/remote-relay-installer.test.ts)                           |      5 | Relay 必须验证可启动的完整发布才标记就绪                           |
| [packages/runtime/src/remote-relay-lifecycle.node-test.ts](../packages/runtime/src/remote-relay-lifecycle.node-test.ts)                 |      4 | 远程升级和锁回收不能伤害活跃任务或新所有者                         |
| [packages/runtime/src/remote-rpc-client.test.ts](../packages/runtime/src/remote-rpc-client.test.ts)                                     |      2 | 远程写入结果未知时不得自动重放，握手失败必须关闭                   |
| [packages/runtime/src/remote-workspaces.integration.ts](../packages/runtime/src/remote-workspaces.integration.ts)                       |      2 | 通过真实 SSH 部署与重连仍保持远端数据和进程所有权                  |
| [packages/runtime/src/rpc-server.test.ts](../packages/runtime/src/rpc-server.test.ts)                                                   |      2 | RPC 拒绝无效边界输入并保留终端写入顺序                             |
| [packages/runtime/src/runtime-startup.node-test.ts](../packages/runtime/src/runtime-startup.node-test.ts)                               |      2 | 启动服务可响应且执行必须等待必要桥接就绪                           |
| [packages/runtime/src/script-discovery-remote.test.ts](../packages/runtime/src/script-discovery-remote.test.ts)                         |      2 | 远程命令不能回退本地，旧 Relay 不可误执行子目录命令                |
| [packages/runtime/src/script-discovery.test.ts](../packages/runtime/src/script-discovery.test.ts)                                       |      2 | 发现命令不得执行不可信配置或逃出工作区                             |
| [packages/runtime/src/script-manager.test.ts](../packages/runtime/src/script-manager.test.ts)                                           |      5 | 命令按项目与工作区归属，失败或提前停止后可安全重试                 |
| [packages/runtime/src/session-manager.test.ts](../packages/runtime/src/session-manager.test.ts)                                         |      8 | 会话身份与账号固定，恢复不能新建替代会话或复活删除记录             |
| [packages/runtime/src/session-store.test.ts](../packages/runtime/src/session-store.test.ts)                                             |      2 | 工作区草稿和聊天绑定必须保持所有权与恢复能力                       |
| [packages/runtime/src/simulator/android.test.ts](../packages/runtime/src/simulator/android.test.ts)                                     |      3 | 输入与工具执行不能作用于被替换的设备或二进制                       |
| [packages/runtime/src/simulator/native-client.test.ts](../packages/runtime/src/simulator/native-client.test.ts)                         |      3 | 迟到创建或清理失败不能遗留设备捕获进程                             |
| [packages/runtime/src/simulator/service.test.ts](../packages/runtime/src/simulator/service.test.ts)                                     |      6 | 设备关闭和重新附加需释放输入，旧目标不能控制新会话                 |
| [packages/runtime/src/skill-catalog.test.ts](../packages/runtime/src/skill-catalog.test.ts)                                             |      3 | 技能禁用优先于回退，内容路径按工作区隔离                           |
| [packages/runtime/src/skill-maintenance.test.ts](../packages/runtime/src/skill-maintenance.test.ts)                                     |      9 | 技能更新不能覆盖未知副本或并发变更，也不能把跳过当成功             |
| [packages/runtime/src/ssh-askpass.node-test.ts](../packages/runtime/src/ssh-askpass.node-test.ts)                                       |      1 | SSH askpass 原生通道保留秘密字节且不执行 shell 元字符              |
| [packages/runtime/src/ssh-browser-proxy.test.ts](../packages/runtime/src/ssh-browser-proxy.test.ts)                                     |      1 | 远程浏览器断线不得退回本地网络                                     |
| [packages/runtime/src/ssh-host-trust.test.ts](../packages/runtime/src/ssh-host-trust.test.ts)                                           |      3 | SSH 主机信任区分撤销与变更，不得覆盖被撤销密钥                     |
| [packages/runtime/src/ssh-passwordless.node-test.ts](../packages/runtime/src/ssh-passwordless.node-test.ts)                             |      4 | 免密授权可恢复且撤销仅影响自己的密钥                               |
| [packages/runtime/src/ssh-passwordless.test.ts](../packages/runtime/src/ssh-passwordless.test.ts)                                       |      3 | 免密操作使用原授权路径并保留其他密钥与跳板配置                     |
| [packages/runtime/src/ssh-transport.node-test.ts](../packages/runtime/src/ssh-transport.node-test.ts)                                   |      4 | 真实 SSH 重连不重复远端操作、撤销立即失效、秘密走 askpass          |
| [packages/runtime/src/storage.node-test.ts](../packages/runtime/src/storage.node-test.ts)                                               |     27 | 数据库事务、迁移与重启保持聊天、草稿、版本、计划和凭据一致         |
| [packages/runtime/src/terminal-annotation-draft.test.ts](../packages/runtime/src/terminal-annotation-draft.test.ts)                     |      2 | 批注只能填入空闲终端且不能自动提交 Enter                           |
| [packages/runtime/src/terminal-execution-target-contract.test.ts](../packages/runtime/src/terminal-execution-target-contract.test.ts)   |      4 | 打包原生 PTY 可解析，执行环境隔离且只按 argv 传递                  |
| [packages/runtime/src/terminal-history.test.ts](../packages/runtime/src/terminal-history.test.ts)                                       |      5 | 终端持久历史在写入失败和重试时不能丢失或重复                       |
| [packages/runtime/src/terminal-local.node-test.mjs](../packages/runtime/src/terminal-local.node-test.mjs)                               |      5 | 真实 PTY 可启动、保持凭据隔离并正确关闭                            |
| [packages/runtime/src/terminal-manager-lifecycle.test.ts](../packages/runtime/src/terminal-manager-lifecycle.test.ts)                   |      7 | 终端恢复点、创建失败和关闭须保留可恢复状态与所属账号               |
| [packages/runtime/src/terminal-mcp.test.ts](../packages/runtime/src/terminal-mcp.test.ts)                                               |      7 | 真实终端 CLI 的临时 MCP 配置隔离并可清理                           |
| [packages/runtime/src/terminal-operation-queue.test.ts](../packages/runtime/src/terminal-operation-queue.test.ts)                       |      4 | 终端清屏、快照与退出必须以输出顺序为边界                           |
| [packages/runtime/src/terminal-output-flow.test.ts](../packages/runtime/src/terminal-output-flow.test.ts)                               |      3 | 终端隐藏和清屏后快照不能重复或丢失输出                             |
| [packages/runtime/src/terminal-terminate-all.test.ts](../packages/runtime/src/terminal-terminate-all.test.ts)                           |      1 | 全部关闭须阻止新终端，失败仍保留重试对象                           |
| [packages/runtime/src/turn-diff-evidence.test.ts](../packages/runtime/src/turn-diff-evidence.test.ts)                                   |      2 | Diff 不能把外部编辑或模糊匹配算作 Agent 修改                       |
| [packages/runtime/src/turn-diff-store.node-test.ts](../packages/runtime/src/turn-diff-store.node-test.ts)                               |     15 | 回合快照不可变；真实脏基线、取消与补丁证据不能混用                 |
| [packages/runtime/src/turn-patch-export.test.ts](../packages/runtime/src/turn-patch-export.test.ts)                                     |      1 | 不完整或不安全的历史补丁禁止导出                                   |
| [packages/runtime/src/website-favicon.test.ts](../packages/runtime/src/website-favicon.test.ts)                                         |      3 | 图标请求拒绝危险 URL、过大内容与不可信重定向                       |
| [packages/runtime/src/website-title.test.ts](../packages/runtime/src/website-title.test.ts)                                             |      2 | 网页标题请求不得带凭据或访问非公开地址                             |
| [packages/runtime/src/worktree-manager.node-test.ts](../packages/runtime/src/worktree-manager.node-test.ts)                             |     10 | 工作树和克隆失败不毁数据，远程项目不能走本地文件系统               |

## 验证记录

环境：Windows，Bun 1.4.3，Node 24.12.0。对照版本为本轮开始时的 `8899b696da73fd816a5a89e9d01e5803b39c89a5`。对照用例来自该版本的原始文件，在同一目录的临时副本中运行，结束后移除；未切换或覆盖工作树。

| 检查                                                       | 结果                                                                                            |
| ---------------------------------------------------------- | ----------------------------------------------------------------------------------------------- |
| `bun install --frozen-lockfile --ignore-scripts --offline` | 通过；同步工作区元数据后，现有锁定依赖可离线安装，无版本升级                                    |
| `bun run typecheck`                                        | 六个工作区全部通过                                                                              |
| 发布流水线的五组 focused tests                             | 32 通过、0 失败                                                                                 |
| 最终 `bun run test` 的 Bun 阶段                            | 544 通过、32 跳过、25 失败，601 次执行 / 117 个文件；此阶段失败使默认命令停止，后续阶段另行执行 |
| 独立执行默认 Node 阶段                                     | 100 通过、10 跳过、8 失败、1 取消；SSH 超时后的残留进程由本轮检查终止，不能视为完整通过         |
| `bun run test:chat-queue`                                  | 28 通过、1 失败                                                                                 |
| `bun run test:chat-branching`                              | 39 通过、0 失败                                                                                 |
| `bun run test:runtime-startup`                             | 2 通过、0 失败                                                                                  |
| 选择清单与实际源码对照                                     | 136 个文件 / 651 个定义一致，无遗失的保留用例、缺失的相对导入或无引用的辅助声明                 |
| `git diff --check`                                         | 通过                                                                                            |

首轮 Bun 还有一次更新适配器的 5 秒超时，单独重跑和最终全量都通过；另一个失败是固定命令预览格式断言，已经删除该格式限制，保留“不接受注入命令”和未知维护方法必须拒绝的假设。最终 25 个 Bun 失败均在原始用例中复现。Node 的 8 个失败、SSH 超时和队列的 1 个失败也均以原始用例对照复现。

### 保留的未通过项

| 范围                                                                          | 本机结果与边界                                                                                                                                |
| ----------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------- |
| 文件、附件、MCP、脚本发现、Provider 安装、Pi 子任务、回合 Diff 的符号链接检查 | Windows 创建文件符号链接报 `EPERM`，用例未能建立前提；保留授权与路径逃逸假设                                                                  |
| 辅助生成进程取消、Relay probe、SSH 公钥授权脚本                               | 依赖 POSIX 可执行脚本、`which` 或 `/bin/sh`，当前 Windows 环境不满足；保留进程退出与远端部署/授权假设                                         |
| 终端批注图片路径、打包 PTY 路径                                               | 既有断言使用 POSIX 路径分隔符，在 Windows 得到反斜杠；打包兼容与不自动提交的假设仍保留                                                        |
| Simulator Node pipe 子进程                                                    | 把整个 bundle 放入 `node -e`，Windows 报 `ENAMETOOLONG`；保留管道错误后可恢复假设                                                             |
| `terminal-history.test.ts` 的不可读历史恢复                                   | 恢复文件后预期 `original!`，实际只有 `!`；这是需要后续诊断的数据恢复失败，不能归为样式差异或删掉                                              |
| Git pull、patch export、队列 submodule 边界                                   | 当前 Git 检出产生 CRLF，而既有预期为 LF；补丁字节一致性与同一已结算快照的假设仍保留                                                           |
| `git-manager.node-test.ts` 的 index 锁与远端配置                              | 原始用例同样缺少预期的 `[workspace]` 错误信息及 `repository` 锁作用域，未改动产品逻辑绕过检查                                                 |
| SSH passwordless / transport                                                  | Node 出现 `execution_async_id` 原生断言崩溃；系统 OpenSSH 用例 15 秒超时后进程未退出。原始文件对照同样复现；对照使用 `--test-force-exit` 收尾 |
| Storage 不支持的迁移版本                                                      | 拒绝迁移后的临时数据库目录清理报 `EPERM`；原始用例同样复现，不能声明该测试通过                                                                |

本轮没有运行可选 Electron 原生窗口检查、真实远端 SSH、付费模型请求或签名打包发布。保留这些入口不等于已验证所有目标 OS/架构。没有新增跳过条件、修改 Git 全局配置或修改产品代码来掩盖上述失败。
