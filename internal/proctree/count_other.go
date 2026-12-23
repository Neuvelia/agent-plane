//go:build unix && !linux

package proctree

// countGroup is a lower bound: without /proc the caller only knows the group is
// not empty.
func countGroup(int) int { return 1 }

// onlyZombies and noneListed prove nothing here: a listing is not proof without
// /proc, so only the kernel's own answer makes the group empty.
func onlyZombies(int) bool { return false }

func noneListed(int) bool { return false }
