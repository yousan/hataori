//go:build darwin && !cgo

package supervisor

import "os"

// Without libc's descriptor ACL API, effective privacy cannot be verified.
func snapshotDarwinPrivate(*os.File, bool) error { return errSnapshot }
