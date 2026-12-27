/**
 * The English texts, which also set the shape of the other languages. A line
 * break splits a text where the page has room for it, after a space where the
 * lines can also be joined, and names in braces are filled in by fill().
 */
const en = {
  title: "Hearth · A native workspace for AI agents",
  description:
    "Use Codex, Claude Code and three more agents in one window, and keep several tasks moving at once. Free and open source, for macOS, Windows and Linux.",
  header: {
    workspace: "Workspace",
    parallel: "Parallel tasks",
    workflow: "Workflow",
    faq: "FAQ",
    download: "Download",
    menu: "Navigation menu",
    language: "Language",
    theme: "Theme",
    themes: { system: "System", light: "Light", dark: "Dark" },
  },
  hero: {
    tagline: "A native workspace for AI agents.",
    text: "Manage several agents in one place\nand keep every task moving.",
    repository: "View on GitHub",
    terms: "Free and open source · macOS, Windows, Linux",
    greet: "Say hello to Hearthling, the little flame",
  },
  download: {
    title: "Get started with Hearth",
    button: "Download",
    buttonFor: "Download for {system}",
    installer: "Download for {system}, {name}",
    others: "Choose another version",
    commands: "Or install from the command line",
    unix: "macOS, Linux",
  },
  workbench: {
    label: "Demo of the Hearth desktop app",
    window: "The example project Atlas, with its files, changes and terminal",
    chapters: ["Chat", "Changes", "Tests"],
    play: "Play the demo",
    pause: "Pause the demo",
    fullscreen: "Watch in full screen",
    exitFullscreen: "Exit full screen",
    search: "Search",
    newChat: "New Chat",
    projects: "Projects",
    chat: "Add a palette shortcut",
    otherChat: "Adjust the navigation",
    workFolder: "My work",
    workChats: ["Sort product research", "Write release notes", "Review user feedback"],
    settings: "Settings",
    uncommitted: "Uncommitted changes",
    files: "Files",
    sourceControl: "Source Control",
    changes: "Changes",
    unstaged: "Changes",
    message: "Commit message",
    stageAll: "Stage All",
    terminal: "Terminal",
    request: "Add a ⌘ K shortcut to the command palette, with a test.",
    reply: "I’ll check the key events first, so the shortcut stays quiet while someone types.",
    read: "Read 3 files",
    changed: "Changed 2 files",
    summary: "Added ⌘ K in {file}. The palette stays closed while you type in a text field.",
    tests: "Added 5 tests that you can run in the terminal.",
    run: "Show a run of {command}",
    replay: "Run again",
    placeholder: "Let’s change the world. / for commands, @ for references",
    commits: "Commits",
    branches: "Branches",
    remotes: "Remotes",
    usage: "Example of CPU and memory usage",
  },
  agents: {
    title: "Switch agents. \nKeep the chat.",
    choose: "Choose an agent to see an example handoff",
    handoffTitle: "The chat goes along",
    handoffText:
      "Switch agents within a chat. The next one learns about the messages so far, the commands that ran and the files that changed.",
    before: "Found it: search results aren’t sorted by relevance.",
    switched: "Switched from {from} to {to}",
    after: "Taking over. I’ll fix the order, then add tests.",
    quotaTitle: "See what’s left",
    quotaText:
      "Remaining usage and reset times are right there. Keep work and personal accounts apart, and choose which one a new task uses.",
    work: "Work",
    personal: "Personal",
    left: "{amount} left",
    limit: "5-hour limit",
    reset: "Work resets in 1 hr 20 min",
    extensions: "Hearth also manages your MCP servers and Skills in one place.",
  },
  parallel: {
    title: "Several tasks,\nall at once.",
    text: "In the same project, let Codex fix the search while Claude Code adds a shortcut. Give each task its own Git worktree, so their changes stay apart.",
    choose: "See the parallel tasks",
    tasks: [
      { title: "Fix search ranking", state: "Tests passed", result: "8 tests passed" },
      { title: "Add a palette shortcut", state: "To review", result: "2 files to review" },
    ],
  },
  workflow: {
    title: "From idea to done, \nin one window.",
    choose: "Steps",
    demo: "A demo of the steps, from the first message to remote work",
    /** The short title is for phones, where all five share a row. */
    steps: [
      {
        title: "Chat and edit",
        short: "Chat",
        text: "Say what should change, and the agent edits the files in your project.",
      },
      {
        title: "Run and preview",
        short: "Run",
        text: "Start a project command, open the local address and see the result in Hearth.",
      },
      {
        title: "Mark up the page",
        short: "Mark",
        text: "Select an element in the preview and tell the agent what to adjust.",
      },
      {
        title: "Review and commit",
        short: "Review",
        text: "Check the changes line by line, pick the files and commit to the current branch.",
      },
      {
        title: "Work remotely",
        short: "Remote",
        text: "Open a project over SSH. Agents and terminals run on the host, and keep going when you disconnect.",
      },
    ],
    request: "Add the Apple icon to the download button.",
    reply: "The Apple icon is in. Ready to preview.",
    run: "Run and preview",
    preview: "Preview localhost:5173 and mark it up",
    button: "Download for macOS",
    annotate: "Mark up the download button",
    comment: "Center the icon with the text.",
    commentDone: "Icon and text are now centered.",
    send: "Send the note",
    review: "Review the changes",
    stage: "Stage {file}",
    commit: "Commit changes",
    committed: "✓ Committed",
    replay: "Replay this step",
    previous: "Previous step",
    next: "Next step",
  },
  browser: {
    title: "Done?\nIt takes a look.",
    text: "Agents can use the built-in browser themselves: open pages, click, fill in forms and take screenshots to check that a change really works. The page is in the tab next to the chat, so you can step in at any time.",
    log: [
      "Open localhost:5173/login",
      "Fill in email and password",
      "Click “Sign in”",
      "Take a screenshot to confirm",
    ],
    signInTitle: "Sign in to Atlas",
    signIn: "Sign in",
    welcome: "Hello, Jo",
    welcomeText: "Where to this weekend?",
  },
  tools: {
    title: "The little things.",
    resume: {
      title: "Resume sessions",
      text: "Pick up a session that you started on the command line.",
      sessions: [
        { title: "Fix sign-in page", when: "CLI · Yesterday" },
        { title: "Update packages", when: "CLI · Monday" },
      ],
      action: "Resume session",
    },
    queue: {
      title: "Queue messages",
      text: "Write the next message while a task is still running.",
      running: "Changing 3 files",
      messages: ["Add one more test", "Update the README"],
    },
    side: {
      title: "Side chats",
      text: "Ask a question without interrupting the task.",
      question: "Why does this function need a lock?",
      running: "The main chat keeps running",
    },
    branching: {
      title: "Rewind and branch",
      text: "Go back to an earlier message, or explore another idea.",
      fork: "Branch into new chat",
      rewind: "Rewind to here",
    },
    away: {
      title: "Step away",
      text: "Get notified when a task is done or needs you. Your computer stays awake while it runs.",
      waiting: "Needs approval",
      done: "Completed",
      awake: "Prevent sleep while running",
    },
    simulator: {
      title: "iOS Simulator",
      text: "Preview and use your app next to the chat. Needs a Mac with Xcode.",
      app: "Trails",
    },
  },
  faq: {
    title: "Questions",
    items: [
      {
        question: "What is Hearth?",
        answer:
          "Hearth is a native workspace for AI agents. It is where you manage several agents, give them tasks, follow their progress and check what they did.",
      },
      {
        question: "I already use Claude Code or Codex. Why Hearth?",
        answer:
          "Hearth keeps the chats of all your projects together. When you switch tasks, the files, terminals and changes that belong to each one are there with it.",
      },
      {
        question: "How is it different from the official Codex and Claude desktop apps?",
        answer:
          "The official apps center on their own agents. Hearth puts agents from different companies in one window, where they share your projects, files, terminals and changes. You can also switch to another agent within a chat.",
      },
      {
        question: "Which agents are supported?",
        answer:
          "Codex, Claude Code, OpenCode, Pi and Antigravity CLI. The available models and tools depend on the agent and its provider.",
      },
      {
        question: "What carries over when I switch agents?",
        answer:
          "The new agent receives the messages so far, the most recent commands and the names of the changed files. After the switch, earlier messages can no longer be edited or rewound. Switching works in chats of local projects once the current task has finished, but not in SSH projects or side chats.",
      },
      {
        question: "Can I continue a session from the command line?",
        answer:
          "Yes. Hearth lists the agent sessions in the current project folder that can be resumed. Choose one and carry on.",
      },
      {
        question: "Can I use my existing accounts and subscriptions?",
        answer:
          "You can sign in with the accounts or API settings that each agent supports. Whether a subscription can be used, and which models and limits it includes, is up to its provider.",
      },
      {
        question: "Does Hearth cost anything?",
        answer:
          "Hearth’s source code is available under the Apache 2.0 license, and you are free to build and use it. Model subscriptions and API calls from other companies may be billed separately.",
      },
      {
        question: "Do my files leave my computer?",
        answer:
          "You can open projects locally. When you use cloud models, connect to a remote host or use external tools, related content may be sent to those services, depending on your settings and actions.",
      },
      {
        question: "Can I open an existing project?",
        answer:
          "Yes. Open a local folder or Git repository, or clone a remote one. You can keep using your existing worktrees.",
      },
      {
        question: "How do I run several agents on different tasks?",
        answer:
          "Start a chat for each task. To work on different branches of a repository at the same time, create a Git worktree for each one, so that their changes live in separate folders.",
      },
      {
        question: "Do I need Git or GitHub?",
        answer:
          "Chats and local folders work without a GitHub account. Branches, worktrees and commits need a Git repository.",
      },
      {
        question: "Does a running task stop when I switch chats?",
        answer:
          "No, its task and terminals keep running. If you close a chat that still has running services or unsaved files, Hearth asks you first.",
      },
      {
        question: "Can I connect to a remote server?",
        answer:
          "Yes. With an SSH connection you can open remote projects, browse files and run commands in Hearth. Agents and terminals run on the host and continue after you disconnect. The agents need to be installed and signed in on that host first.",
      },
      {
        question: "Which operating systems are supported?",
        answer:
          "macOS, Windows and Linux, each for x64 and ARM64. The Windows installer is not signed yet. If you see a warning, choose “More info” and then “Run anyway”.",
      },
    ],
  },
};

export type Messages = typeof en;
export default en;
