package main

import (
	"os/exec"

	"github.com/Neuvelia/tarmind/internal/adapter/confine"
	"github.com/Neuvelia/tarmind/internal/shell"
)

// landlock gives the Shell launcher the kernel's write confinement (F3.9b T8).
// It is composed here because adapters never import each other.
type landlock struct{}

// Confine implements shell.WriteConfiner.
func (landlock) Confine(command *exec.Cmd, root string, directories []string) (shell.ConfinedStart, error) {
	start, err := confine.Confine(command, root, directories)
	if err != nil {
		return nil, err // never a typed nil in the interface
	}
	return start, nil
}
