package main

import (
	"fmt"
	"os"
)

// canonicalDir returns the path of the open directory d as the kernel
// names it.
func canonicalDir(d *os.File) (string, error) {
	return os.Readlink(fmt.Sprintf("/proc/self/fd/%d", d.Fd()))
}
