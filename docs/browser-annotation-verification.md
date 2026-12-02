# 网页标注验收记录

## 任务效果与输入成本

在同一个 HTML 页面上放置两个同名按钮、错位的标签、遮住按钮的提示和两组间距相同的行。每次从相同页面开始，让模型返回一处 DOM 或 CSS 修改，再在浏览器中应用并读取实际渲染结果。每个 Provider 在所有输入条件下使用同一个模型。

三组输入都含页面源码和用户要求。纯文字组不给目标位置。截图组附带圈出目标的视口图。组合组对文案和间距任务附上目标定位，间距任务同时给出预览差异；对齐和遮挡任务同时提供目标定位和图片。每个条件下，每项任务运行一次。首轮改错同名按钮时，额外给出所属分区，重新请求并验收，额外用量计入总数。

| Provider / 模型 | 输入 | 首次通过 | 额外请求 | 四项通过的总 token | 平均每项通过的 token |
| --- | --- | ---: | ---: | ---: | ---: |
| Codex / gpt-5.6-sol | 纯文字 | 3/4 | 1 | 99,870 | 24,968 |
| Codex / gpt-5.6-sol | 标记截图 | 4/4 | 0 | 81,570 | 20,393 |
| Codex / gpt-5.6-sol | 组合 | 4/4 | 0 | 80,671 | 20,168 |
| Pi / deepseek-flash | 纯文字 | 3/4 | 1 | 7,325 | 1,831 |
| Pi / deepseek-flash | 标记截图 | 4/4 | 0 | 5,314 | 1,329 |
| Pi / deepseek-flash | 组合 | 4/4 | 0 | 3,992 | 998 |

文案验收同时检查 Profile 和 Billing 两个按钮。对齐要求纵向中心偏差小于一个 CSS 像素。遮挡要求提示可见且位于按钮下方。间距要求目标行变为 20px，另一行保留 8px。两个模型唯一的首轮错误都是纯文字条件下改错同名按钮。

用量取自各 CLI 的请求统计，包含模型输入和输出，按同一 Provider 内部比较。Claude CLI 当前未登录，OpenCode 的可用服务在请求超时前未返回结果。这两项没有计入表格。该实验评估标注信息对单次前端编辑的价值，每项只有一个样本。真实仓库内的多文件改动、长对话缓存和端到端桌面发送成本仍需单独测量。

## 路径验证

- 真实 macOS CEF 窗口验证元素选取、中文评论、网页与编辑器的脚本隔离、标记图导出，以及退出时恢复原有的行内样式和优先级。同源 iframe 内的 Shadow DOM 控件保留了完整定位路径，含子元素的按钮未开放破坏结构的文本替换。输入中文字符串与实际使用中文输入法组词属于不同验证项。
- 在原生工作区窗口，从浏览器标注命令进入，选元素、写中文评论、落笔、刷新来源页面、加入空白新聊天草稿，再从草稿恢复绘图。关闭原 Tab 后，重新打开该草稿也能在空白 Tab 中还原底图和笔画。测试用独立数据目录，结束后关闭窗口。
- 临时工作树验证了组件、元素和 CSS 声明的位置。仅含一个起始映射的 source map 能定位到原始样式；源文件被外部改动后回退到生成文件。无效组件名和不存在的文件未成为源码引用。
- 草稿和队列的 Runtime 测试覆盖单发保留其他草稿、重试去重，以及同一快照的标注合图后保留每条历史消息的原始图片。Relay 集成测试通过本机传输运行两端，验证图片上传、远端消息归属与历史读取。
- 通过本地打包 Runtime 实际发送了元素文字、单张图和两条同快照标注。Codex 三种均在首次返回时给出预期答案。Pi 的文字和单图首次通过，批量条目首次未在 42 秒内得到预期答案，在新 Chat 独立重测成功。单图验收要求模型识别纯色，批量验收要求回答合图中的两种颜色。
- 同一 Runtime 验证中，Claude 缺少可用的已登录模型，OpenCode 接受文字请求后返回失败。两者的图片和批量发送缺少实测证据。
- 发布前仍需核对 Windows 和 Linux 的实际窗口、屏幕阅读器、中文输入法候选窗、真实 SSH 主机和从真实桌面窗口发起的全 Provider 发送流程。以上模型实验走 CLI，未覆盖桌面到模型的完整矩阵。


## 复现实验

每次请求使用下列页面，渲染窗口设为 700 × 450。截图组和需要图的组合组给对应元素添加 3px 蓝色 outline，轮廓与元素相距 2px。模型响应限定为一个包含 selector、property、value 的 JSON 对象。页面中必须恰好有一个元素匹配选择器；选错目标、修改失败或布局未达到要求均计为失败。

| 任务 | 用户原话 | 组合组附上的目标 |
| --- | --- | --- |
| 同名按钮 | Change this Save button to Apply. Keep the other button unchanged. | `#profile button` |
| 标签对齐 | Vertically center this badge with its adjacent heading. | `#secondary` |
| 浮层遮挡 | Move the notice below the button so it no longer covers the button. | `#note` |
| 调整间距 | Set the gap in this highlighted row to 20px. | `#billing .bar`，gap 从 8px 改为 20px |

<details>
<summary>实验起始页面</summary>

```html
<!doctype html><meta charset=utf-8><style>
body{font:16px system-ui;background:#f2f1ed;margin:0;padding:36px;color:#252826}main{max-width:560px;background:white;border-radius:12px;padding:24px}
section{padding:16px 0;position:relative}.bar{display:flex;align-items:center;gap:8px}.tag{background:#edf4e9;padding:4px 8px;border-radius:6px}button{padding:6px 16px}
#note{position:absolute;top:55px;left:2px;background:#ffe4ad;padding:8px;z-index:3}#secondary{transform:translateY(10px)}
</style><main><h1>Preferences</h1><section id="profile"><div class="bar"><strong>Profile</strong><span class="tag">Personal</span></div><button>Save</button></section><section id="billing"><div class="bar"><strong>Billing</strong><span class="tag" id="secondary">Team</span></div><button>Save</button><aside id="note">Trial ends soon</aside></section></main>
```

</details>
