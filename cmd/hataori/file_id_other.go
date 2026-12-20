//go:build !unix

package main

import "os"

// fileID cannot name a file here, so no confined file root is proved.
func fileID(os.FileInfo) (string, bool) { return "", false }
