import type { PrivacyTexts } from "./en";

export default {
  title: "隐私说明",
  description: "Hearth 在你的电脑上保存什么，应用和官网会连接哪些服务。",
  updated: "最后更新：2026 年 12 月 29 日",
  intro:
    "使用 Hearth 不需要注册 Hearth 账号。你的对话和代码不会发送给我们，应用里也没有统计、广告或跟踪代码。",
  sections: [
    {
      title: "保存在你的电脑上",
      text: "对话、设置和文件都保存在你的电脑上。通过 SSH 工作时，那台主机上也会保存一部分数据。MCP 服务的密钥会加密保存。",
    },
    {
      title: "发送给其他服务的内容",
      text: "你发送的消息，以及智能体工作时读取的内容，会发送给你使用的模型服务商、MCP 服务和其他工具。应用还会连接 GitHub 等服务，用来检查更新，以及显示剩余额度、头像和链接预览，其中可能包含仓库名称。在内置浏览器的地址栏里搜索时，内容会发送给 Google。各项服务适用其自己的隐私条款。",
    },
    {
      title: "这个网站",
      text: "本网站由 Cloudflare 提供访问，并用 Cloudflare Web Analytics 统计访问情况，统计不使用 Cookie。安装包和版本信息来自 GitHub。这两家服务会看到你的 IP 地址，详见 {cloudflare} 和 {github} 的隐私说明。我们只用一个 Cookie 记住你选择的语言。你在应用里登录插件时，该服务返回的登录结果会经过本网站转到你电脑上的应用，我们不保存。",
    },
    {
      title: "联系我们",
      text: "Hearth 是开源项目，由 {maintainer} 维护。如果有隐私方面的问题，请在 {issues} 上提出。那里的内容是公开的，请不要写入个人信息。",
    },
  ],
} satisfies PrivacyTexts;
