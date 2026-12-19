//go:build !linux

package supervisor

import "os"

func (*putBackRestore) restoreLocked(*os.Root, putBackRef, snapshotRef, string, placing, string) (putBackRestoreResult, error) {
	return putBackRestoreResult{Status: putBackRestoreRefused}, errPutBackRestore
}
