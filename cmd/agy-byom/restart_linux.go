//go:build linux

package main

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
)

func platformRestartHost(base, logPath string) restartHost {
	return restartHost{
		Find:      findLinuxInstances,
		Quit:      func(i appInstance) error { return syscall.Kill(i.PID, syscall.SIGTERM) },
		Ancestors: linuxAncestors,
		Strays:    linuxStrayServers,
		KillStray: func(pid int) error { return syscall.Kill(pid, syscall.SIGTERM) },
		Remaining: linuxRemaining,
		Launch: func(i appInstance, env []string) (func() bool, error) {
			return launchLinux(i, env, logPath)
		},
	}
}

// findLinuxInstances reads /proc for the user's own processes named
// "antigravity" and keeps the roots of that tree.
func findLinuxInstances() ([]appInstance, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var procs []rawProc
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		dir := "/proc/" + e.Name() + "/"
		comm, err := os.ReadFile(dir + "comm")
		if err != nil || strings.TrimSpace(string(comm)) != "antigravity" {
			continue
		}
		if st, err := os.Stat(dir); err != nil {
			continue
		} else if sys, ok := st.Sys().(*syscall.Stat_t); !ok || int(sys.Uid) != os.Getuid() {
			continue
		}
		exe, err := os.Readlink(dir + "exe")
		if err != nil {
			continue
		}
		p := rawProc{PID: pid, Exe: strings.TrimSuffix(exe, " (deleted)")}
		if stat, err := os.ReadFile(dir + "stat"); err == nil {
			p.PPID = statParentPID(string(stat))
		}
		if cmd, err := os.ReadFile(dir + "cmdline"); err == nil {
			all := strings.Split(strings.TrimRight(string(cmd), "\x00"), "\x00")
			if len(all) > 1 {
				p.Args = all[1:]
			}
		}
		procs = append(procs, p)
	}
	return rootInstances(procs), nil
}

// linuxStrayServers lists App language_servers (not the agy CLI's own).
func linuxStrayServers() []int {
	procs, ok := listLanguageServers("")
	if !ok {
		return nil
	}
	var out []int
	for _, p := range procs {
		if strings.Contains(" "+p.Flavor+" ", " cli ") {
			continue
		}
		out = append(out, p.PID)
	}
	return out
}

func launchLinux(i appInstance, env []string, logPath string) (func() bool, error) {
	cmd := exec.Command(i.Exe, i.Args...)
	cmd.Env = append(os.Environ(), env...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if home, err := os.UserHomeDir(); err == nil {
		cmd.Dir = home
	}
	if logPath != "" {
		if f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600); err == nil {
			cmd.Stdout, cmd.Stderr = f, f
			defer f.Close() // the child keeps its own descriptor
		}
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	var exited atomic.Bool
	go func() { _ = cmd.Wait(); exited.Store(true) }() // also reaps it: no zombie
	return exited.Load, nil
}

// linuxAncestors walks this process's parent chain through /proc.
func linuxAncestors() []int {
	var out []int
	pid := os.Getppid()
	for i := 0; pid > 1 && i < 64; i++ {
		out = append(out, pid)
		stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if err != nil {
			break
		}
		pid = statParentPID(string(stat))
	}
	return out
}

// linuxRemaining counts the user's live (non-zombie) processes named
// "antigravity", helpers included.
func linuxRemaining() int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		dir := "/proc/" + e.Name() + "/"
		comm, err := os.ReadFile(dir + "comm")
		if err != nil || strings.TrimSpace(string(comm)) != "antigravity" {
			continue
		}
		if st, err := os.Stat(dir); err != nil {
			continue
		} else if sys, ok := st.Sys().(*syscall.Stat_t); !ok || int(sys.Uid) != os.Getuid() {
			continue
		}
		if stat, err := os.ReadFile(dir + "stat"); err == nil && statState(string(stat)) == "Z" {
			continue
		}
		n++
	}
	return n
}
