package main

import "golang.org/x/sys/unix"

// dropTermios sets, and drops what was typed and not read yet.
const getTermios, setTermios, dropTermios = unix.TCGETS, unix.TCSETS, unix.TCSETSF
