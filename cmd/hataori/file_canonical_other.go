//go:build !linux && !darwin

package main

import (
	"errors"
	"os"
)

// canonicalDir cannot name an open directory here, so no confined file root
// is proved.
func canonicalDir(*os.File) (string, error) {
	return "", errors.New("the system cannot name an open directory")
}
