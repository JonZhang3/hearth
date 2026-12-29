package contracts

import (
	"encoding/json"
	"time"
)

// SourceControlRemoteTimeout gives network operations their own request budget.
const SourceControlRemoteTimeout = 120 * time.Second

// SourceControlRequest carries the existing Git RPC inputs used by the native workbench.
type SourceControlRequest struct {
	Selection         *SourceControlHistorySelection `json:"selection,omitempty"`
	Scope             *SourceControlHistoryScope     `json:"scope,omitempty"`
	Refs              []string                       `json:"refs,omitempty"`
	ThreadID          string                         `json:"threadId,omitempty"`
	TurnIDs           []string                       `json:"turnIds,omitempty"`
	IncludeDivergence *bool                          `json:"includeDivergence,omitempty"`
	WorktreeID        string                         `json:"worktreeId"`
	Source            GitDiffSource                  `json:"source"`
	Collection        string                         `json:"collection,omitempty"`
	Action            string                         `json:"action,omitempty"`
	Paths             []string                       `json:"paths,omitempty"`
	DiscardTargets    []ExplorerGitDecoration        `json:"discardTargets,omitempty"`
	Area              string                         `json:"area,omitempty"`
	Message           string                         `json:"message,omitempty"`
	All               bool                           `json:"all,omitempty"`
	Amend             bool                           `json:"amend,omitempty"`
	Signoff           bool                           `json:"signoff,omitempty"`
	Commit            string                         `json:"commit,omitempty"`
	Branch            string                         `json:"branch,omitempty"`
	StartPoint        string                         `json:"startPoint,omitempty"`
	NewName           string                         `json:"newName,omitempty"`
	Upstream          string                         `json:"upstream,omitempty"`
	Name              string                         `json:"name,omitempty"`
	Target            string                         `json:"target,omitempty"`
	Cursor            string                         `json:"cursor,omitempty"`
	Remote            string                         `json:"remote,omitempty"`
	URL               string                         `json:"url,omitempty"`
	PushURL           *string                        `json:"pushUrl,omitempty"`
	Fetch             bool                           `json:"fetch,omitempty"`
	SetUpstream       bool                           `json:"setUpstream,omitempty"`
	ExpectedSource    *SourceControlPushSource       `json:"expectedSource,omitempty"`
	Filter            SourceControlHistoryFilter     `json:"filter"`
	Operation         string                         `json:"operation,omitempty"`

	KnownComparison *SourceControlComparisonRevision `json:"knownComparison,omitempty"`
}

// MarshalJSON omits unrelated input fields from the shared request envelope.
func (r SourceControlRequest) MarshalJSON() ([]byte, error) {
	type wire SourceControlRequest
	source, filter := r.Source, r.Filter
	encoded, err := json.Marshal(struct {
		Source *GitDiffSource              `json:"source,omitempty"`
		Filter *SourceControlHistoryFilter `json:"filter,omitempty"`
		*wire
	}{
		Source: func() *GitDiffSource {
			if source.Kind == "" {
				return nil
			}
			return &source
		}(),
		Filter: func() *SourceControlHistoryFilter {
			if filter.Query == "" && len(filter.AuthorEmails) == 0 && filter.After == "" && filter.Before == "" && filter.Ref == "" && len(filter.Refs) == 0 && !filter.All {
				return nil
			}
			return &filter
		}(),
		wire: (*wire)(&r),
	})
	return encoded, err
}

// UnmarshalJSON distinguishes an omitted push URL from an explicit clear.
func (r *SourceControlRequest) UnmarshalJSON(raw []byte) error {
	type wire SourceControlRequest
	var value wire
	if err := json.Unmarshal(raw, &value); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	if string(fields["pushUrl"]) == "null" {
		value.PushURL = new("")
	}
	*r = SourceControlRequest(value)
	return nil
}

type SourceControlChange struct {
	ExplorerGitDecoration
	Additions *int `json:"additions,omitempty"`
	Deletions *int `json:"deletions,omitempty"`
}

type SourceControlStatus struct {
	Branch                *string                           `json:"branch"`
	Head                  *string                           `json:"head"`
	Upstream              *string                           `json:"upstream"`
	Ahead                 int                               `json:"ahead"`
	Behind                int                               `json:"behind"`
	Operation             string                            `json:"operation"`
	Entries               []SourceControlChange             `json:"entries"`
	WorktreeLineStats     *SourceControlLineStats           `json:"worktreeLineStats,omitempty"`
	WorktreeFileLineStats map[string]SourceControlLineStats `json:"worktreeFileLineStats,omitempty"`
}

// SourceControlDiffExpired is the state of a file in a past turn whose content is no longer
// kept, because a later turn of the Chat changed files. Its line counts remain.
const SourceControlDiffExpired = "expired"

type SourceControlDiff struct {
	ChangeType   string `json:"changeType,omitempty"`
	PreviousPath string `json:"previousPath,omitempty"`
	Path         string `json:"path"`
	// Checkout is the Worktree that Path starts in, if not the Chat's own. Only the files
	// of a past turn have one.
	Checkout  string `json:"checkout,omitempty"`
	State     string `json:"state"`
	Original  string `json:"original,omitempty"`
	Modified  string `json:"modified,omitempty"`
	Patch     string `json:"patch,omitempty"`
	Additions *int   `json:"additions,omitempty"`
	Deletions *int   `json:"deletions,omitempty"`
	// Old and New describe the two file versions. A side that does not exist is
	// nil, as both are for a past turn, which is stored with its Chat.
	Old *SourceControlDiffSide `json:"old,omitempty"`
	New *SourceControlDiffSide `json:"new,omitempty"`
	// Unchanged reports that both sides hold the same bytes, as a pure rename does.
	Unchanged bool `json:"unchanged,omitempty"`
}

// SourceControlDiffSide identifies one version of a changed file, so its
// content can be opened with FilePreviewOpenMethod.
type SourceControlDiffSide struct {
	Size     int64  `json:"size"`
	MimeType string `json:"mimeType,omitempty"`
	// Object is the content in the repository, or empty for the Worktree's file.
	Object string `json:"object,omitempty"`
	// Version changes whenever the content may have.
	Version string `json:"version"`
	// Encoding names the encoding the text was converted from, if not UTF-8.
	Encoding string `json:"encoding,omitempty"`
	// LFSMissing marks a Git LFS pointer whose content is not on this host.
	LFSMissing bool `json:"lfsMissing,omitempty"`
	// Commit is the commit a submodule stands at, and Dirty whether it has
	// changes of its own.
	Commit string `json:"commit,omitempty"`
	Dirty  bool   `json:"dirty,omitempty"`
}

// SourceControlDiffEntry adds optional summary counts to a Native Diff source.
type SourceControlDiffEntry struct {
	GitDiffSource
	Additions *int `json:"additions,omitempty"`
	Deletions *int `json:"deletions,omitempty"`
}

// GitDiffAreaCombined compares the committed file with the working file across the index.
const GitDiffAreaCombined = "combined"

type SourceControlPatch struct {
	State  string `json:"state"`
	Patch  string `json:"patch,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// SourceControlChatSwitch is the git.branch action that switches a Worktree
// only while no Chat works in it, and loses no change. Branch is a full ref.
// ThreadID, whose first message asks for it and names Paths, may be empty.
const SourceControlChatSwitch = "switch-for-chat"

// SourceControlChatPaths is the git.branch action that changes nothing and
// fails unless the Worktree has Paths.
const SourceControlChatPaths = "check-for-chat"

type SourceControlMutation struct {
	RemoteSummary     *SourceControlRemoteSummary `json:"remoteSummary,omitempty"`
	RemoteChange      *SourceControlRemoteChange  `json:"remoteChange,omitempty"`
	Status            SourceControlStatus         `json:"status"`
	StatusUnavailable bool                        `json:"statusUnavailable,omitempty"`
	RemoteResults     []SourceControlRemoteResult `json:"remoteResults,omitempty"`
}

type SourceControlRemoteSummary struct {
	Action          string `json:"action"`
	Pulled          int    `json:"pulled,omitempty"`
	Pushed          int    `json:"pushed,omitempty"`
	UpdatedBranches int    `json:"updatedBranches,omitempty"`
	AddedBranches   int    `json:"addedBranches,omitempty"`
	RemovedBranches int    `json:"removedBranches,omitempty"`
	ChangedTags     int    `json:"changedTags,omitempty"`
	Changed         bool   `json:"changed"`
	Completed       bool   `json:"completed"`
	FailedPhase     string `json:"failedPhase,omitempty"`
}

type SourceControlRefChange struct {
	From string  `json:"from"`
	To   *string `json:"to"`
}

type SourceControlRemoteChange struct {
	WorktreeIDs []string                 `json:"worktreeIds"`
	Remote      string                   `json:"remote"`
	NewName     *string                  `json:"newName"`
	Refs        []SourceControlRefChange `json:"refs"`
}

type SourceControlRemoteResult struct {
	Remote string `json:"remote"`
	Error  string `json:"error,omitempty"`
}

func IsSourceControlMethod(method string) bool {
	switch method {
	case "git.status", "git.diff", "git.turnDiffFiles", "git.exportPatch", "git.change", "git.commit", "git.branch", "git.createTag", "git.recover", "git.history", "git.historyContext", "git.historyAuthors", "git.historyCount", "git.commitFiles", "git.branches", "git.branchDivergence", "git.turnChanges", "git.compare", "git.remotes", "git.remote":
		return true
	}
	return false
}

type SourceControlPushSource struct {
	Branch string `json:"branch"`
	Head   string `json:"head"`
}
type SourceControlHistoryFilter struct {
	Query        string   `json:"query"`
	AuthorEmails []string `json:"authorEmails"`
	After        string   `json:"after,omitempty"`
	Before       string   `json:"before,omitempty"`
	Ref          string   `json:"ref,omitempty"`
	Refs         []string `json:"refs,omitempty"`
	All          bool     `json:"all,omitempty"`
}
type SourceControlCommit struct {
	CommittedAt string                          `json:"committedAt"`
	Refs        []SourceControlHistoryReference `json:"refs"`
	ID          string                          `json:"id"`
	ParentIDs   []string                        `json:"parentIds"`
	Author      string                          `json:"author"`
	AuthorEmail string                          `json:"authorEmail"`
	AuthoredAt  string                          `json:"authoredAt"`
	Subject     string                          `json:"subject"`
	Message     string                          `json:"message"`
}
type SourceControlHistoryAuthor struct {
	Name        string `json:"name"`
	Email       string `json:"email"`
	CommitCount int    `json:"commitCount"`
}

type SourceControlHistory struct {
	Scope       *SourceControlHistoryScope   `json:"snapshotScope,omitempty"`
	DidHitLimit bool                         `json:"didHitLimit"`
	Count       int                          `json:"count"`
	ScopeCount  *int                         `json:"scopeCount,omitempty"`
	Authors     []SourceControlHistoryAuthor `json:"authors,omitempty"`
	Items       []SourceControlCommit        `json:"items"`
	NextCursor  *string                      `json:"nextCursor"`
}
type SourceControlBranch struct {
	WorktreePath         string  `json:"-"`
	Subject              string  `json:"subject"`
	CheckedOutWorktreeID *string `json:"checkedOutWorktreeId"`
	Name                 string  `json:"name"`
	FullName             string  `json:"fullName"`
	Kind                 string  `json:"kind"`
	Current              bool    `json:"current"`
	Target               string  `json:"target"`
	Upstream             *string `json:"upstream"`
	Ahead                *int    `json:"ahead"`
	Behind               *int    `json:"behind"`
	Occupied             bool    `json:"occupied"`
}

// SourceControlComparisonRevision identifies the endpoints and their visible history.
type SourceControlComparisonRevision struct {
	Head       string `json:"head"`
	TargetHead string `json:"targetHead"`
	MergeBase  string `json:"mergeBase,omitempty"`
	Ahead      int    `json:"ahead"`
	Behind     int    `json:"behind"`
}

type SourceControlComparison struct {
	SourceControlComparisonRevision
	LineStats *SourceControlLineStats `json:"lineStats,omitempty"`
	Target    string                  `json:"target"`
	Unchanged bool                    `json:"unchanged,omitempty"`
	Entries   []SourceControlChange   `json:"entries"`
}
type SourceControlLineStats struct {
	Additions int `json:"additions"`
	Deletions int `json:"deletions"`
}

type SourceControlRemote struct {
	HeadBranch *string  `json:"headBranch"`
	Name       string   `json:"name"`
	FetchURL   string   `json:"fetchUrl"`
	PushURL    string   `json:"pushUrl"`
	Branches   []string `json:"branches"`
}

func parseSourceControlResult(method string, raw json.RawMessage) (any, error) {
	var result any
	switch method {
	case "git.status":
		result = new(SourceControlStatus)
	case "git.turnDiffFiles":
		result = new([]SourceControlDiffEntry)
	case "git.diff":
		result = new(SourceControlDiff)
	case "git.exportPatch":
		result = new(SourceControlPatch)
	case "git.history", "git.historyAuthors", "git.historyCount":
		result = new(SourceControlHistory)
	case "git.historyContext":
		result = new(SourceControlHistoryContext)
	case "git.branchDivergence":
		result = new([]SourceControlBranchDivergence)
	case "git.turnChanges":
		result = new([]SourceControlTurnSummary)
	case "git.commitFiles":
		result = new([]SourceControlChange)
	case "git.branches":
		result = new([]SourceControlBranch)
	case "git.compare":
		result = new(SourceControlComparison)
	case "git.remotes":
		result = new([]SourceControlRemote)
	default:
		result = new(SourceControlMutation)
	}
	if err := json.Unmarshal(raw, result); err != nil {
		return nil, err
	}
	return result, nil
}

type SourceControlHistoryReference struct {
	FullName string `json:"fullName"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Revision string `json:"revision"`
	IsHead   bool   `json:"isHead"`
}
type SourceControlHistorySelection struct {
	Mode   string   `json:"mode"`
	Target *string  `json:"target,omitempty"`
	Refs   []string `json:"refs,omitempty"`
}
type SourceControlHistoryScope struct {
	Mode       string                          `json:"mode"`
	Current    *SourceControlHistoryReference  `json:"current"`
	Upstream   *SourceControlHistoryReference  `json:"upstream"`
	Base       *SourceControlHistoryReference  `json:"base"`
	Comparison *SourceControlHistoryReference  `json:"comparison"`
	Heads      []SourceControlHistoryReference `json:"heads"`
	RefsDigest *string                         `json:"refsDigest"`
}
type SourceControlHistoryContext struct {
	Scope      SourceControlHistoryScope       `json:"scope"`
	Refs       []SourceControlHistoryReference `json:"refs"`
	Divergence *SourceControlHistoryDivergence `json:"divergence"`
}
type SourceControlHistoryDivergence struct {
	Ref       SourceControlHistoryReference `json:"ref"`
	MergeBase *string                       `json:"mergeBase"`
	Ahead     int                           `json:"ahead"`
	Behind    int                           `json:"behind"`
}
type SourceControlBranchDivergence struct {
	FullName       string  `json:"fullName"`
	Target         *string `json:"target"`
	UpstreamTarget *string `json:"upstreamTarget"`
	Ahead          *int    `json:"ahead"`
	Behind         *int    `json:"behind"`
	Unavailable    bool    `json:"unavailable"`
}
type SourceControlTurnSummary struct {
	TurnID string              `json:"turnId"`
	State  string              `json:"state"`
	Files  []SourceControlDiff `json:"files"`
}
