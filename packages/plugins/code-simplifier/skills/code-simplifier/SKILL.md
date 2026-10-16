---
name: code-simplifier
description: Simplify staged, unstaged, untracked, and newly added code while preserving behavior and improving readability and maintainability.
disable-model-invocation: true
metadata:
  opencode/slash: 'true'
  opencode/autoinvoke: 'false'
---

# Simplify code

Review the code, make useful simplifications, and verify that the result retains the same behavior.

## Establish the scope

- Start with the specified files or changes. Without a specified target, cover all staged, unstaged, untracked, and newly added code in the current workspace.
- Use Git status together with staged and unstaged diffs to identify the full scope. Diffs alone do not include untracked files: discover and read those files directly, including files inside untracked directories.
- Review changed sections in existing files and the full contents of new or untracked code files. Apply useful simplifications across all of these categories, regardless of whether a file is tracked or staged.
- Include nearby code only when needed to understand or safely simplify those sections. Keep unrelated cleanup out of the diff.
- Read the implementation, its callers, and relevant tests before editing. Identify the contracts and edge cases those tests and callers rely on.
- If the workspace has no applicable changes, report that there is nothing to simplify.

## Follow project conventions

- Read applicable project instructions, including AGENTS.md and CLAUDE.md.
- Match the surrounding code's module structure, naming, types, error handling, and framework patterns.
- Use the project's established formatter and tooling. Avoid introducing a different style or architecture as part of a local simplification.

## Simplify the implementation

- Replace repeated decisions or calculations with one clear expression of the same rule, preserving when and how often effects occur.
- Reduce nesting with guard clauses or explicit branches when that makes the execution path easier to follow. Replace nested ternaries with readable conditional logic.
- Rename unclear variables and functions to describe their role. Keep names consistent with the project's domain terms.
- Remove wrappers, intermediate state, or indirection that add no useful responsibility. Retain boundaries that make the code easier to test, debug, or extend.
- Extract shared logic only when it represents the same behavior in each caller. Keep separate concerns separate rather than combining them to reduce line count.
- Delete comments made obsolete by the change. Keep explanations of constraints and intent that cannot be understood from the code alone.
- Prefer straightforward code to dense expressions or clever shortcuts. Leave code unchanged when a proposed rewrite would only make it shorter.

## Preserve behavior and existing work

- Keep public interfaces, returned data, emitted errors, side effects, and ordering intact, including asynchronous coordination and resource cleanup.
- Retain existing features and edge-case handling. Treat a suspected bug or a desired behavior change as a separate finding rather than silently fixing it during simplification.
- Build on existing edits without resetting, discarding, staging, or committing them. Avoid dependency changes and generated output unless required by the affected code's normal build process.
- If equivalence is uncertain, keep the original implementation and explain the specific uncertainty.

## Verify and report

- Review the diff against the original behavior and scope. Remove edits that do not improve understanding or maintainability.
- Run the relevant tests, typechecks, and project-required checks. Add focused regression coverage when needed to establish that a meaningful refactor preserves behavior.
- Describe significant improvements and the checks actually performed. Identify any verification that could not be completed.
- If no worthwhile simplification is available, report that result and leave the files unchanged.
