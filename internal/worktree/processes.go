package worktree

import "context"

// Processes ends what was started in a worktree. A process that still works
// there holds it open, and could write into it while it is deleted.
type Processes interface {
	// End returns nil only when nothing started in directory, or below it, can
	// run any more. It is bounded and gives up with an error.
	End(ctx context.Context, directory string) error
}

// EndProcessesWith makes Remove end the processes of a worktree with p before it
// deletes anything, and keep the worktree when p cannot. Call it before the
// first Remove. Without it Remove ends nothing.
func (m *Manager) EndProcessesWith(p Processes) { m.processes = p }

func (m *Manager) endProcesses(ctx context.Context, h *Handle) error {
	if m.processes == nil {
		return nil
	}
	if err := m.processes.End(ctx, h.path); err != nil {
		return fail(CodeRemove, "a process that was started in the worktree could not be stopped, so nothing more was deleted; end it before you delete the worktree", err)
	}
	return nil
}
