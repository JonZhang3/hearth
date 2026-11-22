package runtimeclient

import (
	"context"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

func (client *Client) ListDirectory(ctx context.Context, workspace, path string) ([]c.DirectoryEntry, error) {
	var result []c.DirectoryEntry
	err := client.Request(ctx, "files.listDirectory", c.FileRequest{WorkspaceID: workspace, RelativePath: path}, &result)
	return result, err
}
func (client *Client) FileMutation(ctx context.Context, method string, input c.FileRequest) (*c.FileMutationResult, error) {
	var result c.FileMutationResult
	err := client.Request(ctx, method, input, &result)
	return &result, err
}
func (client *Client) FileTarget(ctx context.Context, workspace, path, purpose string) (*c.NativeFileTarget, error) {
	var result c.NativeFileTarget
	err := client.Request(ctx, "files.resolveNativeTarget", c.FileRequest{WorkspaceID: workspace, RelativePath: path, Purpose: purpose}, &result)
	return &result, err
}
func (client *Client) ExplorerDecorations(ctx context.Context, workspace string) ([]c.ExplorerGitDecoration, error) {
	var result c.GitDecorationResult
	err := client.Request(ctx, "git.decorations", c.FileRequest{WorkspaceID: workspace}, &result)
	// The renderer uses compact glyphs; the wire retains source enum values.
	codes := map[string]string{"added": "A", "modified": "M", "deleted": "D", "renamed": "R", "copied": "C", "type-changed": "T", "unmerged": "U", "unknown": "?"}
	for i := range result.Entries {
		result.Entries[i].Status = codes[result.Entries[i].Status]
	}
	return result.Entries, err
}
func (client *Client) ReadFile(ctx context.Context, workspace, path string) (*c.FileReadResult, error) {
	return client.ReadEditorFile(ctx, workspace, path, false)
}

// ReadEditorFile can request the disk text for a recovered draft before switching to a preview.
func (client *Client) ReadEditorFile(ctx context.Context, workspace, path string, recoverText bool) (*c.FileReadResult, error) {
	var result c.FileReadResult
	err := client.Request(ctx, "files.read", c.FileRequest{WorkspaceID: workspace, RelativePath: path, RecoverText: recoverText}, &result)
	return &result, err
}

// UpdateFileDraft changes only one editor's recovery fields in the Runtime store.
func (client *Client) UpdateFileDraft(ctx context.Context, input c.FileDraftUpdateInput) (*c.FileDraftUpdateResult, error) {
	var result c.FileDraftUpdateResult
	err := client.Request(ctx, "workspaceSession.updateFileDraft", input, &result)
	return &result, err
}

func (client *Client) SearchFiles(ctx context.Context, workspace, query string, limit int) (c.FileSearchResult, error) {
	var result c.FileSearchResult
	err := client.Request(ctx, "files.search", c.FileRequest{WorkspaceID: workspace, Query: query, Limit: limit}, &result)
	return result, err
}
