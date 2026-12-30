/**
 * The English texts, which also set the shape of the other languages. A line
 * break splits a text where the page has room for it, after a space where the
 * lines can also be joined, and names in braces are filled in by fill().
 */
const en = {
  title: "Hearth · Hand your work to AI",
  description:
    "Write documents, do research, sort files or build a website: hand it to AI. Hearth brings Codex, Claude Code and other AI into one window, where they work on several things at once. Free, for macOS, Windows and Linux.",
  header: {
    home: "Home",
    docs: "Docs",
    download: "Download",
    menu: "Navigation menu",
    language: "Language",
    theme: "Theme",
    themes: { system: "System", light: "Light", dark: "Dark" },
  },
  hero: {
    tagline: "Hand your work to AI.",
    text: "Write, research, organize or build,\nseveral things at the same time.",
    repository: "View on GitHub",
    terms: "Available for · macOS, Windows, Linux",
    greet: "Say hello to Hearthling, the little flame",
  },
  download: {
    title: "Get started with Hearth",
    button: "Download",
    buttonFor: "Download for {system}",
    installer: "Download for {system}, {name}",
    others: "Choose another version",
    commands: "Or use the command line",
    copy: "Copy",
    copied: "Copied",
  },
  workbench: {
    label: "Demo of the Hearth desktop app",
    window: "The example folder My work, with a chat, its files and a report",
    chapters: ["Ask", "Report", "Revise"],
    play: "Play the demo",
    pause: "Pause the demo",
    fullscreen: "Watch in full screen",
    exitFullscreen: "Exit full screen",
    search: "Search",
    newChat: "New Chat",
    projects: "Projects",
    workFolder: "My work",
    chat: "Sort user feedback",
    workChats: ["Sum up the research", "Write release notes"],
    otherChat: "Adjust the navigation",
    settings: "Settings",
    files: "Files",
    request:
      "Turn the Feedback folder into a report. List what people care about most and suggest what to do.",
    reply: "I’ll read all three files first, group what belongs together, and then write the report.",
    read: "Read 3 files",
    created: "Created 1 file",
    summary:
      "The report is ready: {file}. Slow exports come up most often, followed by past records that are hard to find.",
    followUp: "Add a summary at the top, three sentences at most.",
    followUpReply: "Sure, I’ll put it right below the title.",
    changed: "Changed 1 file",
    followUpDone: "The summary is in, just two sentences.",
    folder: "Feedback",
    sources: ["Interviews.md", "Survey.csv", "App reviews.csv"],
    report: {
      file: "Feedback report.md",
      title: "User feedback report",
      intro: "126 comments from interviews, a survey and app reviews.",
      summaryTitle: "Summary",
      summary:
        "People care most about export speed, which 41 of 126 comments mention. Fix that first, then add a search for past records.",
      topicsTitle: "What people care about most",
      topic: "Problem",
      count: "Mentions",
      topics: ["Exports are slow", "Past records are hard to find", "Too many reminders"],
      adviceTitle: "Suggestions",
      advice: [
        "Speed up exports and show their progress.",
        "Add a search for past records.",
        "Let people choose their reminders.",
      ],
    },
    placeholder: "Let’s change the world. / for commands, @ for references",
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
  },
  hearthmates: {
    title: "Regular work,\nregular helpers.",
    text: "Reviewing contracts, translating, research: set up a Hearthmate for each. Give it a name and a few rules, then call it with @ in any chat.",
    more: "About Hearthmates",
    mates: [
      { name: "Reviewer", use: "Checks dates, amounts and gaps" },
      { name: "Translator", use: "Keeps terms consistent" },
      { name: "Researcher", use: "Finds facts, with sources" },
    ],
    request: ["check this contract. ", "write a German version."],
    work: [
      { doing: "Checking the payment dates", done: "Found 2 problems" },
      { doing: "Translating page 3", done: "German version ready" },
    ],
    result: "Two payment dates don’t match, and I marked them. The German version is ready too:",
    file: "contract-de.docx",
  },
  parallel: {
    title: "Several tasks,\nall at once.",
    text: "In the same project, let Codex fix the search while Claude Code adds a shortcut. Give each task its own worktree, so their changes stay apart.",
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
  plugins: {
    title: "Your services,\nright in the chat.",
    text: "Connect them once, then ask Hearth to look things up, edit pages or put a site online. You decide what it may see and change.",
    more: "About plugins",
    choose: "Choose a service to see an example",
    examples: {
      notion: {
        request: "Find last week’s meeting notes and list the to-dos.",
        action: "Read “Weekly meeting”",
        reply: "There are three things to do:",
        items: [
          { title: "Send the samples", note: "By Friday" },
          { title: "Confirm the booth size", note: "Sam" },
          { title: "Update the quote", note: "Next Monday" },
        ],
      },
      github: {
        request: "Which PRs are still open, and what are they waiting for?",
        action: "Looked at 3 PRs",
        reply: "Three PRs are open:",
        items: [
          { title: "Fix slow export", note: "Needs review" },
          { title: "Update packages", note: "Tests failed" },
          { title: "Add dark icons", note: "New comments" },
        ],
      },
      cloudflare: {
        request: "Put this site online.",
        action: "Deployed to Workers",
        reply: "The site is online:",
        items: [
          { title: "Build", note: "18 s" },
          { title: "Deploy", note: "Done" },
          { title: "atlas.example.com", note: "Reachable" },
        ],
      },
      supabase: {
        request: "How many people signed up this week?",
        action: "Queried the users table",
        reply: "A third more than last week:",
        items: [
          { title: "This week", note: "128" },
          { title: "Last week", note: "96" },
          { title: "From invitations", note: "41" },
        ],
      },
    },
    extensions: "Add other services through MCP. Hearth manages your Skills too.",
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
    folders: {
      title: "Several folders, one project",
      text: "Keep the site and its API apart, and change them together.",
      project: "Atlas",
      folders: [
        { name: "website", changes: "3 files changed" },
        { name: "api", changes: "1 file changed" },
      ],
    },
    command: {
      title: "Run commands",
      text: "Click a command in a reply to run it. The agent gets the result.",
      run: "Run command",
      done: "8 tests passed",
      handed: "The agent has the result",
    },
    plan: {
      title: "See the plan first",
      text: "For bigger tasks, read what the agent intends to do before it starts.",
      steps: ["Read three interviews", "Outline the report", "Write a draft and check the numbers"],
      accept: "Yes, implement this plan",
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
        question: "How is it different from the official Codex and Claude apps?",
        answer:
          "The official apps center on their own agents. Hearth puts agents from different companies in one window, where they share your projects, files, terminals and changes. You can also switch to another agent within a chat.",
      },
      {
        question: "Can I use it without writing code?",
        answer:
          "Yes. Write documents, sort through material or make spreadsheets. Add a folder, or just start a chat.",
      },
      {
        question: "Can I use my existing accounts and subscriptions?",
        answer:
          "You can sign in with the accounts or API settings that each agent supports. Whether a subscription can be used, and which models and limits it includes, is up to its provider.",
      },
      {
        question: "Does Hearth cost anything?",
        answer:
          "No. Hearth is open source under the Apache 2.0 license. Model subscriptions and API calls are billed by their own providers.",
      },
      {
        question: "Do my files leave my computer?",
        answer:
          "Your projects can stay on your computer. When you use cloud models, connect to a remote host or use external tools, related content may be sent to those services.",
      },
      {
        question: "What carries over when I switch agents?",
        answer:
          "The messages so far, the most recent commands and the names of the changed files. After the switch, earlier messages can no longer be edited or rewound. Switching works in chats of local projects once the current task has finished, but not in side chats.",
      },
      {
        question: "What do I need for a remote server?",
        answer:
          "An SSH connection, and the agents installed and signed in on that host. Then you can open remote projects, browse files and run commands in Hearth.",
      },
      {
        question: "Which operating systems are supported?",
        answer:
          "macOS, Windows and Linux, each for x64 and ARM64. The Windows installer is not signed yet. If you see a warning, choose “More info” and then “Run anyway”.",
      },
    ],
  },
  footer: {
    privacy: "Privacy",
    license: "License",
  },
};

export type Messages = typeof en;
export default en;
