// Command generate converts the reference i18next catalogs to native ICU messages.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/egoist/mygo/i18n"
)

var interpolation = regexp.MustCompile(`\{\{\s*([A-Za-z][A-Za-z0-9]*)\s*\}\}`)
var words = regexp.MustCompile(`[^A-Za-z0-9]+`)

// Native's Terminal menu offers two browser destinations as short labels.
var terminalBrowserDestinations = map[string][2]string{
	"en":    {"In-App Browser", "System Browser"},
	"zh-CN": {"应用内浏览器", "系统浏览器"},
	"zh-TW": {"應用程式內瀏覽器", "系統瀏覽器"},
	"zh-HK": {"應用程式內瀏覽器", "系統瀏覽器"},
	"ja":    {"アプリ内ブラウザー", "システムブラウザー"},
}

var elapsedCopy = map[string]struct{ label, pair, seconds, minutes, hours string }{
	"en":    {"Elapsed: {duration}", "{major} {minor}", "{count, plural, one {1 second} other {# seconds}}", "{count, plural, one {1 minute} other {# minutes}}", "{count, plural, one {1 hour} other {# hours}}"},
	"zh-CN": {"用时 {duration}", "{major} {minor}", "{count}秒", "{count}分钟", "{count}小时"},
	"zh-TW": {"用時 {duration}", "{major} {minor}", "{count}秒", "{count}分鐘", "{count}小時"},
	"zh-HK": {"用時 {duration}", "{major} {minor}", "{count}秒", "{count}分鐘", "{count}小時"},
	"ja":    {"所要時間 {duration}", "{major}{minor}", "{count}秒", "{count}分", "{count}時間"},
}

var reviewCopy = map[string][3]string{
	"en":    {"{count, plural, one {1 comment} other {# comments}}", "{count, plural, one {Show 1 more comment} other {Show # more comments}}", "Show fewer comments"},
	"zh-CN": {"{count} 条评论", "再显示 {count} 条评论", "收起评论"},
	"zh-TW": {"{count} 則評論", "再顯示 {count} 則評論", "收合評論"},
	"zh-HK": {"{count} 則評論", "再顯示 {count} 則評論", "收起評論"},
	"ja":    {"コメント {count} 件", "さらに {count} 件表示", "コメントを折りたたむ"},
}

// providerAccountCopy names a managed account without exposing its email:
// a numbered fallback label and a phrase for "this account" in sentences.
var providerAccountCopy = map[string]struct{ unnamed, this string }{
	"en":    {"Account {index}", "this account"},
	"zh-CN": {"账户 {index}", "此账户"},
	"zh-TW": {"帳戶 {index}", "此帳戶"},
	"zh-HK": {"帳戶 {index}", "此帳戶"},
	"ja":    {"アカウント {index}", "このアカウント"},
}

// providerUsageNotStartedCopy describes a Claude quota window that has not
// started: its clock begins with the next message sent on that account.
var providerUsageNotStartedCopy = map[string]struct{ full, short string }{
	"en":    {"Starts with your first message", "not started"},
	"zh-CN": {"发送首条消息后开始计时", "未开始"},
	"zh-TW": {"傳送第一則訊息後開始計時", "未開始"},
	"zh-HK": {"傳送第一則訊息後開始計時", "未開始"},
	"ja":    {"最初のメッセージで計測開始", "未開始"},
}

// nativeCopy holds messages only the Native desktop shows, keyed like the
// reference catalogs, across Project settings, Chats, navigation, Quick
// Search and commands. A removed Worktree keeps its Chats as read-only
// transcripts.
var nativeCopy = map[string]map[string]string{
	"chat.failure.freeUsageLimit":         {"en": "OpenCode’s free usage limit has been reached. Switch to a model with available quota and try again.", "zh-CN": "OpenCode 免费额度已用尽。请切换到有可用额度的模型后重试。", "zh-TW": "OpenCode 免費額度已用盡。請切換至仍有可用額度的模型後重試。", "zh-HK": "OpenCode 免費額度已用盡。請切換至仍有可用額度的模型後重試。", "ja": "OpenCode の無料利用枠の上限に達しました。利用枠が残っているモデルに切り替えて、もう一度お試しください。"},
	"chat.failure.outcomeUnknown":         {"en": "OpenCode could not confirm the outcome. Check the session before retrying.", "zh-CN": "无法确认 OpenCode 是否已执行此请求。请先检查会话记录，再决定是否重试。", "zh-TW": "無法確認 OpenCode 是否已執行此請求。請先檢查工作階段記錄，再決定是否重試。", "zh-HK": "無法確認 OpenCode 是否已執行此請求。請先檢查工作階段記錄，再決定是否重試。", "ja": "OpenCode がリクエストを実行したか確認できません。再試行する前にセッションの履歴を確認してください。"},
	"fileExplorer.revealFiltered":         {"en": "Enable “{setting}” in File Explorer to see this folder.", "zh-CN": "请在文件浏览器中启用「{setting}」以查看此目录。", "zh-TW": "請在檔案總管中啟用「{setting}」以查看此資料夾。", "zh-HK": "請在檔案總管中啟用「{setting}」以查看此資料夾。", "ja": "このフォルダーを表示するには、ファイルエクスプローラーで「{setting}」を有効にしてください。"},
	"chat.modelChanged":                   {"en": "Model changed from {previous} to {current}.", "zh-CN": "模型已从 {previous} 更改为 {current}。", "zh-TW": "模型已從 {previous} 變更為 {current}。", "zh-HK": "模型已由 {previous} 更改為 {current}。", "ja": "モデルを {previous} から {current} に変更しました。"},
	"projectSettings.worktrees":           {"en": "Worktrees", "zh-CN": "工作树", "zh-TW": "工作樹", "zh-HK": "工作樹", "ja": "ワークツリー"},
	"projectSettings.mainWorktree":        {"en": "Main", "zh-CN": "主工作树", "zh-TW": "主工作樹", "zh-HK": "主工作樹", "ja": "メイン"},
	"projectSettings.worktreeActions":     {"en": "Worktree actions", "zh-CN": "工作树操作", "zh-TW": "工作樹操作", "zh-HK": "工作樹操作", "ja": "ワークツリーの操作"},
	"projectSettings.noSsh":               {"en": "No SSH hosts are bound to this project.", "zh-CN": "此项目尚未绑定 SSH 主机。", "zh-TW": "此專案尚未綁定 SSH 主機。", "zh-HK": "此專案尚未綁定 SSH 主機。", "ja": "このプロジェクトに SSH ホストは設定されていません。"},
	"projectSettings.noScripts":           {"en": "No commands yet.", "zh-CN": "暂无命令。", "zh-TW": "尚無命令。", "zh-HK": "尚無命令。", "ja": "コマンドはまだありません。"},
	"projectSettings.manageScripts":       {"en": "Manage commands", "zh-CN": "管理命令", "zh-TW": "管理命令", "zh-HK": "管理命令", "ja": "コマンドを管理"},
	"projectSettings.dangerZone":          {"en": "Danger zone", "zh-CN": "危险操作", "zh-TW": "危險操作", "zh-HK": "危險操作", "ja": "危険な操作"},
	"projectSettings.removeProjectHint":   {"en": "Hide this project from Hearth. Its Chats are kept and come back when you add the folder again.", "zh-CN": "从 Hearth 中移除此项目。聊天记录会保留，重新添加此目录即可恢复。", "zh-TW": "從 Hearth 中移除此專案。聊天記錄會保留，重新加入此目錄即可恢復。", "zh-HK": "從 Hearth 中移除此專案。聊天記錄會保留，重新加入此目錄即可恢復。", "ja": "このプロジェクトを Hearth から削除します。チャットは保持され、フォルダを再度追加すると復元されます。"},
	"navigation.removeProjectDescription": {"en": "Remove {name} from the current app? Files, Git worktrees and Chats are kept. Add the folder again to restore it.", "zh-CN": "从当前应用中移除 {name}？磁盘文件、Git worktree 和聊天记录都会保留，重新添加此目录即可恢复。", "zh-TW": "從目前應用程式中移除 {name}？磁碟檔案、Git worktree 和聊天記錄都會保留，重新加入此目錄即可恢復。", "zh-HK": "從目前應用程式中移除 {name}？磁碟檔案、Git worktree 和聊天記錄都會保留，重新加入此目錄即可恢復。", "ja": "現在のアプリから {name} を削除しますか？ディスク上のファイル、Git worktree、チャットは保持され、フォルダを再度追加すると復元されます。"},
	"chatDetails.removed":                 {"en": "Worktree removed", "zh-CN": "工作树已删除", "zh-TW": "工作樹已刪除", "zh-HK": "工作樹已刪除", "ja": "ワークツリーは削除済みです"},
	"worktree.missingTerminalsClosed":     {"en": "The worktree folder no longer exists. Closed {count} terminals.", "zh-CN": "工作树目录已不存在，已关闭 {count} 个终端。", "zh-TW": "工作樹目錄已不存在，已關閉 {count} 個終端機。", "zh-HK": "工作樹目錄已不存在，已關閉 {count} 個終端機。", "ja": "ワークツリーのフォルダが見つからないため、{count} 個のターミナルを閉じました。"},
	"shortcuts.commands.chat_previous":    {"en": "Previous Chat", "zh-CN": "上一个聊天", "zh-TW": "上一個聊天", "zh-HK": "上一個聊天", "ja": "前のチャット"},
	"shortcuts.commands.chat_next":        {"en": "Next Chat", "zh-CN": "下一个聊天", "zh-TW": "下一個聊天", "zh-HK": "下一個聊天", "ja": "次のチャット"},
	"shortcuts.commands.chat_index":       {"en": "Go to Chat 1–9", "zh-CN": "跳转到聊天 1–9", "zh-TW": "跳至聊天 1–9", "zh-HK": "跳至聊天 1–9", "ja": "チャット 1–9 に移動"},
	"quickSearch.description":             {"en": "Search tabs and files in the current worktree, or jump to Chats, Projects and commands.", "zh-CN": "搜索当前工作树的标签页和文件，或跳转到聊天、项目与命令。", "zh-TW": "搜尋目前工作樹的分頁和檔案，或跳轉至聊天、專案與命令。", "zh-HK": "搜尋目前工作樹的分頁和檔案，或跳轉至聊天、專案與命令。", "ja": "現在のワークツリーのタブとファイルを検索するか、チャット、プロジェクト、コマンドに移動します。"},
	"github.project":                      {"en": "Project", "zh-CN": "项目", "zh-TW": "專案", "zh-HK": "專案", "ja": "プロジェクト"},
	"projectAdd.cloneFromUrl":             {"en": "Clone from URL", "zh-CN": "从 URL 克隆", "zh-TW": "從 URL 複製", "zh-HK": "從 URL 複製", "ja": "URL からクローン"},
	"projectAdd.gitDescription":           {"en": "Clone a remote Git repository", "zh-CN": "克隆远程 Git 仓库", "zh-TW": "複製遠端 Git 儲存庫", "zh-HK": "複製遠端 Git 儲存庫", "ja": "リモートの Git リポジトリをクローン"},
	"chat.emptyTitle":                     {"en": "What should we build in <project/>?", "zh-CN": "我们要在 <project/> 中构建什么？", "zh-TW": "我們要在 <project/> 中建構什麼？", "zh-HK": "我們要在 <project/> 中建立甚麼？", "ja": "<project/> で何を作りましょうか？"},
	"chat.contextLocked":                  {"en": "This Chat has started, so its project and worktree can't change.", "zh-CN": "对话已开始，无法更改项目或工作树。", "zh-TW": "對話已開始，無法變更專案或工作樹。", "zh-HK": "對話已開始，無法更改專案或工作樹。", "ja": "会話が始まっているため、プロジェクトとワークツリーは変更できません。"},
	"chat.searchProjects":                 {"en": "Search projects", "zh-CN": "搜索项目", "zh-TW": "搜尋專案", "zh-HK": "搜尋專案", "ja": "プロジェクトを検索"},
	"navigation.referenceLocal":           {"en": "Local", "zh-CN": "本地", "zh-TW": "本機", "zh-HK": "本機", "ja": "ローカル"},
	"navigation.referenceRemote":          {"en": "Remote", "zh-CN": "远程", "zh-TW": "遠端", "zh-HK": "遠端", "ja": "リモート"},
	"navigation.referenceWorktree":        {"en": "Worktree · {name}", "zh-CN": "工作树 · {name}", "zh-TW": "工作樹 · {name}", "zh-HK": "工作樹 · {name}", "ja": "ワークツリー · {name}"},
	"worktreeCreate.addSsh":               {"en": "Add SSH host", "zh-CN": "添加 SSH 主机", "zh-TW": "新增 SSH 主機", "zh-HK": "新增 SSH 主機", "ja": "SSH ホストを追加"},
	"worktreeCreate.runOn":                {"en": "Runs on", "zh-CN": "运行于", "zh-TW": "執行於", "zh-HK": "執行於", "ja": "実行場所"},
	"worktreeCreate.source":               {"en": "Create from", "zh-CN": "创建来源", "zh-TW": "建立來源", "zh-HK": "建立來源", "ja": "作成元"},
	"worktreeCreate.advanced":             {"en": "More", "zh-CN": "更多", "zh-TW": "更多", "zh-HK": "更多", "ja": "その他"},
	"chat.searchWorktrees":                {"en": "Search worktrees and branches", "zh-CN": "搜索工作树和分支", "zh-TW": "搜尋工作樹和分支", "zh-HK": "搜尋工作樹和分支", "ja": "ワークツリーとブランチを検索"},
	"chat.noWorktrees":                    {"en": "No matching worktrees.", "zh-CN": "没有匹配的工作树。", "zh-TW": "沒有符合的工作樹。", "zh-HK": "沒有符合的工作樹。", "ja": "一致するワークツリーがありません。"},
	"chat.createOrCheckoutBranch":         {"en": "Create or check out a branch…", "zh-CN": "创建或检出新分支…", "zh-TW": "建立或檢出新分支…", "zh-HK": "建立或檢出新分支…", "ja": "ブランチを作成またはチェックアウト…"},
	"chat.playLogoAnimation":              {"en": "Play flame animation", "zh-CN": "播放火焰动画", "zh-TW": "播放火焰動畫", "zh-HK": "播放火焰動畫", "ja": "炎のアニメーションを再生"},
	"chat.stopLogoAnimation":              {"en": "Stop flame animation", "zh-CN": "停止火焰动画", "zh-TW": "停止火焰動畫", "zh-HK": "停止火焰動畫", "ja": "炎のアニメーションを停止"},
	"chat.landingTitle":                   {"en": "What do you want to build?", "zh-CN": "你想构建什么？", "zh-TW": "你想打造什麼？", "zh-HK": "你想構建甚麼？", "ja": "何を作りましょうか？"},
	"chat.landingNoProject":               {"en": "Add a project to start your first Chat.", "zh-CN": "添加一个项目，开始你的第一个聊天。", "zh-TW": "新增一個專案，開始你的第一個聊天。", "zh-HK": "新增一個專案，開始你的第一個聊天。", "ja": "プロジェクトを追加して、最初のチャットを始めましょう。"},
	"chat.landingChooseProject":           {"en": "Choose a project in the sidebar to start a Chat, or add a new one.", "zh-CN": "从左侧选择一个项目开始聊天，或添加新项目。", "zh-TW": "從左側選擇一個專案開始聊天，或新增專案。", "zh-HK": "從左側選擇一個專案開始聊天，或新增專案。", "ja": "サイドバーでプロジェクトを選んでチャットを始めるか、新しく追加してください。"},
	"chat.landingUnavailable":             {"en": "This worktree is unavailable. Choose another project or Chat in the sidebar.", "zh-CN": "此工作树暂时不可用，请从左侧选择其他项目或聊天。", "zh-TW": "此工作樹暫時無法使用，請從左側選擇其他專案或聊天。", "zh-HK": "此工作樹暫時無法使用，請從左側選擇其他專案或聊天。", "ja": "このワークツリーは利用できません。サイドバーで別のプロジェクトかチャットを選んでください。"},
	"quickSearch.groups.chats":            {"en": "Chats", "zh-CN": "聊天", "zh-TW": "聊天", "zh-HK": "聊天", "ja": "チャット"},
	"chat.worktreeRemovedTitle":           {"en": "This Chat's worktree was removed", "zh-CN": "此聊天所在的工作树已删除", "zh-TW": "此聊天所在的工作樹已刪除", "zh-HK": "此聊天所在的工作樹已刪除", "ja": "このチャットのワークツリーは削除されました"},
	"chat.worktreeRemovedDescription":     {"en": "You can still read this conversation, but it can't continue.", "zh-CN": "仍可查看聊天记录，但无法继续对话。", "zh-TW": "仍可檢視聊天記錄，但無法繼續對話。", "zh-HK": "仍可檢視聊天記錄，但無法繼續對話。", "ja": "会話は閲覧できますが、続けることはできません。"},
	"navigation.worktreeLocked":           {"en": "Another tool has locked this worktree, so its directory can't be deleted. Clear “Delete worktree directory” to remove it from Hearth only.", "zh-CN": "此工作树已被其他工具锁定，无法删除其目录。取消勾选“删除工作树目录”即可只从应用中移除。", "zh-TW": "此工作樹已被其他工具鎖定，無法刪除其目錄。取消勾選「刪除工作樹目錄」即可只從應用程式中移除。", "zh-HK": "此工作樹已被其他工具鎖定，無法刪除其目錄。取消剔選「刪除工作樹目錄」即可只從應用程式中移除。", "ja": "別のツールがこのワークツリーをロックしているため、ディレクトリを削除できません。「ワークツリーディレクトリを削除」をオフにすると、Hearth からのみ削除できます。"},
	"navigation.newConversation":          {"en": "New…", "zh-CN": "新建…", "zh-TW": "新增…", "zh-HK": "新增…", "ja": "新規作成…"},
	"scripts.run":                         {"en": "Run {name}", "zh-CN": "运行 {name}", "zh-TW": "執行 {name}", "zh-HK": "執行 {name}", "ja": "{name} を実行"},
	"scripts.restart":                     {"en": "Restart {name}", "zh-CN": "重启 {name}", "zh-TW": "重新啟動 {name}", "zh-HK": "重新啟動 {name}", "ja": "{name} を再起動"},
	"scripts.showOutput":                  {"en": "Show output of {name}", "zh-CN": "查看 {name} 的输出", "zh-TW": "檢視 {name} 的輸出", "zh-HK": "檢視 {name} 的輸出", "ja": "{name} の出力を表示"},
	"scripts.manage":                      {"en": "Manage commands…", "zh-CN": "管理命令…", "zh-TW": "管理命令…", "zh-HK": "管理命令…", "ja": "コマンドを管理…"},
	"scripts.state.exited":                {"en": "Exited · code {code}", "zh-CN": "已退出 · 代码 {code}", "zh-TW": "已結束 · 代碼 {code}", "zh-HK": "已結束 · 代碼 {code}", "ja": "終了 · コード {code}"},
	"scripts.state.stopped":               {"en": "Stopped", "zh-CN": "已停止", "zh-TW": "已停止", "zh-HK": "已停止", "ja": "停止済み"},
	"scripts.deleteRunning":               {"en": "It is still running and will keep running after it is deleted.", "zh-CN": "命令仍在运行，删除后不会停止。", "zh-TW": "命令仍在執行，刪除後不會停止。", "zh-HK": "命令仍在執行，刪除後不會停止。", "ja": "コマンドは実行中です。削除しても停止しません。"},
	"chat.terminalsEndTitle":              {"en": "End this Chat's Terminals?", "zh-CN": "结束这个聊天的终端？", "zh-TW": "結束這個聊天的終端機？", "zh-HK": "結束這個聊天的終端機？", "ja": "このチャットのターミナルを終了しますか？"},
	"chat.terminalsEndDescription":        {"en": "Terminals belong to their Chat. {count} still running here will end: {names}.", "zh-CN": "终端归属于所在的聊天。这里仍在运行的 {count} 个终端会被结束：{names}。", "zh-TW": "終端機歸屬於所在的聊天。這裡仍在執行的 {count} 個終端機會被結束：{names}。", "zh-HK": "終端機歸屬於所在的聊天。這裡仍在執行的 {count} 個終端機會被結束：{names}。", "ja": "ターミナルはチャットに属します。実行中の {count} 個が終了します：{names}。"},
	"chat.terminalsEndConfirm":            {"en": "End and Continue", "zh-CN": "结束并继续", "zh-TW": "結束並繼續", "zh-HK": "結束並繼續", "ja": "終了して続行"},
	"scripts.runningCount":                {"en": "{count} running", "zh-CN": "{count} 个运行中", "zh-TW": "{count} 個執行中", "zh-HK": "{count} 個執行中", "ja": "{count} 件実行中"},
	"scripts.localOnly":                   {"en": "Commands run only in worktrees on this computer for now.", "zh-CN": "目前只能在本机工作树中运行命令。", "zh-TW": "目前只能在本機工作樹中執行命令。", "zh-HK": "目前只能在本機工作樹中執行命令。", "ja": "現在、コマンドはこのコンピュータのワークツリーでのみ実行できます。"},
	"navigation.removalBlockedTitle":      {"en": "Resolve these before removing:", "zh-CN": "请先处理以下问题再移除：", "zh-TW": "請先處理以下問題再移除：", "zh-HK": "請先處理以下問題再移除：", "ja": "削除する前に次の問題を解決してください:"},
	"navigation.blockerMainWorktree":      {"en": "This is the project's main worktree.", "zh-CN": "这是项目的主工作树。", "zh-TW": "這是專案的主工作樹。", "zh-HK": "這是專案的主工作樹。", "ja": "これはプロジェクトのメインワークツリーです。"},
	"navigation.blockerDirtyFiles":        {"en": "The worktree has uncommitted changes.", "zh-CN": "工作树中有未提交的更改。", "zh-TW": "工作樹中有未提交的變更。", "zh-HK": "工作樹中有未提交的更改。", "ja": "ワークツリーに未コミットの変更があります。"},
	"navigation.blockerDirtyDraft":        {"en": "A file has unsaved edits.", "zh-CN": "有文件的编辑尚未保存。", "zh-TW": "有檔案的編輯尚未儲存。", "zh-HK": "有檔案的編輯尚未儲存。", "ja": "未保存の編集があるファイルがあります。"},
	"navigation.blockerRunningTerminal":   {"en": "A terminal is still running.", "zh-CN": "有终端仍在运行。", "zh-TW": "有終端機仍在執行。", "zh-HK": "有終端機仍在執行。", "ja": "実行中のターミナルがあります。"},
	"navigation.blockerRunningAgent":      {"en": "An agent is still working or waiting for you.", "zh-CN": "有智能体仍在工作或等待你处理。", "zh-TW": "有智能體仍在工作或等待你處理。", "zh-HK": "有智能體仍在工作或等待你處理。", "ja": "作業中または応答待ちのエージェントがあります。"},
}

// chatSendFailureCopy explains a Chat turn that could not start. The Composer
// gets the message back, so the copy names only what went wrong.
var chatSendFailureCopy = map[string]map[string]string{
	"chat.failure.unsent":             {"en": "Message not sent", "zh-CN": "消息未发送", "zh-TW": "訊息未傳送", "zh-HK": "訊息未傳送", "ja": "メッセージを送信できませんでした"},
	"chat.failure.unsentMark":         {"en": "Not sent", "zh-CN": "未发送", "zh-TW": "未傳送", "zh-HK": "未傳送", "ja": "未送信"},
	"userErrors.chatSend":             {"en": "The reply could not start. Please try again.", "zh-CN": "未能开始回复，请稍后重试。", "zh-TW": "未能開始回覆，請稍後重試。", "zh-HK": "未能開始回覆，請稍後重試。", "ja": "応答を開始できませんでした。もう一度お試しください。"},
	"userErrors.chatSessionOccupied":  {"en": "This conversation is in use in another app.", "zh-CN": "该会话正在其他应用中使用。", "zh-TW": "此對話正在其他應用程式中使用。", "zh-HK": "此對話正在其他應用程式中使用。", "ja": "この会話は別のアプリで使用中です。"},
	"userErrors.chatSessionArchived":  {"en": "Another app archived this conversation.", "zh-CN": "该会话已在其他应用中归档。", "zh-TW": "此對話已在其他應用程式中封存。", "zh-HK": "此對話已在其他應用程式中封存。", "ja": "この会話は別のアプリでアーカイブされました。"},
	"userErrors.chatSessionMissing":   {"en": "Another app deleted this conversation.", "zh-CN": "该会话已在其他应用中删除。", "zh-TW": "此對話已在其他應用程式中刪除。", "zh-HK": "此對話已在其他應用程式中刪除。", "ja": "この会話は別のアプリで削除されました。"},
	"userErrors.chatModelUnavailable": {"en": "The selected model is unavailable. Choose another model.", "zh-CN": "所选模型暂不可用，请换一个模型。", "zh-TW": "所選模型暫不可用，請改用其他模型。", "zh-HK": "所選模型暫不可用，請改用其他模型。", "ja": "選択したモデルは利用できません。別のモデルを選んでください。"},
	"userErrors.chatProviderLaunch":   {"en": "The agent could not start. Check its installation in Settings.", "zh-CN": "智能体未能启动，请在设置中检查安装。", "zh-TW": "智能體未能啟動，請在設定中檢查安裝。", "zh-HK": "智能體未能啟動，請在設定中檢查安裝。", "ja": "エージェントを起動できませんでした。設定でインストールを確認してください。"},
	"userErrors.chatMcp":              {"en": "An MCP server is misconfigured. Check MCP servers in Settings.", "zh-CN": "MCP 配置有误，请在设置中检查 MCP 服务器。", "zh-TW": "MCP 設定有誤，請在設定中檢查 MCP 伺服器。", "zh-HK": "MCP 設定有誤，請在設定中檢查 MCP 伺服器。", "ja": "MCP の設定に問題があります。設定で MCP サーバーを確認してください。"},
}

var pauseQueueCopy = map[string]string{
	"en": "Pause queue", "zh-CN": "暂停队列", "zh-HK": "暫停佇列", "zh-TW": "暫停佇列", "ja": "キューを一時停止",
}

var chatFailureCopy = map[string]struct{ interrupted, archived string }{
	"en":    {"Reply interrupted", "Session archived"},
	"zh-CN": {"回复中断", "会话已归档"},
	"zh-TW": {"回覆中斷", "工作階段已封存"},
	"zh-HK": {"回覆中斷", "工作階段已封存"},
	"ja":    {"応答が中断されました", "セッションはアーカイブ済みです"},
}

// Another client of the same Provider can archive or delete a Chat's native
// session. The Chat view replaces its transcript with this notice.
var providerSessionCopy = map[string]struct{ archivedTitle, archivedDescription, restore, restoreFailed, missingTitle, missingDescription string }{
	"en":    {"This chat is archived", "Unarchive this chat to open it.", "Unarchive and open", "Could not restore this conversation. Please try again.", "This conversation was deleted", "Its history is no longer available, so it can't be continued here."},
	"zh-CN": {"当前聊天已归档", "取消归档此聊天后即可打开", "取消归档并打开", "无法恢复此对话，请重试。", "此对话已删除", "其历史记录已不可用，无法在这里继续。"},
	"zh-TW": {"此對話已封存", "取消封存後即可開啟此對話", "取消封存並開啟", "無法還原此對話，請重試。", "此對話已刪除", "其歷史記錄已無法使用，無法在這裡繼續。"},
	"zh-HK": {"此對話已封存", "取消封存後即可開啟此對話", "取消封存並開啟", "無法還原此對話，請重試。", "此對話已刪除", "其歷史記錄已無法使用，無法在這裡繼續。"},
	"ja":    {"このチャットはアーカイブされています", "アーカイブを解除すると、このチャットを開けます。", "アーカイブを解除して開く", "この会話を復元できませんでした。もう一度お試しください。", "この会話は削除されました", "履歴が利用できないため、ここでは続けられません。"},
}

// Resource restart copy describes the native service and the effect on open work.
var localServiceRestartCopy = map[string]struct{ label, title, description, success string }{
	"en":    {"Restart local service", "Restart the local service?", "The app window stays open. Running terminal tasks and conversations will stop. Your projects and chat history are kept.", "Local service restarted."},
	"zh-CN": {"重启本地服务", "重启本地服务？", "应用窗口会保持打开。正在运行的终端任务和对话会停止，项目和聊天记录会保留。", "本地服务已重启。"},
	"zh-TW": {"重新啟動本機服務", "要重新啟動本機服務嗎？", "應用程式視窗會保持開啟。正在執行的終端機工作和對話會停止，專案和聊天記錄會保留。", "本機服務已重新啟動。"},
	"zh-HK": {"重新啟動本機服務", "要重新啟動本機服務嗎？", "應用程式視窗會保持開啟。正在執行的終端機工作和對話會停止，專案和聊天記錄會保留。", "本機服務已重新啟動。"},
	"ja":    {"ローカルサービスを再起動", "ローカルサービスを再起動しますか？", "アプリのウィンドウは開いたままです。実行中のターミナルタスクと会話は停止し、プロジェクトとチャット履歴は保持されます。", "ローカルサービスを再起動しました。"},
}

var browserEngineRestartCopy = map[string]string{
	"en":    "Restart Hearth to open this page.",
	"zh-CN": "重启 Hearth 后即可重新打开此页面。",
	"zh-TW": "重新啟動 Hearth 後即可再次開啟此頁面。",
	"zh-HK": "重新啟動 Hearth 後即可再次開啟此頁面。",
	"ja":    "Hearth を再起動して、このページを開き直してください。",
}

var resourceFootprintCopy = map[string]string{
	"en":    "Footprint",
	"zh-CN": "物理内存",
	"zh-TW": "實體記憶體",
	"zh-HK": "實體記憶體",
	"ja":    "物理メモリ",
}

// Platform memory metric headings for the resource panel: RSS (Linux) and
// working set (Windows).
var resourceMemoryMetricCopy = map[string][2]string{
	"en":    {"RSS", "Working set"},
	"zh-CN": {"常驻内存", "工作集"},
	"zh-TW": {"常駐記憶體", "工作集"},
	"zh-HK": {"常駐記憶體", "工作集"},
	"ja":    {"常駐メモリ", "ワーキングセット"},
}

var restartTerminalPendingCopy = map[string]string{
	"en":    "A terminal is still starting or stopping. Wait for it to start, or retry stopping it before restarting the service.",
	"zh-CN": "有终端正在启动或尚未停止。请等终端启动完成，或重试终止终端后再重启服务。",
	"zh-TW": "有終端機正在啟動或尚未停止。請等終端機啟動完成，或重試終止終端機後再重新啟動服務。",
	"zh-HK": "有終端機正在啟動或尚未停止。請等終端機啟動完成，或重試終止終端機後再重新啟動服務。",
	"ja":    "起動中または停止が完了していないターミナルがあります。起動が完了するまで待つか、停止をやり直してからサービスを再起動してください。",
}

var openCodePermissionCopy = map[string]struct{ toggle, description, once, scope, rules string }{
	"en":    {"Auto-approve requests", "Automatically allow each permission request in this chat.", "Allow once", "Allow always can approve matching requests in other sessions of this project.", "Matching rules"},
	"zh-CN": {"自动批准请求", "自动允许此对话中的每次权限请求。", "仅允许这次", "「始终允许」也可放行此项目其他会话中的匹配请求。", "匹配规则"},
	"zh-HK": {"自動批准請求", "自動允許此對話中的每個權限請求。", "只允許這次", "「永遠允許」亦可允許此項目其他對話中符合規則的請求。", "符合條件的規則"},
	"zh-TW": {"自動核准請求", "自動允許這段對話中的每個權限請求。", "僅允許這次", "「永遠允許」也可放行此專案其他對話中符合規則的請求。", "比對規則"},
	"ja":    {"リクエストを自動承認", "このチャットの権限リクエストを毎回自動で許可します。", "今回のみ許可", "常に許可すると、このプロジェクトの別のセッションでもルールに一致するリクエストが許可されることがあります。", "対象のルール"},
}

var codexPermissionCopy = map[string]struct{ ask, askDescription, auto, autoDescription, full, fullDescription string }{
	"en":    {"Ask for approval", "Always ask to edit external files and use the internet", "Approve for me", "Only ask for actions detected as potentially unsafe", "Full access", "Unrestricted access to the internet and any file on your computer"},
	"zh-CN": {"请求批准", "修改工作区外的文件或联网前，先询问你。", "替我审批", "仅在操作可能不安全时询问你。", "完全访问权限", "可自由访问互联网和电脑上的任何文件。"},
	"zh-TW": {"請求核准", "修改工作區外的檔案或連上網際網路前，先詢問你。", "替我審核", "僅在操作可能不安全時詢問你。", "完整存取權限", "可自由存取網際網路和電腦上的任何檔案。"},
	"zh-HK": {"請求批准", "修改工作區外的檔案或連接互聯網前，先詢問你。", "替我審批", "只在操作可能不安全時詢問你。", "完全存取權限", "可自由存取互聯網和電腦上的任何檔案。"},
	"ja":    {"承認を求める", "ワークスペース外のファイルを編集する前や、インターネットに接続する前に確認します。", "承認を任せる", "安全でない可能性がある操作だけ確認します。", "フルアクセス", "インターネットとコンピューター上のすべてのファイルに制限なくアクセスできます。"},
}

var claudePermissionCopy = map[string]struct{ manual, manualDescription, edits, editsDescription, auto, autoDescription, plan, planDescription, bypass, bypassDescription string }{
	"en":    {"Manual", "Always ask before making changes", "Accept edits", "Automatically accept all file edits", "Auto", "Claude handles permission decisions", "Plan", "Create a plan before making changes", "Bypass permissions", "Claude can modify or delete files without asking"},
	"zh-CN": {"手动", "更改前始终询问", "接受编辑", "自动接受所有文件编辑", "自动", "由 Claude 处理权限决策", "计划", "在进行更改前制定计划", "跳过权限确认", "Claude 可以在不询问的情况下修改或删除文件"},
	"zh-TW": {"手動", "變更前一律詢問", "接受編輯", "自動接受所有檔案編輯", "自動", "由 Claude 處理權限決策", "計畫", "變更前先擬定計畫", "略過權限確認", "Claude 可以不經詢問就修改或刪除檔案"},
	"zh-HK": {"手動", "更改前一律詢問", "接受編輯", "自動接受所有檔案編輯", "自動", "由 Claude 處理權限決策", "計劃", "更改前先制定計劃", "略過權限確認", "Claude 可以不經詢問便修改或刪除檔案"},
	"ja":    {"手動", "変更前に常に確認する", "編集を受け入れる", "すべてのファイル編集を自動的に承認", "自動", "Claude が権限の決定を処理します", "プラン", "変更を加える前に計画を作成", "権限をバイパス", "Claude は確認なしにファイルを変更または削除できます"},
}

var chatMessageTooLongCopy = map[string]string{
	"en":    "Message too long. Shorten it to send.",
	"zh-CN": "消息太长了，请缩短后发送。",
	"zh-TW": "訊息太長了，請縮短後傳送。",
	"zh-HK": "訊息太長了，請縮短後傳送。",
	"ja":    "メッセージが長すぎます。短くして送信してください。",
}

var chatFileLimitCopy = map[string]string{
	"en":    "Attach up to 100 files per message.",
	"zh-CN": "每条消息最多添加 100 个文件。",
	"zh-TW": "每則訊息最多加入 100 個檔案。",
	"zh-HK": "每則訊息最多加入 100 個檔案。",
	"ja":    "1 件のメッセージに添付できるファイルは 100 個までです。",
}

var chatAttachmentUnavailableCopy = map[string]string{
	"en":    "A Chat attachment is unavailable. Remove it and attach the file again.",
	"zh-CN": "有一个聊天附件无法读取。请移除该附件后重新添加。",
	"zh-TW": "有一個聊天附件無法讀取。請移除該附件後重新加入。",
	"zh-HK": "有一個聊天附件無法讀取。請移除該附件後重新加入。",
	"ja":    "チャットの添付ファイルを読み込めません。添付を削除して、もう一度追加してください。",
}

// worktreeTerms maps each locale's reference "Workspace" term to Native's
// "Worktree". Native has no Workspace concept: a Chat runs in a Worktree of its
// Project. The reference catalogs keep their wording for the legacy desktop.
var worktreeTerms = map[string]*strings.Replacer{
	"en":    strings.NewReplacer("Workspace", "Worktree", "workspace", "worktree"),
	"zh-CN": strings.NewReplacer("Workspace", "Worktree", "workspace", "worktree", "工作区", "工作树"),
	"zh-TW": strings.NewReplacer("Workspace", "Worktree", "workspace", "worktree", "工作區", "工作樹", "工作区", "工作樹"),
	"zh-HK": strings.NewReplacer("Workspace", "Worktree", "workspace", "worktree", "工作區", "工作樹", "工作区", "工作樹"),
	"ja":    strings.NewReplacer("Workspace", "Worktree", "workspace", "worktree", "ワークスペース", "ワークツリー"),
}

// renameWorkspaceTerms renames keys, message arguments, and visible copy.
func renameWorkspaceTerms(locale string, messages map[string]string) map[string]string {
	keys := strings.NewReplacer("Workspace", "Worktree", "workspace", "worktree", "WORKSPACE", "WORKTREE")
	renamed := make(map[string]string, len(messages))
	for key, value := range messages {
		next := keys.Replace(key)
		if _, exists := renamed[next]; exists {
			panic("worktree rename collides with an existing key: " + locale + "/" + next)
		}
		renamed[next] = localizeWorktreeTerm(locale, worktreeTerms[locale].Replace(value))
	}
	return renamed
}

// traditionalChars converts the Simplified characters the reference
// Traditional catalogs still contain. It was derived from ICU's Hans-Hant
// transform over those catalogs, with Taiwan and Hong Kong usage for 啟 and
// 帳, and the 複/復 split decided by phrase before the single character.
var traditionalChars = strings.NewReplacer(
	"复制", "複製", "恢复", "恢復", "重复", "重複", "与", "與", "个", "個", "为", "為", "于", "於", "仓", "倉",
	"会", "會", "关", "關", "内", "內", "写", "寫", "冲", "衝", "创", "創", "删", "刪", "别", "別",
	"务", "務", "动", "動", "单", "單", "发", "發", "变", "變", "号", "號", "后", "後", "启", "啟",
	"围", "圍", "处", "處", "复", "復", "审", "審", "并", "並", "库", "庫", "开", "開", "异", "異",
	"当", "當", "录", "錄", "态", "態", "户", "戶", "择", "擇", "断", "斷", "无", "無", "显", "顯",
	"暂", "暫", "权", "權", "条", "條", "标", "標", "检", "檢", "没", "沒", "测", "測", "状", "狀",
	"献", "獻", "现", "現", "码", "碼", "确", "確", "筛", "篩", "签", "簽", "类", "類", "结", "結",
	"给", "給", "络", "絡", "绝", "絕", "继", "繼", "续", "續", "缩", "縮", "网", "網", "联", "聯",
	"范", "範", "获", "獲", "装", "裝", "认", "認", "议", "議", "记", "記", "访", "訪", "证", "證",
	"评", "評", "试", "試", "该", "該", "详", "詳", "请", "請", "调", "調", "负", "負", "贡", "貢",
	"责", "責", "败", "敗", "账", "帳", "资", "資", "载", "載", "输", "輸", "达", "達", "过", "過",
	"进", "進", "远", "遠", "连", "連", "选", "選", "链", "鏈", "闭", "閉", "问", "問", "页", "頁",
	"项", "項", "题", "題", "验", "驗",
)

// cjkGap is a space between two CJK characters; neither Chinese nor Japanese
// separates words with spaces, so these are leftovers from removed terms.
var cjkGap = regexp.MustCompile(`([\p{Han}\p{Hiragana}\p{Katakana}、。，「」（）：；！？]) +([\p{Han}\p{Hiragana}\p{Katakana}、。，「」（）：；！？])`)

// regionalTerms replaces Mainland vocabulary that survives character
// conversion with the words each region's software uses. Longer phrases come
// first so they win over their parts; 項目 is only replaced where it means a
// Project, since it also means an item. Both regions write 儲存庫 for a
// repository, as the reference catalogs mostly do. Hong Kong keeps its own
// 網絡, 用戶, 插件, 快捷鍵 and 字體, which the reference mixed with Taiwan's.
var regionalTerms = map[string]*strings.Replacer{
	"zh-TW": strings.NewReplacer(append(sharedTraditionalTerms,
		"退出計畫模式", "結束計畫模式", "表達式", "運算式", "協議", "通訊協定", "網絡", "網路",
		"字體", "字型", "快捷鍵", "快速鍵", "插件", "外掛程式", "改動", "變更",
	)...),
	"zh-HK": strings.NewReplacer(append(sharedTraditionalTerms,
		"協議", "協定", "網路", "網絡", "使用者", "用戶", "外掛程式", "插件", "外掛", "插件",
		"快速鍵", "快捷鍵", "字型", "字體", "改動", "更改",
	)...),
}

var sharedTraditionalTerms = []string{
	"打開源代碼管理", "開啟原始碼控制", "代碼倉庫", "程式碼儲存庫", "倉庫", "儲存庫", "存放庫", "儲存庫",
	"訪問權限", "存取權限", "訪問", "存取", "遠程地址", "遠端位址", "遠程", "遠端", "本地工作樹", "本機工作樹",
	"地址欄", "網址列", "強製刷新", "強制重新整理", "刷新", "重新整理", "恢復默認", "恢復預設", "默認", "預設",
	"所有項目", "所有專案", "所選項目", "所選專案", "為項目", "為專案", "部分項目", "部分專案",
	"當前響應", "目前回應", "響應", "回應", "當前", "目前",
	"文件差異", "檔案差異", "不支持", "不支援", "支持", "支援", "跳轉至", "跳至", "跳轉", "跳至",
	"獲取", "取得", "打開", "開啟", "添加", "新增", "集成", "整合",
	"布局", "版面", "設置", "設定", "配置", "設定", "進程", "程序",
	"菜單", "選單", "加載", "載入", "搜索", "搜尋", "鏈接", "連結", "創建", "建立", "保存", "儲存",
	"剪切", "剪下", "卸載", "解除安裝", "新建", "新增", "會話：", "對話：",
}

// regionalMessages overrides whole messages whose word is ambiguous elsewhere:
// 撤銷 stays for revoking access but Undo is 還原.
var regionalMessages = map[string]string{"撤銷": "還原"}

// productTerms maps the English product nouns the reference catalogs leave
// inside translated sentences to each locale's word, so one thing is not
// called by two names. Worktree matches any case; the others only as the
// capitalized product noun.
var productTerms = map[string][]productTerm{
	"zh-CN": {{"worktree", "工作树", true}, {"Chat", "聊天", false}, {"Tab", "标签页", false}, {"Project", "项目", false}},
	"zh-TW": {{"worktree", "工作樹", true}, {"Chat", "聊天", false}, {"Tab", "分頁", false}, {"Project", "專案", false}},
	"zh-HK": {{"worktree", "工作樹", true}, {"Chat", "聊天", false}, {"Tab", "分頁", false}, {"Project", "專案", false}},
	"ja":    {{"worktree", "ワークツリー", true}, {"Chat", "チャット", false}, {"Tab", "タブ", false}, {"Project", "プロジェクト", false}},
}

type productTerm struct {
	english, word string
	anyCase       bool
}

var cjkText = regexp.MustCompile(`[\p{Han}\p{Hiragana}\p{Katakana}]`)

// localizeWorktreeTerm converts leftover Simplified characters in the
// Traditional catalogs, then replaces the English product nouns with the
// locale's words. It leaves message arguments and markup such as {worktree} and
// <worktreeName/> intact, skips sentences the reference left fully in
// English, and drops the spaces that only separated a term from CJK text.
func localizeWorktreeTerm(locale, value string) string {
	terms, ok := productTerms[locale]
	if !ok {
		return value
	}
	if locale == "zh-TW" || locale == "zh-HK" {
		value = traditionalChars.Replace(value)
	}
	if regional, ok := regionalTerms[locale]; ok {
		if replacement, ok := regionalMessages[value]; ok {
			value = replacement
		}
		value = regional.Replace(value)
	}
	for _, term := range terms {
		if !cjkText.MatchString(value) && !strings.EqualFold(strings.TrimSpace(value), term.english) {
			continue
		}
		value = replaceProductTerm(value, term)
	}
	// Two passes, since one match consumes the character the next one needs.
	value = cjkGap.ReplaceAllString(value, "${1}${2}")
	return cjkGap.ReplaceAllString(value, "${1}${2}")
}

func replaceProductTerm(value string, term productTerm) string {
	size := len(term.english)
	var out strings.Builder
	for i := 0; i < len(value); {
		rest := value[i:]
		matched := len(rest) >= size && (rest[:size] == term.english || term.anyCase && strings.EqualFold(rest[:size], term.english))
		if matched {
			prev, next := byte(0), byte(0)
			if i > 0 {
				prev = value[i-1]
			}
			if len(rest) > size {
				next = rest[size]
			}
			if !strings.ContainsRune("<{/_", rune(prev)) && !isASCIILetter(prev) && !strings.ContainsRune("/>}_", rune(next)) && !isASCIILetter(next) {
				out.WriteString(term.word)
				i += size
				continue
			}
		}
		out.WriteByte(value[i])
		i++
	}
	word := regexp.QuoteMeta(term.word)
	before := regexp.MustCompile(`([\p{Han}\p{Hiragana}\p{Katakana}、。，「」（）]) ` + word)
	after := regexp.MustCompile(word + ` ([\p{Han}\p{Hiragana}\p{Katakana}、。，「」（）])`)
	result := before.ReplaceAllString(out.String(), "${1}"+term.word)
	return after.ReplaceAllString(result, term.word+"${1}")
}

func isASCIILetter(b byte) bool { return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' }

// unusedReferenceKeys are reference catalog messages the Native desktop no
// longer shows; they stay out of its catalogs and typed messages.
var unusedReferenceKeys = map[string]bool{
	"agentNotification.conversation": true, "navigation.collapseWorktree": true, "navigation.expandWorktree": true,
	"navigation.detachedHead": true, "navigation.folder": true, "navigation.linkedWorktree": true,
	"navigation.mainWorktree": true, "navigation.removalBlocked": true, "navigation.standaloneChat": true,
	"navigation.worktreePath": true, "navigation.worktreeRequiresGit": true, "projectAdd.search": true,
	"quickSearch.commands.fileExplorer": true, "quickSearch.commands.sourceControl": true,
	"quickSearch.groups.worktrees": true, "quickSearch.unavailable": true, "ssh.executionHost": true,
	"worktree.createResource": true, "worktree.emptyActionPrompt": true, "worktree.noActiveActionPrompt": true,
	"worktree.standaloneDescription": true, "sourceControl.uncommittedChanges": true,
}

func main() {
	source := flag.String("source", "../../../desktop/src/i18n/locales", "Reference catalogs")
	output := flag.String("out", "catalogs", "Generated catalogs")
	flag.Parse()
	must(os.MkdirAll(*output, 0755))
	var english map[string]string
	for _, locale := range []string{"en", "zh-CN", "zh-TW", "zh-HK", "ja"} {
		flat := map[string]string{}
		for _, path := range []string{filepath.Join(*source, locale+".json")} {
			data, err := os.ReadFile(path)
			must(err)
			var value any
			must(json.Unmarshal(data, &value))
			flatten(flat, "", value)
		}
		native := map[string]string{}
		for key, value := range flat {
			if strings.HasSuffix(key, "_one") || strings.HasSuffix(key, "_other") {
				continue
			}
			native[key] = convert(value)
		}
		for key, value := range flat {
			if strings.HasSuffix(key, "_other") {
				base := strings.TrimSuffix(key, "_other")
				one, exists := flat[base+"_one"]
				if exists {
					native[base] = "{count, plural, one {" + convert(one) + "} other {" + convert(value) + "}}"
				} else {
					native[base] = convert(value)
				}
			}
		}
		elapsed := elapsedCopy[locale]
		native["chat.elapsed.label"], native["chat.elapsed.pair"] = elapsed.label, elapsed.pair
		native["chat.elapsed.seconds"], native["chat.elapsed.minutes"], native["chat.elapsed.hours"] = elapsed.seconds, elapsed.minutes, elapsed.hours
		review := reviewCopy[locale]
		native["chat.review.count"], native["chat.review.more"], native["chat.review.less"] = review[0], review[1], review[2]
		native["chatResponse.denyNetwork"] = map[string]string{"en": "Deny network access", "zh-CN": "拒绝网络访问", "zh-HK": "拒絕網路存取", "zh-TW": "拒絕網路存取", "ja": "ネットワークアクセスを拒否"}[locale]
		native["chatQueue.pause"] = pauseQueueCopy[locale]
		notStarted := providerUsageNotStartedCopy[locale]
		native["providerUsage.notStarted"], native["providerUsage.notStartedShort"] = notStarted.full, notStarted.short
		accountCopy := providerAccountCopy[locale]
		native["settings.providerAccounts.unnamed"], native["settings.providerAccounts.thisAccount"] = accountCopy.unnamed, accountCopy.this
		failure := chatFailureCopy[locale]
		native["chat.failure.reply"] = failure.interrupted
		native["chat.failure.archived"] = failure.archived
		for key, copy := range nativeCopy {
			native[key] = copy[locale]
		}
		for key, copy := range chatSendFailureCopy {
			native[key] = copy[locale]
		}
		session := providerSessionCopy[locale]
		native["chatResponse.providerArchivedTitle"] = session.archivedTitle
		native["chatResponse.providerArchivedDescription"] = session.archivedDescription
		native["chatResponse.providerRestore"] = session.restore
		native["chatResponse.providerRestoreFailed"] = session.restoreFailed
		native["chatResponse.providerMissingTitle"] = session.missingTitle
		native["chatResponse.providerMissingDescription"] = session.missingDescription
		browserLabels := terminalBrowserDestinations[locale]
		native["terminal.linkInAppBrowser"] = browserLabels[0]
		native["terminal.linkSystemBrowser"] = browserLabels[1]
		restartCopy := localServiceRestartCopy[locale]
		native["resources.actions.restart"] = restartCopy.label
		native["resources.actions.restartTitle"] = restartCopy.title
		native["resources.actions.restartDescription"] = restartCopy.description
		native["resources.actions.restarted"] = restartCopy.success
		native["resources.actions.restartTerminalPending"] = restartTerminalPendingCopy[locale]
		native["resources.memoryFootprint"] = resourceFootprintCopy[locale]
		native["resources.memoryRss"] = resourceMemoryMetricCopy[locale][0]
		native["resources.memoryWorkingSet"] = resourceMemoryMetricCopy[locale][1]
		native["browser.engineRestartRequired"] = browserEngineRestartCopy[locale]
		native["chatComposer.pastedText"] = map[string]string{"en": "Pasted text", "zh-CN": "粘贴的文本", "zh-TW": "貼上的文字", "zh-HK": "貼上的文字", "ja": "貼り付けたテキスト"}[locale]
		native["chatComposer.mcpStatus.unknown"] = map[string]string{"en": "Status unknown", "zh-CN": "状态未知", "zh-TW": "狀態未知", "zh-HK": "狀態未知", "ja": "状態不明"}[locale]
		native["chatComposer.messageTooLong"] = chatMessageTooLongCopy[locale]
		oc := openCodePermissionCopy[locale]
		native["chat.autoAcceptPermissions"] = oc.toggle
		native["chat.permission.openCode.description"] = oc.description
		native["chat.permission.openCode.once"] = oc.once
		native["chat.permission.openCode.scope"] = oc.scope
		native["chat.permission.openCode.rules"] = oc.rules
		claude := claudePermissionCopy[locale]
		native["chat.permission.claude.default"] = claude.manual
		native["chat.permission.claude.defaultDescription"] = claude.manualDescription
		native["chat.permission.claude.acceptEdits"] = claude.edits
		native["chat.permission.claude.acceptEditsDescription"] = claude.editsDescription
		native["chat.permission.claude.auto"] = claude.auto
		native["chat.permission.claude.autoDescription"] = claude.autoDescription
		native["chat.permission.claude.plan"] = claude.plan
		native["chat.permission.claude.planDescription"] = claude.planDescription
		native["chat.permission.claude.bypass"] = claude.bypass
		native["chat.permission.claude.bypassDescription"] = claude.bypassDescription
		permission := codexPermissionCopy[locale]
		native["chat.permission.codex.default"] = permission.ask
		native["chat.permission.codex.defaultDescription"] = permission.askDescription
		native["chat.permission.codex.autoReview"] = permission.auto
		native["chat.permission.codex.autoReviewDescription"] = permission.autoDescription
		native["chat.permission.codex.full"] = permission.full
		native["chat.permission.codex.fullDescription"] = permission.fullDescription
		native["chatComposer.fileLimit"] = chatFileLimitCopy[locale]
		native["userErrors.attachmentUnavailable"] = chatAttachmentUnavailableCopy[locale]
		native = renameWorkspaceTerms(locale, native)
		for key := range unusedReferenceKeys {
			delete(native, key)
		}
		for key, message := range native {
			if _, err := i18n.ParseMessage(message); err != nil {
				panic(fmt.Sprintf("%s/%s: %v", locale, key, err))
			}
		}
		if locale == "en" {
			english = native
		} else {
			for key, value := range native {
				sourceMessage, exists := english[key]
				if !exists {
					panic("translation has no source key: " + locale + "/" + key)
				}
				sourceParsed, _ := i18n.ParseMessage(sourceMessage)
				translated, _ := i18n.ParseMessage(value)
				available := map[string]bool{}
				for _, arg := range sourceParsed.Args() {
					available[arg.Name] = true
				}
				for _, arg := range translated.Args() {
					if !available[arg.Name] {
						panic("translation requires undeclared argument: " + locale + "/" + key + "/" + arg.Name)
					}
				}
			}
		}
		data, err := json.MarshalIndent(native, "", "  ")
		must(err)
		must(os.WriteFile(filepath.Join(*output, locale+".json"), append(data, '\n'), 0644))
	}
	keys := make([]string, 0, len(english))
	for key := range english {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var code strings.Builder
	code.WriteString("// Code generated by go generate; DO NOT EDIT.\npackage i18n\n")
	used := map[string]bool{}
	for _, key := range keys {
		name := ""
		for _, part := range words.Split(key, -1) {
			if part != "" {
				name += strings.ToUpper(part[:1]) + part[1:]
			}
		}
		if used[name] {
			panic("generated method collision: " + name)
		}
		used[name] = true
		message, err := i18n.ParseMessage(english[key])
		must(err)
		args := message.Args()
		var params, values []string
		for _, arg := range args {
			typ := "string"
			if arg.Name == "count" {
				typ = "int"
			}
			params = append(params, arg.Name+" "+typ)
			values = append(values, strconv.Quote(arg.Name)+":"+arg.Name)
		}
		fmt.Fprintf(&code, "func (t Translator) %s(%s) string { return catalog.Format(t.Locale,%q,map[string]any{%s}) }\n", name, strings.Join(params, ","), key, strings.Join(values, ","))
	}
	formatted, err := format.Source([]byte(code.String()))
	must(err)
	must(os.WriteFile("messages_gen.go", formatted, 0644))
	fmt.Printf("Generated %d typed messages for five languages\n", len(keys))
}
func flatten(out map[string]string, key string, value any) {
	switch v := value.(type) {
	case string:
		out[key] = v
	case map[string]any:
		for name, child := range v {
			next := name
			if key != "" {
				next = key + "." + name
			}
			flatten(out, next, child)
		}
	case []any:
		for index, child := range v {
			flatten(out, fmt.Sprintf("%s.%d", key, index), child)
		}
	default:
		panic("unsupported translation value: " + key)
	}
}
func convert(value string) string {
	var result strings.Builder
	last := 0
	for _, match := range interpolation.FindAllStringSubmatchIndex(value, -1) {
		result.WriteString(escape(value[last:match[0]]))
		result.WriteByte('{')
		result.WriteString(value[match[2]:match[3]])
		result.WriteByte('}')
		last = match[1]
	}
	result.WriteString(escape(value[last:]))
	return result.String()
}
func escape(s string) string {
	return strings.NewReplacer("'", "''", "{", "'{'", "}", "'}'", "#", "'#'").Replace(s)
}
func must(err error) {
	if err != nil {
		panic(err)
	}
}
