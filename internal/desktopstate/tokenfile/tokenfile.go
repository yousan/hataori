// Package tokenfile names the token files of the desktop app's saved
// connections. It imports nothing, so that a chat service's driver can ask
// without the desktop's state.
package tokenfile

import "strings"

// Prefix starts the name of a saved connection's token file.
const Prefix = "desktop-integration-"

// Is reports whether name is that of a saved connection's token file. The
// connection is bound to what the file holds, so no one is to be told to put
// another token there.
func Is(name string) bool { return strings.HasPrefix(name, Prefix) }
