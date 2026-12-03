//go:build darwin && !cgo

package supervisor

// Without libc's descriptor ACL API, effective privacy cannot be verified.
func snapshotDarwinPrivate(*snapshotDarwinFile, bool) error { return errSnapshot }
