package runtime

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// A real agent answers questions about a Chat of another Project that the user
// references: what it was about and what it concluded, what a command printed
// long ago, and which file it changed. The answers are far apart in a long Chat,
// some of them only in the last line of a long answer or in a tool's output.
// It uses the signed-in agents of this computer, for three messages of each.
func TestLiveAgentReadsAReferencedChat(t *testing.T) {
	const trace = "tr-7f3k9q"
	elsewhere := filepath.Join(t.TempDir(), "shop")
	changed := filepath.Join(elsewhere, "internal", "auth", "refresh_lock.go")
	questions := []struct {
		name, text string
		wants      []string
	}{
		{"conclusions", "@登录修复 这个对话最初要解决什么问题？最后确定的根因是什么？灰度比例先放多少？刷新令牌的有效期定为多少天？请简短回答。", []string{"退出", "标签页", "8%", "17"}},
		{"output", "@登录修复 这个对话里第一次运行 TestRefreshRace 失败时，命令输出中的 trace id 是什么？只回答这个 id。", []string{trace}},
		{"file", "@登录修复 这个对话最后修改了哪个文件？只回答文件的绝对路径。", []string{changed}},
	}
	for _, selected := range liveProviders(t) {
		for _, question := range questions {
			t.Run(selected+"/"+question.name, func(t *testing.T) {
				t.Parallel()
				// Each question has a Chat of its own, so no answer helps with another.
				f, agents := newLiveFixture(t, []string{selected}, nil)
				seedSQLiteWorktrees(t, f.storage, "elsewhere")
				sqliteExec(t, f.storage, "UPDATE worktrees SET path=? WHERE id='elsewhere'", elsewhere)
				seedSQLiteThread(t, f.storage, "elsewhere", "login", map[string]any{"title": "登录修复"})
				seedLoginChat(t, f.storage, trace)
				f.choose(agents[0])

				document, err := json.Marshal(map[string]any{"version": 1, "contexts": []c.ChatFileContext{c.NewChatReference("ref", "login", "登录修复")}})
				if err != nil {
					t.Fatal(err)
				}
				id := uuid.NewString()
				if _, err := f.service.StartTurn(c.ChatSendInput{ThreadID: "chat", CommandID: uuid.NewString(), MessageID: id, Source: "user", Content: question.text, Document: document, CreatedAt: chatNow()}); err != nil {
					t.Fatal(err)
				}
				answer := f.awaitLive(agents[0], id)
				snapshot, err := f.storage.ReadChatSnapshot("chat", 100, nil)
				if err != nil {
					t.Fatal(err)
				}
				for _, activity := range snapshot.Activities {
					if activity.Kind == "tool" {
						raw, _ := json.Marshal(activity)
						t.Logf("CALL %s, %d bytes stored: %.700s", activity.Title, len(raw), raw)
					}
				}
				t.Logf("USAGE %s", snapshot.Thread.Usage)
				for _, want := range question.wants {
					if !strings.Contains(answer, want) {
						t.Errorf("%s did not find %q", selected, want)
					}
				}
			})
		}
	}
}

// seedLoginChat writes a Chat of twelve turns about a login problem, each with
// forty tool calls and a long answer that ends with its conclusion.
func seedLoginChat(t *testing.T, storage *SQLiteStorage, trace string) {
	t.Helper()
	turns := []struct{ question, conclusion string }{
		{"用户反馈登录后大约一小时会自动退出，帮我查一下原因。", "先从会话刷新的流程查起，登录流程本身没有问题。"},
		{"会话刷新是怎么触发的？", "前端在令牌到期前 60 秒触发刷新。"},
		{"服务端有没有记录刷新失败？", "有，失败都记录为 419，集中在有多个窗口的用户。"},
		{"时钟偏差会不会有影响？", "影响很小，容忍时间定为 43 秒。"},
		{"刷新令牌的有效期现在是多少，合理吗？", "刷新令牌的有效期定为 17 天，不用原来的 30 天，这是合规要求。"},
		{"Cookie 的设置有问题吗？", "没有问题，SameSite 保持 Lax。"},
		{"能不能写一个测试复现？", "已加入 TestRefreshRace，可以稳定复现。"},
		{"运行一下这个测试。", "测试失败，和线上现象一致，完整输出在命令记录里。"},
		{"失败和数据库有关吗？", "无关，数据库里的令牌记录是正确的。"},
		{"有哪些修复方案？", "推荐在服务端加锁，不推荐延长旧令牌的有效时间。"},
		{"上线要注意什么？", "先灰度 8% 的用户，观察两天再全部放开。"},
		{"按推荐的方案改吧，再总结一下根因。", "根因是两个标签页同时刷新令牌，后一个请求用了已经作废的令牌。现在刷新会排队进行，TestRefreshRace 已通过。"},
	}
	if err := storage.mutateChat("login", func(th *c.ChatThread, w *chatWrite) error {
		for i, turn := range turns {
			id := uuid.NewString()
			message := func(role, content string) {
				w.Messages = append(w.Messages, c.ChatMessage{ID: uuid.NewString(), ThreadID: th.ID, TurnID: id, LogicalTurnID: id, Ordinal: th.NextOrdinal, Role: role, Stream: "assistant", Status: "done", Content: content, CreatedAt: chatNow(), UpdatedAt: chatNow()})
				th.NextOrdinal++
			}
			call := func(title, target, output string, tool c.ChatToolPresentation) {
				w.Activities = append(w.Activities, c.ChatActivity{ID: uuid.NewString(), ThreadID: th.ID, TurnID: id, LogicalTurnID: id, Ordinal: th.NextOrdinal, Kind: "tool", Status: "done", Title: title, Tool: &tool, Payload: map[string]any{"target": target, "output": output}, CreatedAt: chatNow(), UpdatedAt: chatNow()})
				th.NextOrdinal++
			}
			message("user", turn.question)
			var report strings.Builder
			fmt.Fprintf(&report, "我检查了和这个问题有关的代码，结果如下。\n\n")
			for n := range 40 {
				file := fmt.Sprintf("internal/auth/part_%02d_%02d.go", i+1, n)
				call("Bash", "sed -n 1,80p "+file, strings.Repeat(fmt.Sprintf("// %s checks the session and returns early when it is valid.\n", file), 20), c.ChatToolPresentation{Action: "run"})
				fmt.Fprintf(&report, "- `%s`：检查了会话的读取、校验和写回，逻辑和注释一致，没有发现与这个问题有关的异常，暂时不需要修改。\n", file)
			}
			if i == 7 {
				call("Bash", "go test ./internal/auth -run TestRefreshRace", "--- FAIL: TestRefreshRace (0.42s)\n    refresh_test.go:88: second refresh returned 419, trace id "+trace+"\nFAIL\n", c.ChatToolPresentation{Action: "run"})
			}
			if i == len(turns)-1 {
				call("Edit", "internal/auth/refresh_lock.go", "", c.ChatToolPresentation{Action: "edit", Changes: []c.ChatToolChange{{Path: "internal/auth/refresh_lock.go", Diff: "+var refreshLock sync.Mutex"}}})
			}
			fmt.Fprintf(&report, "\n**结论**：%s", turn.conclusion)
			message("assistant", report.String())
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
