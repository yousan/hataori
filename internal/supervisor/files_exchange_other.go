//go:build !linux && !darwin

package supervisor

import "errors"

func exchangeFiles(dir int, from, to string) error {
	return errors.New("atomic file exchange is unsupported on this platform")
}
