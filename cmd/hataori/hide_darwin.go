package main

import "golang.org/x/sys/unix"

// dropTermios sets, and drops what was typed and not read yet.
const getTermios, setTermios, dropTermios = unix.TIOCGETA, unix.TIOCSETA, unix.TIOCSETAF
