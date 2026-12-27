import type { Messages } from "./en";

export default {
  title: "Hearth · 原生打造的 AI 工作台",
  description:
    "在一個視窗裡使用 Codex、Claude Code 等五個智能體，讓不同的任務同時推進。免費開源，支援 macOS、Windows 和 Linux。",
  header: {
    workspace: "工作台",
    parallel: "並行任務",
    workflow: "工作流程",
    faq: "常見問題",
    download: "下載",
    menu: "導覽選單",
    language: "語言",
    theme: "主題",
    themes: { system: "跟隨系統", light: "淺色", dark: "深色" },
  },
  hero: {
    tagline: "原生打造的 AI 工作台。",
    text: "在一個地方管理多個智能體，\n讓不同的任務同時推進。",
    repository: "在 GitHub 上查看",
    terms: "免費開源 · macOS、Windows、Linux",
    greet: "和小火苗 Hearthling 打招呼",
  },
  download: {
    title: "開始使用 Hearth",
    button: "下載",
    buttonFor: "下載 {system} 版",
    installer: "下載 {system} {name} 版",
    others: "選擇其他版本",
    commands: "也可以用命令列安裝",
    unix: "macOS、Linux",
  },
  workbench: {
    label: "Hearth 桌面操作示範",
    window: "Atlas 範例專案，可切換檔案、程式碼變更與終端機",
    chapters: ["對話", "程式碼變更", "終端機測試"],
    play: "播放示範",
    pause: "暫停示範",
    fullscreen: "全螢幕觀看",
    exitFullscreen: "結束全螢幕",
    search: "搜尋",
    newChat: "新增聊天",
    projects: "專案",
    chat: "為命令面板新增快速鍵",
    otherChat: "調整導覽列版面",
    workFolder: "我的工作",
    workChats: ["整理產品調查資料", "撰寫版本更新說明", "分析使用者意見"],
    settings: "設定",
    uncommitted: "未提交的變更",
    files: "檔案",
    sourceControl: "原始碼控制",
    changes: "變更",
    unstaged: "未暫存的變更",
    message: "提交訊息",
    stageAll: "全部暫存",
    terminal: "終端機",
    request: "幫命令面板加上 ⌘ K 快速鍵，再補一個測試。",
    reply: "我先檢查鍵盤事件，避免在輸入文字時誤觸快速鍵。",
    read: "讀取了 3 個檔案",
    changed: "修改了 2 個檔案",
    summary: "已在 {file} 加入 ⌘ K。在輸入框裡打字時，命令面板不會彈出。",
    tests: "補了 5 個測試，可以在終端機執行。",
    run: "示範執行 {command}",
    replay: "重新示範",
    placeholder: "來改變這個世界吧。輸入 / 使用命令，@ 加入引用",
    commits: "提交",
    branches: "分支",
    remotes: "遠端儲存庫",
    usage: "CPU 使用率與記憶體用量範例",
  },
  agents: {
    title: "換個搭檔，\n接著聊。",
    choose: "選擇智能體，查看交接範例",
    handoffTitle: "對話一起交接",
    handoffText: "同一個對話裡換智能體，之前的訊息、執行過的命令和改過的檔案都會告訴下一位。",
    before: "已經找到問題：搜尋結果沒有依相關度排序。",
    switched: "已從 {from} 切換至 {to}",
    after: "接著處理。先改排序，再補上測試。",
    quotaTitle: "額度看得見",
    quotaText: "剩餘額度和重設時間直接顯示。工作帳戶和個人帳戶分開管理，新任務用哪個由你決定。",
    work: "工作帳戶",
    personal: "個人帳戶",
    left: "剩餘 {amount}",
    limit: "5 小時額度",
    reset: "工作帳戶將在 1 小時 20 分後重設",
    extensions: "MCP 伺服器和 Skills 也在 Hearth 裡集中管理。",
  },
  parallel: {
    title: "多個任務，\n同時推進。",
    text: "同一個專案裡，讓 Codex 修正搜尋問題，讓 Claude Code 新增快速鍵。為不同任務建立獨立的 Git Worktree，分別保留各自的變更。",
    choose: "查看並行任務",
    tasks: [
      { title: "修正搜尋結果排序", state: "測試通過", result: "8 項測試通過" },
      { title: "新增命令面板快速鍵", state: "待審查", result: "2 個檔案待審查" },
    ],
  },
  workflow: {
    title: "從想法到完成，\n都在一個視窗。",
    choose: "操作步驟",
    demo: "從對話編輯到遠端工作的操作示範",
    steps: [
      { title: "對話與編輯", short: "對話", text: "說出想改的地方，讓智能體直接編輯專案裡的檔案。" },
      {
        title: "終端機與預覽",
        short: "終端機",
        text: "選一條專案命令啟動，點開本機網址，直接在工作台裡看效果。",
      },
      { title: "網頁標註", short: "標註", text: "在預覽裡選取元素，直接告訴智能體哪裡需要調整。" },
      { title: "審查與提交", short: "審查", text: "逐行核對變更，勾選需要的檔案，提交到目前的分支。" },
      {
        title: "遠端工作區",
        short: "遠端",
        text: "透過 SSH 開啟遠端專案。智能體和終端機直接在遠端主機上執行，中斷連線也不會停下。",
      },
    ],
    request: "幫首頁的下載按鈕加上 Apple 圖示。",
    reply: "已加上 Apple 圖示，可以預覽了。",
    run: "執行並預覽",
    preview: "預覽 localhost:5173 並標註",
    button: "下載 macOS 版",
    annotate: "標註下載按鈕",
    comment: "讓圖示和文字垂直置中。",
    commentDone: "圖示和文字已置中對齊。",
    send: "傳送標註",
    review: "查看變更",
    stage: "暫存 {file}",
    commit: "提交變更",
    committed: "✓ 已提交",
    replay: "重新示範目前步驟",
    previous: "上一步",
    next: "下一步",
  },
  browser: {
    title: "改完，\n自己打開看看。",
    text: "智能體可以直接操作內建瀏覽器：開啟頁面、點擊、填表、截圖，檢查變更是否真的有效。頁面就在旁邊的分頁裡，你也可以隨時操作。",
    log: ["開啟 localhost:5173/login", "填寫電子郵件和密碼", "點擊「登入」", "截圖，確認已經登入"],
    signInTitle: "登入 Atlas",
    signIn: "登入",
    welcome: "你好，Jo",
    welcomeText: "週末去哪裡走走？",
  },
  tools: {
    title: "用著順手。",
    resume: {
      title: "恢復工作階段",
      text: "之前在命令列裡聊到一半的工作階段，可以在這裡繼續。",
      sessions: [
        { title: "修正登入頁", when: "終端機 · 昨天" },
        { title: "升級套件", when: "終端機 · 週一" },
      ],
      action: "恢復工作階段",
    },
    queue: {
      title: "訊息排隊",
      text: "任務還在執行，也能先寫好下一則。",
      running: "正在修改 3 個檔案",
      messages: ["再補一個測試", "更新 README"],
    },
    side: {
      title: "側聊",
      text: "隨時追問，不打斷正在進行的任務。",
      question: "這個函式為什麼要加鎖？",
      running: "主對話繼續執行",
    },
    branching: {
      title: "回退與分叉",
      text: "回到之前的訊息重新開始，或另開一條思路。",
      fork: "分叉到新聊天",
      rewind: "回退到此處",
    },
    away: {
      title: "放心離開",
      text: "完成或需要你時發出通知，執行期間防止電腦自動睡眠。",
      waiting: "等待核准",
      done: "已完成",
      awake: "執行時防止自動睡眠",
    },
    simulator: {
      title: "iOS 模擬器",
      text: "在對話旁預覽和操作 App。需要 Mac 和 Xcode。",
      app: "附近路線",
    },
  },
  faq: {
    title: "常見問題",
    items: [
      {
        question: "Hearth 是什麼？",
        answer:
          "Hearth 是一個原生 AI 工作台。你可以在這裡管理多個智能體，安排任務，查看進度，檢查它們完成的工作。",
      },
      {
        question: "已經在用 Claude Code 或 Codex，為什麼還需要 Hearth？",
        answer:
          "在 Hearth 中，你可以把不同專案的對話放在一起管理。切換任務時，相關檔案、終端機和變更都在對應的工作空間裡。",
      },
      {
        question: "和 Codex、Claude 的官方桌面應用程式有什麼不同？",
        answer:
          "官方桌面應用程式主要圍繞自家的智能體。Hearth 把不同廠商的智能體放在同一個視窗裡，共用專案、檔案、終端機和變更，也可以在一個對話裡換另一個智能體接著做。",
      },
      {
        question: "支援哪些智能體？",
        answer:
          "目前支援 Codex、Claude Code、OpenCode、Pi 和 Antigravity CLI。可用的模型和工具取決於智能體及其服務供應商。",
      },
      {
        question: "換智能體時，哪些內容會帶過去？",
        answer:
          "之前的訊息、最近執行的命令和改過的檔案名稱會交給新的智能體。切換後，之前的訊息不能再編輯或回退。目前只能在本機專案的對話裡切換，並且需要等目前任務結束，SSH 專案和側聊不支援。",
      },
      {
        question: "命令列裡已有的工作階段能繼續嗎？",
        answer: "可以。Hearth 會列出目前專案目錄下可以恢復的智能體工作階段，選擇一個就能接著聊。",
      },
      {
        question: "能沿用已有的帳戶和訂閱嗎？",
        answer:
          "可以使用智能體支援的帳戶登入或 API 設定。已有訂閱能否使用、包含哪些模型和額度，以對應服務供應商的規則為準。",
      },
      {
        question: "使用 Hearth 需要付費嗎？",
        answer:
          "Hearth 的原始碼依 Apache 2.0 授權條款開放，可以自行建置和使用。第三方模型的訂閱和 API 呼叫可能另外計費。",
      },
      {
        question: "我的檔案會離開電腦嗎？",
        answer:
          "可以在本機開啟專案。呼叫雲端模型、連線遠端主機或使用外部工具時，相關內容可能會傳送至相應服務，具體取決於你的設定和操作。",
      },
      {
        question: "可以開啟已有的專案嗎？",
        answer: "可以開啟本機資料夾或 Git 儲存庫，也可以複製遠端儲存庫，繼續使用已有的 Worktree。",
      },
      {
        question: "如何讓多個智能體同時處理不同任務？",
        answer:
          "為每項任務新增對話。需要同時修改一個儲存庫的不同分支時，可以為它們建立獨立的 Git Worktree，讓變更分別儲存在各自的目錄裡。",
      },
      {
        question: "一定要使用 Git 或 GitHub 嗎？",
        answer: "一般對話和本機資料夾不需要 GitHub 帳戶。要使用分支、Worktree 和提交功能，需要 Git 儲存庫。",
      },
      {
        question: "切換對話後，執行中的任務會停止嗎？",
        answer:
          "切換對話不會停止原來的任務和終端機。關閉對話時，如果還有正在執行的服務或未儲存的檔案，Hearth 會先請你確認。",
      },
      {
        question: "能連線遠端伺服器嗎？",
        answer:
          "可以。設定 SSH 連線後，就能在工作台裡開啟遠端專案、瀏覽檔案和執行命令。智能體和終端機直接在遠端主機上執行，中斷連線後也會繼續。使用前需要在那台主機上安裝並登入智能體。",
      },
      {
        question: "支援哪些作業系統？",
        answer:
          "支援 macOS、Windows 和 Linux，都提供 x64 和 ARM64 版本。Windows 安裝程式暫未簽署，安裝時如果出現警告，請依序選擇「其他資訊」和「仍要執行」。",
      },
    ],
  },
} satisfies Messages;
