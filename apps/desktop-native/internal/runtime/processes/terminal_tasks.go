package processes

// TerminalTask identifies a process observed in an owned Unix terminal session.
type TerminalTask struct {
	PID, Session int
	ParentPID    int
	StartedAt    string
}
