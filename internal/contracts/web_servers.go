package contracts

// WorktreeWebServersRequest asks which local web pages a Worktree's
// processes serve.
type WorktreeWebServersRequest struct {
	WorktreeID string `json:"worktreeId"`
}

// WorktreeWebServer is a listening HTTP server that answered with an HTML
// page, owned by a process started from the Worktree or working inside it.
type WorktreeWebServer struct {
	URL  string `json:"url"`
	Port int    `json:"port"`
	// Name is the program serving the page, such as vite or next.
	Name string `json:"name"`
	PID  int    `json:"pid"`
}

type WorktreeWebServers struct {
	Servers []WorktreeWebServer `json:"servers"`
}
