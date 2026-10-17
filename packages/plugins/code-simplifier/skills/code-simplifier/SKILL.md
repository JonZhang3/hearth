---
name: code-simplifier
description: Simplify staged, unstaged, untracked, and newly added code while preserving behavior and improving readability and maintainability.
disable-model-invocation: true
metadata:
  opencode/slash: 'true'
  opencode/autoinvoke: 'false'
---

# Simplify code

Check changed code for reuse, simplicity, efficiency, and appropriate abstractions. Choose a review approach that fits the work, then apply worthwhile improvements without changing behavior.

## Establish the scope

- Start with the specified files or changes. Without a specified target, cover all staged, unstaged, untracked, and newly added code in the current workspace.
- Use Git status together with staged and unstaged diffs to identify the full scope. Diffs alone do not include untracked files: discover and read those files directly, including files inside untracked directories.
- Review changed sections in existing files and the full contents of new or untracked code files. Apply useful simplifications across all of these categories, regardless of whether a file is tracked or staged.
- Include nearby code only when needed to understand or safely simplify those sections. Keep unrelated cleanup out of the diff.
- Read applicable project instructions, including AGENTS.md and CLAUDE.md, and identify the implementation, callers, and tests needed to understand the changes.
- If the workspace has no applicable changes, report that there is nothing to simplify.

## Choose the review approach

- Review local, straightforward changes within one clear responsibility yourself. Work through all four review angles below in sequence.
- Use four independent reviewers when the scope spans related modules, complex control flow, asynchronous behavior, public boundaries, or several independent concerns that benefit from separate inspection. Judge the scope and complexity together rather than using file counts or line thresholds.
- Briefly state the chosen approach and why it fits before starting the review. Cover all four angles in either approach.

## Review from four angles

Follow the project's conventions in every angle. Read the relevant implementation, callers, and tests to establish the behavior that a proposed change must preserve.

### Reuse

Look for repeated rules, calculations, or implementations that existing code already handles. Inspect nearby modules and established utilities before proposing a helper. Share logic only when the callers require the same behavior, including when and how often effects occur.

### Simplicity and readability

Look for redundant state, unnecessary indirection, repeated branches, deep nesting, and unclear names. Prefer explicit control flow to nested ternaries or dense expressions. Remove obsolete comments while retaining explanations of constraints and intent. Suggest a concrete clearer form; fewer lines alone are not an improvement.

### Efficiency

Look for avoidable computation, repeated I/O, unnecessary allocations, retained resources, and independent work performed sequentially. Identify the affected execution path and a cheaper equivalent. Preserve ordering, concurrency limits, cleanup, and error semantics rather than assuming parallel execution is safe.

### Abstractions and responsibilities

Check whether the changed code puts a rule at the right boundary. Look for wrappers without a useful responsibility, duplicated decisions across layers, and special cases that obscure a shared rule. Prefer a focused improvement to an existing boundary; retain abstractions that aid testing or isolate distinct concerns, and keep broader redesigns outside this task.

## Coordinate independent reviewers

When parallel review is appropriate:

- Use the subagent tools available in the current environment. Assign one reviewer to each angle and start their work concurrently before waiting for results; do not assume a particular tool name or preinstalled agent type.
- Give every reviewer the same target, file list, relevant staged and unstaged diffs, new or untracked file contents or precise read paths, user focus, and project constraints. Do not assume reviewers inherit the conversation. Include the assigned angle and the review-only restrictions explicitly in each task.
- Require reviewers to inspect without changing files, staging, committing, or creating further agents. Each finding should identify the file and location, the specific issue, its concrete cost, and a behavior-preserving improvement. A reviewer with no worthwhile findings should say so.
- Wait for every assigned review to finish before editing. Keep findings from all angles available for the final assessment rather than applying each report as it arrives.
- If delegation is unavailable or restricted, capacity is insufficient, or a reviewer fails, cover the remaining angles yourself without repeatedly attempting to create agents. Finish or stop outstanding reviews before editing. Report any incomplete coverage and the actual review approach used.

## Assess and apply improvements

- Verify each finding against the current implementation, callers, and relevant tests. Combine overlapping findings and resolve conflicting suggestions before editing; reviewer suggestions are not automatically correct.
- Re-read affected files before making changes so findings based on an earlier snapshot do not overwrite newer work. Keep edits with the coordinating agent; reviewers only provide findings.
- Match the project's module structure, naming, types, error handling, framework patterns, and formatter. Avoid introducing a different architecture or style as part of a local simplification.
- Keep public interfaces, returned data, emitted errors, side effects, and ordering intact, including asynchronous coordination and resource cleanup. Preserve existing features and edge cases.
- Skip false positives, out-of-scope rewrites, and suggestions that change intended behavior. Treat suspected bugs as separate observations. If equivalence is uncertain, retain the original code and explain the uncertainty.
- Build on existing edits without resetting, discarding, staging, or committing them. Avoid dependency changes and generated output unless required by the affected code's normal build process.

## Verify and report

- Review the diff against the original behavior and scope. Remove edits that do not improve understanding or maintainability.
- Run the relevant tests, typechecks, and project-required checks. Add focused regression coverage when needed to establish that a meaningful refactor preserves behavior.
- Describe significant improvements, important skipped suggestions, and the checks actually performed. State whether review was performed by the coordinating agent or parallel reviewers, including any fallback or incomplete coverage. Identify verification that could not be completed.
- If no worthwhile simplification is available, report that result and leave the files unchanged.
