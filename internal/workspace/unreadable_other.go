//go:build !linux

package workspace

func (c *checker) unreadableProcess(f openFile, last bool) (bool, string, bool) {
	return false, "", false
}
