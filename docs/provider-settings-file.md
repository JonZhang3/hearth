# Provider 配置文件化与 Linux 安全存储

## 1. 目标和范围

- Provider 实例配置和 Provider 应用设置从 SQLite 挪到数据目录下的 `config.toml`，用户可以手改、可以纳入 dotfiles 同步。
- Provider 探测结果的缓存从 SQLite 挪到独立的缓存文件。
- 删除两张多余的表：`provider_model_catalogs`、`provider_turns`。
- MCP 的 Linux 安全存储改为直接调用 Secret Service 的 D-Bus 接口，拿不到时退回本地密钥文件并明确提示。

留在 SQLite：`provider_accounts`、`provider_codex_reset_attempts`、`provider_history_imports`、`provider_history_items`、`provider_sessions`。其中 `provider_account_selections` 并入 `provider_accounts`（见 6.4），其余保持原样。

数据库改动并入现有的迁移版本 2，基于 v1 迁移。

## 2. 最终布局

| 数据 | 原位置 | 新位置 |
| --- | --- | --- |
| Provider 实例配置 | `provider_instances` | `config.toml` 的 `[providers.instances.<id>]` |
| Provider 应用设置 | `provider_application_settings` | `config.toml` 中按功能分开的 `[chat]`、`[git]`、`[skills]`、`[plugins]`、`[providers]`（见 3.2） |
| Provider 探测结果缓存 | `provider_snapshot_cache` | `caches/providers/<id>.json` |
| 模型目录 | `provider_model_catalogs` | 删除（与快照缓存重复） |
| Provider 轮次 | `provider_turns` | 删除（没有代码读写） |
| 账号、Codex 重置记录 | 两张表，外键关联 `provider_instances` | 留在 SQLite，重建表去掉这条外键 |
| 账号选择 | `provider_account_selections` | 并入 `provider_accounts` 的 `selected` 列（见 6.4） |
| 导入记录、导入条目、会话 | 三张表 | 不变 |

## 3. `config.toml`

### 3.1 为什么用现有的 `config.toml`

- MCP 设置已经在这个文件里（`[mcp.servers.<id>]`），用户只需要找一个文件。
- 已有成熟的读写工具（`mcp_toml.go`）：
  - `editHearthConfigTable` 只替换目标表的表达式，其余表、注释和格式原样保留；
  - `writeHearthConfig` 先写临时文件，再比较磁盘上的内容是否仍是读取时的那份，不同就报冲突，相同才原子替换。
- TOML 支持注释，适合手改。

这两个函数从 MCP 代码里提出来，放进共用的 `hearth_config.go`，MCP 和 Provider 都用它们。

### 3.2 结构

现在的 `provider_application_settings` 名义上是 Provider 设置，其实装着五类不同功能的设置。我逐个查了它们的使用位置：

| 现有字段 | 实际作用 | 归属 |
| --- | --- | --- |
| `checkForUpdates` | 定期检查智能体命令行工具（Codex、Claude Code 等）有没有新版本，界面文案是"自动检查智能体更新"。和 Hearth 应用自身的更新无关，后者由 Desktop 的 `app_update` 单独负责 | 所有 Provider 共用 |
| `autoRefreshUsage` | 自动查询当前账号的额度。关闭后只在启动 Hearth、打开额度面板或手动刷新时查询 | 所有 Provider 共用 |
| `defaultChatModel` | 新建 Chat 时默认选用的模型 | Chat |
| `chatTitleModel` | Provider 没给标题时，用来生成 Chat 标题的模型；不设置时沿用当前 Chat 的模型 | Chat |
| `promptSuggestions` | 一轮对话结束后，在空的输入框里显示建议的下一句。默认打开，对所有 Provider 生效 | Chat |
| `promptSuggestionModel` | 给自身不提供建议的 Provider 生成建议的模型；不设置时沿用当前 Chat 的模型。只对本机的 Chat 生效，SSH 主机上的 Chat 使用该主机自己的设置 | Chat |
| `agentModels` | 设置里的“伙伴”：名称、头像、适合做什么、用哪个模型，以及工作要求。对话里的智能体遇到适合的工作时，用 `create_agent` 交给对应的伙伴；用户也可以用 `@` 或直接说名字来指定。工作要求只发给伙伴自己。没有名称的条目只说明哪个模型适合做什么。最多 20 条；名称不超过 40 个字符，不区分大小写且不能重复；适合做什么不超过 500 个字符，工作要求不超过 8000 个；默认为空。有名称的条目各有一个文件夹，见下文“伙伴的文件夹”，`config.toml` 的 `agent_models` 只保存没有名称的条目 | Chat |
| `commitMessageModel`、`commitMessagePrompt` | 在源代码管理里生成提交信息时用的模型和提示词 | Git |
| `disabledSkillIds` | 被关掉的技能。存的是哈希值，手改时无法辨认 | 技能 |
| `disabledPluginIds` | 被关掉的插件 | 插件 |

所以不再用一个笼统的 `[settings]`，而是按功能分表：

```toml
[chat]
default_model = { provider = "codex", model = "gpt-6.2-sol", options = { reasoningEffort = "low" } }
title_model = { provider = "claude", model = "claude-haiku-5-5" }
prompt_suggestions = true
prompt_suggestion_model = { provider = "codex", model = "gpt-6.2-sol", options = { reasoningEffort = "low" } }
agent_models = [
  { provider = "claude", model = "claude-haiku-5-5", use_for = "编写测试、简单文案" },
]

[git.commit_message]
model = { provider = "codex", model = "gpt-6.2-sol", options = { reasoningEffort = "low" } }
prompt = """
...
"""

[skills]
disabled = ["~/.claude/skills/release-notes", { provider = "codex", scope = "builtin", name = "imagegen" }]

[plugins]
disabled = ["example-plugin"]

[providers]
check_for_updates = true
auto_refresh_usage = true

# 默认实例只写和默认值不同的字段
[providers.instances.codex]
env = { OPENAI_API_KEY = "$MY_OPENAI_KEY" }

[providers.instances.codex-work]
kind = "codex"
name = "Codex（工作）"
command = "codex"
home = "~/.codex-work"

[providers.instances.claude]
enabled = false
```

`codex` 和 `codex-work` 是同一种 Provider 的两个实例，各用各的目录（见第 4 节）。

**分组规则**
- 按"谁在用这个设置"分表，表名就是功能名：`[chat]`、`[git]`、`[skills]`、`[plugins]`、`[providers]`。以后其他功能的设置也照此放进各自的表，不再往 Provider 下面堆。
- `[providers]` 里只放对所有 Provider 生效的设置。实例放在 `[providers.instances.<id>]` 下，不和共用设置混在同一层，读者一眼就能分清哪些是设置、哪些是实例。

**实例字段**

| 字段 | 原字段 | 适用类型 | 说明 |
| --- | --- | --- | --- |
| `kind` | `kind` | 全部 | 新增实例必填；默认实例可省略 |
| `name` | `displayName` | 全部 | 界面显示的名字。新增实例必填；默认实例可省略 |
| `enabled` | `enabled` | 全部 | 默认 `true`，所以只在停用时写出来 |
| `command` | `binaryPath` | 全部 | 命令名或绝对路径。新增实例必填；默认实例省略时和 ID 相同 |
| `args` | `launchArgs` | 全部 | |
| `terminal_args` | `terminalLaunchArgs` | 全部 | |
| `env` | `environmentVariables` | 全部 | 见下 |
| `home` | `homePath` | codex、claude | codex 对应 `CODEX_HOME`；claude 是启动时替换的 `HOME` |
| `shadow_home` | `shadowHomePath` | codex | |
| `agent_dir` | `agentDir` | pi | |
| `server_url` | `serverUrl` | opencode | |

- 写了不适用于该类型的字段（比如给 codex 写 `agent_dir`），或者写了不认识的字段，都算配置错误，并指出是哪一个字段。手改时拼错字段名，不会被悄悄忽略。
- 字段值的校验沿用现有的 `ParseProviderInstanceConfig` 规则，再加上第 4 节的实例规则。

**`env`**
- 值必须写成 `$来源变量名`，意思是"启动时从 Hearth 继承的环境里取这个变量的值，以左边的名字传给 Provider"。现在的映射关系不变，只是加了 `$` 前缀，让人一看就知道这是引用，不是变量值本身。
- 不带 `$` 的固定值暂时不接受，所以文件里不会出现任何密钥。以后如果要支持固定值（比如给 OpenCode 指定配置目录，见 4.4），再放开这条限制。
- 保持文件中的书写顺序，读取时用 `unstable` 解析器按顺序取键，保证配置指纹稳定。

**技能和插件**
- `[skills] disabled` 写的是可读的标识：有文件路径的技能写路径，没有路径的内置技能写 `{ provider, scope, name }`。读取时再换算成现在的哈希 ID，技能目录的其他代码不用改。
- 哈希无法反推。迁移时还没有发现过技能，所以旧的哈希值先原样写进 `[skills] legacy_disabled_ids`。技能目录第一次完成发现时，把能对上的换成可读标识写进 `disabled`，删掉 `legacy_disabled_ids`；对不上的（对应技能已经不存在）丢弃。这是 Runtime 唯一一次自己改写这个文件，并且只在升级后发生一次。
- `[plugins] disabled` 写插件 ID。

**默认模型不再由 Runtime 自动写入**
- 现在，探测完成后会把第一个可用的模型写进 `defaultChatModel` 和 `commitMessageModel`；删除 Provider 时，也会把指向它的选择改写成备选模型。
- 改为：没写 `default_model` 或 `[git.commit_message] model` 时，运行时使用"第一个可用的模型"，界面显示为"自动（当前为某模型）"。写了却不可用（比如 Provider 被删除或停用）时，同样退回第一个可用的模型，并在设置页标出这一项不可用。
- 这样，除了升级后转换技能标识的那一次（见下面"技能和插件"），Runtime 只在用户从界面修改设置时才写这个文件，不会自己往用户的配置文件里写东西。

**其他规则**
- 字段名用 snake_case。模型选项（`options`）的键原样保留，因为它们直接传给 Provider。
- 没设置的可选字段、等于默认值的字段都不写出来。
- Provider 在界面上的排列顺序跟随文件中的书写顺序。

**伙伴的文件夹**

每个有名称的伙伴在数据目录里有自己的文件夹，不写进 `config.toml`：

```text
hearthmates/<编号>/
  profile.toml       name、use_for、model、avatar（预设头像）、order（在列表里的位置）
  instructions.md    工作要求，没有时不存在
  avatar.png         上传的头像，256×256，使用预设头像时不存在
  skills/<名称>/      只有这个伙伴使用的 Skill，格式和其他 Skills 一样，内有 SKILL.md
  mcp.json           只有这个伙伴使用的 MCP 服务器，格式和其他工具的 mcpServers 一样，没有时不存在
  .skill-lock.json   从 Git 仓库添加的 Skills 的来源，格式和 ~/.agents/.skill-lock.json 一样，用来检查更新
  .claude-code/      Hearth 为 Claude Code 生成，随时可以删除
```

- 编号就是文件夹的名字，改名称不会改变它。复制出来的文件夹是另一个伙伴，要换一个名称才能使用。
- 文件可以手动修改，读取时机和 `config.toml` 相同。某个文件夹读不了时，只有这个伙伴不能用，原因显示在设置页，其他伙伴照常使用和保存。
- 旧版本写在 `agent_models` 里的伙伴在启动时移入文件夹。移动前把原文件另存为 `config.before-hearthmates.toml`，最后才从 `config.toml` 里删除；中途失败时，下次启动再做一次。
- 删除伙伴时，文件夹移到系统废纸篓；做不到时移到 `hearthmates/.deleted`。
- 伙伴的 Skills 只在启动它的智能体时传入，不写进智能体自己的目录；全局的 Skills、插件仍然可用，同名时用伙伴自己的。修改从下一条消息起生效，已经读过它的聊天会得到提示，重新读取。从链接或文件夹添加时只复制文件，不运行其中的任何命令。侧边聊天、伙伴再创建的聊天和 SSH 主机不使用它们，远程设备不能修改它们。
- 伙伴的 MCP 服务器同样只在启动它的智能体时传入，同名时用伙伴自己的，修改从下一条消息起生效，适用范围和它的 Skills 相同。密钥存放在系统的安全存储里，文件中只留下 `${hearth:secret}`；也可以写 `${变量名}`，引用环境变量。文件夹复制到另一台电脑后，需要重新填写密钥。
- 不是在 Hearth 界面里添加或修改的服务器，如果要运行本机命令，或者会读取环境变量，用户确认后才会使用；内容改变后需要再次确认。某个服务器用不了时，智能体照常工作。启动前就能看出的原因，例如未确认、缺少密钥或找不到命令，会显示在聊天中；命令启动后自己退出时没有提示。写了 `"disabled": true` 的服务器不使用。
- `agent-avatars/owners.json` 记录每个伙伴现在的头像，已删除的伙伴保留最后一个。聊天按编号从这里取头像；旧聊天里只有名称，按伙伴获得编号时的名称查找。

### 3.3 读取

- 新增 `ProviderSettingsStore`，由 Runtime 启动时创建。它在内存里保存最近一次有效的解析结果，以及对应的原始字节。
- 以下时机会重新读文件，只要字节和上次相同就直接跳过：
  - 打开 Provider 设置；
  - 每次写入之前；
  - 发起新的 Chat 执行或探测之前；
  - 每 5 分钟一次的后台刷新。

  这和 MCP 现在的做法一致，不需要引入文件监听依赖。
- **文件无效时**（语法错误、校验失败或文件类型不对）：
  - 继续使用内存里最近一次有效的配置；
  - 设置页显示错误，带上文件路径和原因，错误码为 `PROVIDER_CONFIG_INVALID`；
  - 拒绝界面写入，避免覆盖用户正在修改的内容。
- **文件不存在时**：等同于空配置，四个默认实例都按默认值运行（见 3.5）。

### 3.4 写入

- 界面的每次修改（新增或编辑 Provider、启用或停用、改设置）只改写对应的表。
- 写入时带上读取时的原始字节；如果磁盘上的内容已经变了，就返回冲突 `PROVIDER_CONFIG_CONFLICT`。界面重新读取后，用户需要再操作一次。
- 只有界面上的修改会写这个文件。探测完成后不再补写默认模型（见 3.2），删除 Provider 时也不再改写模型选择。
- `ProviderSettingsStore` 自己持有一把锁，串行化界面发起的写入。

### 3.5 默认 Provider

- 默认的四个实例（`codex`、`claude`、`opencode`、`pi`）总是存在，不能删除，这一点和现在一样。
- 它们的表可以不写：没写就用默认值（`kind` 和 ID 相同，`name` 是产品名，`command` 和 ID 相同）。写了的话，只需要写和默认值不同的字段，比如停用就写 `enabled = false`。
- 用户在界面上改了默认实例，才写出它的表，而且只写改动过的字段。Runtime 不会为了"补上"默认实例去写文件。
- 删掉默认实例的表，等于把它恢复成默认值。

### 3.6 外部修改的应用

重新读取后发现内容变了，就和内存里的配置逐个比较：

| 变化 | 处理 |
| --- | --- |
| 新增实例 | 按"新增 Provider"的流程创建并探测 |
| 实例配置变化 | 按"编辑 Provider"的流程替换并重新探测 |
| 实例被删除 | 和界面删除做同样的运行时收尾：停止它的 Chat 执行和 Terminal，从 MCP 解除关联，从注册表移除。**不删除**它的账号记录和认证文件；如果之后用同一个 ID 加回来，账号继续可用 |
| `[chat]`、`[git]`、`[skills]`、`[plugins]`、`[providers]` 共用设置变化 | 直接生效，并通知界面。早期版本写入的 `status_hooks` 不再读取 |

手改删掉一个 Provider 往往只是误操作或临时注释掉，所以只停运行时，不删用户数据。

## 4. 同一种 Provider 的多个实例

以后会支持同一种 Provider 添加多个实例，各自使用不同的目录，比如两个 Codex 分别用 `~/.codex` 和 `~/.codex-work`，对应两套登录、配置和会话记录。这里说的"目录"是 Provider 自己的配置目录，不是项目的工作区。

### 4.1 现状

Runtime 已经按实例 ID 而不是 Provider 类型来区分资源：
- 线程和 Chat 记录的是 `providerInstanceId`；
- 账号、账号选择、Codex 重置记录、导入记录都以实例 ID 为键；
- Codex 共享 app-server 的键是"实例 ID + 账号"，OpenCode 进程的键包含实例 ID；
- Desktop `preferences.json` 中按 Provider 记住的模型选择，也以实例 ID 为键；
- 配置指纹包含目录字段，改了目录，旧缓存自动失效。

所以，多实例不需要改数据结构。配置文件这一层要补上以下规则。

### 4.2 实例 ID

- 实例 ID 就是表名 `[providers.instances.<id>]`。它只能由小写字母、数字和连字符组成，长度为 1 到 64：既能作为 TOML 的裸键，也能直接作为缓存文件名。
- 实例 ID 是持久身份，创建后不能修改。它被以下位置引用：
  - SQLite：线程、Chat、会话、账号、导入记录；
  - `preferences.json`；
  - `config.toml` 中每个 MCP 服务的 `providers = { ... }`；
  - 缓存文件名。

  要改名字，就改 `name`。
- 在文件里手改 ID，按"删除旧实例、新增实例"处理（规则见 3.6）：使用旧 ID 的 Chat 会显示为 Provider 不可用，用回原来的 ID 后恢复。设置页在出现这种情况时提示："有 N 个 Chat 使用的 Provider `<id>` 已不在配置中。"
- 界面新建实例时自动生成 ID，规则是类型加序号（`codex-2`、`codex-3`），已被占用就顺延；用户也可以在创建时自己填写。

### 4.3 目录不能重叠

同一种 Provider 的两个实例如果指向同一个目录，会共用登录状态、配置和会话记录：同一批原生会话会被两个实例各导入一次，Codex 的 shadow home 也会互相覆盖。因此：

- 每个实例都有一个"有效目录"，计算规则如下，结果会展开 `~`，并做路径清理和符号链接解析：

  | 类型 | 有效目录 |
  | --- | --- |
  | codex | `home`，未设置时为 `~/.codex` |
  | claude | `home`，未设置时为用户主目录 |
  | pi | `agent_dir`，未设置时为 `~/.pi/agent` |
  | opencode | 见 4.4 |

- 同一类型的实例，有效目录不能相同。Codex 的 `shadow_home` 也不能和任何实例的有效目录或 shadow home 相同。
- 违反规则时：
  - 界面保存直接被拒绝，错误码为 `PROVIDER_HOME_CONFLICT`，并指出与哪个实例冲突；
  - 文件里手写出冲突时，书写顺序在前的实例照常可用；后面那个标记为配置错误，不启动、不探测、不导入历史，设置页显示原因。其他实例不受影响。
- 默认实例使用默认目录，所以新增的同类实例必须设置自己的目录。

### 4.4 OpenCode

OpenCode 目前没有目录字段，`env` 也只能映射变量名，不能给变量赋一个固定值。所以第二个 OpenCode 实例现在没法指定独立的配置目录。

本次先拒绝创建第二个 OpenCode 实例，界面上不提供这个入口；文件里手写的第二个实例按 4.3 标记为配置错误。等确认 OpenCode 支持的配置目录变量后，再增加 `config_dir` 字段。

### 4.5 默认实例

- 默认的四个实例仍然总是存在、不能删除，表可以省略（见 3.5）。
- 新增实例都不是默认实例，可以在界面或文件里删除。

## 5. 探测结果缓存文件

- 路径为 `<数据目录>/caches/providers/<id>.json`，每个实例一个文件，内容是现在的 `ProviderSnapshotCache`：类型、配置指纹、快照、检查时间。
- 先写临时文件，再原子替换。新内容和现有文件相同就不写，探测结果不变时，5 分钟一次的刷新不再产生写入。
- 读取：
  - 文件缺失、解析失败、类型或指纹不匹配时，都当作没有缓存；
  - 用缓存填好的状态仍然是 `checking`，模型标记为过时，规则和现在的 `HydrateProviderSnapshot` 一致。
- 删除 Provider 时一并删掉它的缓存文件。启动时会删除不属于任何已配置实例的缓存文件：这些只是缓存，删了不会丢数据。
- 不再有模型目录这一级兜底：`HydrateProviderSnapshot` 只读快照缓存。

## 6. SQLite 改动（并入版本 2）

### 6.1 迁移步骤

在版本 2 的迁移中新增一步，放在其他表的改动之后：

1. 读出 `provider_instances` 和 `provider_application_settings` 的所有行，按 3.2 的规则转换。
2. 读取现有的 `config.toml`：
   - 文件里还没有 `[chat]`、`[git]`、`[skills]`、`[plugins]`、`[providers]` 中的任何一个时，在文件末尾追加转换出来的表，已有的 MCP 内容和注释不动。转换结果全是默认值时，什么都不写。
   - 文件里已经有其中任何一个时，保留文件里的内容，不写入。这样，迁移因崩溃重跑时，会沿用第一次写好的文件。
   - 转换时：
     - `env` 的来源名前面加上 `$`；
     - 技能的哈希 ID 写进 `legacy_disabled_ids`（见 3.2）；
     - 等于默认值的字段不写；
     - 默认实例只写出和默认值不同的字段；
     - `defaultChatModel`、`commitMessageModel` 原样写出：它们是用户已经确认过的选择，或者是原来自动补写的结果，写出来能保持升级前后行为一致。
3. 写文件（临时文件加原子替换），这一步在数据库事务提交**之前**完成。如果之后事务失败，下次启动重跑迁移时会走第 2 步的"已有"分支。
4. 重建 `provider_accounts` 和 `provider_codex_reset_attempts`，去掉对 `provider_instances` 的外键。`provider_accounts` 同时加上 `selected` 列，按 6.4 从 `provider_account_selections` 填入，然后删除 `provider_account_selections`。
5. 删除 `provider_instances`、`provider_application_settings`、`provider_snapshot_cache`、`provider_model_catalogs`、`provider_turns`。

快照缓存不导出：升级后第一次启动时，各 Provider 会显示几秒的"检查中"，探测完成后恢复正常。

Relay 在远程主机上运行同样的迁移，写入远程数据目录下的 `config.toml`。

### 6.2 删除 Provider 时清理数据库

原来靠外键级联删除，现在改为在 `deleteProvider` 中显式清理。顺序如下：

1. 现有的运行时收尾，不变。
2. 从 `config.toml` 删除该实例的表；遇到冲突就中止，什么都不删。
3. 在一个事务里删除该实例的 `provider_accounts` 和 `provider_codex_reset_attempts` 行，账号选择随账号行一起删除。指向它的模型选择不改写，按 3.2 在运行时退回第一个可用的模型。
4. 删除托管的认证文件和缓存文件，这一步和现在一样。

如果第 2 步成功、第 3 步失败，会留下几行孤儿数据。读取账号时一律只认已配置的实例，所以孤儿行不会产生影响；之后再删除或加回同一个 ID 时，它们会被处理。启动时**不**自动清扫，理由见 3.6。

### 6.3 改为不经过 SQL 的地方

- `chat_execution.go:222`：原来从 `provider_instances` 读取 `config_json`，改为从注册表读取配置。
- `chat_navigation.go:299`：原来在 SQL 里查 Provider 类型，改为由调用方从注册表取得类型后传入。

### 6.4 账号选择并入账号表

`provider_account_selections` 每个实例一行，`account_id` 指向当前选中的托管账号。`account_id` 为空和没有这一行是同一个意思：都表示使用系统账号，也就是 Provider 自己登录的那个账号。所以，它可以换成账号行上的一个标志：

```sql
selected INTEGER NOT NULL DEFAULT 0 CHECK (selected IN (0, 1))
CREATE UNIQUE INDEX provider_accounts_selected ON provider_accounts(provider_instance_id) WHERE selected = 1;
```

- 部分唯一索引保证每个实例最多只有一个选中的账号。没有任何账号选中时，就是使用系统账号。
- **选中账号**：在一个事务里先清掉该实例原来选中的账号，再选中目标账号。不能合成一条 `UPDATE`，因为 SQLite 逐行检查唯一约束，两行可能短暂地同时为 1。**改用系统账号**：只做第一步。
- **删除账号**：选中状态跟着行一起消失，自动回到系统账号。`DeleteProviderAccount` 里清空选择的那条语句可以删掉。
- **两类不一致的数据无法再出现**：
  - 选中一个属于别的实例的账号（选择表里的实例 ID 和账号所属实例不一致）；
  - 选中一个已经不存在的账号。

  所以，`ProviderAccountExecutions.active` 里检查并清理这两种情况的代码可以删掉，只保留"账号正在删除中就当作没选中"的判断。
- **SQL 简化**：`bindDefaultChatAccount`（`chat_execution.go:1144`）不再需要关联查询，改为 `SELECT account_id FROM provider_accounts WHERE provider_instance_id = ? AND selected = 1`。
- **迁移**：重建 `provider_accounts` 时，选择表中指向本实例账号的那一行，对应账号的 `selected` 设为 1；指向别的实例或已不存在的账号的选择丢弃，等同于使用系统账号，和现在运行时的清理结果一致。
- `provider_account_selections.updated_at` 只写不读，不保留。

## 7. Linux 安全存储（MCP vault）

### 7.1 改用 D-Bus 直接调用 Secret Service

`platform/mcp_vault_linux.go` 不再调用 `secret-tool`，改用 `go.mod` 中已有的 `godbus/dbus` 直接访问 `org.freedesktop.secrets`：

1. 连接会话总线，`OpenSession("plain")`。会话总线是本用户私有的，和 libsecret 的默认信任边界相同。
2. `SearchItems`，属性为 `application=Hearth`、`store=<service>`，和现在 `secret-tool` 写入的条目一致，已有的主密钥可以直接读到。
3. 如果条目处于锁定状态，调用 `Unlock`，等待解锁提示的 `Completed` 信号。用户取消就返回错误。
4. 用 `GetSecrets` 读出密钥，值仍是 base64 文本，与旧条目兼容。
5. 需要新建时，在 `default` 别名指向的集合里调用 `CreateItem`，标签为 `Hearth MCP`。没有默认集合时，调用 `CreateCollection` 创建一个（会弹出提示），用户取消就返回错误。

### 7.2 退回本地密钥文件

**只有**确认系统里没有 Secret Service 时才退回：
- 连不上会话总线；或
- 总线上没有 `org.freedesktop.secrets`，并且激活它时返回 `ServiceUnknown`。

以下情况**不**退回，直接报错：钥匙环锁定且用户取消解锁、调用超时、其他后端错误、已有条目但读取失败。否则，一次偶发的失败就会让 Hearth 换一把新密钥，旧数据从此解不开。

退回时：
- 主密钥是 32 字节随机数，写进 `<数据目录>/mcp-local.key`，权限 0600。创建时用"临时文件加硬链接"，与 Windows 实现的做法一致，避免并发创建出两把密钥。
- 用这把密钥加密的密文，前缀为 `hearth-mcp-local-v1:`；钥匙环密钥的密文仍然是 `hearth-mcp-v1:`。解密时按前缀选用对应的密钥。所以即使之后系统装上了钥匙环，新密钥写进钥匙环，旧密文仍能用文件密钥解开。只要还可能存在带这个前缀的密文，就不删除这个文件。
- vault 增加一个 `status` 操作，返回 `keyring`、`local` 或 `unavailable`。MCP 设置页在 `local` 时显示一行提示，说明密钥目前保存在本地文件中、保护较弱。

macOS（钥匙串）和 Windows（DPAPI）的实现不变。

## 8. 代码改动

| 位置 | 改动 |
| --- | --- |
| `runtime/hearth_config.go`（新） | 从 `mcp_toml.go` 提出 `readHearthConfig`、`writeHearthConfig`、`editHearthConfigTable` |
| `runtime/provider_settings_store.go`（新） | 解析、校验（含第 4 节的实例 ID 和目录规则）、按需重新读取、局部写入、冲突检测、外部修改比较 |
| `runtime/provider_snapshot_files.go`（新） | 缓存文件的读写、内容不变时跳过写入、删除和清理 |
| `runtime/sqlite_providers.go`、`sqlite_provider_settings.go`、`sqlite_provider_cache.go` | 删除，相应方法移到新的 store 上；约 25 处 `ListProviders` 调用和相关接口改为指向新的 store |
| `runtime/provider_cache_hydration.go`、`provider_probe_commit.go` | 改用缓存文件，去掉模型目录 |
| `runtime/provider_configuration*.go` | 删除流程按 6.2 调整，接入外部修改的应用（3.6） |
| `runtime/chat_execution.go`、`chat_navigation.go` | 按 6.3 修改；`bindDefaultChatAccount` 按 6.4 修改 |
| `runtime/sqlite_provider_accounts.go`、`provider_account_execution.go` | 账号选择改为读写 `selected` 列，删掉不再需要的清理代码（6.4） |
| `runtime/sqlite_chat_ownership.go`（版本 2） | 按 6.1 增加迁移步骤 |
| `cmd/runtime/startup.go`、`cmd/relay/main.go` | 创建 `ProviderSettingsStore` 并传给 `OpenHostProviders` |
| `platform/mcp_vault_linux.go`、`mcp_vault.go` | 7.1、7.2 |
| 设置界面 | 配置无效或冲突时的错误提示；MCP 使用本地密钥时的提示 |
| `docs/chat-ownership-model.md`、`docs/persistence-model.md` | 修订记录和表清单 |

## 9. 验证

只保留能证明产品假设的测试：

- **升级**：从带有自定义 Provider、已选模型、账号和 MCP 配置的 v1 库升级后：
  - Provider 和设置原样出现在 `config.toml`，MCP 部分和注释不变；
  - 账号仍然属于原来的 Provider；
  - 五张表都已删除。
- **升级重跑**：`config.toml` 已经写好、数据库事务却没提交的情况下，重跑迁移会沿用文件内容，不重复写入，也不覆盖。
- **写入冲突**：界面保存时文件已被外部修改，保存被拒绝，外部修改不会丢失。
- **无效文件**：Runtime 继续用最近一次有效的配置运行，拒绝界面写入，文件内容不变。
- **手改删除 Provider**：它的执行被停止，账号记录和认证文件都还在；用同一个 ID 加回后，账号继续可用。
- **切换账号**：同一个实例在任何时刻最多只有一个选中的账号；选中的账号被删除后，回到系统账号，新 Chat 不会绑定到已删除的账号。
- **界面删除 Provider**：它的账号、账号选择和重置记录都被删除；指向它的默认模型在运行时退回第一个可用的模型，设置页标出这一项不可用。
- **手改配置的错误提示**：拼错的字段名、不适用于该类型的字段、不带 `$` 的 `env` 值，都会被报为配置错误，并指出是哪一项，不会被悄悄忽略。
- **多实例**：
  - 两个 Codex 实例使用不同目录时，各自的账号、会话和历史导入互不干扰；
  - 两个同类实例的目录相同时（包括经过 `~` 展开或符号链接后相同），界面保存被拒绝；手写进文件时，只有后一个被标记为错误，前一个照常可用；
  - 手改实例 ID 后，用旧 ID 的 Chat 显示为不可用，改回后恢复，数据不丢失。
- **Linux vault**：
  - 只有在没有 Secret Service 时才会退回本地文件；钥匙环锁定或取消解锁时报错，不会生成新密钥；
  - 钥匙环变为可用后，`hearth-mcp-local-v1:` 密文仍能解开；
  - 旧版 `secret-tool` 写入的主密钥，用新实现能直接读到。

  前两条用假的 D-Bus 服务测试；第三条需要真实的 Secret Service，作为需要显式开启的测试。

常规检查：`go build ./...`、`go test -race ./...`、`golangci-lint run ./...`；在 dev 中用 v1 库做一次真实迁移，再手改一次 `config.toml` 并确认生效。

## 9. 实现与方案的差异

第 1～7 节已实现。实现时有以下调整：

- **手写的目录冲突**：整份 Provider 配置视为无效，沿用上一次有效的配置，设置页显示错误并拒绝保存；不是只标记后一个实例（4.3）。
- **外部删除实例**：只做运行时收尾，不解除 MCP 关联。关联和账号一样保留，用同一个 ID 加回来时继续生效（3.6）。
- **`mcp_associations` 也去掉了指向 `provider_instances` 的外键**；界面删除 Provider 时在同一事务里删掉它的关联行（6.2）。
- **界面顺序**：仍是默认实例在前、其余按 ID 排列，不跟随文件书写顺序（3.2）。
- **`[skills] disabled` 只写技能文件路径**：能在界面开关的技能都有路径，内置技能的 `{ provider, scope, name }` 形式没有实现（3.2）。
- **"自动"选项**：界面只显示"自动"，不显示当前对应的模型；写了但不可用的模型选择没有单独标出（3.2）。
- **执行前不重新读取文件**：只在打开设置页和 5 分钟一次的后台刷新时读取（3.3）。
- **`status` 不经过 Runtime**：vault 在 Desktop 进程中，MCP 设置页直接调用 `status`；钥匙环存在但出错时返回 `unavailable`，设置页只在 `local` 时显示提示（7.2）。
- **新建条目的选择**：同一个 store 有多个条目时（并发创建），按创建时间最早的那个读取，所有 Runtime 选到同一把密钥（7.1）。
