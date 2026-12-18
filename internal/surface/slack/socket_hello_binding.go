package slack

import (
	"errors"
	"strings"
)

// Binding failures form a closed set, like the decode failures they sit
// beside. They never quote the expected or the received application ID.
var (
	errSocketHelloExpectationMissing = errors.New("slack: socket hello: no expected application")
	errSocketHelloAppMismatch        = errors.New("slack: socket hello names another application")
)

// bindSocketHelloApp accepts one received Socket Mode hello only when it names
// exactly the expected application. expected is the caller's own, independently
// established application ID; this helper never derives one from auth.test
// (which reports no application), a bot ID, a webhook or another connection.
//
// A blank expectation refuses before the frame is read. A frame the decoder
// refuses returns the decoder's own fixed error. An application ID that is not
// byte-for-byte equal to expected, including one that differs only in case or
// surrounding space, is a mismatch. Every failure returns the zero facts.
//
// It is pure: it sends no ACK, opens no connection, calls nothing back and
// grants no inbound authority. Accepting a hello says only that the connection
// announced the expected application.
func bindSocketHelloApp(expected string, data []byte) (socketHelloFacts, error) {
	if strings.TrimSpace(expected) == "" {
		return socketHelloFacts{}, errSocketHelloExpectationMissing
	}
	facts, err := decodeSocketHello(data)
	if err != nil {
		return socketHelloFacts{}, err
	}
	if facts.AppID != expected {
		return socketHelloFacts{}, errSocketHelloAppMismatch
	}
	return facts, nil
}
