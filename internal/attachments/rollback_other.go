//go:build !linux && !darwin

package attachments

func relocateCopy(from int, old string, to int, name string) error { return errCopy }
