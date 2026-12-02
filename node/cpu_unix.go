//go:build unix

package node

import (
	"syscall"
	"time"
)

// processCPU returns the CPU time the node's process used.
// shortcut: ffmpeg and yt-dlp aren't counted, as rusage has children only once they exit; sum /proc/<pid>/stat of running ones if their share matters.
func processCPU() time.Duration {
	var ru syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &ru) != nil {
		return 0
	}
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}
