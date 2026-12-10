//go:build !linux

package workspace

func (c *checker) unreadableProcess(f openFile) (bool, string) { return false, "" }
