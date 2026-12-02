package node

import (
	"bytes"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// cpuSample is the CPU time used up to a moment, and the loads measured
// since the sample before.
type cpuSample struct {
	at                   time.Time
	process              time.Duration
	busy, total          uint64
	systemLoad, nodeLoad float64
}

func takeCPUSample() cpuSample {
	busy, total := systemCPU()
	return cpuSample{at: time.Now(), process: processCPU(), busy: busy, total: total}
}

// cpuLoad returns the system's and the node's CPU load, from 0 to 1 of all
// cores, since the last measurement. One under a second old is reused, so
// stats asked for often still cover a useful span.
func (s *Server) cpuLoad() (system, node float64) {
	s.cpuMu.Lock()
	defer s.cpuMu.Unlock()
	last := s.cpu
	if time.Since(last.at) < time.Second {
		return last.systemLoad, last.nodeLoad
	}
	s.cpu = takeCPUSample()
	// Clamped, as a failed read gives 0 and /proc/stat's iowait can go back.
	s.cpu.nodeLoad = clamp(float64(s.cpu.process-last.process)/float64(s.cpu.at.Sub(last.at))/float64(runtime.NumCPU()), 0, 1)
	if s.cpu.total > last.total && s.cpu.busy >= last.busy {
		s.cpu.systemLoad = min(float64(s.cpu.busy-last.busy)/float64(s.cpu.total-last.total), 1)
	}
	return s.cpu.systemLoad, s.cpu.nodeLoad
}

// systemCPU returns the system's busy and total CPU time in ticks.
// shortcut: Linux only, from /proc/stat; other systems need cgo or a dependency, so their system load stays 0.
func systemCPU() (busy, total uint64) {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0, 0
	}
	return parseProcStat(b)
}

// parseProcStat reads the "cpu" line of /proc/stat: user, nice, system,
// idle, iowait, irq, softirq, steal, then guest times already in user and nice.
func parseProcStat(b []byte) (busy, total uint64) {
	line, _, _ := bytes.Cut(b, []byte("\n"))
	fields := strings.Fields(string(line))
	if len(fields) < 5 || fields[0] != "cpu" {
		return 0, 0
	}
	for i, f := range fields[1:min(len(fields), 9)] {
		n, _ := strconv.ParseUint(f, 10, 64)
		total += n
		if i != 3 && i != 4 { // idle, iowait
			busy += n
		}
	}
	return busy, total
}
