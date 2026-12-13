package tmux

import (
	"errors"
	"os"
)

func ownFixtureDaemons() error {
	return errors.New("the macOS test fixture requires tmux >=3.2 for foreground ownership")
}

func adoptedFixtureServers() ([]*os.Process, error) { return nil, nil }

func legacyFixtureServerPID(string) (int, bool) { return 0, false }
