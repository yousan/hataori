package tmux

import "errors"

func ownFixtureDaemons() error {
	return errors.New("the macOS test fixture requires tmux >=3.2 for foreground ownership")
}
