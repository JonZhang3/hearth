import type { Messages } from "./en";

export default {
  title: "Hearth · 原生构建的 AI 工作台",
  description:
    "在一个窗口里使用 Codex、Claude Code 等五个智能体，让不同的任务同时推进。免费开源，支持 macOS、Windows 和 Linux。",
  header: {
    workspace: "工作台",
    parallel: "并行任务",
    workflow: "工作流",
    faq: "常见问题",
    download: "下载",
    menu: "导航菜单",
    language: "语言",
    theme: "主题",
    themes: { system: "跟随系统", light: "浅色", dark: "深色" },
  },
  hero: {
    tagline: "原生构建的 AI 工作台。",
    text: "在一个地方管理多个智能体，\n让不同的任务同时推进。",
    repository: "在 GitHub 上查看",
    terms: "免费开源 · macOS、Windows、Linux",
    greet: "和小火苗 Hearthling 打招呼",
  },
  download: {
    title: "开始使用 Hearth",
    button: "下载",
    buttonFor: "下载 {system} 版",
    installer: "下载 {system} {name} 版",
    others: "选择其他版本",
    commands: "也可以用命令行安装",
    unix: "macOS、Linux",
  },
  workbench: {
    label: "Hearth 桌面操作演示",
    window: "Atlas 示例项目，可切换文件、代码变更与终端",
    chapters: ["对话", "代码变更", "终端测试"],
    play: "播放演示",
    pause: "暂停演示",
    fullscreen: "全屏观看",
    exitFullscreen: "退出全屏",
    search: "搜索",
    newChat: "新聊天",
    projects: "项目",
    chat: "为命令面板添加快捷键",
    otherChat: "调整导航栏布局",
    workFolder: "我的工作",
    workChats: ["整理产品调研资料", "撰写版本更新说明", "分析用户反馈"],
    settings: "设置",
    uncommitted: "未提交的更改",
    files: "文件",
    sourceControl: "源代码管理",
    changes: "更改",
    unstaged: "未暂存的更改",
    message: "提交消息",
    stageAll: "暂存全部",
    terminal: "终端",
    request: "给命令面板加上 ⌘ K 快捷键，再补一个测试。",
    reply: "我先检查键盘事件，避免在输入文字时误触快捷键。",
    read: "读取了 3 个文件",
    changed: "修改了 2 个文件",
    summary: "已在 {file} 加入 ⌘ K。在输入框里打字时，命令面板不会弹出。",
    tests: "补了 5 个测试，可以在终端运行。",
    run: "演示运行 {command}",
    replay: "重新演示",
    placeholder: "来改变这个世界吧。输入 / 使用命令，@ 添加引用",
    commits: "提交",
    branches: "分支",
    remotes: "远程仓库",
    usage: "CPU 使用率与内存占用示例",
  },
  agents: {
    title: "换个搭档，\n接着聊。",
    choose: "选择智能体，查看交接示例",
    handoffTitle: "对话一起交接",
    handoffText: "同一个对话里换智能体，之前的消息、运行过的命令和改过的文件都会告诉下一位。",
    before: "已经定位到问题：搜索结果没有按相关度排序。",
    switched: "已从 {from} 切换到 {to}",
    after: "接着处理。先改排序，再补上测试。",
    quotaTitle: "额度看得见",
    quotaText: "剩余额度和重置时间直接显示。工作账户和个人账户分开管理，新任务用哪个由你决定。",
    work: "工作账户",
    personal: "个人账户",
    left: "剩余 {amount}",
    limit: "5 小时额度",
    reset: "工作账户将在 1 小时 20 分后重置",
    extensions: "MCP 服务和 Skills 也在 Hearth 里集中管理。",
  },
  parallel: {
    title: "多个任务，\n同时推进。",
    text: "同一个项目里，让 Codex 修复搜索问题，让 Claude Code 添加快捷键。为不同任务创建独立的 Git Worktree，分别保留各自的改动。",
    choose: "查看并行任务",
    tasks: [
      { title: "修复搜索结果排序", state: "测试通过", result: "8 项测试通过" },
      { title: "添加命令面板快捷键", state: "待审查", result: "2 个文件待审查" },
    ],
  },
  workflow: {
    title: "从想法到完成，\n都在一个窗口。",
    choose: "操作步骤",
    demo: "从对话编辑到远程工作的操作演示",
    steps: [
      { title: "对话与编辑", short: "对话", text: "说出想改的地方，让智能体直接编辑项目里的文件。" },
      {
        title: "终端与预览",
        short: "终端",
        text: "选一条项目命令启动，点开本地地址，直接在工作台里看效果。",
      },
      { title: "网页标注", short: "标注", text: "在预览里选中元素，直接告诉智能体哪里需要调整。" },
      { title: "审查与提交", short: "审查", text: "逐行核对改动，勾选需要的文件，提交到当前分支。" },
      {
        title: "远程工作区",
        short: "远程",
        text: "通过 SSH 打开远程项目。智能体和终端直接在远程主机上运行，断开连接也不会停下。",
      },
    ],
    request: "给首页的下载按钮加上 Apple 图标。",
    reply: "已加上 Apple 图标，可以预览了。",
    run: "运行并预览",
    preview: "预览 localhost:5173 并标注",
    button: "下载 macOS 版",
    annotate: "标注下载按钮",
    comment: "让图标和文字垂直居中。",
    commentDone: "图标和文字已居中对齐。",
    send: "发送标注",
    review: "查看改动",
    stage: "暂存 {file}",
    commit: "提交更改",
    committed: "✓ 已提交",
    replay: "重新演示当前步骤",
    previous: "上一步",
    next: "下一步",
  },
  browser: {
    title: "改完，\n自己打开看看。",
    text: "智能体可以直接操作内置浏览器：打开页面、点击、填表、截图，检查改动是否真的有效。页面就在旁边的标签页里，你也可以随时操作。",
    log: ["打开 localhost:5173/login", "填写邮箱和密码", "点击“登录”", "截图，确认已经登录"],
    signInTitle: "登录 Atlas",
    signIn: "登录",
    welcome: "你好，Jo",
    welcomeText: "周末去哪儿走走？",
  },
  tools: {
    title: "用着顺手。",
    resume: {
      title: "恢复已有会话",
      text: "之前在命令行里聊到一半的会话，可以在这里继续。",
      sessions: [
        { title: "修复登录页", when: "终端 · 昨天" },
        { title: "升级依赖", when: "终端 · 周一" },
      ],
      action: "恢复会话",
    },
    queue: {
      title: "消息排队",
      text: "任务还在运行，也能先写好下一条。",
      running: "正在修改 3 个文件",
      messages: ["再补一个测试", "更新 README"],
    },
    side: {
      title: "侧聊",
      text: "随时追问，不打断正在进行的任务。",
      question: "这个函数为什么要加锁？",
      running: "主对话继续运行",
    },
    branching: {
      title: "回退与分叉",
      text: "回到之前的消息重新开始，或另开一条思路。",
      fork: "分叉到新聊天",
      rewind: "回退到此处",
    },
    away: {
      title: "放心离开",
      text: "完成或需要你时发出通知，运行期间防止电脑自动休眠。",
      waiting: "等待批准",
      done: "已完成",
      awake: "运行时防止自动休眠",
    },
    simulator: {
      title: "iOS 模拟器",
      text: "在对话旁预览和操作 App。需要 Mac 和 Xcode。",
      app: "附近路线",
    },
  },
  faq: {
    title: "常见问题",
    items: [
      {
        question: "Hearth 是什么？",
        answer:
          "Hearth 是一个原生 AI 工作台。你可以在这里管理多个智能体，安排任务，查看进展，检查它们完成的工作。",
      },
      {
        question: "已经在用 Claude Code 或 Codex，为什么还需要 Hearth？",
        answer:
          "在 Hearth 中，你可以把不同项目的对话放在一起管理。切换任务时，相关文件、终端和改动都在对应的工作空间里。",
      },
      {
        question: "和 Codex、Claude 的官方桌面应用有什么不同？",
        answer:
          "官方桌面应用主要围绕自家的智能体。Hearth 把不同厂商的智能体放在同一个窗口里，共用项目、文件、终端和改动，也可以在一个对话里换另一个智能体接着做。",
      },
      {
        question: "支持哪些智能体？",
        answer:
          "目前支持 Codex、Claude Code、OpenCode、Pi 和 Antigravity CLI。可用的模型和工具取决于智能体及其服务商。",
      },
      {
        question: "换智能体时，哪些内容会带过去？",
        answer:
          "之前的消息、最近运行的命令和改过的文件名会交给新的智能体。切换后，之前的消息不能再编辑或回退。目前只能在本地项目的对话里切换，并且需要等当前任务结束，SSH 项目和侧聊不支持。",
      },
      {
        question: "命令行里已有的会话能继续吗？",
        answer: "可以。Hearth 会列出当前项目目录下可以恢复的智能体会话，选择一个就能接着聊。",
      },
      {
        question: "能沿用已有的账号和订阅吗？",
        answer:
          "可以使用智能体支持的账号登录或 API 配置。已有订阅能否使用、包含哪些模型和额度，以对应服务商的规则为准。",
      },
      {
        question: "使用 Hearth 需要付费吗？",
        answer:
          "Hearth 的源代码按 Apache 2.0 许可证开放，可以自行构建和使用。第三方模型的订阅和 API 调用可能单独计费。",
      },
      {
        question: "我的文件会离开电脑吗？",
        answer:
          "可以在本地打开项目。调用云端模型、连接远程主机或使用外部工具时，相关内容可能会发送至相应服务，具体取决于你的配置和操作。",
      },
      {
        question: "可以打开已有的项目吗？",
        answer: "可以打开本地文件夹或 Git 仓库，也可以克隆远程仓库，继续使用已有的 Worktree。",
      },
      {
        question: "如何让多个智能体同时处理不同任务？",
        answer:
          "为每项任务新建对话。需要同时修改一个仓库的不同分支时，可以为它们创建独立的 Git Worktree，让改动分别保存在各自的目录里。",
      },
      {
        question: "一定要使用 Git 或 GitHub 吗？",
        answer: "普通对话和本地文件夹不需要 GitHub 账号。要使用分支、Worktree 和提交功能，需要 Git 仓库。",
      },
      {
        question: "切换对话后，运行中的任务会停止吗？",
        answer:
          "切换对话不会停止原来的任务和终端。关闭对话时，如果还有正在运行的服务或未保存的文件，Hearth 会先请你确认。",
      },
      {
        question: "能连接远程服务器吗？",
        answer:
          "可以。配置 SSH 连接后，就能在工作台里打开远程项目、浏览文件和运行命令。智能体和终端直接在远程主机上运行，断开连接后也会继续。使用前需要在那台主机上安装并登录智能体。",
      },
      {
        question: "支持哪些操作系统？",
        answer:
          "支持 macOS、Windows 和 Linux，都提供 x64 和 ARM64 版本。Windows 安装包暂未签名，安装时如果出现警告，请依次选择“更多信息”和“仍要运行”。",
      },
    ],
  },
} satisfies Messages;
