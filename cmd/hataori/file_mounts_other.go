//go:build !linux && !darwin

package main

import "errors"

// fileMounts cannot list mounts here, so no confined file root is proved.
func fileMounts() ([]fileMount, error) {
	return nil, errors.New("the system's mounts cannot be listed")
}
