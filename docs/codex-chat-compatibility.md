# Codex Chat compatibility

The protocol baseline is the public app-server types from `codex-cli 0.173.0`.
Regenerate the protocol inventory with `codex app-server generate-ts --out <temporary-directory>` and compare
`ThreadItem`, `ServerNotification` and `ServerRequest` when updating the provider.

## Timeline items

| Native type | Live presentation | Reopened Hearth Chat | Codex history import |
| --- | --- | --- | --- |
| userMessage | Submitted message with attachments | Stored message | Native prompt and attachment references |
| agentMessage | Streaming Markdown, commentary or final answer | Stored phase and body | Native phase and final body |
| reasoning | Indexed summary or content, inside the work disclosure | Displayed reasoning | Summary preferred over full content |
| plan | Streaming proposal, separate from the step list | Stored proposal | Native proposal |
| commandExecution | Read, list, search and run actions, command, stdin, output and exit status | Persisted details and outcome | Native actions, aggregate output and outcome; no inferred stdin |
| fileChange | Patch replaces the previous patch on the same tool | Final tool diff | Native changes and status |
| mcpToolCall | Server tool, arguments, ordered blocks, structured result or error | Stored result; images use attachment references | Same decoder; native final result |
| dynamicToolCall | Tool name, arguments, ordered result blocks | Stored result | Same decoder |
| functionCallOutput | Merge on known invocation identity, otherwise preserve the output as an activity | Stored result | Join by identity within the turn |
| webSearch | Search, open page, or find in page | Stored query, URL and result | Same native actions |
| imageView | Consecutive views share a disclosure with file paths | Same grouping | Same grouping |
| imageGeneration | Placeholder while generating, then the image; a Turn's images follow its answer, several side by side at one height, with the rest behind a count and all of them in the preview; the file path only when an image cannot load | Thread-owned images survive removal of the source | Embedded image, current session's generation directory, or worktree image reference. Responses over the message limit are read in smaller pages, then item by item; an unreadable item leaves a notice |
| collabAgentToolCall, subAgentActivity | Existing child Chat detail and run identity; matching announcements share one entry | Stored child record if available | Native child references; no invented child transcript |
| hookPrompt | Hook feedback marked separately from user prompts | Stored feedback | Native fragments |
| sleep | Wait activity and duration | Stored duration | Native duration |
| enteredReviewMode, exitedReviewMode | Entered or left review and supplied description | Stored transition | Native transition |
| contextCompaction | Context compaction activity | Stored outcome | Native item |

## Turn notifications and server requests

| Native event or request | Live disposition | History evidence |
| --- | --- | --- |
| turn/started, turn/completed, item/started, item/completed | Update the owning turn or item | Final snapshots, item IDs and provider timing |
| item/agentMessage/delta, item/plan/delta | Append text to the owning item | Final text; delta timing unavailable |
| item/reasoning/summaryTextDelta, item/reasoning/textDelta, item/reasoning/summaryPartAdded | Separate indexed streams; the part marker adds no visible row | Final summary/content arrays |
| item/commandExecution/outputDelta, item/commandExecution/terminalInteraction | Append output or record input on the command | Hearth preserves observed input; native imports use native output |
| item/fileChange/patchUpdated, item/fileChange/outputDelta | Update current file changes or legacy textual output | Native final patch |
| turn/diff/updated, turn/plan/updated | Update turn-wide change evidence or task steps | Locally recorded evidence and steps; item snapshots alone do not reconstruct earlier revisions |
| item/commandExecution/requestApproval, item/fileChange/requestApproval, item/permissions/requestApproval | Process-owned decision with the exact offered scope | Local decisions are historical; an imported tool cannot grant permission |
| item/tool/requestUserInput, mcpServer/elicitation/request, serverRequest/resolved | Existing question, supported consent and resolution paths | Reopen as records; no request replay |
| item/autoApprovalReview/started, item/autoApprovalReview/completed, autoApprovalReview/strictReviewRequired | Review identity distinct from target command, rationale and policy notice | Observed notifications in Hearth; not inferred from thread/read |
| hook/started, hook/completed | Submission blocks annotate the prompt and stop feedback accompanies the reply. Other runs and routine status messages remain hidden. | Stored runs, including legacy tool-shaped records. CLI 0.173.0 turn snapshots do not contain run statistics. |
| guardianWarning, model/rerouted | Thread-targeted notice | Observed notifications; no synthesized history |
| warning, configWarning, deprecationNotice | Provider diagnostics stay outside the conversation, including warnings carrying a thread ID | Previously stored generic warnings are omitted from the transcript |
| item/tool/call | Existing registered Hearth dynamic tool dispatch | Tool result items if supplied |
| item/mcpToolCall/progress | No additional visible progress row | None |
| thread/tokenUsage/updated, thread/status/changed, thread/started, thread/closed | Usage and lifecycle owners | Not separate message rows |
| thread/compacted | Deprecated; use the contextCompaction item | No duplicate row |
| requestOptionPicker, requestSetupCodexContextPicker, plan/requestImplementation | Unavailable in the public app-server ServerRequest union | No actionable replay |
| applyPatchApproval, execCommandApproval, attestation/generate, account/chatgptAuthTokens/refresh and unrecognized requests | Unsupported requests receive a JSON-RPC error on the owned subscription or global host | No synthesized interaction |

Account, environment, realtime audio, process, raw response, search indexing,
project navigation and model telemetry notifications are outside the Chat timeline.
MCP application resources with a supported web URI get a native entry point.
Opaque application URIs remain readable; Hearth does not host an MCP application
inside the timeline. Unknown tool items retain a disclosure.

## Verification

- The session transport fixture exercises turn grants, session grants, denial,
  exact scope, wrong-turn rejection and response delivery.
- SQLite projection and import fixtures check refused commands, ordered results,
  commentary phase, retained terminal input and read-only history. Generated-image
  ownership tests cover foreign paths and restoring a stored image after removal.
- An opt-in macOS native window using the shared Hearth timeline received two
  real Codex command lifecycles. The side Chat also received staggered sample
  events. From the first tool start through both completions and manual group
  expansion and collapse, the marked message and group header stayed at the
  same screen Y (0 px displacement in 499 main and 111 side captures).
  Reduced-motion runs with staggered events and the same two clicks also
  measured 0 px across 48 main and 21 side captures.
- Approval-review, strict-review, hook, rich MCP, image and SSH results require
  matching provider capabilities for end-to-end live verification. Protocol
  decoding or a passing build alone is not evidence of a live provider run.
