package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

func sourceCommitChanges(ctx context.Context, root, commit string) ([]c.SourceControlChange, error) {
	oid, err := sourceCommit(ctx, root, commit)
	if err != nil {
		return nil, err
	}
	parent, err := sourceCommit(ctx, root, oid+"^1")
	if err != nil {
		// diff-tree handles root commits without assuming a SHA-1 empty tree.
		return sourceNameStats(ctx, root, []string{"diff-tree", "--root", "--no-commit-id", "-r"}, []string{oid}, "committed")
	}
	return sourceNameStats(ctx, root, []string{"diff"}, []string{parent, oid}, "committed")
}

func sourceNameStats(ctx context.Context, root string, command, revs []string, area string) ([]c.SourceControlChange, error) {
	read := func(flag string) (string, error) {
		args := append(append([]string{}, command...), flag, "-z", "--find-renames", "--no-ext-diff", "--no-textconv")
		return sourceGit(ctx, root, append(append(args, revs...), "--")...)
	}
	rows, err := read("--name-status")
	if err != nil {
		return nil, err
	}
	raw, err := read("--numstat")
	if err != nil {
		return nil, err
	}
	stats := sourceNumstat(raw)
	result := sourceNameChanges(rows, area)
	for i := range result {
		if n, ok := stats[result[i].Path]; ok {
			result[i].Additions, result[i].Deletions = &n[0], &n[1]
		}
	}
	return result, nil
}

func sourceNameChanges(rows, area string) []c.SourceControlChange {
	result := []c.SourceControlChange{}
	tokens := strings.Split(rows, "\x00")
	for i := 0; i+1 < len(tokens) && tokens[i] != ""; {
		kind := tokens[i][0]
		i++
		prior := ""
		if (kind == 'R' || kind == 'C') && i+1 < len(tokens) {
			prior = tokens[i]
			i++
		}
		if i >= len(tokens) {
			break
		}
		path := tokens[i]
		i++
		status := map[byte]string{'A': "added", 'M': "modified", 'D': "deleted", 'R': "renamed", 'C': "copied", 'T': "type-changed"}[kind]
		if status == "" {
			status = "unknown"
		}
		result = append(result, c.SourceControlChange{ExplorerGitDecoration: c.ExplorerGitDecoration{Path: path, PreviousPath: prior, Area: area, Status: status}})
	}
	return result
}

func sourceComparison(ctx context.Context, root, target string, known *c.SourceControlComparisonRevision) (c.SourceControlComparison, error) {
	result := c.SourceControlComparison{Target: target, Entries: []c.SourceControlChange{}}
	oid, err := sourceCommit(ctx, root, target)
	if err != nil {
		return result, err
	}
	head, err := sourceCommit(ctx, root, "HEAD")
	if err != nil {
		return result, err
	}
	base, ahead, behind, err := sourceComparisonRange(ctx, root, head, oid)
	if err != nil {
		return result, err
	}
	result.SourceControlComparisonRevision = c.SourceControlComparisonRevision{Head: head, TargetHead: oid, Ahead: ahead, Behind: behind}
	if base != nil {
		result.MergeBase = *base
	}
	if known != nil && *known == result.SourceControlComparisonRevision {
		result.Unchanged = true
		return result, nil
	}
	if head == oid {
		result.LineStats = &c.SourceControlLineStats{}
		return result, nil
	}
	baseline := oid
	if result.MergeBase != "" {
		baseline = result.MergeBase
	}
	result.Entries, err = sourceNameStats(ctx, root, []string{"diff"}, []string{baseline, head}, "committed")
	if err == nil {
		stats := &c.SourceControlLineStats{}
		for _, entry := range result.Entries {
			// Git reports "-" for binary files. They have no text-line delta.
			if entry.Additions != nil && entry.Deletions != nil {
				stats.Additions += *entry.Additions
				stats.Deletions += *entry.Deletions
			}
		}
		result.LineStats = stats
	}
	return result, err
}

// History needs the commit range without reading or diffing changed files.
func sourceComparisonRange(ctx context.Context, root, head, target string) (mergeBase *string, ahead, behind int, err error) {
	if head == target {
		return &head, 0, 0, nil
	}
	base, err := sourceMergeBase(ctx, root, head, target)
	if err != nil {
		return nil, 0, 0, err
	}
	if base != "" {
		mergeBase = &base
	}
	counts, err := sourceGit(ctx, root, "rev-list", "--left-right", "--count", target+"..."+head)
	if err == nil {
		_, _ = fmt.Sscan(counts, &behind, &ahead)
	}
	return mergeBase, ahead, behind, err
}

func sourceMergeBase(ctx context.Context, root, head, target string) (string, error) {
	if head == target {
		return head, nil
	}
	base, err := sourceGit(ctx, root, "merge-base", "--", target, head)
	var exit *exec.ExitError
	if ctx.Err() == nil && errors.As(err, &exit) && exit.ExitCode() == 1 {
		return "", nil
	}
	return strings.TrimSpace(base), err
}

func sourceHistory(ctx context.Context, root string, in c.SourceControlRequest) (c.SourceControlHistory, error) {
	result := c.SourceControlHistory{Items: []c.SourceControlCommit{}, Scope: in.Scope, Authors: []c.SourceControlHistoryAuthor{}}
	filter := in.Filter
	if len(filter.Query) > 256 || len(filter.AuthorEmails) > 20 || len(filter.Refs) > 100 {
		return result, errors.New("Invalid Git history filter")
	}
	for _, email := range filter.AuthorEmails {
		if email == "" || len(email) > 320 || strings.ContainsAny(email, "<>\x00\r\n") {
			return result, errors.New("Invalid Git history author")
		}
	}
	parseDate := func(value string) (time.Time, error) {
		if value == "" {
			return time.Time{}, nil
		}
		if parsed, err := time.Parse(time.RFC3339, value); err == nil {
			return parsed, nil
		}
		return time.ParseInLocation(time.DateOnly, value, time.Local)
	}
	after, aErr := parseDate(filter.After)
	before, bErr := parseDate(filter.Before)
	if aErr != nil || bErr != nil || !after.IsZero() && !before.IsZero() && !after.Before(before) {
		return result, errors.New("History start must be earlier than the end")
	}
	args := []string{"log", "--topo-order", "-z", "--format=%H%x00%P%x00%an%x00%ae%x00%aI%x00%cI%x00%s%x00%B", "--fixed-strings", "--max-count=51"}
	var heads []string
	ref := filter.Ref
	if ref == "" {
		ref = "HEAD"
	}
	if in.Scope != nil && in.Scope.Mode != "all" {
		if len(in.Scope.Heads) > 100 {
			return result, errors.New("Too many Git history references")
		}
		for _, ref := range in.Scope.Heads {
			rev, err := sourceCommit(ctx, root, ref.Revision)
			if err != nil || rev != ref.Revision {
				return result, errors.New("Invalid pinned Git history revision")
			}
			heads = append(heads, rev)
		}
	} else if filter.All || in.Scope != nil && in.Scope.Mode == "all" {
		out, err := sourceGit(ctx, root, "for-each-ref", "--format=%(objectname)", "refs/heads", "refs/remotes")
		if err != nil {
			return result, err
		}
		heads = strings.Fields(out)
		if in.Scope != nil && in.Scope.RefsDigest != nil {
			refs, err := sourceHistoryReferences(ctx, root)
			if err != nil {
				return result, err
			}
			data, _ := json.Marshal(refs)
			if fmt.Sprintf("%x", sha256.Sum256(data)) != *in.Scope.RefsDigest {
				return result, errors.New("Git history references changed. Refresh and try again.")
			}
			for _, ref := range refs {
				heads = append(heads, ref.Revision)
			}
		}
		if head, err := sourceCommit(ctx, root, "HEAD"); err == nil {
			heads = append(heads, head)
		}
		if len(heads) > 2000 {
			return result, errors.New("Too many Git history references")
		}
	} else if len(filter.Refs) > 0 {
		for _, ref := range filter.Refs {
			head, err := sourceCommit(ctx, root, ref)
			if err != nil {
				return result, err
			}
			heads = append(heads, head)
		}
	} else if head, err := sourceCommit(ctx, root, ref); err == nil {
		heads = []string{head}
	} else if ref != "HEAD" {
		return result, err
	}
	if len(heads) == 0 {
		return result, nil
	}
	if in.Target != "" {
		target, err := sourceCommit(ctx, root, in.Target)
		if err != nil {
			return result, err
		}
		heads = append(heads, "^"+target) // Only the commits that the target lacks.
	}
	snapshot, _ := json.Marshal(struct {
		Heads  []string
		Filter c.SourceControlHistoryFilter
	}{heads, filter})
	signature := fmt.Sprintf("%x", sha256.Sum256(snapshot))
	skip := 0
	if in.Cursor != "" {
		digest, offset, ok := strings.Cut(in.Cursor, ":")
		skip, _ = strconv.Atoi(offset)
		if !ok || digest != signature || skip <= 0 || skip > 1_000_000 {
			return result, errors.New("Git history changed. Refresh and try again.")
		}
	}
	args = append(args, "--skip="+strconv.Itoa(skip))
	exactHash := ""
	if query := filter.Query; len(query) >= 4 && len(query) <= 64 && strings.IndexFunc(query, func(r rune) bool { return !strings.ContainsRune("0123456789abcdefABCDEF", r) }) < 0 {
		if oid, err := sourceCommit(ctx, root, query); err == nil {
			for _, head := range heads {
				if _, err = sourceGit(ctx, root, "merge-base", "--is-ancestor", oid, head); err == nil {
					exactHash = oid
					break
				}
			}
		}
	}
	if filter.Query != "" && exactHash == "" {
		args = append(args, "--grep="+filter.Query, "--regexp-ignore-case")
	}
	scopeHeads := heads
	if exactHash != "" {
		heads = []string{exactHash + "^!"}
	}
	for _, email := range filter.AuthorEmails {
		args = append(args, "--author=<"+email+">")
	}
	if !after.IsZero() {
		args = append(args, "--after="+after.Format(time.RFC3339))
	}
	if !before.IsZero() {
		args = append(args, "--before="+before.Format(time.RFC3339))
	}
	if in.Cursor == "" {
		if raw, err := sourceGit(ctx, root, append(append([]string{"rev-list", "--count", "--fixed-strings"}, args[6:]...), heads...)...); err == nil {
			result.Count, _ = strconv.Atoi(strings.TrimSpace(raw))
		}
		if filter.Query == "" && len(filter.AuthorEmails) == 0 && after.IsZero() && before.IsZero() {
			result.ScopeCount = &result.Count
		} else if raw, err := sourceGit(ctx, root, append([]string{"rev-list", "--count"}, scopeHeads...)...); err == nil {
			if count, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil {
				result.ScopeCount = &count
			}
		}
		if raw, err := sourceGit(ctx, root, append(append([]string{"log", "-z", "--format=%an%x00%ae", "--max-count=20000"}, scopeHeads...), "--")...); err == nil {
			authorMap := map[string]int{}
			rows := strings.Split(raw, "\x00")
			for i := 0; i+1 < len(rows); i += 2 {
				email := rows[i+1]
				if j, ok := authorMap[email]; ok {
					result.Authors[j].CommitCount++
				} else if len(result.Authors) < 1000 {
					authorMap[email] = len(result.Authors)
					result.Authors = append(result.Authors, c.SourceControlHistoryAuthor{Name: rows[i], Email: email, CommitCount: 1})
				}
			}
			slices.SortFunc(result.Authors, func(a, b c.SourceControlHistoryAuthor) int {
				return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
			})
		}
	}
	out, err := sourceGit(ctx, root, append(append(args, heads...), "--")...)
	if err != nil {
		return result, err
	}
	rows := strings.Split(out, "\x00")
	refs, _ := sourceHistoryReferences(ctx, root)
	byOID := map[string][]c.SourceControlHistoryReference{}
	for _, ref := range refs {
		byOID[ref.Revision] = append(byOID[ref.Revision], ref)
	}
	for i := 0; i+7 < len(rows) && rows[i] != ""; i += 8 {
		if len(result.Items) == 50 {
			next := signature + ":" + strconv.Itoa(skip+50)
			result.NextCursor = &next
			break
		}
		result.Items = append(result.Items, c.SourceControlCommit{ID: rows[i], ParentIDs: strings.Fields(rows[i+1]), Author: rows[i+2], AuthorEmail: rows[i+3], AuthoredAt: rows[i+4], CommittedAt: rows[i+5], Subject: rows[i+6], Message: strings.TrimSpace(rows[i+7]), Refs: append([]c.SourceControlHistoryReference{}, byOID[rows[i]]...)})
	}
	return result, nil
}

func sourceBranches(ctx context.Context, root string) ([]c.SourceControlBranch, error) {
	const format = "%(refname)%00%(objectname)%00%(upstream:short)%00%(upstream:track)%00%(HEAD)%00%(worktreepath)%00%(subject)%00"
	raw, err := sourceGit(ctx, root, "for-each-ref", "--format="+format, "refs/heads", "refs/remotes")
	result := []c.SourceControlBranch{}
	if err != nil {
		return result, err
	}
	// Fields end in NUL, so a worktree path can itself include a newline.
	parts := strings.Split(raw, "\x00")
	for i := 0; i+6 < len(parts); i += 7 {
		full := strings.TrimPrefix(parts[i], "\n")
		name, kind := strings.TrimPrefix(full, "refs/heads/"), "local"
		if full == name {
			name, kind = strings.TrimPrefix(full, "refs/remotes/"), "remote"
		}
		if name == "" || kind == "remote" && strings.HasSuffix(name, "/HEAD") {
			continue
		}
		row := c.SourceControlBranch{Name: name, FullName: full, WorktreePath: parts[i+5], Kind: kind, Target: parts[i+1], Subject: parts[i+6], Current: parts[i+4] == "*", Occupied: parts[i+5] != "" && parts[i+5] != root}
		if parts[i+2] != "" {
			row.Upstream = &parts[i+2]
			if parts[i+3] != "[gone]" {
				a, b := 0, 0
				for _, value := range strings.Split(strings.Trim(parts[i+3], "[]"), ",") {
					var side string
					var count int
					if _, err := fmt.Sscan(value, &side, &count); err == nil {
						if side == "ahead" {
							a = count
						}
						if side == "behind" {
							b = count
						}
					}
				}
				row.Ahead, row.Behind = &a, &b
			}
		}
		result = append(result, row)
	}
	return result, nil
}

// sourceHistoryReferences maps moving names to immutable commit revisions.
func sourceHistoryReferences(ctx context.Context, root string) ([]c.SourceControlHistoryReference, error) {
	raw, err := sourceGit(ctx, root, "for-each-ref", "--format=%(refname)%00%(objectname)%00%(*objectname)%00%(objecttype)%00%(*objecttype)%00%(HEAD)%00", "refs/heads", "refs/remotes", "refs/tags")
	refs := []c.SourceControlHistoryReference{}
	if err != nil {
		return refs, err
	}
	parts := strings.Split(raw, "\x00")
	for i := 0; i+5 < len(parts); i += 6 {
		full := strings.TrimPrefix(parts[i], "\n")
		rev := parts[i+1]
		var kind, name string
		switch {
		case strings.HasPrefix(full, "refs/heads/"):
			kind, name = "local", strings.TrimPrefix(full, "refs/heads/")
		case strings.HasPrefix(full, "refs/remotes/"):
			kind, name = "remote", strings.TrimPrefix(full, "refs/remotes/")
			if strings.HasSuffix(name, "/HEAD") {
				continue
			}
		case strings.HasPrefix(full, "refs/tags/"):
			kind, name = "tag", strings.TrimPrefix(full, "refs/tags/")
		default:
			continue
		}
		if parts[i+3] != "commit" {
			if parts[i+4] != "commit" {
				continue
			}
			rev = parts[i+2]
		}
		if rev != "" {
			refs = append(refs, c.SourceControlHistoryReference{FullName: full, Name: name, Kind: kind, Revision: rev, IsHead: parts[i+5] == "*"})
		}
	}
	return refs, nil
}

func sourceHistoryContext(ctx context.Context, root string, in c.SourceControlRequest) (c.SourceControlHistoryContext, error) {
	selection := in.Selection
	if selection == nil {
		selection = &c.SourceControlHistorySelection{Mode: "auto"}
	}
	refs, err := sourceHistoryReferences(ctx, root)
	result := c.SourceControlHistoryContext{Refs: refs, Scope: c.SourceControlHistoryScope{Mode: selection.Mode, Heads: []c.SourceControlHistoryReference{}}}
	if err != nil {
		return result, err
	}
	s := &result.Scope
	status, err := readSourceStatus(ctx, root)
	if err != nil {
		return result, err
	}
	if status.Head != nil {
		s.Current = &c.SourceControlHistoryReference{FullName: "HEAD", Name: "HEAD", Kind: "local", Revision: *status.Head, IsHead: true}
	}
	find := func(name string) *c.SourceControlHistoryReference {
		for _, ref := range refs {
			if ref.FullName == name || ref.Name == name {
				return &ref
			}
		}
		return nil
	}
	if status.Branch != nil {
		if ref := find("refs/heads/" + *status.Branch); ref != nil {
			s.Current = ref
		}
	}
	if status.Upstream != nil {
		s.Upstream = find(*status.Upstream)
	}
	add := func(ref *c.SourceControlHistoryReference) {
		if ref != nil && !slices.ContainsFunc(s.Heads, func(r c.SourceControlHistoryReference) bool { return r.Revision == ref.Revision }) {
			s.Heads = append(s.Heads, *ref)
		}
	}
	switch selection.Mode {
	case "auto":
		add(s.Current)
		add(s.Upstream)
	case "comparison":
		if selection.Target != nil {
			s.Comparison = find(*selection.Target)
			if s.Comparison == nil {
				return result, errors.New("Comparison reference no longer exists")
			}
		}
		add(s.Current)
		add(s.Comparison)
	case "all":
		raw, _ := json.Marshal(refs)
		digest := fmt.Sprintf("%x", sha256.Sum256(raw))
		s.RefsDigest = &digest
		add(s.Current)
	case "custom":
		if len(selection.Refs) == 0 || len(selection.Refs) > 100 {
			return result, errors.New("Select one or more history references")
		}
		for _, name := range selection.Refs {
			ref := find(name)
			if ref == nil {
				return result, errors.New("History reference no longer exists")
			}
			add(ref)
		}
	default:
		return result, errors.New("Invalid Git history range")
	}
	target := s.Comparison
	if target == nil {
		target = s.Upstream
	}
	if target != nil && s.Current != nil {
		if base, ahead, behind, err := sourceComparisonRange(ctx, root, s.Current.Revision, target.Revision); err == nil {
			result.Divergence = &c.SourceControlHistoryDivergence{Ref: *target, MergeBase: base, Ahead: ahead, Behind: behind}
			if base != nil {
				s.Base = &c.SourceControlHistoryReference{FullName: *base, Name: *base, Kind: "local", Revision: *base}
			}
		}
	}
	return result, nil
}

func sourceBranchDivergence(ctx context.Context, root string, refs []string) ([]c.SourceControlBranchDivergence, error) {
	if len(refs) > 64 {
		return nil, errors.New("Too many Git branch references")
	}
	rows, err := sourceBranches(ctx, root)
	if err != nil {
		return nil, err
	}
	result := make([]c.SourceControlBranchDivergence, 0, len(refs))
	for _, ref := range refs {
		if !sourceRef(ref) || !strings.HasPrefix(ref, "refs/heads/") && !strings.HasPrefix(ref, "refs/remotes/") {
			return nil, errors.New("Invalid Git branch reference")
		}
		i := slices.IndexFunc(rows, func(row c.SourceControlBranch) bool { return row.FullName == ref })
		item := c.SourceControlBranchDivergence{FullName: ref, Unavailable: i < 0}
		if i >= 0 {
			row := rows[i]
			item.Target, item.Ahead, item.Behind = &row.Target, row.Ahead, row.Behind
			if row.Upstream != nil {
				if oid, err := sourceCommit(ctx, root, *row.Upstream); err == nil {
					item.UpstreamTarget = &oid
					raw, err := sourceGit(ctx, root, "rev-list", "--left-right", "--count", row.Target+"..."+oid)
					ahead, behind := 0, 0
					if _, parseErr := fmt.Sscan(raw, &ahead, &behind); err == nil && parseErr == nil {
						item.Ahead, item.Behind = &ahead, &behind
					} else {
						item.Unavailable = true
					}
				} else {
					item.Unavailable = true
				}
			}
		}
		result = append(result, item)
	}
	return result, nil
}
