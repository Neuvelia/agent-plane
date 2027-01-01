package proctree

import (
	"os"
	"os/exec"
	"testing"
)

// kept records what a Keeper is given; its Starting records nothing.
type kept struct {
	directories []string
	trees       []*Tree
}

func (*kept) Starting() RecordEntry { return nil }

func (k *kept) Keep(directory string, tree *Tree) {
	k.directories = append(k.directories, directory)
	k.trees = append(k.trees, tree)
}

// roadmap: F3.1-AC9
func TestAKeeperGetsEveryStartedTreeAndNoOther(t *testing.T) {
	keeper := &kept{}
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Dir = t.TempDir()
	tree, err := StartRecorded(cmd, nil, keeper)
	if err != nil {
		t.Fatal(err)
	}
	if err := tree.Wait(); err != nil {
		t.Fatal(err)
	}
	if _, err := StartRecorded(exec.Command(cmd.Dir+"/missing"), nil, keeper); err == nil {
		t.Fatal("a missing program started")
	}
	if len(keeper.trees) != 1 || keeper.trees[0] != tree || keeper.directories[0] != cmd.Dir {
		t.Fatalf("kept %v", keeper.directories)
	}
}
