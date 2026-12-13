package workerssh

import (
	"fmt"
	"os"
	"testing"

	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/proctest"
)

func TestMain(m *testing.M) {
	proctest.EndWithTest()
	if len(os.Args) == 3 {
		var err error
		switch os.Args[1] {
		case "readiness-host":
			err = host.Run(os.Args[2])
		case "ssh-stderr-parent", "ssh-stderr-child":
			err = sshStderrHelper(os.Args[1], os.Args[2])
		default:
			os.Exit(m.Run())
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}
