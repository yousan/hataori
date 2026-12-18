package claudecode

import "testing"

// Claude Code 2.1.352 (#2928) passes the real-CLI start tests with the codec
// as it was for 2.1.348; its captures only record it. They are every scenario
// of TestLiveTrustFiles and TestLiveFolderTrust, replayed as for 2.1.346.
func TestTrustDialogsOf2_1_352(t *testing.T) {
	replayLiveTrustRuns(t, "2.1.352", 50)
}
