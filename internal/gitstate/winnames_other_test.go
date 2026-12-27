//go:build !windows

package gitstate

import (
	"context"
	"reflect"
	"testing"
)

// Issue #324: names that only Windows rewrites stay ordinary files elsewhere.
func TestNamesWindowsRewritesAreOrdinaryFiles(t *testing.T) {
	ctx := context.Background()
	dir := anyRepo(t)
	baseline, err := Capture(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{"CON", "dot", "dot.", "space "}
	for _, name := range names {
		write(t, dir, name, name)
	}
	got, err := Changed(ctx, baseline)
	if err != nil || !reflect.DeepEqual(got, names) {
		t.Fatalf("got %q, %v", got, err)
	}
}
