package supervisor

import "golang.org/x/sys/unix"

func makeWorkerFIFO(path string) error { return unix.Mkfifo(path, 0600) }
