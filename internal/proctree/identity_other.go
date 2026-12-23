//go:build !linux && !darwin

package proctree

import (
	"context"
	"errors"
	"fmt"
)

var errNoIdentity = fmt.Errorf("process identity on this platform: %w", errors.ErrUnsupported)

// ReadHost always fails: this platform has no readable process identity.
func ReadHost() (Host, error) { return Host{}, errNoIdentity }

// ReadProcess always fails: this platform has no readable process identity.
func ReadProcess(int) (Process, error) { return Process{}, errNoIdentity }

// GroupMembers always fails: this platform has no readable process identity.
func GroupMembers(int) ([]Process, error) { return nil, errNoIdentity }

// ListGroups always fails: this platform has no readable process identity.
func ListGroups(context.Context, []int) (map[int]Group, error) { return nil, errNoIdentity }
