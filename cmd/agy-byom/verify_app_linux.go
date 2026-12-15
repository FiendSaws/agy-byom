//go:build linux

package main

import (
	"os"
	"strconv"
	"strings"
	"time"
)

// clockTicksPerSecond is USER_HZ, which is 100 on every Linux architecture Go
// supports.
const clockTicksPerSecond = 100

// listLanguageServers finds the user's running Antigravity language_server
// processes through /proc and reports whether each one got the gateway URL.
func listLanguageServers(base string) ([]appProcess, bool) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, false
	}
	boot := bootTime()
	var out []appProcess
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		dir := "/proc/" + e.Name() + "/"
		comm, err := os.ReadFile(dir + "comm")
		if err != nil || strings.TrimSpace(string(comm)) != "language_server" {
			continue
		}
		p := appProcess{PID: pid}
		if cmd, err := os.ReadFile(dir + "cmdline"); err == nil {
			p.Flavor = languageServerFlavor(string(cmd))
		}
		if stat, err := os.ReadFile(dir + "stat"); err == nil && !boot.IsZero() {
			if ticks, ok := procStatStartTicks(string(stat)); ok {
				p.Started = boot.Add(time.Duration(ticks) * time.Second / clockTicksPerSecond)
			}
		}
		if env, err := os.ReadFile(dir + "environ"); err == nil {
			p.EnvKnown = true
			p.HasGatewayEnv = envHasGateway(string(env), base)
		}
		out = append(out, p)
	}
	return out, true
}

func bootTime() time.Time {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return time.Time{}
	}
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "btime "); ok {
			if sec, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
				return time.Unix(sec, 0)
			}
		}
	}
	return time.Time{}
}

// procStatStartTicks extracts the starttime field (22nd) of /proc/<pid>/stat.
// The command name sits in parentheses and may itself contain spaces or ")",
// so the fields are counted after the last ")".
func procStatStartTicks(stat string) (uint64, bool) {
	i := strings.LastIndexByte(stat, ')')
	if i < 0 {
		return 0, false
	}
	fields := strings.Fields(stat[i+1:])
	if len(fields) < 20 { // fields[0] is field 3 (state); starttime is field 22
		return 0, false
	}
	v, err := strconv.ParseUint(fields[19], 10, 64)
	return v, err == nil
}
