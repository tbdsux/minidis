//go:build !unix

package node

import "time"

// processCPU returns 0: Getrusage is Unix only.
// shortcut: no node load outside Unix; use GetProcessTimes if the node runs on Windows.
func processCPU() time.Duration { return 0 }
