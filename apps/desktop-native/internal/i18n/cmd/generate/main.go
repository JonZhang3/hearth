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
	"en":    {"This conversation was archived", "Restore it from the archive to continue here.", "Restore from archive", "Could not restore this conversation. Please try again.", "This conversation was deleted", "Its history is no longer available, so it can't be continued here."},
	"zh-CN": {"此对话已归档", "从归档中恢复后即可在这里继续。", "从归档中恢复", "无法恢复此对话，请重试。", "此对话已删除", "其历史记录已不可用，无法在这里继续。"},
	"zh-TW": {"此對話已封存", "從封存中還原後即可在這裡繼續。", "從封存中還原", "無法還原此對話，請重試。", "此對話已刪除", "其歷史記錄已無法使用，無法在這裡繼續。"},
	"zh-HK": {"此對話已封存", "從封存中還原後即可在這裡繼續。", "從封存中還原", "無法還原此對話，請重試。", "此對話已刪除", "其歷史記錄已無法使用，無法在這裡繼續。"},
	"ja":    {"この会話はアーカイブされました", "アーカイブから復元すると、ここで続けられます。", "アーカイブから復元", "この会話を復元できませんでした。もう一度お試しください。", "この会話は削除されました", "履歴が利用できないため、ここでは続けられません。"},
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
		renamed[next] = worktreeTerms[locale].Replace(value)
	}
	return renamed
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
