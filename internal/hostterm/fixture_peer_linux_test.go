package hostterm

import "golang.org/x/sys/unix"

// socketPeer returns the pid of the peer of the connected Unix socket fd:
// for a client, the process that listens.
func socketPeer(fd int) (int, error) {
	cred, err := unix.GetsockoptUcred(fd, unix.SOL_SOCKET, unix.SO_PEERCRED)
	if err != nil {
		return 0, err
	}
	return int(cred.Pid), nil
}
