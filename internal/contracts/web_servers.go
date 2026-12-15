package contracts

// WorktreeWebServersRequest asks which local web pages a Worktree's
// processes serve.
type WorktreeWebServersRequest struct {
	WorktreeID string `json:"worktreeId"`
}

// WorktreeWebServer is a listening HTTP server that answered with an HTML
// page, owned by a process started from the Worktree or working inside it, or
// by a container of its Docker Compose project.
type WorktreeWebServer struct {
	URL  string `json:"url"`
	Port int    `json:"port"`
	// Name is the program serving the page, such as vite or next, or the
	// Compose service.
	Name string `json:"name"`
	// PID is zero for a container.
	PID int `json:"pid"`
}

type WorktreeWebServers struct {
	Servers []WorktreeWebServer `json:"servers"`
}
