//go:build !linux

package hostprobe

import "github.com/Neuvelia/tarmind/internal/app/permissions"

// kernelFacts reports no kernel mechanism: Landlock and unprivileged
// namespaces are Linux features and macOS and Windows have no equivalent here.
func kernelFacts() permissions.Facts { return permissions.Facts{} }
