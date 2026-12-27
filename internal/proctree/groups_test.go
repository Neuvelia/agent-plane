//go:build linux || darwin

package proctree

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestAnswerGroupsAsksAloneOnlyWhatTheListingDoesNotSettle(t *testing.T) {
	live := []Process{{Identity: Identity{PID: 10}, Group: 10, Live: true}}
	dead := []Process{{Identity: Identity{PID: 20}, Group: 20}}
	for name, final := range map[string]bool{"final": true, "not final": false} {
		var asked []int
		listing := groupListing{
			members: map[int][]Process{10: live, 20: dead},
			final:   final,
			gone: func(pgid int) error {
				if pgid == 30 {
					return nil
				}
				return errors.New("exists")
			},
			alone: func(pgid int) ([]Process, error) { asked = append(asked, pgid); return nil, nil },
		}
		got, err := listing.answerGroups(context.Background(), []int{10, 20, 30, 40, 40})
		if err != nil || len(got) != 4 || !reflect.DeepEqual(got[10].Members, live) {
			t.Fatal(name, got, err)
		}
		want := []int{40} // listed nowhere, yet the kernel knows it
		if !final {
			want = []int{20, 40}
		}
		if !reflect.DeepEqual(asked, want) {
			t.Fatalf("%s: asked alone %v, want %v", name, asked, want)
		}
	}
}

func TestListGroupsStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ListGroups(ctx, []int{1 << 30}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
