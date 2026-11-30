package main

import (
	"errors"
	"io"
	"net"
	"syscall"
)

// browserEndpointErrorCategory classifies the existing owned-endpoint GET
// failure without formatting its error, URL, address, or response.
func browserEndpointErrorCategory(err error) string {
	var timeout net.Error
	switch {
	case errors.As(err, &timeout) && timeout.Timeout():
		return "timeout"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "refused"
	case errors.Is(err, syscall.ECONNRESET):
		return "reset"
	case errors.Is(err, io.EOF):
		return "eof"
	default:
		return "other"
	}
}
