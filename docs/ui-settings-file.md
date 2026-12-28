# UI 偏好移到 config.toml 和 keybindings.json

> 状态：已实现。和方案不同之处见第 13 节。

## 1. 目标和范围

- 用户能手改、能放进 dotfiles 同步的 UI 偏好，从 `preferences.json` 和 `power-preferences.json` 移到数据目录下的 `config.toml`，和 MCP、Provider 的配置放在一起。
- 快捷键单独放在数据目录下的 `keybindings.json`。这是 VS Code、Zed 和 Codex（`~/.codex/keybindings.json`）的共同做法，用户熟悉，也方便照文档复制；快捷键条目多，放进 `config.toml` 会让它变长。
- 程序自己记下来的界面状态（上次选了什么、哪些 Project 收起、Diff Tab 滚到哪里）不是配置，不进 `config.toml`，留在改名后的状态文件里。
- 不涉及 SQLite，不改迁移版本。SQLite 里的界面状态（`chat_views`、`worktree_file_tabs`、`sidebar_pins` 等）跟着 Project 和 Chat 走，不动。
- 不涉及 SSH 主机：远程主机的 `config.toml` 只有那台主机上的 Runtime 读，UI 偏好只存在本机。

## 2. 哪些是配置，哪些是状态

判断标准：用户会不会想手改它、把它同步到另一台机器。会的就是配置；只是程序替用户记住的就是状态。

| 现有字段 | 文件 | 作用 | 去向 |
| --- | --- | --- | --- |
| `theme` | `preferences.json` | 跟随系统、浅色、深色 | `config.toml` |
| `language` | 同上 | 界面语言 | `config.toml` |
| `appearance` | 同上 | 配色方案和自定义颜色 | `config.toml` |
| `typography` | 同上 | 界面和代码的字号、字体 | `config.toml` |
| `pointerCursor` | 同上 | 可点击元素显示手形指针 | `config.toml` |
| `autoSaveMode`、`autoSaveDelayMs` | 同上 | 自动保存 | `config.toml` |
| `defaultDiffLayout` | 同上 | Diff 默认并排还是单栏 | `config.toml` |
| `browserCookiePolicy` | 同上 | 内置浏览器的 Cookie 策略 | `config.toml` |
| `defaultExternalApplicationId` | 同上 | "在外部应用中打开"默认用哪个应用 | `config.toml` |
| `notifications` | 同上 | 系统通知的时机、开关、声音和音量 | `config.toml` |
| `shortcuts` | 同上 | 快捷键覆盖，按平台分开 | `keybindings.json` |
| `preventSleep`、`keepAwakeOnLidClose` | `power-preferences.json` | 防止休眠 | `config.toml` |
| `lastChatProvider` | `preferences.json` | 上次新建 Chat 用的 Provider | 状态 |
| `chatSelections` | 同上 | 每个 Provider 上次成功使用的模型和选项 | 状态 |
| `hostChatSelections` | 同上 | 每台 SSH 主机上次成功使用的模型、选项和权限 | 状态 |
| `providerModels` | 同上 | 模型选择器里模型的排序和隐藏 | `config.toml` |
| `sourceDiffTabs` | 同上 | 每个 Diff Tab 的显示方式、展开、选区、查找 | 状态 |
| `sourceCommitDrafts` | 同上 | 提交信息草稿 | 状态 |
| `sidebarCollapsedProjects` | 同上 | 侧边栏收起了哪些 Project | 状态 |
| `hearth-shell-sidebar-open`、`-width` | `shell.json` | 左侧边栏是否打开、宽度 | 状态，`shell.json` 不动 |

`downloads.json` 是下载记录，属于数据，不动。

`chatSelections` 和 `[chat] default_model` 不重复：后者是用户设定的默认模型，由 Runtime 读；前者只是 Desktop 记住的"上次用的"，用于预选。

模型的排序和隐藏是用户整理出来的，算偏好；"上次用的"才是状态。Codex 也这样划分：模型选择器里显示哪些推理强度写在 `config.toml` 的 `[desktop]`，最近用过的模型组合写在状态库里。

## 3. `config.toml` 中的结构

沿用 Provider 方案的分组规则：按功能分表，表名就是功能名；字段名用 snake_case；只写和默认值不同的字段。

```toml
[general]
language = "zh-CN"          # system | en | ja | zh-CN | zh-TW | zh-HK

[appearance]
theme = "dark"              # system | light | dark
palette = "ayu"
zoom = 125                  # 50 | 67 | 75 | 80 | 90 | 100 | 110 | 125 | 150 | 175 | 200，默认 100
pointer_cursor = false
wrap_code_blocks = true     # 聊天代码块自动换行，由代码块上的按钮切换
show_hearthling = false     # Composer 上的 Hearthling，默认显示

# 自定义颜色：配色方案 → 浅色或深色 → 颜色名
[appearance.colors.ayu.dark]
accent = "#ffb454"

[appearance.fonts]
ui_size = 13
code_size = 12
ui = ["Inter", "PingFang SC"]
code = ["JetBrains Mono"]

[editor]
auto_save = "after-delay"   # off | after-delay | on-focus-change | on-window-change
auto_save_delay_ms = 1500

[diff]
layout = "inline"           # side-by-side | inline

[browser]
cookies = "shared"

[open_in]
default_app = "vscode"

[notifications]
timing = "always"
permission = false
question = true
sound = "glass"
volume = 60

[power]
prevent_sleep = true
keep_awake_on_lid_close = false

# 模型选择器，按 Provider 实例
[model_picker.codex]
order = ["gpt-6.2-sol", "gpt-6.3-astra"]
hidden = ["gpt-5.6-terra"]
```

- 字体列表保持书写顺序，前面的优先。
- **模型选择器不放进 `[providers.instances.<id>]`。** 那张表归 Runtime 写，放进去就成了两个进程写同一张表，Runtime 的字段校验也要放行这两个字段。`[model_picker.<实例>]` 是 Desktop 自己的表。
  - 实例被删除后，它的 `[model_picker.<实例>]` 留在文件里，Desktop 忽略它，不当作错误；以后加回同一个 ID 的实例，原来的排序会重新生效。
  - 排序里出现 Provider 已经不提供的模型时跳过，不删掉，这和现在的行为一致。
- 默认外部应用用 `[open_in] default_app`，和 Codex 的 `[desktop.open-in-target-preferences] global` 对应。Codex 还支持按项目路径指定不同的应用（`perPath`），这次不做；以后要做时放进同一张表。
- 枚举值和现有的 JSON 取值相同，只有字段名改成 snake_case。
- 键都放在表里，不写顶层键：TOML 的顶层键必须写在第一个表之前，手改和程序插入都容易放错位置。
- 不加 `[desktop]` 这样的命名空间（Codex 是这样做的），沿用 Provider 方案按功能分表的规则。哪些表归 Desktop 写，由第 5 节的表名清单决定。

## 4. `keybindings.json`

```json
{
  "macos": [
    { "command": "workbench.quickOpen", "key": "cmd+p" },
    { "command": "chat.new", "key": null }
  ],
  "linux": [
    { "command": "workbench.quickOpen", "key": "ctrl+p" }
  ]
}
```

- 和 Codex、VS Code 一样，每条是 `{ command, key }`，`"key": null` 表示取消这个命令的快捷键。文件里只写用户改过的命令。
- **按平台分组**，这一点和 Codex 不同。键名是 `macos`、`windows`、`linux`，读写时和 `shortcuts.Platform` 互相转换。同一份文件同步到另一个平台时，不会套用 macOS 的组合键；这是现在 `shortcuts` 字段已有的规则。
- `key` 写成可读的字符串：修饰键和键名用 `+` 连接，名字沿用 `shortcuts` 包现有的存储名，比较时不区分大小写。
- 读取规则沿用现有的 `shortcuts.Load` 和 `Sanitize`：认不出的键、修饰键和只读命令丢弃，冲突按现有规则处理；不认识的命令 ID 在快捷键设置页列出。一条写错不影响其他条目。
- 文件不是合法的 JSON 时，继续用最近一次有效的结果，快捷键设置页显示错误，并拒绝界面写入。
- 由 Desktop 读写，读取时机和第 6 节相同。界面修改时，读出当前文件、改这一个平台的这一条、整个文件原子替换；写之前比较磁盘内容，变了就重读后重做，规则和第 7 节的冲突处理相同。
- JSON 不能保留注释，所以整个文件替换没有损失。

## 5. 由谁读写

- **Desktop 直接读写 `config.toml` 中的这些表，不经过 Runtime。** Desktop 的表是 `[general]`、`[appearance]`、`[editor]`、`[diff]`、`[browser]`、`[open_in]`、`[notifications]`、`[power]`、`[model_picker]`，以及它们的子表。 窗口创建前就要知道主题、语言和字号，那时 Runtime 可能还没启动或者启动失败；UI 偏好也只属于本机 Desktop。
- **两个进程写同一个文件。** Runtime 写 `[mcp]`、`[chat]`、`[git]`、`[providers]` 等表，Desktop 写第 3 节的表。双方都用 `writeHearthConfig`：先写临时文件，确认磁盘内容仍是读取时那份，再原子替换，不会互相覆盖。
- **Runtime 忽略这些表。** `parseProviderSettings` 只取自己的表，MCP 只读 `[mcp]`，现在就不受影响。
- **读写工具改为共享包。** `hearth_config.go` 中的 `readHearthConfig`、`editHearthConfigTable`、`editHearthConfigValue`、`writeHearthConfig` 移到 `apps/desktop/internal/hearthconfig`，Runtime 和 Desktop 都调用它。两边都是真实调用方，符合 AGENTS.md 的共享规则。
- Desktop 只认自己的表名，同样忽略其他表。

## 6. 读取

- 新增 `UISettingsStore`（在 `apps/desktop/internal/app`），取代 `PreferenceStore` 中的配置部分。它保存最近一次有效的结果和对应的原始字节。
- 读取时机，字节没变就跳过：
  - Desktop 启动时，在创建窗口之前；
  - 窗口获得焦点时；
  - 打开设置时；
  - 每次写入之前。

  窗口获得焦点时重读，用户在编辑器里改完 `config.toml` 切回 Hearth，主题和字号就立即生效。改了字号时，已打开的编辑器和 Terminal 按 AGENTS.md 的要求就地应用，保留撤销记录、选区和 PTY 会话。
- **一个值不合法时，只影响这个值**：这一项退回默认值，其余照常；设置页在对应位置标出"`config.toml` 中的值无效"，并写明是哪个键。这和现在 `preferences.json` 逐字段恢复的行为一致：一个字段坏了，不会抹掉别的设置。
- **写了不认识的键时**：同样在设置页列出键名，不影响其他设置。拼错的键不会被悄悄忽略。
- **整个文件不是合法的 TOML 时**：继续用最近一次有效的结果；第一次启动就遇到时用默认值。设置页显示错误和文件路径，并拒绝 UI 写入，避免改坏用户正在编辑的文件。
- **文件不存在时**：全部用默认值。

## 7. 写入

- 界面每改一项，只改写这一个键（`editHearthConfigValue`）。改回默认值时删掉这个键；表里没有键了，就连表头一起删掉（Provider 方案里已有这条规则）。
- **连续调整的控件合并写入。** 修改在内存里立即生效，写盘等到操作停止 500ms 后或松手时。颜色选择器拖动时每移动一下都会调用一次修改，现在每次都重写整个 `preferences.json`；照搬到 `config.toml` 会让用户开着这个文件的编辑器不停重新加载。音量滑块已经是松手才保存（`OnValueCommit`），其余控件照此处理。退出前把还没写盘的修改写掉。
- **冲突时自动重试。** 磁盘内容已经变了（例如 Runtime 刚改了 Provider 设置），就重新读文件，对新内容重做这一个键的修改，最多重试三次。这和 Provider 设置不同：Provider 遇到冲突会让用户重新操作。原因是 UI 的修改只设置一个值，不依赖文件里的其他内容，重做的结果和用户的意图一样；Provider 表单则可能基于过时的内容提交。
- **重试不覆盖手改。** 重读后，如果这个键的值和 Desktop 上次读到的不同，说明用户在外部改了同一个键，以文件为准：不写入，界面改为显示文件里的值。
- Runtime 不受 Desktop 写入的影响：它判断 Provider 设置是否变化，比较的是解析后的设置而不是文件字节；它每次写入前都会重读文件，所以只在两次写入几乎同时发生时才会遇到冲突。
- 写入失败时（磁盘只读、文件是不合法的 TOML），修改在本次运行中照样生效，并报告错误，和现在 `PreferenceStore.UpdateChecked` 的行为一致。
- 写入在 Desktop 的后台 goroutine 中进行，结果用 `mygo.RunOnMain` 应用。

## 8. 状态文件

- `preferences.json` 去掉配置字段后，剩下的是状态，改名为 `desktop-state.json`。只剩状态的文件还叫 preferences，会让人以为改它能改设置。
- `shell.json` 不动：它本来就只有状态，并进来没有收益，只多一步升级。
- 读取规则不变：逐字段恢复，一个字段坏了不影响其他字段。
- 状态文件不面向手改，继续用 JSON，整个文件原子替换。

## 9. 升级

Desktop 启动时、读取设置之前执行一次：

1. `preferences.json` 或 `power-preferences.json` 存在时，把其中的配置字段转成第 3 节的键，写入 `config.toml`。只写和默认值不同的值，`config.toml` 中已经有的键不覆盖。
2. `shortcuts` 有内容时写入 `keybindings.json`；这个文件已经存在时不覆盖。
3. 把状态字段写入 `desktop-state.json`。
4. 删除 `preferences.json`、`power-preferences.json`。

- 顺序保证中途退出不丢数据：旧文件最后删除，下次启动会重做；第 1、2 步不覆盖已有的内容，所以重做不会把用户刚改的值改回去。
- `config.toml` 不是合法的 TOML 时，跳过升级、保留旧文件，这次运行先用旧文件里的值，设置页提示修复文件。
- 不需要备份：旧文件里的值都被原样转写，而且旧文件在转写成功之后才删除。

## 10. 已定的选择

- 模型选择器的排序和隐藏进 `config.toml` 的 `[model_picker.<实例>]`（第 3 节）。
- 快捷键单独放在 `keybindings.json`，`key` 用 `"cmd+shift+p"` 这样的字符串（第 4 节）。
- 默认外部应用用 `[open_in] default_app`，不做按项目覆盖（第 3 节）。
- 不加 `[desktop]` 命名空间（第 3 节）。

## 11. 代码改动

| 位置 | 改动 |
| --- | --- |
| `apps/desktop/internal/hearthconfig`（新） | 从 `runtime/hearth_config.go` 移来的读写函数；Runtime 改为调用它 |
| `apps/desktop/internal/app/preferences.go` | 拆成 `UISettingsStore`（`config.toml`）和状态存储（`desktop-state.json`）；TOML 和现有结构体互相转换；第 9 节的升级 |
| `apps/desktop/internal/app/power.go` | 改为读写 `UISettingsStore` |
| `apps/desktop/internal/shortcuts`、`apps/desktop/internal/app` | 读写 `keybindings.json`：`{ command, key }` 和现有覆盖结构互相转换，`key` 字符串的格式化和解析 |
| `apps/desktop/cmd/workbench` | `main.go` 在创建窗口前打开存储并执行升级；窗口获得焦点时重读并应用变化；设置页显示无效的值、未知的键和文件错误 |
| i18n | 设置页的"值无效"和文件错误文案，5 个语言 |

调用 `d.preferences.Current.X` 的地方尽量不改：`UISettingsStore` 继续提供同样的结构体，只是数据来自 `config.toml`。

## 12. 验证

测试只保留能证明产品假设的：

- **升级不丢设置**：用一份带非默认值的 `preferences.json`、`power-preferences.json` 升级，`config.toml` 里有对应的键，快捷键写进 `keybindings.json`，状态文件里有状态字段，旧文件删除；`config.toml` 中原有的注释、MCP 和 Provider 表不变。中途退出后再启动，结果相同，已有的键不被覆盖。
- **一个坏值不影响其他设置**：某个键写了非法值，只有这一项退回默认值；`keybindings.json` 里一条写错，其他快捷键照常生效。
- **快捷键按平台生效**：同一份 `keybindings.json` 在 Linux 上不套用 `macos` 下的组合键。
- **模型排序跟着实例走**：删除一个 Provider 实例后，它的 `[model_picker.<实例>]` 不报错；加回同一个 ID 的实例，排序恢复。
- **两个进程同时写不丢修改**：Runtime 写 Provider 设置和 Desktop 写主题交错发生时，两边的修改都在文件里。
- **重试不覆盖手改**：Desktop 写某个键时，文件里这个键已被外部改过，结果保留外部的值。
- **退出不丢修改**：合并写入还没到时间就退出，修改仍写进文件。
- **不合法的 TOML 不会被改写**：文件有语法错误时，界面修改不写盘，文件内容不变。
- **改回默认值不留痕迹**：设置改回默认值后，文件和修改前完全一样。

手动验证（dev 包）：用现有的数据目录升级；在编辑器里改 `config.toml` 的主题和字号，切回 Hearth 后立即生效，已打开的编辑器和 Terminal 保留状态；修改快捷键后重启仍然有效。

## 13. 实现记录

和第 11 节的不同：

- 没有拆成独立的 `UISettingsStore`。`internal/app` 中保留一个 `PreferenceStore`，同时管理 `config.toml`、`keybindings.json`、`desktop-state.json` 三个文件，调用方继续用 `d.preferences.Current.X` 和 `Update`。新加的接口：`Flush`、`Commit`、`Close`、`LoadFiles`、`ApplyReload`、`Reload`、`Problems`、`OnExternalEdit`。
- 文件读写都不在 UI 线程上：
  - `Update` 延迟 500ms 后在后台写盘；松手、回车或失去焦点时调用 `Commit`，立即在后台写盘。
  - 重读分两步：`LoadFiles` 在后台写掉待写内容、读取文件；`ApplyReload` 在主线程合并。重读期间有新的修改，就丢弃这次结果；期间有写盘，就再读一次。同时只跑一次重读。
  - 快捷键在主线程立即生效，在后台写盘；写盘失败时恢复原来的快捷键并提示（期间又改过就不恢复）。电源设置在电源服务自己的 goroutine 里写盘，失败时恢复原值，电源服务照旧拒绝这次修改。
  - 只有两处仍在主线程上读写文件：启动时（窗口还没创建）和退出时（必须写完才退出）。
- 写盘时某个键在文件里已被手改过，就保留文件里的值，并通知主线程重读，界面马上显示文件里的值。代码位置：`preference_store.go`（读写、合并写入、冲突重试）、`preferences_legacy.go`（第 9 节的升级）、`ui_settings_config.go`（键和字段的对应、校验）、`ui_keybindings.go`（`keybindings.json` 的读写）。
- `power.go` 不再读写文件，电源设置写进 `config.toml` 的 `[power]`。
- 设置页不在每个控件旁标注无效的值，而是在分区标题下列出问题，每条带键名（例如 `notifications.volume: invalid value`）。问题只显示在键所属的分区：`appearance`、`notifications` 各自的分区，`diff` 在 Git，`model_picker` 在 Provider，`keybindings.json` 在键盘快捷键，其余表在通用；整个文件无法读取时，显示在每个含有该文件设置的分区。
- 在快捷键页修改快捷键会重写当前平台的整组，组里无法识别的条目随之去掉；其他设置的写入不碰 `keybindings.json`。
- `keybindings.json` 中修饰键按 Cmd/Super、Ctrl、Alt、Shift 的顺序书写（`cmd+shift+k`），读取时不区分顺序和大小写。
- TOML 字符串由 go-toml 写成单引号形式（`theme = 'dark'`）。

已验证：`go build ./...`；`golangci-lint run ./apps/desktop/...`；`go test -race ./apps/desktop/...`。第 12 节的自动化场景都有测试，在 `internal/app/sidebar_preferences_test.go`。另做了两处变异检查：去掉"手改优先"判断，或去掉升级时"不覆盖已有键"的判断，对应的测试都会失败。

dev 包手动验证（2026-12-12）：
- 用现有数据目录升级：`preferences.json` 被删除；`config.toml` 原有的 `[chat]`、`[git.commit_message]` 不变，新增 `[appearance] palette = 'ayu'`；状态字段进了 `desktop-state.json`；默认值没有写入。
- 在外部改主题和界面字号后切回窗口，立即生效，设置页显示的是新值。
- 在设置页改代码字号，文件只多了 `code_size` 这一行，手写的双引号值保持原样；改回默认值后这一行被删掉。
- 写入非法值 `notifications.volume = "loud"`，设置页列出 `notifications.volume: invalid value`；删掉后重新打开设置页，列表消失。

- 在 `keybindings.json` 里加一条未知命令，问题只出现在键盘快捷键页，外观页没有。
- 旧版 `preferences.json` 带自定义快捷键时，升级生成 `{"macos": [{"command": "project.open", "key": "cmd+shift+k"}]}`，快捷键页显示 ⇧⌘K，快捷键没有写进 `desktop-state.json`。
- 在快捷键页把"上一个聊天"设为未绑定，文件写入 `"key": null`；退出重启后仍是未绑定。"全部恢复默认"后文件为 `{}`。
- 打开 Terminal 并运行命令、在编辑器里输入未保存的文字后，在外部把代码字号改为 18：编辑器和 Terminal 立即变大，草稿和光标都在，Terminal 输出保留并重新换行，同一个 shell 仍能执行命令，编辑器的撤销仍能撤回改字号之前的输入。

改为后台读写后的 dev 包验证（2026-12-12）：
- 在外部改主题后打开设置，页面显示新值。
- 先在外部把 `code_size` 改成 20（不触发重读），再在设置页改成 16：文件保留 20，写盘后输入框自动变成 20。
- 把 `keybindings.json` 换成目录让写盘失败，然后取消一个快捷键：出现"快捷键保存失败"提示，快捷键恢复为原来的 ⌘[。
- 没能验证"松手后立即写盘、不等 500ms"：工具调用的延迟远大于 500ms，测不出差别。

