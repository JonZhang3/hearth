# Chat 归属模型重构方案

> 状态：已完成（2026-12-12）。各块的结果见 15.1。第 5～14 节保留为最初的方案，实际实现与它不同的地方汇总在 15.2；版本 2 后来并入的改动见第 0 节第八版；后续的窗口切分见第 18 节。
> 范围：Runtime SQLite schema、contracts、core、Runtime 服务、runtimeclient、Desktop app 层、Desktop 界面、SSH Relay、i18n、文档，以及代码中不恰当的 Worktree 命名（包括文件名）。

## 0. 修订记录

第二版在第一版基础上补充了以下内容：

- 第一版的 3 个待确认项已经查清，结论见 3.3、4.2、5.5。
- 补充第一版漏掉的部分：
  - composer 里已有的 Project 和 Worktree 选择器，以及 `chat.tab.moveEmpty`（6.4）。
  - 侧聊和分支的字段归属（5.5）。
  - 远程 Chat 的最小适配（10.2）。
  - 模拟器状态（5.2）。
  - 退出前的未保存草稿检查（8.3）。
  - 删除或丢失 Worktree 时对 Chat 的影响（8.4）。
  - Provider 历史导入（8.5）。
  - 通知跳转（11.1）。
  - `internal/app` 和 `runtimeclient` 两层（第 11 节）。
  - `ApplicationSession.CurrentView` 的取值（5.3）。
  - Terminal 退役记录的键（8.2）。
  - 错误码和 i18n（第 12 节）。
- 新增第 12 节：命名规范和重命名清单（包括文件名）。

第三版（评审结论）：

- 远程 Chat 的完整重构推迟到后续 SSH 优化时再做，本次只做最小适配（10.2）。
- 把草稿移到已有草稿的 Project 时，采用默认行为（6.4）。
- `file_autosave.go` 中两个函数的命名在实现时根据具体逻辑决定（12.3）。

第四版（实施中的调整）：

- 实施顺序改为按功能分块（15.1）。每块有自己的迁移版本、自己的提交，测试都通过。原计划一次完成 schema、存储层和 Runtime 服务，改动面太大，中间状态无法验证。
- provider Chat 的导航字段继续由触发器维护（6.1）。写入线程、消息、活动和 Provider 会话的路径有十几处，逐处同步容易遗漏；触发器和写入在同一个事务里，也是现在 `chat_navigation` 的做法。terminal Chat 没有线程，它的字段由 Go 写入。
- 迁移框架每个版本单独提交事务，不是整个升级一个事务（13.1）。升级前已经备份，失败的版本整体回滚，之前的版本保留。
- 外键检查只拒绝迁移新引入的违规；数据库里原有的违规不阻止升级，否则用户会永远无法升级。
- `project_navigation_versions` 不再需要：`chat_navigation_versions` 没有任何读取方，直接删除。

第五版（草稿模型，评审结论）：

- 草稿 Chat 改为**全局只有一个**，不属于任何 Project 的列表（6.3）。它记录当前选中的 Project、worktree 和分支，可以随时改。取代"每个 Project 一个草稿"和现有的"每个 worktree 一个新建页面"。
- 切换草稿的 Project 或 worktree 时：文件 Tab 和 Diff Tab 关闭（有修改先提示保存或丢弃）；Terminal 继续运行并显示"不在这个 Chat 的工作空间内"的提示；文件浏览器和 Source Control 跟随新的 worktree；浏览器和模拟器不变（6.4）。
- `chat_views` 以 `view_id` 为主键，`chat_id` 是外键而不是主键：Agent 线程从父 Chat 打开时有自己的 view，一个 Chat 可以有多个 view。terminal Chat 的 view ID 保留 `terminal:<tab>`，它和 Chat 的关系由 `chat_id` 表示。
- 第 2 块拆成 2a（存储层）、2b（全局草稿）、2c（跨 worktree 的 Terminal 提示），见 15.1。

第六版（窗口切分，评审结论）：

- 第 3 块（文件草稿表）不做：目标已由现有模型满足，按方案改会破坏"一个文件在一个 worktree 里只有一个编辑器"（15.1）。
- 第 4 块改为只让 Runtime 用 Tab 和 pane 找 Terminal，不再带 worktree；恢复信息表 `terminal_agent_recovery` 不动，不建 `terminal_sessions`（15.1）。
- 新增后续目标：一个窗口切分成多格，每格放一个 Chat，普通 Chat 和 terminal Chat 可以混排；右侧栏分为窗口共有的工具和跟着焦点的工具（第 18 节）。这次重构只保证不和它冲突。

第七版（完成后核对）：

- 第 7 块删除 `chat_threads.worktree_id`，线程的 worktree 只记在它所属的 Chat 上（迁移 v5，15.1）。核对时确认同一个 Chat 的线程总在同一个 worktree：模型创建 Agent 用的 `create_agent` 工具不带 worktree；`chat.agents.create` 的 worktree 参数没有调用方，一并删除。
- 标题、归档、Provider 和模型不移到 `chats`（5.5）：线程快照是它们唯一写入的地方，`chats` 中对应的列由触发器在同一事务里同步，不会出现两个不一致的值。
- 第 5～14 节保留为最初的方案，与实现的差异汇总在 15.2。
- 开发时的迁移版本 2～5 合并为一个版本 2（15.1）。发布过的版本只有 v1，中间版本只存在于开发用的数据库里。
- `worktrees.availability` 增加 `detached`，取代 `removed_local_worktrees` 和 `detached_remote_worktrees` 两张隐藏列表（4.2），并入版本 2。
- 版本 2 顺带两项读取优化：`chat_activities` 加部分索引 `chat_activities_pending_request`，读历史时查待处理审批和提问不再解析整个线程的活动；Codex 工具行去掉与解码结果重复的 `payload.commandActions`、`payload.result.content`/`structuredContent`、`contentItems`、`functionOutput`，只留在 `tool.actions` 和 `tool.results` 中（13.2 第 13 步）。本地 Runtime 返回给 Desktop 的历史页和推送的快照，省略已完成的大工具行（超过 4 KiB）的输出，展开时按 `ChatHistoryRead.activityId` 读回整行；Runtime 自己读快照不省略，Relay 也不省略。
- 版本 2 删除 `chat_events`。它每次写线程追加一行 `'{}'`，只用来产生快照序号。序号改为 `chat_threads.revision`，由单行表 `chat_revision` 全库递增分配，迁移时取各线程在 `chat_events` 中的最大序号，计数器从已分配过的最大序号接着走（13.2 第 3 步）。序号仍然全库递增、不重复，协议不变。

第八版（版本 2 后来并入的改动）：

本方案完成后，又有两项改动并入版本 2。它们不属于 Chat 归属模型，记在这里是为了说明版本 2 的完整内容。

- Provider 实例和 Provider 共用设置从 SQLite 移到数据目录下的 `config.toml`，探测结果移到缓存文件；迁移把旧设置一次写入 `config.toml`，再重建剩下的表。方案和实现见 `docs/provider-settings-file.md`。
- 侧聊和子 Agent 的表：
  - `chat_side_cuts` 并入 `chat_side_references`：截断点成为 `chat_side_references.cut`（自增主键），`failed_ids` 一起移过去；从未读取的 `session_id`、`assistant_id`、`history_ordinal` 删除。迁移保留每个问题的截断点和它看到的父线程旧版本，自增计数器接着走，新问题不会拿到用过的截断点。旧的 7 个侧聊触发器先删除，打开数据库时按新表重建。
  - `chat_agent_notifications` 删除：子 Agent 通知父 Chat 的命令以 `child:<子线程>:<turn>` 为 `command_id`，`chat_agent_commands` 的主键保证同一个 Turn 只通知一次。升级前已发送的通知转成同 ID、已结算的命令。
  - Provider 原生子 Agent 的三张表（`chat_provider_agents`、`chat_provider_agent_messages`、`chat_provider_agent_activities`）保留。它们的工具行是 Provider 的原始数据，没有解码后的工具展示，精简存储和省略大输出都用不上；改成隐藏线程要改动所有遍历 `chat_threads` 的地方，收益不抵改动。
  - 本地 Runtime 返回 Hearth 管理的子 Agent 详情时，也省略超过 4 KiB 的已完成工具输出，展开时从子 Agent 自己的线程读回整行。
  - 测试：`TestSQLiteUpgradeKeepsSideQuestionsAndAgentReports`、`TestChatToolOutputLeftOutOfThePageReadsBackWhole`。

## 1. 背景

界面已经是 `Project → Chats`，数据层仍是 `Project → Worktree → Chat`。侧边栏在 `sidebarProjectRows`（`apps/desktop/cmd/workbench/sidebar_chats.go`）里把各个 Worktree 的结果拍平后再排序。这层不一致已经造成实际问题：

- **Terminal Chat 不按最近使用排序。** Terminal 行由桌面端从内存里的 `d.terminals` 拼出来（`sidebar_terminals.go`），`SortAt` 固定为 `tab.CreatedAt`，也没有 `LastResponseAt`。
- **重启后 Terminal Chat 不在列表里。** `d.terminals` 只在 Terminal 内容被渲染时创建（`terminal.go` 的 `terminalContent`）。
- **非当前 view 的 Terminal 无法重命名。** `renameSidebarTerminal` 走 `reconcileWorktreeSession`，而它通过 `GetWorktreeSession` 取到的是 Worktree 当前激活的 view，目标 Tab 不在其中时写入无效（未在界面上实测）。
- **历史只能按 Worktree 分页。** `chat_navigation` 的索引是 `(worktree_id, archived, sort_at)`，桌面端要为每个 Worktree 各开一个历史流再合并。
- **排序字段靠触发器维护。** `chat_navigation_*` 触发器在每次更新 thread 时用 `json_extract` 扫描 messages 和 activities 计算 `sort_at`，逻辑藏在 SQL 里，代价也高。
- **命名误导。** 大量只属于 Chat 的 view 和导航概念都以 `Worktree` 命名，例如 `WorktreeSession`、`WorktreeTab`、`worktreeSession.*` RPC 和 `worktree.*` 文案键。读代码时很难分辨哪些真正与目录有关。

## 2. 目标与非目标

目标：

1. Chat 是主实体，直接属于 Project。Worktree 是 Chat 引用的目录资源，不再是 Chat 的父级。
2. provider Chat 和 terminal Chat 是同一实体的两种类型，共用持久化、排序、历史分页、重命名和归档。
3. 每项数据只有一个来源。导航字段由写入路径在同一事务内维护，不再使用触发器。
4. 引入有版本的数据库迁移机制，迁移可回滚。
5. 代码中 `Worktree` 一词只表示目录资源，其余含义一律改名，包括文件名。

非目标：

- 不改变 Provider 执行、消息和事件的存储格式（`chat_messages`、`chat_activities`、`chat_events` 等）。
- 不做"把已经发送过消息的 Chat 移到另一个 Worktree"。
- 不改变 Project 命令、Git、文件浏览器等目录功能的行为。

## 3. 目标模型

```text
projects
 ├─ chats                      主实体
 │   ├─ worktree_id            引用：Chat 运行的目录（NOT NULL，不级联删除）
 │   ├─ chat_threads           provider Chat 的会话：主线程、编辑版本分支、侧聊
 │   │   └─ chat_messages / chat_activities / chat_events / …   不变
 │   ├─ terminal_sessions      Provider 启动的 Terminal 的恢复信息
 │   ├─ chat_views             这个 Chat 的 Tabs、布局、右侧栏
 │   └─ chat_view_threads      view 中展示的 Chat 和模拟器
 ├─ worktrees                  目录资源
 │   └─ worktree_file_tabs     一个目录里共享的文件 Tab 和未保存草稿（第 3 块不做，见 15.1）
 ├─ project_navigation_versions
 └─ application_session.current_chat_id
```

### 3.1 归属规则

| 数据 | 归属 | 原因 |
| --- | --- | --- |
| 标题、类型、Provider、模型、排序时间、归档状态 | Chat | 描述的是这段对话 |
| Tabs、布局、右侧栏、文件浏览器展开状态、Source Control 视图状态、Browser 状态 | Chat 的 view | AGENTS.md：每个 Chat 有自己的 view |
| Terminal Tab 和它的进程 | 打开它的 Chat 的 view | 关闭 Tab 结束进程；删除 Chat 时结束其中的 Terminal |
| 文件未保存草稿、磁盘基线 | Worktree 加路径 | 同一目录中的同一文件只能有一份草稿，否则多个 Chat 会互相覆盖 |
| Project 命令的运行和输出 Terminal | Worktree | 一个目录里同一命令只能有一个运行实例 |
| 路径、分支、HEAD、显示名、可用状态 | Worktree | 目录本身的事实或用户设置 |
| opencode 服务进程、Web 服务端口、资源占用 | Worktree | 按目录启动和统计 |

### 3.2 为什么保留 worktrees 表

worktrees 表不只是 ID 映射：

- `display_name` 是用户设置的名字，无法从磁盘读到。
- `availability` 记录可用、不可用、已分离、已删除等状态，墓碑只存在于数据库里。
- 远程主机离线时，路径和分支只能从这里读取。
- `binding_id` 记录 worktree 属于本地还是哪台 SSH 主机。
- 它是 `chats.worktree_id` 和 `file_drafts.worktree_id` 外键指向的目标。

### 3.3 哪些 Terminal 是 terminal Chat

现在有三种 Terminal：

| 种类 | 创建方式 | v2 |
| --- | --- | --- |
| 独立的 agent Terminal 会话 | Project 的"+"菜单，Runtime 为它创建 `terminal:<tab>` view（`session_store.go`） | 一行 `kind='terminal'` 的 `chats` |
| Chat view 中由 Provider 启动的 Terminal Tab | `createTerminalInGroup(instance, …)` 插入当前 view | 所属 Chat 的工具，不单独出现在列表里，但它的恢复信息写入 `terminal_sessions` |
| Chat view 中的普通 Terminal Tab，以及 Project 命令输出 | 普通 Terminal 或 `script:<id>` | 不是 Chat，也没有恢复信息 |

现在第二种和"在普通 Terminal 里手动运行 agent"也会出现在侧边栏里，v2 不再单独列出它们。

已查明：恢复信息只在 Runtime 通过 Provider 配置启动 pane 时登记（`terminal.go` 中的 `setTerminalRecovery`）。Project 命令输出的 pane 只镜像命令进程（`IsScriptRunTab` 分支），不会有恢复信息。

## 4. 身份与 ID 规则

| 实体 | 生成方式 | 说明 |
| --- | --- | --- |
| Chat | 随机 UUIDv4 | 迁移来的 provider Chat 沿用根线程的 `thread_id`；迁移来的 terminal Chat 沿用 Terminal Tab ID（都是 UUID） |
| Thread | 随机 UUIDv4 | 不变 |
| Worktree | 随机 UUIDv4；按 `(binding, 规范化路径)` 查到未删除的记录就沿用 | 保持现状。添加 Project 和新建 worktree（`worktree_create.go` 通过 `p.save`）走同一逻辑（`project_add.go`）；远程 worktree 的 ID 由远程主机生成后同步过来 |
| 文件 Tab | `UUIDv5(worktree_id + "\x00" + 相对路径)` | 保持现状（`core.FileTabID`） |
| 草稿 | `(worktree_id, 相对路径)`；外部文件用绝对路径 | 用路径本身做键 |

### 4.1 Worktree ID 不使用确定性哈希

考虑过 `ID = hash(project_id, binding, path)`，最终不采用：

1. **会破坏"删除后同一路径新建是新身份"的规则。** 旧 worktree 的 Chat 会挂到新 checkout 上，而新 checkout 可能是另一个分支。旧的未保存草稿也会出现在新 checkout 的同名文件上，保存时会把旧内容写进新分支。要避免这些，就要加一个代次计数并存进数据库，确定性哈希也就没有意义了。
2. **路径不是稳定身份。** macOS 默认文件系统不区分大小写；以后支持 `git worktree move` 时，ID 会随路径变化。
3. **仍然需要 worktrees 表**（见 3.2），省不了存储。

文件 Tab 可以用确定性 ID，是因为它的父级 `worktree_id` 已经区分了代次。

### 4.2 区分"分离"和"删除"

现在 `availability='removed'` 有两种含义：

- 本地删除（`worktree_remove.go`）：checkout 已删除。同一路径新建时，由于 `FindLocalWorktreeByPath` 排除了 `removed` 的记录，会得到新身份。
- 远程从侧边栏移除（`remote_worktree_sidebar.go` 的 `detachSidebarWorktree`）：checkout 仍然存在，只是不再显示。用户重新添加时，`sqlite_worktree_sync.go` 恢复原身份。

两种行为都正确，问题在于它们共用同一个状态值。v1 另用两张隐藏列表区分：本地的 `removed_local_worktrees(project_id, path)` 和远程的 `detached_remote_worktrees(binding_id, path)`。本地加回时只删除列表记录，`FindLocalWorktreeByPath` 仍排除 `removed`，于是得到新身份，原来的 Chat 只能只读打开。

v2 把"隐藏但 checkout 还在"改为 `availability='detached'`，本地和远程都一样，两张隐藏列表删除：

- 写入隐藏列表的地方只有隐藏操作本身，那时 worktree 记录一定存在；远程解绑时记录和列表一起删除。所以列表里不会有"还没有记录的路径"，早先认为不能合并的理由不成立（只有测试会单独写入路径）。
- 同步时跳过 `detached` 的路径；两处 upsert 遇到 `detached` 记录也保持不变。
- 加回时把 `detached` 改为 `unavailable`，随后的同步给出真实状态，身份不变，Chat 重新可用。在同一路径新建 worktree 前（目录已被手动删掉），把 `detached` 改为 `removed`，新 checkout 得到新身份。
- 对外仍显示为 `removed`（`presentedAvailability`），contracts 和界面不变。

| 状态 | checkout | 重新出现时 | Chat |
| --- | --- | --- | --- |
| `detached` | 存在 | 恢复原身份，Chat 重新可用 | 保留 |
| `removed` | 已删除 | 分配新身份 | 保留，显示为目录不可用 |

## 5. Schema v2

> 本节到第 14 节是最初的方案。实际的 schema 见 15.1 中各块的实现，差异见 15.2。

### 5.1 新增

```sql
CREATE TABLE chats (
  id                   TEXT PRIMARY KEY,
  project_id           TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  worktree_id          TEXT NOT NULL REFERENCES worktrees(id),
  kind                 TEXT NOT NULL CHECK (kind IN ('provider', 'terminal')),
  state                TEXT NOT NULL CHECK (state IN ('draft', 'active', 'archived')),
  owner                TEXT NOT NULL DEFAULT 'local' CHECK (owner IN ('local', 'remote')), -- 见第 10 节
  title                TEXT NOT NULL DEFAULT '',
  title_source         TEXT NOT NULL DEFAULT 'auto' CHECK (title_source IN ('auto', 'manual', 'native', 'agent')),
  provider_instance_id TEXT,
  model_id             TEXT,
  active_thread_id     TEXT,          -- provider：当前展示的编辑版本线程；terminal：NULL
  created_at           TEXT NOT NULL,
  sort_at              TEXT NOT NULL, -- 最后一次用户提交时间；还没有提交时为 created_at
  response_at          TEXT,          -- 最后一次完成回复的时间
  opened_at            TEXT,          -- 最后一次被打开的时间
  archived_at          TEXT,
  working              INTEGER NOT NULL DEFAULT 0,
  attention            INTEGER NOT NULL DEFAULT 0,
  starting             INTEGER NOT NULL DEFAULT 0,
  CHECK ((state = 'archived') = (archived_at IS NOT NULL))
);
CREATE INDEX chats_order     ON chats(project_id, state, sort_at DESC, id DESC);
CREATE INDEX chats_worktree  ON chats(worktree_id);
CREATE INDEX chats_working   ON chats(working) WHERE working = 1;
CREATE INDEX chats_attention ON chats(attention) WHERE attention = 1;
-- 全局唯一的草稿 Chat（6.3）
CREATE TABLE chat_draft (
  singleton_id INTEGER PRIMARY KEY CHECK (singleton_id = 1),
  chat_id      TEXT NOT NULL REFERENCES chats(id) ON DELETE CASCADE
);

-- 一个 Chat 可以有多个 view：它自己的，以及从它打开的 Agent 线程的
CREATE TABLE chat_views (
  view_id        TEXT PRIMARY KEY,
  chat_id        TEXT NOT NULL REFERENCES chats(id) ON DELETE CASCADE,
  worktree_id    TEXT NOT NULL REFERENCES worktrees(id) ON DELETE CASCADE,
  schema_version INTEGER NOT NULL,
  snapshot_json  TEXT NOT NULL,
  updated_at     TEXT NOT NULL,
  opened_at      TEXT            -- 最后一次被展示的时间，取代 worktree_active_views
);

-- view 中展示的 Chat 线程和模拟器，用于清理时判断哪些空 Chat 已经没有 view 引用
CREATE TABLE chat_view_threads (
  view_id   TEXT NOT NULL REFERENCES chat_views(view_id) ON DELETE CASCADE,
  thread_id TEXT NOT NULL,
  PRIMARY KEY (view_id, thread_id)
);
CREATE INDEX chat_view_threads_thread ON chat_view_threads(thread_id);

CREATE TABLE terminal_sessions (
  chat_id             TEXT NOT NULL REFERENCES chats(id) ON DELETE CASCADE,
  tab_id              TEXT NOT NULL,
  pane_id             TEXT NOT NULL,
  agent_kind          TEXT NOT NULL CHECK (agent_kind IN ('codex', 'claude', 'pi', 'opencode')),
  provider_session_id TEXT NOT NULL,
  session_file        TEXT,
  cwd                 TEXT NOT NULL,
  config_json         TEXT NOT NULL,
  status              TEXT NOT NULL CHECK (status IN ('live', 'quit', 'claimed', 'failed')),
  captured_at         TEXT NOT NULL,
  updated_at          TEXT NOT NULL,
  metadata_json       TEXT,
  PRIMARY KEY (chat_id, tab_id, pane_id)
);

CREATE TABLE file_drafts (
  worktree_id   TEXT NOT NULL REFERENCES worktrees(id) ON DELETE CASCADE,
  path          TEXT NOT NULL,          -- 相对路径
  content       TEXT NOT NULL,
  baseline_json TEXT NOT NULL,
  updated_at    TEXT NOT NULL,
  PRIMARY KEY (worktree_id, path)
);

CREATE TABLE external_file_drafts (
  path          TEXT PRIMARY KEY,       -- 绝对路径
  content       TEXT NOT NULL,
  baseline_json TEXT NOT NULL,
  updated_at    TEXT NOT NULL
);

CREATE TABLE project_navigation_versions (
  project_id TEXT PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
  version    INTEGER NOT NULL
);
```

`terminal_sessions` 以 `(chat_id, tab_id, pane_id)` 为主键，因为 terminal Chat 的 Terminal 和 provider Chat view 中由 Provider 启动的 Terminal Tab（3.3）都需要恢复信息。

### 5.2 修改

| 表 | 变更 |
| --- | --- |
| `chat_threads` | 删除 `worktree_id`，新增 `chat_id TEXT NOT NULL REFERENCES chats(id) ON DELETE CASCADE` 和索引 `chat_threads_chat(chat_id)`。根线程的 `thread_id` 等于 `chat_id`；编辑版本分支和侧聊通过 `chat_id` 归属到同一个 Chat |
| `worktrees` | `availability` 增加 `detached`（4.2） |
| `simulator_thread_state` | 不变：它以 thread 为键，跟随线程 |
| `provider_history_imports` | 不变：它以 thread 为键；导入时创建 Chat 的逻辑见 8.5 |

### 5.3 application_session 快照

| 字段 | v1 | v2 |
| --- | --- | --- |
| `schemaVersion` | 1 | 2 |
| `currentWorktreeId` | Worktree ID | 删除 |
| `currentChatId` | 无 | Chat ID |
| `currentView` | `worktree` 或 `standalone-chat` | `chat` 或 `standalone-chat` |
| `currentProjectId` | 保留 | 保留，并且必须等于 `currentChatId` 所属的 Project |

### 5.4 删除

| 表或对象 | 去向 |
| --- | --- |
| `chat_navigation`、`chat_navigation_schema`、`chat_navigation_*` 触发器和索引（包括建在 `chat_messages`、`chat_activities` 上的 `chat_navigation_*` 索引） | 合并进 `chats`，由写入路径维护。对仍需要的消息和活动索引，按新查询逐个评估后保留或重建 |
| `chat_navigation_versions` | `project_navigation_versions` |
| `chat_landing` | `chat_draft` |
| `worktree_views` | `chat_views` |
| `worktree_view_threads` | `chat_view_threads` |
| `worktree_active_views` | `chat_views.opened_at`：每个 worktree 最近展示的 view |
| `worktree_file_tabs` | 保留（第 3 块不做，见 15.1） |
| `terminal_agent_recovery` | `terminal_sessions` |
| `removed_local_worktrees`、`detached_remote_worktrees` | `worktrees.availability='detached'`（4.2） |
| `chat_side_cuts`、`chat_agent_notifications` | 不在最初的方案中，后来并入版本 2：分别并入 `chat_side_references` 和 `chat_agent_commands`（第 0 节第八版） |

`validateExistingSchema`（`sqlite_storage.go`）中对 `chat_navigation_schema` 的检查也要换成 v2 的检查。

### 5.5 数据唯一来源

已查明：侧聊有自己的标题、手动标题标记、归档状态和模型，创建时从父线程复制（`chat_side.go`）。从回复分叉出的 Chat 有自己的模型基线（`chat_edit_version.go` 中的 `forkModelBaseline`）。编辑消息和“回退到此处”不再创建版本分支：在原线程内回退，被替换的内容移到 `chat_replaced_items`（`chat_rewind.go`）；旧的编辑版本分支不迁移。一个线程绑定一个 Provider 会话（`provider_sessions` 以 `thread_id` 为主键），第一条消息后不能更换 Provider 实例或账号。因此这些字段**保留在线程级别**。

实际采用（第 7 块后）：

| 字段 | Chat 级别（`chats`） | 线程级别（`chat_threads.snapshot_json`） |
| --- | --- | --- |
| Project 和 worktree | 唯一来源 | 不保存；读取时由所属 Chat 的 `worktree_id` 填入 `ChatThread.WorktreeID`，写入时去掉 |
| 标题 | 只有 terminal Chat 保存自己的标题；provider Chat 的列表标题读当前版本线程 | provider 线程的唯一来源，侧聊各有一份 |
| 归档 | 由触发器从当前版本线程同步 | 唯一来源 |
| Provider 和模型 | 不保存 | 唯一来源，每个线程一份，执行时使用 |
| 排序、回复时间、工作状态 | 由触发器从线程、消息、活动和 Provider 会话计算 | 无 |

最初的方案是"写入线程的函数在同一事务中同时更新 `chats`，不使用触发器"，并把根线程的标题和归档移到 `chats`。第四版改为继续用触发器（6.1），第七版决定不移动标题和归档（第 0 节）。

## 6. 导航与草稿

### 6.1 导航字段的维护

以下写入都和触发它的数据在**同一事务**里完成，然后发送一次导航变更事件。provider Chat 的字段由 `chat_threads`、`chat_messages`、`chat_activities`、`provider_sessions` 上的触发器维护，只跟随 Chat 当前展示的版本线程（`chats.active_thread_id`）；侧聊、fork 和 Agent 线程不影响它所属 Chat 的排序。terminal Chat 由 Go 写入：

| 事件 | provider Chat | terminal Chat |
| --- | --- | --- |
| 用户提交 | 写入用户消息时，`sort_at = 消息 created_at`（与现在的触发器一致，统计所有 `role = user` 的消息） | hook 收到非回放的 `userpromptsubmit`、`beforeagentstart` 或 `agentstart` 时，`sort_at = 当前时间` |
| 回复完成 | 写入有内容的 assistant 消息时，`response_at = lastContentAt 或 created_at` | hook 收到非回放的 `stop`、`agentend`、`agentsettled` 或 `sessionidle` 时，`response_at = 当前时间` |
| 工作状态 | 由 Turn 状态更新 `working` 和 `starting` | 由 hook 活动状态更新 `working` |
| 需要处理 | 待处理的审批或输入更新 `attention` | hook 的权限请求或提问更新 `attention` |
| 标题 | 生成或手动修改 | 非回放的 hook 标题在 `title_source != 'manual'` 时写入；用户重命名时写入并设为 `manual` |
| 打开 | 导航到这个 Chat 时更新 `opened_at` | 同左 |

**回放约束**：Terminal 重新连接时会回放 hook 历史（`terminal.go` 中的 `pane.hooks.replay`）。回放事件（`replayed == true`）一律不能写入 `chats`。

**只有 terminal Chat 写入 `chats`**：provider Chat 的 view 中某个 Terminal Tab 里运行的 agent，只写 `terminal_sessions`，不改变它所属 Chat 的排序。

### 6.2 历史分页

`chat.history(projectId, cursor)` 查询 `chats WHERE project_id = ? AND state = 'active'`，按 `(sort_at DESC, id DESC)` 排序，游标为 `(sort_at, id)`。侧聊和非当前的编辑版本分支本来就不是 `chats` 的行，查询时不需要再像现在这样写 `parentThreadId` 和 `branch.active` 的子查询。

### 6.3 草稿 Chat

- 全局只有一个草稿 Chat，就是新建 Chat 页面。`chat_draft` 单行表记录它（取代按 worktree 记录的 `chat_landing`），草稿被删除时这一行跟着删除。
- 草稿不出现在任何 Project 的 Chat 列表里。它的 `project_id`、`worktree_id` 是当前选中的 Project 和 worktree，可以随时改；一个 Project 都没有时不建草稿。
- 草稿的 view ID 就是它的 Chat ID。不再有"view ID 等于 Worktree ID"的空白 view。
- 侧边栏"新聊天"打开草稿，选中最近使用的 Project 和它的 worktree；Project 的"+"打开草稿，选中这个 Project 和它的默认 worktree。草稿里已经输入的内容保留。
- 发送第一条消息后，草稿成为所选 Project 下的普通 Chat，view 和 ID 不变；`chat_draft` 清空，下次打开新建页面时再建新的草稿。
- 草稿选中的 worktree 被删除，或者 Project 被移除时，草稿改选最近使用的另一个 Project。
- 清理"关闭后没有消息的 Chat"时，跳过草稿。

### 6.4 已有的 Project 和 Worktree 选择器

composer 中已经有 Project 和 Worktree 选择器（`chat_composer_context.go` 中的 `chatWorktreePicker` 和 `presentComposerWorktrees`），空 Chat 可以通过 `chat.tab.moveEmpty`（`chat.go` 中的 `canMoveEmptyChat`，Runtime 端是 `MoveEmptyTab`）移到另一个 worktree 的 view 中。如果草稿中已经引用了 worktree 的上下文，`core.ChatDraftWorktreeBound` 会阻止移动。

v2 中：

- `chat.tab.moveEmpty` 改为 `chat.moveDraft(chatId, worktreeId)`：修改草稿线程的 worktree，`chats` 的 `project_id`、`worktree_id` 由触发器跟随；view 保留原来的 ID，移到新的 worktree 下。
- 只有草稿可以移动。`ChatDraftWorktreeBound` 的限制保留。
- 移动时 view 中各类 Tab 的处理：

  | Tab | 处理 |
  | --- | --- |
  | 文件、Diff | 关闭。桌面端先对有修改的文件提示保存或丢弃，用户取消则不移动 |
  | Terminal | 继续运行在原目录，Tab 记录自己的 worktree；顶部提示"此终端不在与此聊天关联的工作空间内"，提供"关闭"和"打开新终端" |
  | 浏览器、模拟器 | 保留 |
  | 文件浏览器、Source Control | 跟随新的 worktree，展开状态重置 |

- 新建 Chat 页面直接复用 composer 中已有的 Project 和 Worktree 选择器。

## 7. Contracts 变更（`internal/contracts`）

| 现在 | v2 |
| --- | --- |
| `WorktreeAgentSummary`，`Kind` 为 `chat` 或 `terminal` | `ChatSummary`：`ID`、`ProjectID`、`WorktreeID`、`Kind`（provider 或 terminal）、`State`、`Owner`、`Title`、`ProviderKind`、`ProviderInstanceID`、`ModelID`、`Activity`、`CreatedAt`、`SortAt`、`ResponseAt`、`CompletionID`、`CanArchive`、`Sequence`；terminal 另带 `TabID`、`PaneID` |
| `Key()` 为 `chat:<thread>` 或 `terminal:<worktree>:<pane>` | `Key()` 统一为 Chat ID |
| `AgentHistoryRead{WorktreeID, Cursor{SortAt, ThreadID}}` | `ChatHistoryRead{ProjectID, Cursor{SortAt, ChatID}}` |
| `AgentNavigationSnapshot`、`AgentNavigationChange`、`AgentNavigationEvent` | `ChatNavigationSnapshot`、`ChatNavigationChange`、`ChatNavigationEvent`，变更按 `ProjectID` 和 `ChatID` 标识 |
| `WorktreeSession`（`ViewID` 为 thread ID、Worktree ID 或 `terminal:<tab>`） | `ChatView{ChatID, …}`，不再有前缀约定；删除 `TerminalViewID` 和 `TerminalViewTab` |
| `FileTab.WorktreeID`、`GitDiffTab.WorktreeID` | 删除，由所属 Chat 的 worktree 决定 |
| `WorktreeDirtyDraftRef` | `FileDraftRef{WorktreeID or ExternalPath, Path}` |
| `ApplicationSession` | 见 5.3 |
| `ChatHistoryRead{WorktreeID, ThreadID}`（读取单个 Chat） | `{ChatID, ThreadID}` |
| `ProjectWithWorktrees` | 保留：Worktrees 是 Project 下的资源列表，不包含 Chat |
| `RemoteRelayProtocolVersion = 1`，能力 `agent-navigation` | `2`，能力 `chat-navigation` |

RPC 方法和事件的改名见 12.4。

## 8. Runtime 变更

### 8.1 按模块

| 模块（v2 文件名） | 变更 |
| --- | --- |
| `sqlite_migrations.go`（新增） | 迁移框架（第 13 节） |
| `sqlite_storage.go` | schema 校验改为 v2；view 和文件草稿的读写函数移到下面两个新文件 |
| `sqlite_chats.go`（新增） | `chats` 的读写；线程写入时同步更新 Chat 级别的字段 |
| `sqlite_chat_views.go`（新增） | `chat_views` 和 `chat_view_threads` 的读写 |
| `sqlite_file_drafts.go`（新增） | `file_drafts` 和 `external_file_drafts` 的读写 |
| `sqlite_chat.go` | 线程写入改为带 `chat_id`；`chatThreadWorktree` 改为从 `chats` 读取 |
| `chat_navigation.go`、`chat_history.go`（由 `agent_navigation.go`、`agent_history.go` 改名） | 按 Project 查询 `chats`；删除 `readAgentNavigationMetadata` |
| `chat_view_store.go`（由 `session_store.go` 改名） | `ChatViewStore` 以 Chat 为键，删除 `worktreeViews`、`active` 和 `tabOwnerLocked` 的按 Worktree 查找；`hydrateLocked` 只填充草稿 |
| `chat_view_service.go`（由 `session_service.go` 改名） | `ChatViewReconciler`；`RetiredTerminalTabs` 见 8.2 |
| `terminal.go`、`terminal_bulk.go`、`agent_hooks.go`、`agent_hook_activity.go` | hook 事件通过 pane 找到所属 Chat，按 6.1 写入 |
| `terminal_recovery.go` | 读写 `terminal_sessions` |
| `worktree_remove.go`、`worktree_removal_inspection.go`、`worktree_resources.go` | 见 8.4 |
| `remote_worktree_relay.go`（由 `remote_worktree_sidebar.go` 改名） | 分离时把 `availability` 设为 `detached` |
| `sqlite_worktree_sync.go` | 只恢复 `detached` 的记录 |
| `chat_service.go`、`chat_remote_execution.go` | `MoveEmptyTab` 改为 `MoveDraft`；远程接管（`AdoptChatThread`）见第 10 节 |
| `chat_provider_history.go` | 见 8.5 |
| `sqlite_remote_projection.go`、`remote_chat_navigation.go`（由 `remote_agent_navigation.go` 改名） | 见第 10 节 |

### 8.2 Terminal 的键

Runtime 现在用 `terminalKey{worktree, tab, pane}` 定位 pane（`terminal.go`），`RetiredTerminalTabs` 也按 `(worktree, tab)` 记录。v2：

- Chat view 中的 Terminal：`terminalKey{chat, tab, pane}`。
- Project 命令输出：`scriptKey{worktree, script}`，与 Chat 无关，也不会退役（`terminal_bulk.go` 中已有这个约束）。

两者拆成两种键后，`IsScriptRunTab` 的各处特殊判断可以去掉。pane 的 cwd 仍然取 Chat 引用的 worktree 路径。

### 8.3 退出前的未保存草稿检查

AGENTS.md 要求"在 Runtime 退出前处理未保存草稿"。现在通过 `worktreeSession.listDirtyDrafts` 和 `WorktreeDirtyDraftRef` 实现。v2 改为直接查询 `file_drafts` 和 `external_file_drafts`，不再遍历各个 view。桌面端关闭流程（`file_close.go`、`file_drafts.go`、`file_autosave.go`）改用 `FileDraftRef`。

### 8.4 删除、分离或丢失 Worktree

现在删除 Worktree 时会关闭它的文件（`CloseWorktreeFiles`）、删除它的所有 view（`ForgetWorktrees`）、移除导航（`ForgetNavigation`、`forgetAgents`），桌面端还会释放对应的 view（`releaseRemovedWorktreeViews`）。目录丢失时走 `worktree_missing.go`。

v2：

- 删除前检查：引用这个 worktree 的 Chat 中有没有正在运行的 Terminal 或 Turn，以及 `file_drafts` 中有没有它的未保存草稿。复用现有的 `WorktreeRemoveInspection` 流程。
- 删除后：结束这些 Chat 中的 Terminal 进程，关闭它们 view 中的文件 Tab 和 Diff Tab，并删除这个 worktree 的 `file_drafts`。**Chat 和 view 都保留**，Chat 标记为目录不可用。
- 分离和目录丢失：只把 Chat 标记为不可用，不删除任何数据；目录恢复后 Chat 重新可用。
- 导航不再"忘记"这个 worktree 的 Chat。

### 8.5 Provider 历史导入

`chat_provider_history.go` 导入 Provider 原生会话时，按 worktree 创建线程（`historyWorktree`）。v2 中导入同时创建一行 `chats`：`project_id` 取所属 Project，`sort_at` 和 `response_at` 取原生会话中最后一次用户消息和回复的时间。

## 9. Desktop 界面变更（`apps/desktop/cmd/workbench`）

| 模块（v2 文件名） | 变更 |
| --- | --- |
| `sidebar_chats.go` | 每个 Project 只有一个历史流（`chat.history`），删除合并多个 Worktree 结果的逻辑和 `sidebarHistorySource`、`forgetSidebarWorktreeAgents` |
| `chat_terminal_overlay.go`（由 `sidebar_terminals.go` 改名） | 不再生成行。桌面端有实时的 `desktopTerminal` 时，用它的活动状态、Provider 类型和退出状态覆盖对应 Chat 行 |
| `chat_view_writes.go`（由 `worktree_session.go` 改名） | 写入队列以 Chat 为键 |
| `main.go` | 当前位置是 Chat；切换 Project 时打开 `opened_at` 最新的 Chat，没有就打开草稿 Chat；`d.data.Session` 改为 `d.data.View` |
| `chat.go`、`chat_composer_context.go` | 移动空 Chat 改用 `chat.moveDraft`（6.4） |
| `terminal.go`、`terminal_actions.go` | `agentSession` 的判断改为看 view 所属 Chat 的 `kind`；重命名改为调用 `chat.rename` |
| `notifications.go` | 通知跳转改为按 Chat ID 打开 |
| `file_close.go`、`file_drafts.go`、`file_autosave.go`、`file_content.go` | 草稿以 `(worktree, path)` 或绝对路径为键 |
| `worktree_actions.go`、`worktree_create.go`（由 `sidebar_worktree_*.go` 改名） | 删除后不再释放 view（8.4） |
| `runtime_recovery.go`（由 `worktree_recovery.go` 改名） | Runtime 重启后恢复当前 Chat 的 view |
| `chat_toolbar.go`（由 `worktree_toolbar.go` 改名） | 只改名 |

## 10. SSH Relay 与远程 Chat

### 10.1 远程数据库迁移

Relay 在远程主机上运行同一套 Runtime 代码，数据库在 `~/.hearth/remote/hearth.sqlite`（`cmd/relay/main.go` 的 `-data-root`）。可执行文件按 BuildID 分目录安装（`relay_installer.go`），但**数据库文件由所有版本共用**。

- 新版 Relay 第一次启动时，对远程数据库执行同样的 v1 → v2 迁移，迁移前在同一目录创建备份。
- `RemoteRelayProtocolVersion` 升到 2，桌面端只连接协议版本相同的 Relay。
- 旧版 Relay 打开 v2 数据库时会返回 `ErrStorageVersion`。桌面端要把它显示为"这台主机已被更新版本的 Hearth 升级"，提示用户升级本机的 Hearth。

### 10.2 远程 Chat：本次只做最小适配

远程 Chat 的完整重构**不在本次范围内**，等后续重新优化 SSH 功能时再做。本次只做保证远程 Chat 继续正常工作的最小适配。

现状：远程 Chat 的线程、消息和导航数据由远程主机保存。本地只保存它的 view（本地的 `worktree_views` 引用远程 worktree），以及首次发送前的草稿线程（发送后通过 `AdoptRemoteThread` 交给远程主机）。侧边栏通过远程历史流读取远程 Chat。

本次必须做的适配：

- **远程主机的数据库会自动迁移。** Relay 和本地 Runtime 是同一套代码，新版 Relay 启动时会执行 10.1 的迁移。在远程主机自己的数据库里，这些 Chat 都是本机 Chat，迁移规则和本地相同。
- **协议版本升到 2。** RPC 和 DTO 改了名，Relay 必须同步升级。
- **本地为远程 Chat 保留占位行。** v2 中 `chat_views` 有指向 `chats` 的外键，所以本地为每个有 view 的远程 Chat 保存一行 `owner='remote'` 的 `chats`。这一行只包含 ID、Project、worktree 和标题，用来满足外键，并在 view 中显示标题，**不同步导航字段**。行在以下时机创建：
  - 迁移时（13.2 第 4 步）；
  - 接管成功时：在同一事务里把本地草稿那一行改为 `owner='remote'`，并删除本地的线程数据。
- **远程 Project 的侧边栏保持现状**：继续通过远程历史流读取远程 Chat，只把 DTO 换成 `ChatSummary`。本地的 `chat.history` 只返回 `owner='local'` 的行。
- 本地侧边栏中 `owner='remote'` 的占位行不参与排序和列表展示，避免和远程历史流重复。

推迟到 SSH 优化时再做：

- 远程 Chat 的导航字段同步到本地镜像，侧边栏统一只查询本地 `chats`。
- 主机离线时显示远程 Chat。
- 远程 Chat 的重命名、归档等操作改为走统一的 `chat.*` RPC。
- 远程 Terminal Chat（现在 agent Terminal 本来就只支持本地 worktree）。

## 11. Desktop app 层和 runtimeclient

### 11.1 `apps/desktop/internal/app`

| v1 | v2 |
| --- | --- |
| `worktree_restorer.go`：`WorktreeRestorer`、`WorktreeRestoreAPI` | `chat_restorer.go`：`ChatRestorer`、`ChatRestoreAPI`，按 Chat 恢复 view |
| `project_navigation.go`：`BeginWorktreeRestore`、`IsWorktreeGeneration`、`CommitWorktreeRestore`；导航状态中选中的是 worktree | `BeginChatRestore`、`IsRestoreGeneration`、`CommitChatRestore`；选中的是 Chat |
| `worktree_open.go`：`PrepareWorktreeForWindowOpen` | `chat_view_open.go`：`PrepareChatViewForWindowOpen` |
| `worktree_provider_state.go`：`WorktreeProviderState`（实际上按 host 合并请求） | `host_provider_state.go`：`HostProviderState` |
| `notification_chat.go`、`notification_terminal.go`：`InvalidateWorktree` | 不再需要按 worktree 失效，改为 `InvalidateChat` 或删除 |
| `project_activation.go`：`AfterWorktreeRemoval`、`RecoverMissingWorktree` | 名字保留，行为按 8.4 调整 |
| `ssh_worktree_state.go` | 保留：它记录的是 worktree 所在主机的连接状态 |

### 11.2 `apps/desktop/internal/runtimeclient`

| v1 | v2 |
| --- | --- |
| `sessions.go`：`GetWorktreeSession`、`UpdateWorktreeSession`、`GetWorktreeTabs`、`ActivateWorktreeView` | `chat_views.go`：`GetChatView`、`UpdateChatView`、`GetChatViewTabs`、`OpenChat` |
| `chat.go`：`ReadWorktreeChat`、`MoveEmptyChat`、`AgentSnapshot`、`AgentHistory` | `ReadChat`、`MoveDraftChat`、`ChatNavigationSnapshot`、`ChatHistory` |
| `worktree_update.go`、`scripts.go` 中的 `StopWorktreeScriptRuns` | 保留 |

## 12. 命名规范与重命名清单

### 12.1 规则

1. `Worktree` 只用来表示**目录资源**：worktree 本身的身份、路径、分支、HEAD、显示名和可用状态；新建、删除、分离、更新、同步；以及按目录进行的文件、Git、命令、Web 服务、资源占用、host 绑定和 SSH 连接状态。
2. Tabs、布局、右侧栏和 Browser 状态属于 **ChatView**，简称 **View**；单个 Tab 是 **ViewTab**。
3. 列表、历史、选中、恢复和打开属于 **Chat**。
4. 导航相关的 `Agent` 一律改为 `Chat`。`Agent` 只用来表示 Provider 的子 agent（`chat_agents`、`chat_provider_agents`）和 Terminal 中运行的 agent 进程（hook、恢复）。
5. 文件名跟随它的主要类型或概念，并用前缀表示所属领域，例如 `chat_view_*.go`、`worktree_*.go`。
6. 只改名不改行为的部分放在**单独的 commit** 里（第 14 节第 0 步），方便审阅。

### 12.2 文件改名

| 现在 | v2 | 说明 |
| --- | --- | --- |
| `internal/contracts/worktree.go` | `internal/contracts/chat_view.go` | 里面全部是 Tab 和 view 类型；`Worktree` 类型本来就在 `projects.go` |
| `internal/contracts/worktree_layout.go` | `internal/contracts/chat_view_layout.go` | |
| `internal/contracts/worktree_schema.go` | `internal/contracts/chat_view_schema.go` | |
| `internal/contracts/worktree_tab_schema.go` | `internal/contracts/view_tab_schema.go` | |
| `internal/contracts/session_rpc.go` | `internal/contracts/chat_view_rpc.go` | |
| `internal/contracts/agent_navigation.go` | `internal/contracts/chat_navigation.go` | |
| `internal/core/worktree.go` | `internal/core/chat_view.go` | |
| `internal/core/worktree_layout.go` | `internal/core/chat_view_layout.go` | |
| `internal/core/worktree_resources.go` | `internal/core/chat_view_normalize.go` | 里面只有 `NormalizeWorktreeSession` |
| `internal/core/worktree_test.go` | `internal/core/chat_view_test.go` | |
| `apps/desktop/internal/runtime/session_store.go` | `chat_view_store.go` | |
| `apps/desktop/internal/runtime/session_service.go` | `chat_view_service.go` | |
| `apps/desktop/internal/runtime/agent_navigation.go` | `chat_navigation.go` | |
| `apps/desktop/internal/runtime/agent_history.go` | `chat_history.go` | |
| `apps/desktop/internal/runtime/remote_agent_navigation.go` | `remote_chat_navigation.go` | |
| `apps/desktop/internal/runtime/remote_worktree_sidebar.go` | `remote_worktree_relay.go` | 处理的是经过 Relay 的 worktree 新建和分离，与侧边栏无关 |
| `apps/desktop/internal/runtimeclient/sessions.go` | `chat_views.go` | |
| `apps/desktop/internal/app/worktree_restorer.go` | `chat_restorer.go` | |
| `apps/desktop/internal/app/worktree_open.go` | `chat_view_open.go` | |
| `apps/desktop/internal/app/worktree_provider_state.go` | `host_provider_state.go` | |
| `apps/desktop/internal/ui/worktree_sidebar.go` | `navigation_sidebar.go` | `WorktreeSidebar` 实际上是左侧导航栏的外壳 |
| `apps/desktop/cmd/workbench/worktree_session.go` | `chat_view_writes.go` | |
| `apps/desktop/cmd/workbench/worktree_toolbar.go` | `chat_toolbar.go` | |
| `apps/desktop/cmd/workbench/worktree_recovery.go` | `runtime_recovery.go` | |
| `apps/desktop/cmd/workbench/sidebar_terminals.go` | `chat_terminal_overlay.go` | |
| `apps/desktop/cmd/workbench/sidebar_worktree_actions.go` | `worktree_actions.go` | |
| `apps/desktop/cmd/workbench/sidebar_worktree_create.go`（以及 `_test.go`） | `worktree_create.go`（以及 `_test.go`） | |

以下文件**保留原名**，它们确实是目录资源：

- contracts：`worktree_create.go`、`worktree_update.go`。
- core：`chat_inline.go` 中的 `ChatDraftWorktreeBound`。
- runtime：`worktree_create.go`、`worktree_execution.go`、`worktree_removal_inspection.go`、`worktree_remove.go`、`worktree_resources.go`、`worktree_update_service.go`、`remote_worktree_update.go`、`sqlite_worktree_sync.go`。
- runtimeclient：`worktree_update.go`。
- app：`ssh_worktree_state.go`。
- workbench：`worktree_missing.go`、`worktree_title.go`（标题栏上的 worktree 选择器）。

### 12.3 类型和函数改名

**contracts**

| 现在 | v2 |
| --- | --- |
| `WorktreeSession` | `ChatView` |
| `WorktreeTab`、`WorktreeTabBase`、`worktreeTab()` | `ViewTab`、`ViewTabBase`、`viewTab()` |
| `WorktreeTabGroup`、`WorktreeTabGroupLayoutNode` | `ViewTabGroup`、`ViewTabGroupLayoutNode` |
| `WorktreeSidebarState`、`WorktreeSourceControlState`、`WorktreeBrowserState` | `ViewSidebarState`、`ViewSourceControlState`、`ViewBrowserState` |
| `ParseWorktreeSession`、`parseWorktreeLayout`、`parseWorktreeSidebar`、`NormalizeWorktreeSidebar` | `ParseChatView`、`parseViewLayout`、`parseViewSidebar`、`NormalizeViewSidebar` |
| `ParseWorktreeTab`、`parseWorktreeBrowser` | `ParseViewTab`、`parseViewBrowser` |
| `ValidateWorktreeLayout`、`SupportsWorktreeSidebar` | `ValidateViewLayout`、`SupportsViewSidebar` |
| `WorktreeSessionGetInput`、`…GetAllInput`、`…UpdateInput` 及其 `Parse*` | `ChatViewGetInput`、`ChatViewGetAllInput`、`ChatViewUpdateInput` |
| `WorktreeTerminalViewInput` | `TerminalChatCreateInput` |
| `WorktreeViewActivateInput` | `ChatOpenInput` |
| `WorktreeSimulatorDeviceInput` | `ChatViewSimulatorDeviceInput` |
| `WorktreeAgentSummary` | `ChatSummary` |
| `AgentNavigation*`、`AgentHistory*` | `ChatNavigation*`、`ChatHistory*` |
| `WorktreeDirtyDraftRef` | `FileDraftRef` |
| `TerminalViewID`、`TerminalViewTab`、`terminalViewPrefix` | 删除 |

保留：`Worktree`、`ProjectWithWorktrees`、`ParseWorktree`、`WorktreeCreate*`、`WorktreeReference*`、`WorktreeRemove*`、`WorktreePreservedBranch`、`WorktreeUpdateInput`、`WorktreeWebServer*`、`WorktreeResourceSummary`、`parseWorktreeSidebarResponse`（改为 `parseWorktreeRelayResponse`）。

**core**

`internal/core/chat_view*.go` 中所有对 view 进行操作的函数，前缀从 `Worktree` 改为 `View`。例如：

- `CreateWorktreeSession` 和 `CreateWorktreeView` 合并为 `NewChatView`。
- `InsertWorktreeTab`、`InsertWorktreeSidebarTab`、`InsertWorktreePreviewTab`、`PinWorktreeTab`、`MoveWorktreeTab`、`ActivateWorktreeTab`、`RemoveWorktreeTabFromSession`、`ReorderWorktreeGroupTabs`、`ReorderWorktreeSidebarTabs`、`RevealWorktreeSidebarTab`、`OpenWorktreeSidebarTool`、`CloseWorktreeSidebarTool`、`SetWorktreeSplitRatio`、`CanPlaceWorktreeTabInSidebar`、`CanPreviewWorktreeTab`、`CollectWorktreeTabGroupIDs`、`WorktreeLayoutDepth`、`WorktreeTabMoveTarget`、`WorktreeRootGroupID`、`NormalizeWorktreeSession`，以及内部函数 `cloneWorktree`、`finishWorktree`、`normalizeWorktreeSidebar`、`replaceWorktreeLeaf`、`removeWorktreeLeaf`、`collapseWorktreeGroup`、`worktreeTime`，一律把 `Worktree` 换成 `View`（`RemoveWorktreeTabFromSession` 改为 `RemoveViewTab`）。

**runtime**

| 现在 | v2 |
| --- | --- |
| `SessionSnapshotStore`、`NewOwnedSessionSnapshotStore` | `ChatViewStore`、`NewOwnedChatViewStore` |
| `WorktreeSessionReconciler`、`ReconcileWorktree`、`PersistWorktree` | `ChatViewReconciler`、`ReconcileChatView`、`PersistChatView` |
| `ChatViewStore` 上的 `GetWorktree`、`ListWorktrees`、`UpdateWorktree`、`AdoptPersistedWorktree`、`OnWorktreeChanged`、`ForgetWorktrees`、`loadWorktreeLocked`、`getWorktreeLocked`、`worktreeFileWrite` | `GetView`、`ListViews`、`UpdateView`、`AdoptPersistedView`、`OnViewChanged`、`CloseWorktreeViews`（8.4）、`loadViewLocked`、`getViewLocked`、`fileDraftWrite` |
| `ListWorktreeViews`、`ListAllWorktreeViews`、`scanWorktreeViewsLocked`、`SaveWorktreeViews`、`writeWorktreeSessionLocked`、`deleteWorktreeViewsLocked` | `ListChatViews`、`ListAllChatViews`、`scanChatViewsLocked`、`SaveChatViews`、`writeChatViewLocked`、`deleteChatViewsLocked` |
| `setActiveWorktreeViewLocked` | 删除 |
| `ListWorktreeFiles`、`writeWorktreeFileLocked` | `ListFileDrafts`、`writeFileDraftLocked` |
| `AgentNavigation`、`refreshWorktree`、`ForgetWorktree`、`forgetWorktreeAgents` | `ChatNavigation`、`refreshProject`；后两个删除（8.4） |
| `worktreeSidebarRelay`、`detachSidebarWorktree` | `worktreeRelay`、`detachRemoteWorktreeLocked` |
| `chatThreadWorktree`、`chatThreadWorktreeLocked` | `chatWorktree`、`chatWorktreeLocked`（从 `chats` 读取） |
| `terminalKey{worktree, tab, pane}` | `terminalKey{chat, tab, pane}` 和 `scriptKey{worktree, script}`（8.2） |

保留：`GetWorktree`（`SQLiteStorage` 上的）、`ResolveWorktreeBinding`、`UpdateWorktreeDisplayName`、`FindLocalWorktreeByPath`、`IsLocalWorktreeRemoved`（实现为 `IsLocalWorktreeDetached`）、`RestoreLocalWorktree`（实现为 `ReviveLocalWorktree`、`RetireLocalWorktree`）、`SyncLocalWorktrees`、`SyncWorktrees`、`FindWorktreeByPath`、`MirrorRemoteWorktree`、`DetachRemoteWorktree`、`RestoreRemoteWorktree`、`IsRemoteWorktreeDetached`（后三个随隐藏列表删除，只留 `RetireRemoteWorktree`）、`CreateWorktree`、`RemoveWorktree`、`InspectWorktreeRemoval`、`InspectWorktreeDetach`、`HandleWorktreeDetach`、`HandleWorktreeCreation`、`WorktreeResources`、`CloseWorktreeFiles`、`WorktreeUpdate*`、`RemoteWorktree*`、`WorktreeExecutionStorage`、`ResolveWorktreeHost`、`AssertLocalWorktree`、`AttachWorktreeResources`，以及 `source_control.go`、`web_servers.go`、`files_watch.go`、`chat_paths.go`、`chat_opencode_process.go`、`chat_provider_opencode.go`、`project_add.go` 中与目录相关的函数。

**workbench**（只列出改名的；其余带 `worktree` 的函数都是目录操作，保留）

| 现在 | v2 |
| --- | --- |
| `worktreeWrite`、`worktreePublication`、`recordWorktreePublication`、`worktreeSessionAfterRead`、`reconcileWorktreeSession`、`enqueueWorktreeOperation`、`enqueueWorktreeViewNavigation`、`worktreeWritePending`、`flushWorktreeWrites`、`takeWorktreeWrite`、`runWorktreeWrite`、`finishWorktreeWrite`、`publishWorktreeSession`、`changeWorktreeSession`、`persistWorktreeChange`、`reportWorktreeError` | `viewWrite`、`viewPublication`、`recordViewPublication`、`chatViewAfterRead`、`reconcileChatView`、`enqueueChatViewOperation`、`enqueueChatNavigation`、`viewWritePending`、`flushViewWrites`、`takeViewWrite`、`runViewWrite`、`finishViewWrite`、`publishChatView`、`changeChatView`、`persistChatViewChange`、`reportViewError` |
| `main.go`：`worktreeBusy` | 拆成 `viewBusy`（view 正在写入）和 `worktreeBusy`（目录正在新建、删除或更新） |
| `main.go`：`beginWorktreeNavigation`、`newWorktreeNavigationIntent`、`clearDeferredWorktreeNavigation`、`completeWorktreeSelection`、`worktreeContent`、`mainWorktreeActiveTab`、`worktreeOwningChatTab`、`reorderMainWorktreeTabs`、`worktreeMainTabs`、`worktreeResourceTab`、`nonWorktreeWorkPending` | `beginChatNavigation`、`newChatNavigationIntent`、`clearDeferredChatNavigation`、`completeChatSelection`、`chatViewContent`、`mainViewActiveTab`、`viewOwningChatTab`、`reorderMainViewTabs`、`viewMainTabs`、`viewResourceTab`、`nonViewWorkPending` |
| `chat.go`：`chatWorktreeState`、`worktreeHasTab`、`worktreeTabTarget`、`presentedWorktreeSession`、`inspectWorktreeChatClose`、`removeWorktreeTab` | `chatViewState`、`viewHasTab`、`viewTabTarget`、`presentedChatView`、`inspectChatClose`、`removeViewTab` |
| `notifications.go`：`openChatInCurrentWorktree`、`openChatInWorktree`、`chatWorktreeMatches`、`worktreeChatOpener`、`openWorktreeChatTab` | `openChat`、`chatOpener`、`openChatTab`；`chatWorktreeMatches` 删除 |
| `right_sidebar.go`：`openWorktreeTool`、`setWorktreeSidebarVisibility` | `openViewTool`、`setViewSidebarVisibility` |
| `tab_switcher.go`：`worktreeSwitchableTabs` | `viewSwitchableTabs` |
| `file_autosave.go`：`selectWorktreeTab`、`keepCurrentSidebarWorktree` | `selectViewTab`、`keepCurrentChat`（`selectWorktree` 和 `loadSelectedWorktree` 在实现时根据具体逻辑命名） |
| `file_drafts.go`：`flushWorktreeFileDrafts` | `flushFileDrafts` |
| `browser_annotation.go`：`worktreeViewChat` | `viewChat` |
| `worktree_recovery.go`：`recoverWorktreeRuntime`、`applyRecoveredWorktree` | `recoverRuntime`、`applyRecoveredChatView` |
| `sidebar_worktree_actions.go`：`releaseRemovedWorktreeViews` | `closeRemovedWorktreeResources` |
| `sidebar_chats.go`：`forgetSidebarWorktreeAgents` | 删除 |
| `d.data.Session` | `d.data.View` |

**ui**：`WorktreeSidebarOptions`、`WorktreeSidebar` 改为 `NavigationSidebarOptions`、`NavigationSidebar`。

### 12.4 RPC 方法、事件和错误码

| 现在 | v2 |
| --- | --- |
| `worktreeSession.get` | `chatView.get` |
| `worktreeSession.update` | `chatView.update` |
| `worktreeSession.simulatorDevice` | `chatView.simulatorDevice` |
| `worktreeSession.activate` | `chat.open` |
| `worktreeSession.openTerminal` | `chat.createTerminal` |
| `worktreeSession.agentSnapshot` | `chat.navigationSnapshot` |
| `worktreeSession.agentHistory` | `chat.history` |
| `worktreeSession.updateFileDraft` | `fileDraft.update` |
| `worktreeSession.listDirtyDrafts` | `fileDraft.listDirty` |
| `chat.tab.moveEmpty` | `chat.moveDraft` |
| 无 | `chat.rename` |
| 事件 `agent.navigation.changed` | `chat.navigation.changed` |
| Relay 能力 `agent-navigation` | `chat-navigation` |
| 错误码 `WORKTREE_VIEW_NOT_FOUND` | `CHAT_VIEW_NOT_FOUND` |
| 错误码 `WORKTREE_TAB_ALREADY_EXISTS` | `VIEW_TAB_ALREADY_EXISTS` |

保留：`worktree.create`、`worktree.createOptions`、`worktree.references.search`、`worktree.remove`、`worktree.remove.inspect`、`worktree.detach`、`worktree.detach.inspect`、`worktree.update`、`worktree.webServers`、`ssh.worktree.status`，以及 `WORKTREE_NOT_FOUND`、`WORKTREE_NOT_AVAILABLE`、`WORKTREE_HOST_MISMATCH`、`WORKTREE_HOST_UNRESOLVED`、`WORKTREE_REMOVE_BLOCKED`、`WORKTREE_REMOVE_FAILED`、`WORKTREE_CREATE_FAILED`、`WORKTREE_BASE_REQUIRED`、`WORKTREE_PATH_UNAVAILABLE`、`WORKTREE_BRANCH_EXISTS`。

### 12.5 i18n 文案键

文案键分布在 `apps/desktop/internal/i18n/catalogs/` 下的 5 个语言文件中，`messages_gen.go` 通过 `go generate` 生成，`user_error.go` 中按错误映射到文案键。

| 现在 | v2 |
| --- | --- |
| `worktree.*`（标签页、分栏、右侧栏、保存、未保存提示、空状态、加载状态等 38 个） | `view.*` |
| `worktree.missingTerminalsClosed` | 保留（目录丢失） |
| `worktreeErrors.terminal*`（13 个） | `terminalErrors.*` |
| `worktreeErrors.provider*`（3 个） | `providerErrors.*` |
| `worktreeErrors.diskFull`、`fileMissing`、`permissionDenied` | `fileErrors.*` |
| `worktreeErrors.generic` | `errors.generic` |
| `worktreeErrors.worktreeUnavailable` | `worktreeErrors.unavailable` |
| `shortcuts.commands.worktree_index`、`worktree_new`、`worktree_next`、`worktree_previous` | 删除（已确认代码中没有使用） |

保留：`chat.chooseWorktree`、`chat.noWorktrees`、`chat.searchWorktrees`、`chat.worktreeMoveBlocked`、`chat.worktreeRemoved*`、`navigation.*Worktree*`、`projectSettings.*orktree*`、`worktreeCreate.*`、`quickSearch.noMainWorktree`、`scripts.*Worktree`、`sourceControl.historyWorktreeChanges`、`terminal.switchWorktree`、`github.worktree`、`notifications.agent.worktree`，这些都是目录相关的文案。

文案的**内容**不随键名改变，只修改提到"Worktree"但实际含义是 Chat 或 view 的文案（实施时逐条检查 5 种语言）。

### 12.6 存储中的 JSON 字段名

v2 迁移时会重写所有 view 快照和 application session 快照，所以字段名可以一起改：view 快照中的 `worktreeId`、`viewId` 改为 `chatId`；Tab 中的 `worktreeId` 删除；application session 的变更见 5.3。

### 12.7 文档

需要更新的文档：

- `AGENTS.md`：Lifecycle Invariants（Chat 的 view、Terminal、命令、草稿）、Structure 和 Entry Points 中的文件名。
- `docs/product-model.md`、`docs/persistence-model.md`：这两份目前是 Electron 时期的历史文档，改写成 v2 的模型。
- `docs/performance-optimization.md`、`docs/codex-chat-compatibility.md`、`apps/desktop/README.md`：修改其中对 `WorktreeSession` 等名字的引用。

### 12.8 第 0 步实施记录

第 0 步已完成：只改名，不改行为，不改任何持久化数据和 JSON 字段名。与上面清单不同的地方以本节为准：

| 项目 | 清单中的写法 | 实际采用 | 原因 |
| --- | --- | --- | --- |
| 导航和历史 RPC | `chat.navigationSnapshot`、`chat.history` | `chatNavigation.getSnapshot`、`chatNavigation.list` | Runtime 会把所有 `chat.` 前缀的方法先交给 Chat 服务处理（`cmd/runtime/requests.go`），`chat.history.*` 也已被占用。`.getSnapshot` 和 `.list` 后缀已经在 Relay 的只读方法列表中（`relayEphemeral`） |
| 历史类型 | `ChatHistory*` | `ChatListRead`、`ChatListCursor`、`ChatListResult`、`ChatListPageSize`、`MaxChatListLimit` | `ChatHistoryRead` 已经用于读取单个 Chat |
| runtime 文件 `agent_history.go` | `chat_history.go` | `chat_list.go` | 同上 |
| `worktreeSession.activate`、`worktreeSession.openTerminal` | `chat.open`、`chat.createTerminal` | `chatView.activate`、`chatView.openTerminal` | 第 0 步语义未变（仍然按 Worktree 激活 view），语义改变时再改名 |
| `WorktreeViewActivateInput` | `ChatOpenInput` | `ChatViewActivateInput` | 同上 |
| `WorktreeTerminalViewInput` | `TerminalChatCreateInput` | `TerminalChatCreateInput` | 一致 |
| `CreateWorktreeSession`、`CreateWorktreeView` | 合并为 `NewChatView` | `CreateBlankChatView`、`CreateChatView` | 合并属于行为变更，留到第 4 步 |
| `ui/worktree_sidebar.go` | 改名为 `navigation_sidebar.go` | 删除 | `WorktreeSidebar` 没有任何调用方 |
| workbench `chatWorktreeState` | `chatViewState` | `chatAreaState` | 它保存的是 Chat 区域的界面状态，不是 view |
| workbench `inspectWorktreeChatClose` | `inspectChatClose` | `inspectViewChatClose` | `inspectChatClose` 已存在 |
| i18n `worktreeErrors.*` | 按类别拆分 | `terminalErrors.<名称>`（去掉 `terminal` 前缀，如 `terminalErrors.startFailed`）、`providerErrors.disabled/missing/unavailable`、`fileErrors.diskFull/missing/permissionDenied`、`errors.generic`、`worktreeErrors.unavailable` | |
| 测试辅助函数 `SaveWorktreeSessions`、`ListWorktreeSessions` | 未列出 | `SaveChatViewSnapshots`、`ListChatViewSnapshots` | 避免和 `SaveChatViews`、`ListChatViews` 重名 |
| 其他 | | `SelectedWorktreeSessionID` → `SelectedChatViewID`，`WorktreeSessions` → `ChatViews`，`SourceWorktreeSession`/`TargetWorktreeSession` → `SourceView`/`TargetView`（JSON 标签不变），`closeMissingWorktreeSession` → `closeMissingWorktreeViews`，`releaseRemovedWorktreeViews` → `releaseRemovedChatViews`，`worktreeViewNavigations` → `chatViewNavigations`，`loadSidebarAgentSnapshot` → `loadSidebarChatSnapshot` | |

留到语义改变时再改名的项目：`worktreeBusy` 的拆分、`ChatViewStore` 上按 Worktree 寻址的方法（`GetWorktree`、`ForgetWorktrees` 等）、`ReconcileWorktree`/`PersistWorktree`、`app` 层的 `WorktreeRestorer` 和导航状态、`sidebar_terminals.go`、通知中的 `openChatInWorktree` 等、`terminalKey`，以及所有 JSON 字段名（`worktreeSession`、`sourceWorktreeSession` 等）。

## 13. 数据迁移（v1 → v2）

### 13.1 迁移框架

- 新增有序的迁移列表，`user_version` 表示已执行到哪一步。打开数据库时：版本低于当前版本就依次执行迁移；版本等于当前版本就直接打开；版本高于当前版本就返回 `ErrStorageVersion`。
- 迁移前用 `VACUUM INTO` 生成 `hearth.v1.backup.sqlite`，备份失败就不迁移。
- 整个迁移在一个事务内执行，期间关闭外键检查，提交前执行 `PRAGMA foreign_key_check` 和 `PRAGMA integrity_check`，有任何问题就回滚。
- 提交后把 `user_version` 设为 2。备份文件保留，也是降级回旧版本的唯一途径。
- 本地 Runtime 和远程 Relay 共用这套迁移代码。

### 13.2 迁移步骤

1. **worktrees**：重建表，让 `availability` 允许 `detached`。`availability='removed'` 且在 `removed_local_worktrees` 或 `detached_remote_worktrees` 中有对应路径的记录，改为 `detached`（同一路径已有未删除的记录时不改；同一路径有多条时只改最后一条）。然后删除这两张表。
2. **provider Chat**：对每个编辑版本的根线程（`branch.rootThreadId` 为空或等于自身，并且不是侧聊）插入一行 `chats`：
   - `id` = 根线程 ID；`project_id` 通过 worktrees 关联得到；`worktree_id` 取自原 `chat_threads.worktree_id`。
   - `title`、`title_source`、`provider_instance_id`、`model_id` 从当前展示的版本线程读取。
   - `sort_at`、`response_at`、`working`、`attention`、`starting` 从 `chat_navigation` 复制。
   - 有 `archivedAt` 就是 `state='archived'`，否则是 `state='active'`；`active_thread_id` 取 `branch.active` 为真的线程。
3. **chat_threads**：重建表，给每个线程填入 `chat_id`：根线程等于自身，编辑版本分支等于根线程，侧聊等于父线程所属的 Chat。从 snapshot 中删除已移到 `chats` 的字段（5.5）。`revision` 取该线程在 `chat_events` 中的最大序号；`chat_revision` 取 `chat_events` 分配过的最大序号（含已删除线程的），然后删除 `chat_events`。
4. **远程 Chat**：本地没有线程、只有 view 的远程 Chat，按 10.2 生成 `owner='remote'` 的占位行：包含 ID、Project、worktree，标题取 view 中 Chat Tab 的标题，`sort_at` 取 view 的 `updatedAt`。不从远程主机读取任何数据。
5. **草稿 Chat**：`chat_landing` 中的线程改为 `state='draft'`。同一 Project 有多个时，保留最近使用的一个；其余没有消息的删除，有内容的改为 `active`。
6. **terminal Chat**：每个 `view_id LIKE 'terminal:%'` 的 `worktree_views` 行插入一行 `chats`：
   - `id` = Terminal Tab ID，`kind='terminal'`。
   - 标题优先取 `TerminalTab.CustomTitle`（此时 `title_source='manual'`），其次取 `terminal_agent_recovery.metadata_json.title`。
   - `sort_at` 取 `terminal_agent_recovery.updated_at`，没有则取 Tab 的 `CreatedAt`。
7. **chat_views**：每个 `worktree_views` 行写入 `chat_views`：
   - 以 thread ID 为 view ID 的，归到该线程所属的 Chat。
   - 以 `terminal:<tab>` 为 view ID 的，归到第 6 步创建的 terminal Chat。
   - 以 Worktree ID 为 view ID 的空白 view，归到这个 Project 的草稿 Chat；没有就新建。同一 Project 有多个空白 view 时，保留最近使用的那个。
   - 快照中的字段按 12.6 改名。`worktree_view_threads` 按同样方式写入 `chat_view_threads`。
8. **文件草稿**（不做，见 15.1）：`worktree_file_tabs` 中 `DirtyDraftContent` 不为空的行：
   - 有 `ExternalPath` 的写入 `external_file_drafts`；同一路径有多份草稿时，按 13.3 处理。
   - 其余的写入 `file_drafts(worktree_id, RelativePath)`。
   - 所有行的 `ViewMode` 写回引用这个 Tab 的各个 view 快照。
9. **terminal_sessions**：`terminal_agent_recovery` 的每一行，通过 `(worktree_id, tab_id)` 找到拥有这个 Tab 的 view 所属的 Chat。找不到所属 Chat 的记录（Tab 已关闭的残留数据）不迁移。
10. **application_session**：`currentWorktreeId` 转换为这个 Worktree 当时激活的 view（`worktree_active_views`）所属的 Chat ID，并按 5.3 修改其他字段。
11. **导航版本**：按 Project 汇总写入 `project_navigation_versions`。
12. 删除 5.4 列出的表、触发器和索引。
13. **Codex 工具行**：`chat_activities` 和 `chat_side_versions` 中的 Codex 命令和 MCP/动态工具行，删除已在 `tool.actions`、`tool.results` 中的原始副本（命令步骤只在两边数量相同时删除）。改写期间删掉 `chat_activities_side_UPDATE` 触发器，避免把含义不变的改写记成侧聊版本；打开数据库时会重新安装它。

### 13.3 冲突和数据丢失策略

- 任何用户内容（消息、未保存草稿、有消息的 Chat）**都不能静默丢弃**。
- 同一个外部文件有多份草稿时，保留最新的一份；其余写入 `external_file_drafts`，路径为 `<原路径>.hearth-conflict-<n>`，打开对应文件时提示用户处理。
- 迁移结束时输出一份统计（各类记录的迁移数量、合并数量、丢弃数量），写入 Runtime 日志。

## 14. 产品默认行为

| 问题 | 默认行为 |
| --- | --- |
| 新建 Chat 页面 | 全局一个草稿 Chat，复用 composer 中已有的 Project 和 Worktree 选择器（6.3） |
| Chat 能否更换 worktree | 只有草稿可以（6.4）；发送第一条消息后固定 |
| 切换草稿的 worktree | 关闭文件和 Diff Tab（先确认未保存内容），Terminal 保留并提示，浏览器和模拟器不变 |
| worktree 删除后 | Chat 保留在列表中，标记为目录不可用；可以查看历史，不能执行 |
| worktree 分离或目录丢失 | Chat 标记为不可用；恢复后重新可用 |
| 回到 Project | 打开上次打开的 Chat，没有就打开草稿并选中这个 Project |
| provider Chat view 中运行的 agent | 不在列表中单独显示，也不影响所属 Chat 的排序 |
| 外部文件 | 同一个绝对路径只有一份草稿 |
| 远程 Chat | 保持现有行为（10.2），后续 SSH 优化时再统一 |

## 15. 实施顺序

在一个功能分支上进行，不写兼容层。每个 commit 都要通过 `go build ./...`，整个功能完成后一次合并。

实际采用的分块顺序见 15.1，下面是最初的计划。

0. **只改名，不改行为**：完成 12.2 到 12.5 中所有"现在可以直接改"的项目，包括 view 类型、core 函数、文件名、workbench 函数、i18n 键和 RPC 方法名。不涉及 schema 和行为，单独一个或几个 commit，跑完整的测试。
1. **迁移框架和 v2 schema**，加上迁移测试。
2. **存储层**：`chats`、`chat_views`、`terminal_sessions`、`file_drafts` 的读写，以及 DTO 组装。
3. **contracts**：第 7 节中改变结构的部分。
4. **Runtime 服务**：导航、历史、view、hook 写入、重命名、`moveDraft`、worktree 的删除和分离、历史导入。
5. **Relay 和远程 Chat 的最小适配**：协议 v2、远程迁移、本地占位行，远程侧边栏改用新 DTO（10.2）。
6. **Desktop app 层和界面**：侧边栏、导航、恢复、Terminal 实时覆盖、文件草稿、通知。
7. **清理**：删除旧代码和过时的测试，更新第 12.7 节列出的文档。

### 15.1 分块实施

| 块 | 内容 | 开发时的迁移版本 | 状态 |
| --- | --- | --- | --- |
| 0 | 只改名（12.8） | 无 | 完成 |
| 框架 | 按版本依次迁移、备份、失败回滚（13.1） | 无 | 完成 |
| 1 | `chats` 成为导航主体：provider Chat 和 terminal Chat 都是它的行；`chat_threads.chat_id`；按 Project 分页；terminal Chat 由非回放的 hook 事件更新排序 | 2 | 完成 |
| 2a | `chat_views` 和 `chat_view_threads` 取代 `worktree_views`、`worktree_view_threads`；view 通过 `chat_id` 属于 Chat；`opened_at` 取代 `worktree_active_views` | 3 | 完成 |
| 2b | 全局草稿 Chat（`chat_draft` 取代 `chat_landing`），移动草稿时带走页面上的 Terminal、浏览器、模拟器和右侧栏布局，关闭文件和 Diff Tab | 4 | 完成 |
| 2c | 跟着草稿移到别的 worktree 的 Terminal：记录自己的 worktree，显示提示 | 无 | 完成 |
| 3 | 文件草稿按路径保存（`file_drafts`、`external_file_drafts`） | 无 | 不做（见下） |
| 4 | Runtime 只用 Tab 和 pane 找 Terminal，不再带 worktree（见下） | 无 | 完成 |
| 5 | 目录丢失时 Chat 只读打开；删除 worktree 后保留 Chat 已有实现，补测试（见下） | 无 | 完成 |
| 6 | 草稿跨主机移动时保留内容；协议 v2、占位行、`detached` 不做（见下） | 无 | 完成 |
| 7 | 删除 `chat_threads.worktree_id`，线程的 worktree 只记在 Chat 上；更新文档（见下） | 5 | 完成 |

开发时每块有自己的迁移版本，完成后合并为一个版本 2：`migrateChatOwnership`（`sqlite_chat_ownership.go`）从 v1 一步建成最终的 schema。下文的"迁移版本 N"指开发时的编号。合并后新建的数据库与原来依次升到 v5 的结构相同；用正式版（v1）数据库的副本分别按旧的四步和合并后的一步升级，各表内容一致（`chat_views.opened_at` 取升级时的时间，除外）。已经升到 3～5 的开发数据库结构与合并后的 v2 相同，手动把 `user_version` 改为 2 即可继续使用。

第 1 块的实现：

- 迁移版本 2（`sqlite_chats_schema.go`）：创建 `chats`；给 `chat_threads` 加 `chat_id`，按"已存在的父线程、编辑版本根线程"一路向上找到所属 Chat；导航字段从 `chat_navigation` 复制；`view_id` 为 `terminal:<tab>` 的 view 生成 terminal Chat，标题取 `CustomTitle`，排序取 `terminal_agent_recovery.updated_at`；删除 `chat_navigation`、`chat_navigation_schema`、`chat_navigation_versions` 和它们的触发器、索引。
- `chats` 暂时只有当前用到的列。`owner`、`provider_instance_id`、`model_id`、`opened_at` 和草稿唯一索引在用到它们的块中加入。provider Chat 的标题、模型仍以线程为准。
- 新线程统一通过 `insertChatThreadLocked` 写入，由它确定 `chat_id`；Chat 自己的线程被删除时，触发器删除这一行 `chats`。删除 Chat 时，被解除父关系的 Agent 线程先成为独立的 Chat（`rehomeChatThreadsLocked`），根线程最后删除。
- 修复了一个旧问题：Chat 切换到编辑后的版本时，原来的历史查询会把它漏掉（根线程不再是当前版本，新版本又有父线程）。
- terminal Chat 在 `OpenTerminalView` 创建 agent Terminal 会话时写入，在它自己的 view 被删除时删除；启动时清理没有 view 的残留行。hook 收到非回放的提交事件时更新 `sort_at`，收到完成事件时更新 `response_at`，然后发送导航事件。
- `ChatListRead` 按 `ProjectID` 读取本地 Chat，按 `WorktreeID` 读取 SSH 主机上的 Chat；游标改为 `(sortAt, chatId)`。`ChatSummary` 增加 `ChatID`、`ProjectID`，terminal 行的键改为 `terminal:<tab>`。
- 桌面侧边栏：本地 Project 只读一个历史流，SSH Worktree 仍各自一个流。terminal 行来自历史，桌面有实时 Terminal 时覆盖它的活动状态和标题；provider Chat view 中运行 agent 的 Terminal 不再单独列出。

第 2a 块的实现：

- 迁移版本 3（`sqlite_chat_views.go`）：`worktree_views`、`worktree_view_threads` 改为 `chat_views`、`chat_view_threads`。每个 view 的 `chat_id` 取它打开的线程所属的 Chat，agent Terminal 会话的 view 取它的 terminal Chat。删除 Chat 时它的 view 跟着删除；Agent 线程独立成 Chat 时，它的 view 跟着转过去。
- `chat_id` 暂时可以为空：worktree 的新建页面和远程 Chat 的 view 在本地没有 Chat。2b 把新建页面改成草稿 Chat 后，只剩远程 Chat 的 view，它们在第 6 块得到占位行。
- `worktree_active_views` 改为 `chat_views.opened_at`：每个 worktree 展示最近打开的 view，没有就展示新建页面。打开一个还没保存过的 view 时，它和打开时间一起写入。
- `chat_view_threads` 只按线程判断 view 是否引用了某个空 Chat，不再要求在同一个 worktree。

第 2b、2c 块的实现：

- 迁移版本 4（`sqlite_chat_draft.go`）：`chat_landing` 改为单行的 `chat_draft`，保留最近使用、还没发送的那个新建页面；其余的成为普通的未发送 Chat，没有内容的按原规则清理。
- 新建页面仍是草稿所在 worktree 的空白 view（view ID 等于 worktree ID），没有像 6.3 写的那样改成草稿的 Chat ID。原因是桌面端的导航、新建页面状态和 Terminal 实时覆盖都按 worktree 寻址，改 ID 牵动面太大；全局只有一个草稿这一点已经由 `chat_draft` 保证。
- 某个 worktree 要显示新建页面而草稿在别处时，Runtime 返回 `CHAT_DRAFT_ELSEWHERE`（附带草稿的线程和 worktree），桌面端把草稿移过来。草稿所在或目标 worktree 已不可用、或在远程主机上时无法移动，Runtime 改为新建一个草稿，原来的成为普通的未发送 Chat。第 6 块之前的已知限制：在本地和远程 worktree 之间来回切换时，草稿里已输入的内容会留在原来那个未发送 Chat 里，列表中看不到。第 6 块已解决。
- 移动草稿（`MoveEmptyTab`，不带 Tab）时，Runtime 用原页面的 Terminal、浏览器和模拟器组成目标 worktree 的页面，删除原页面；文件和 Diff Tab 关闭，Project 命令的输出 Terminal 留在原 worktree。原页面上还有未保存修改的文件时拒绝移动（`CHAT_DRAFT_FILES_DIRTY`），不会丢失修改。
- 桌面端在移动前关闭当前页面的文件和 Diff Tab，有修改的文件逐个弹出保存或丢弃，取消则不移动（`leaveDraftPage`）。composer 的 worktree 选择器、Project 的"+"、侧边栏"新聊天"都走这个流程。
- `TerminalTab.WorktreeID` 记录 Terminal 运行的 worktree（与 view 不同时才有值）。Runtime 的 view 聚合、退役记录、关闭检查和"回到 Shell"都按它找 Terminal，所以移到别处的 Terminal 仍由它原来的 worktree 管理，不会被结束或丢失。桌面端在这类 Terminal 顶部显示"此终端不在与此聊天关联的工作空间内"，提供"关闭"和"打开新终端"。

第 3 块不做，原因：

- 目标"同一 worktree 里同一文件只有一份草稿"已经由现有模型满足：文件 Tab 的 ID 由 `(worktree, 相对路径)` 确定（`core.FileTabID`），`worktree_file_tabs` 按这个 ID 为每个文件保存一份共享状态和草稿，所有 view 都显示它。
- 外部文件在编辑器里只读，`UpdateFileDraft` 也拒绝外部文件，所以不会产生草稿，`external_file_drafts` 没有内容可存。
- 按 5.4 把 Tab 的显示方式写回各个 view，会让 Markdown 的预览和源码模式在各个 Chat 里各不相同，违反 AGENTS.md 的"一个文件在一个 worktree 里只有一个编辑器"。保留这条规则就需要一张共享表，与现在的 `worktree_file_tabs` 相同。
- 尝试过的实现（草稿按路径单独存表、显示方式写回 view）因此撤回。

第 4 块改为只调整 Terminal 的查找方式，原因：

- Terminal Tab 和 pane 的 ID 都是随机 UUID，全局唯一。主键里放 Chat 或 worktree 都是多余的。
- 恢复信息不能要求属于某个 Chat：新建页面（草稿）上的 Terminal 所在的 view 没有 `chat_id`。删除 Chat 时它的 Terminal 退役，`deleteTerminalRecovery` 已经清掉恢复记录，不需要外键级联。
- 将来窗口切分（第 18 节）后，Terminal 可能出现在任意一格，甚至在右侧栏里归窗口所有。它的身份不应该依赖 worktree、view 或 Chat 中的任何一个。Runtime 现在按 `terminalKey{worktree, tab, pane}` 定位 pane，第 2c 块因此要记录 Terminal 原来的 worktree；改为按 Tab 和 pane 定位后，这层绕路可以去掉。pane 的工作目录仍取 Terminal 运行的 worktree。

第 4 块的实现：

- `ChatViewStore.TerminalTab` 按 Tab ID 找到持有它的 view，不管它属于哪个 worktree；内存里没有时，通过 `TerminalViewWorktree` 在 `chat_views` 中查到所属 worktree 并加载。一个 Terminal 只属于一个 view（`TERMINAL_TAB_OWNED`），所以结果唯一。
- `terminalKey` 保留 worktree 字段，但它只表示 Terminal 运行在哪里，由 `terminalKeyLocked` 从 Tab 得出，不再取请求中展示它的 view 的 worktree。Tab 已不在任何 view 中时，取正在运行或正在结束的 pane 的位置。hooks、恢复信息、资源统计按运行位置工作，不需要改。
- Project 命令的输出 Terminal 仍按 worktree 和命令区分：它的 Tab ID 在同一个 Project 的每个 worktree 里相同。
- 退役记录（`RetiredTerminalTabs`）只按 Tab ID 记录，写回持有它的那个 view。普通 Terminal 的 Tab ID 都是随机 UUID，全局唯一。
- 去掉了第 2c 块按 worktree 跨 view 查找的代码：`terminalViewsLocked`、`ListTerminalHosts`、`TerminalHosts`，以及合并 view、列出 worktree 和"回到 Shell"中的跨 worktree 分支。每个 worktree 合并后的 view 恢复为只含它自己 view 中的 Tab。
- 桌面端不需要改：它记录 Terminal 状态时用的 worktree 已经是运行位置，与 Runtime 返回的一致；Project 命令的输出也需要 worktree 才能区分。

第 5 块的调整：

- 开工前核对发现，删除 worktree 后保留 Chat 早已实现：删除只把 worktree 标为 `removed`，Chat 仍在 Project 的列表里，以只读方式打开（`ChatExecutionWorktreeRemoved`）；删除前的检查和删除后结束 Terminal、删掉 view 也已具备。Chat 再打开时会新建 view，所以不保留旧 view。
- 缺的是本地 worktree 的目录被外部删除或移走（`unavailable`）的情况：Chat 打不开。现在它和已删除一样只读打开，标记为 `ChatExecutionWorktreeMissing`，提示"目录不存在"；正在运行的 Turn 不标记，以便仍能停止。SSH worktree 因主机离线而 `unavailable` 时不受影响。
- 桌面端刷新 Project（窗口获得焦点时）后，重新读取目录丢失或恢复的 worktree 中已打开的 Chat，使它变为只读或恢复可用。
- `detached` 状态只影响远程"从侧边栏移除"时的提示措辞，且要重建 `worktrees` 表，移到第 6 块，不做迁移 v5。
- `TestChatsOutliveTheirCheckout` 覆盖：删除和目录丢失后 Chat 仍在列表中并只读打开，目录恢复后可再运行。

第 6 块的调整：

- 草稿的页面不能跟过去时（目标或来源在另一台主机上，或来源 worktree 的目录已不可用），草稿单独移过去：保留已输入的内容和附件，模型改用为目标主机选定的模型；原来的页面保留它的 Terminal 等 Tab，不跟过去。草稿引用了原 worktree 的文件时不能移，原草稿成为未发送 Chat，目标得到新草稿。`TestDraftKeepsItsTextAcrossHosts` 覆盖。
- 不做协议版本升级：桌面端只使用和自己 BuildID 相同的 Relay，握手时检查 BuildID，两端代码总是同一版本。
- 不做占位行：`chat_views.chat_id` 可以为空，远程 Chat 的 view 不需要本地 `chats` 行。
- 主机的数据已被较新版本升级时，旧版桌面端不替换那里的服务，并提示更新本机的 Hearth（`REMOTE_SERVICE_NEWER`）。`TestRelayLeavesANewerServiceRunning` 覆盖。
- 不做远程 `detached` 状态：只影响"从侧边栏移除"后的提示措辞，代价是重建 `worktrees` 表。

第 7 块的实现：

- 迁移版本 5（合并后在 `sqlite_chat_ownership.go`）：重建 `chat_threads`，去掉 `worktree_id`，`chat_id` 改为 `NOT NULL`，快照中的 `worktreeId` 删除。重建前先取下引用这张表的索引和触发器，重建后恢复，Chat 的触发器按当前定义重建。实测本机的 dev（v4）和正式版（v1）数据库副本都能升级，外键和完整性检查通过。
- 线程的 worktree 由 `chats.worktree_id` 决定：读线程时用 `chatThreadJSON` 填入，按 worktree 过滤时用 `chatThreadInWorktree`，写入时用 `storedChatThread` 去掉快照里的 `worktreeId`。移动草稿时改 `chats` 的一行（`moveChatLocked`），Chat 的所有线程一起移动。
- 新 Chat 的 `chats` 行改由 `insertChatThreadLocked` 在插入根线程之前写入，取代触发器 `chats_thread_insert`；给已有 Chat 加线程时，要求它的 worktree 与 Chat 相同。
- 旧代码核对：旧表名只出现在迁移代码中，对第 1 版数据库 `chat_navigation_schema` 的检查用于识别旧库，都保留。桌面端和 contracts 中的"Landing"（新建页面）没有改名，它只是名称，改动面大，另做。
- `TestSQLiteUpgradeListsEveryChatInItsProject` 增加：升级后侧聊仍在它所属 Chat 的 worktree，新消息仍然让 Chat 排到前面（触发器已重建）。

### 15.2 与最初方案的差异

第 5～14 节是动工前的方案。下表列出最终没有做或做法不同的地方，原因见对应的块。

| 最初的方案 | 实际 | 见 |
| --- | --- | --- |
| `chats` 有 `owner`、`provider_instance_id`、`model_id`、`opened_at` 列，`title_source` 有 `native`、`agent` | 都没有加：远程 Chat 在本地没有行；Provider 和模型按线程保存；最近打开的是 view（`chat_views.opened_at`） | 第 2a、6 块，5.5 |
| 导航字段由写入路径同步，不用触发器（第 2 节目标 3、5.5） | provider Chat 的字段继续由触发器维护，与写入在同一事务 | 第 0 节第四版，6.1 |
| `terminal_sessions` 取代 `terminal_agent_recovery`，以 Chat 为主键的一部分 | 不建；Terminal 按 Tab 和 pane 查找 | 第 4 块 |
| `terminalKey{chat, tab, pane}`，另设 `scriptKey` | 键中的 worktree 表示 Terminal 运行的位置，由 Tab 得出；Project 命令输出仍按 worktree 区分 | 第 4 块 |
| `file_drafts`、`external_file_drafts`，退出检查查这两张表 | 不建；文件 Tab 和草稿仍按 `(worktree, 相对路径)` 存在 `worktree_file_tabs` | 第 3 块 |
| `project_navigation_versions` | 不需要 | 第 0 节第四版 |
| `worktrees.availability` 增加 `detached` | 做了，并取代两张隐藏列表；本地也用它，加回时恢复原身份 | 4.2 |
| 草稿的 view ID 等于它的 Chat ID；`chat.moveDraft` | 新建页面仍是 worktree 的空白 view（view ID 等于 worktree ID）；仍用 `chat.tab.moveEmpty` | 第 2b 块 |
| `ApplicationSession` 快照 v2（`currentChatId`） | 不做，仍记录当前 worktree | — |
| 第 7 节中改变结构的 contracts（删除 `FileTab.WorktreeID`、`FileDraftRef` 等） | 只做了改名（12.8），以及 `ChatSummary` 增加 `ChatID`、`ProjectID` | 第 0、1 块 |
| 删除 worktree 后保留 view（8.4） | 删除 view；Chat 保留并只读打开，再打开时新建 view | 第 5 块 |
| 远程协议 v2、本地占位行、旧版 Relay 的提示（10.1、10.2） | 不做 | 第 6 块 |
| 整个升级一个事务（13.1） | 每个版本一个事务，升级前备份 | 第 0 节第四版 |
| 迁移结束时输出统计（13.3） | 没有做 | — |
| 12.7 中 `docs/product-model.md`、`docs/persistence-model.md` 改写成新模型 | 没有改写。`persistence-model.md` 开头注明是 Electron 时期的历史文档；`product-model.md` 仍按 `Project → Workspace → Tabs` 描述，已过时 | — |
| 桌面端和 contracts 中的"Landing"（新建页面）改名 | 没有改，另做 | 第 7 块 |

## 16. 测试与验证

按 AGENTS.md 的要求，只保留能证明产品假设的测试，并优先扩展已有的测试文件。

| 场景 | 假设 | 位置 |
| --- | --- | --- |
| 用由真实 v1 数据库脱敏得到的样本执行迁移 | Chat 数量、顺序、标题、草稿 Chat、Terminal 恢复记录和未保存文件草稿都不丢失 | `sqlite_storage_test.go` |
| 迁移中途失败 | 数据库保持 v1 原样，并且有备份 | 同上 |
| 回放的 hook 提交事件 | 不改变 `sort_at`；新的提交事件会改变 | `agent_hooks_test.go` |
| 两个 Chat 引用同一个 worktree 并编辑同一个文件 | 只有一份草稿，保存后不会互相覆盖 | `chat_view_store` 的现有测试 |
| 退出前检查 | 任何 Chat 中的未保存草稿都会被列出 | 同上 |
| worktree 删除后在同一路径新建 | 得到新身份；旧草稿和旧 Chat 不会挂到新 checkout 上 | 现有的 worktree 测试 |
| 远程分离后重新添加 | 恢复原身份，Chat 重新可用 | 现有的 worktree sync 测试 |
| 移动草稿时目标 Project 已有有内容的草稿 | 拒绝移动，两份草稿都保留 | 现有的 chat service 测试 |
| 关闭 terminal Chat | 删除记录并结束进程，不留下点击后打不开的残留行 | `chat_view_store` 的现有测试 |
| 远程接管 | 本地行变为 `owner='remote'`，本地线程数据被删除；远程 Chat 在侧边栏只出现一次 | 现有的 remote execution 测试 |

第 0 步只改名，不新增测试；测试文件跟随改名，删除那些断言"每个 Worktree 只有一个激活 view"的测试。

验证命令：`go build ./...`、`go test -race ./...`、`golangci-lint run ./...`、`go generate ./apps/desktop/internal/i18n/...`。完成后检查 `grep -rn "WorktreeSession\|worktreeSession\|WorktreeTab\b"` 不再有结果。

手动验证（dev 包）。"未记录"表示可能做过，但没有留下结果，需要补做：

| 检查 | 结果 |
| --- | --- |
| 用 v1 数据目录的副本启动，检查迁移结果 | 已验证（2026-12-12）：dev 数据目录的 v1 备份升级到 v2，完整性和外键检查通过，侧聊和子 Agent 的表按第八版转换，dev 包正常启动 |
| terminal Chat 发送 prompt 后移到最前面；重启后顺序保持不变 | 未记录 |
| 重命名非当前 view 的 Terminal | 未记录 |
| 在新建 Chat 页面切换 Project 和 worktree | 未记录 |
| 删除 worktree 后，它的 Chat 仍在列表中 | 未记录（`TestChatsOutliveTheirCheckout` 覆盖 Runtime 部分） |
| 侧聊提问、子 Agent 结束后通知父 Chat 一次、展开子 Agent 的长工具输出 | 未记录（第八版的改动） |
| SSH 主机的远程迁移、远程 Chat 的发送和侧边栏显示保持正常 | 未记录 |

旧版桌面端连接数据已升级的主机时会提示更新（第 6 块）。

## 17. 风险与待确认项

1. **远程 Chat 的最小适配**（10.2）：已解决，不需要占位行（第 6 块）。
2. **改动规模。** 不含测试，有约 200 个 Go 文件、1258 处引用 `WorktreeID` 或 `worktree_id`，611 个含 `worktree` 的标识符；其中有 470 个是声明（类型或函数）。目录相关的保留，需要改名或修改的在第 12 节中列出。
3. **降级。** 迁移后旧版本无法打开数据库，只能用备份恢复，恢复后 v2 期间产生的数据会丢失。
4. **多台设备共用同一台 SSH 主机。** 其中一台升级后，旧版桌面端安装的旧版 Relay 打不开已升级的远程数据库。旧版桌面端保留较新的服务并提示更新（第 6 块）。

## 18. 后续：窗口切分与右侧栏

这次重构之后再实现。这次重构只保证不和它冲突：Chat 是独立的单元（第 1 块），Terminal 不依赖 worktree 和 view 就能找到（第 4 块）。

### 18.1 窗口切分

- 一个窗口可以切分成多格，每格放一个 Chat。普通 Chat 和 terminal Chat 可以任意混排，例如左右两栏，或者上下左右四格。
- 并排的 Chat 可以来自不同的 Project 或 worktree：每个 Chat 已经记录了自己的 worktree。每格顶部标出它的 Project 和 worktree，至少在和焦点那格不同时显示。
- 同一个 Chat 同一时间只出现在一格里：否则一个文件会有两个编辑器，一个 Terminal 会有两个连接。打开一个已经显示的 Chat 时，焦点跳到它所在的那格。
- 新建 Chat 页面可以是其中一格，在那里选择 Project 和 worktree，发送第一条消息后这一格就成为这个 Chat，与第 6.3 节的草稿模型一致。
- 窗口的切分方式、每格放哪个 Chat、焦点在哪一格，存在新的窗口布局表中。等实现时再加。

### 18.2 右侧栏

整个窗口只有一个右侧栏。它的布局（是否打开、宽度、工具顺序）属于窗口，焦点切换时不变。工具分为两类：

| 类别 | 工具 | 归属 | 焦点切换时 |
| --- | --- | --- | --- |
| 窗口共有 | 浏览器、iOS 模拟器、Terminal | 窗口 | 不变 |
| 跟着焦点 | 文件浏览器、Source Control | 焦点那格 Chat 的 worktree | 显示那个 worktree 的内容 |

- **Terminal**：在焦点那格 Chat 的 worktree 中启动，之后一直在那里运行，不随焦点改变目录。和焦点那格的 worktree 不同时，标出它运行在哪。只有手动关闭它，或者删除它运行的 worktree 时才结束；删除 Chat 不再结束右侧栏的 Terminal。
- **浏览器**：整个窗口共用一套登录状态，取代现在每个 view 各自的 `Browser.ProfileScopeID`。
- **iOS 模拟器**：整个窗口一个模拟器设备，取代现在按线程记录的 `simulator_thread_state`。
- **文件浏览器和 Source Control**：显示焦点那格 Chat 的 worktree。展开的目录和 Source Control 的状态按 worktree 记录，所以在同一个 worktree 的两个 Chat 之间切换焦点时，内容不变。
- **只有一格时也按同样的规则**：切换 Chat 时，浏览器、模拟器和 Terminal 不变，只有文件浏览器和 Source Control 跟着变。这样只有一格和切分成多格时行为一致。

Chat 主区里的 Tab 仍然属于这个 Chat：terminal Chat 自己的 Terminal，provider Chat 主区里的 Terminal、文件和 Diff Tab。删除 Chat 时，结束它主区里的 Terminal。
