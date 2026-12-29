import type { PrivacyTexts } from "./en";

export default {
  title: "隱私說明",
  description: "Hearth 在你的電腦上儲存什麼，應用程式和官網會連線到哪些服務。",
  updated: "最後更新：2026 年 12 月 29 日",
  intro:
    "使用 Hearth 不需要註冊 Hearth 帳戶。你的對話和程式碼不會傳送給我們，應用程式裡也沒有統計、廣告或追蹤程式碼。",
  sections: [
    {
      title: "儲存在你的電腦上",
      text: "對話、設定和檔案都儲存在你的電腦上。透過 SSH 工作時，那台主機上也會儲存一部分資料。MCP 服務的密鑰會加密儲存。",
    },
    {
      title: "傳送給其他服務的內容",
      text: "你傳送的訊息，以及智能體工作時讀取的內容，會傳送給你使用的模型供應商、MCP 服務和其他工具。應用程式還會連線到 GitHub 等服務，用來檢查更新，以及顯示剩餘額度、頭像和連結預覽，其中可能包含儲存庫名稱。在內建瀏覽器的網址列裡搜尋時，內容會傳送給 Google。各項服務適用其自己的隱私條款。",
    },
    {
      title: "這個網站",
      text: "本網站由 Cloudflare 提供存取，並用 Cloudflare Web Analytics 統計造訪情況，統計不使用 Cookie。安裝程式和版本資訊來自 GitHub。這兩家服務會看到你的 IP 位址，詳見 {cloudflare} 和 {github} 的隱私權說明。我們只用一個 Cookie 記住你選擇的語言。你在應用程式中登入外掛程式時，該服務傳回的登入結果會經過本網站轉到你電腦上的應用程式，我們不會儲存。",
    },
    {
      title: "聯絡我們",
      text: "Hearth 是開源專案，由 {maintainer} 維護。如果有隱私方面的問題，請在 {issues} 上提出。那裡的內容是公開的，請不要寫入個人資料。",
    },
  ],
} satisfies PrivacyTexts;
