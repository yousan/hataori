package hostterm

import "golang.org/x/sys/unix"

// socketPeer returns the pid of the peer of the connected Unix socket fd:
// for a client, the process that listens.
func socketPeer(fd int) (int, error) {
	return unix.GetsockoptInt(fd, unix.SOL_LOCAL, unix.LOCAL_PEERPID)
}
