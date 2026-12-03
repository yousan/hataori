//go:build !linux

package supervisor

import "os"

func snapshotStateFilesystem(*os.File) (snapshotAccessModel, error) {
	return 0, errSnapshot
}
