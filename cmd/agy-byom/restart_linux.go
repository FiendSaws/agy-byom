//go:build linux

package main

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

func platformRestartHost(base string) restartHost {
	return restartHost{
		Find:      findLinuxInstances,
		Quit:      func(i appInstance) error { return syscall.Kill(i.PID, syscall.SIGTERM) },
		Ancestors: linuxAncestors,
		Strays:    linuxStrayServers,
		KillStray: func(pid int) error { return syscall.Kill(pid, syscall.SIGTERM) },
		Launch:    launchLinux,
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

func launchLinux(i appInstance, env []string) error {
	cmd := exec.Command(i.Exe, i.Args...)
	cmd.Env = append(os.Environ(), env...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if home, err := os.UserHomeDir(); err == nil {
		cmd.Dir = home
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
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
