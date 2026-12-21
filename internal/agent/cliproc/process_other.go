//go:build !darwin && !linux && !windows

package cliproc

import "context"

// Run fails closed: process ownership is implemented for Darwin, Linux and Windows only.
func Run(context.Context, Spec) error {
	return newError(StageUnsupported, nil, nil)
}
