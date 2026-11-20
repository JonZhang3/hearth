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

// Host trust uses concise product copy while preserving the fingerprint for verification.
var sshHostTrustCopy = map[string][2]string{
	"en":    {"Check with the server administrator that this fingerprint matches before you connect.", "Host fingerprint"},
	"zh-CN": {"连接前，请向服务器管理员确认下方的指纹是否一致。", "主机指纹"},
	"zh-TW": {"連線前，請向伺服器管理員確認下方的指紋是否一致。", "主機指紋"},
	"zh-HK": {"連線前，請向伺服器管理員確認下方的指紋是否一致。", "主機指紋"},
	"ja":    {"接続前に、下のフィンガープリントが一致することをサーバー管理者に確認してください。", "ホストのフィンガープリント"},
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

var chatAttachmentUnavailableCopy = map[string]string{
	"en":    "A Chat attachment is unavailable. Remove it and attach the file again.",
	"zh-CN": "有一个聊天附件无法读取。请移除该附件后重新添加。",
	"zh-TW": "有一個聊天附件無法讀取。請移除該附件後重新加入。",
	"zh-HK": "有一個聊天附件無法讀取。請移除該附件後重新加入。",
	"ja":    "チャットの添付ファイルを読み込めません。添付を削除して、もう一度追加してください。",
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
		browserLabels := terminalBrowserDestinations[locale]
		native["terminal.linkInAppBrowser"] = browserLabels[0]
		native["terminal.linkSystemBrowser"] = browserLabels[1]
		trustCopy := sshHostTrustCopy[locale]
		native["ssh.trustDescription"] = trustCopy[0]
		native["ssh.hostFingerprint"] = trustCopy[1]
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
		native["userErrors.attachmentUnavailable"] = chatAttachmentUnavailableCopy[locale]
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
