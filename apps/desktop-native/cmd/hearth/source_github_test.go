package main

import (
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

func TestSourceGitHubLinkKeepsCredentialsAndUntrustedHostsOut(t *testing.T) {
	remotes := []c.SourceControlRemote{
		{Name: "first", FetchURL: "git@github.com:other/repo.git"},
		{Name: "origin", FetchURL: "https://github.com.example.invalid/other/repo", PushURL: "ssh://git@github.com/owner/project.git?secret=fixture"},
	}
	if got := sourceGitHubRepositoryURL(remotes); got != "https://github.com/owner/project" {
		t.Fatalf("unexpected origin link: %q", got)
	}
	for _, raw := range []string{
		"https://github.com@example.invalid/owner/project",
		"https://github.com/owner/project%2Fcommit",
		"git@github.com:../project",
	} {
		if got := sourceGitHubRepositoryURL([]c.SourceControlRemote{{FetchURL: raw}}); got != "" {
			t.Fatalf("invalid remote produced a GitHub link: %q", got)
		}
	}
}
