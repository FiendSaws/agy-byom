package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"agy-byom/internal/antigravity"
	"agy-byom/internal/config"
)

// A running Antigravity App only reads the shell hook (CLOUD_CODE_URL) when it
// starts, so freshly synced models stay invisible until it is restarted.
// restart-antigravity quits it gracefully, reopens it and waits for proof that
// it asked the gateway for the catalog again. It never kills with SIGKILL and
// never restarts without consent.

// appInstance is the main process of a running Antigravity App or IDE.
type appInstance struct {
	PID  int
	Exe  string   // executable (macOS: inside the .app bundle)
	Args []string // original arguments, where the platform can read them
}

// rawProc is one process of the Antigravity family before the main process is
// picked out.
type rawProc struct {
	PID, PPID int
	Exe       string
	Args      []string
}

// rootInstances keeps the processes whose parent is not itself part of the
// Antigravity family: Electron spawns renderers, GPU and utility helpers (and
// a node sidecar) that all share the executable name, but only the root is the
// App. Helpers launched with --type= are never roots.
func rootInstances(procs []rawProc) []appInstance {
	in := make(map[int]bool, len(procs))
	for _, p := range procs {
		in[p.PID] = true
	}
	var out []appInstance
	for _, p := range procs {
		if in[p.PPID] || p.Exe == "" {
			continue
		}
		helper := false
		for _, a := range p.Args {
			if strings.HasPrefix(a, "--type=") {
				helper = true
				break
			}
		}
		if helper {
			continue
		}
		out = append(out, appInstance{PID: p.PID, Exe: p.Exe, Args: p.Args})
	}
	return out
}

type restartOptions struct {
	Assume      bool // --yes: do not ask
	Interactive bool // a person can answer a prompt
	Base        string
	Bundle      string
	QuitTimeout time.Duration
	WaitTimeout time.Duration
	LaunchLog   string // where the reopened App's output goes, for the error message
}

type restartHost struct {
	Find      func() ([]appInstance, error)
	Quit      func(appInstance) error
	Ancestors func() []int // pids of this process's parents, where readable
	Strays    func() []int // App language_servers that outlive the main process
	KillStray func(int) error
	// Remaining counts every process of the App family still alive, helpers
	// included. Electron lets only one copy run: a copy started while the old
	// one is still closing hands over to it and exits at once.
	Remaining func() int
	// Launch starts the App. The returned func reports whether that process
	// has already exited; nil means the platform cannot tell.
	Launch func(appInstance, []string) (func() bool, error)
	// WaitCatalog waits until the App or IDE (not the CLI) asks the gateway for
	// models at or after since. ok=false means it could not be confirmed.
	WaitCatalog func(since time.Time, timeout time.Duration) (appFetch, bool)
	Sleep       func(time.Duration)
	Now         func() time.Time
}

type restartResult int

const (
	restartNotRunning restartResult = iota
	restartSkipped                  // running, but nobody could be asked
	restartDeclined
	restartQuitFailed
	restartLaunchFailed
	restartDone      // reopened and the catalog request was seen
	restartUnchecked // reopened, catalog request not seen in time
)

func (r restartResult) failed() bool { return r == restartQuitFailed || r == restartLaunchFailed }

func runRestart(h restartHost, o restartOptions, in io.Reader, out io.Writer) restartResult {
	if o.QuitTimeout == 0 {
		o.QuitTimeout = 25 * time.Second
	}
	if o.WaitTimeout == 0 {
		o.WaitTimeout = 90 * time.Second
	}
	insts, err := h.Find()
	if err != nil {
		fmt.Fprintf(out, "! could not list running Antigravity processes: %v\n", err)
	}
	if len(insts) == 0 {
		fmt.Fprintln(out, "Antigravity is not running, so there is nothing to restart. Open it and your models will load.")
		return restartNotRunning
	}

	// Run from a terminal inside Antigravity, quitting it would kill this very
	// command halfway; the person has to use a terminal outside the App.
	if h.Ancestors != nil {
		inApp := map[int]bool{}
		for _, i := range insts {
			inApp[i.PID] = true
		}
		for _, pid := range h.Ancestors() {
			if inApp[pid] {
				fmt.Fprintln(out, "This command is running inside Antigravity's own terminal, so restarting would close it too. Open a terminal outside Antigravity and run `agy-byom restart-antigravity`.")
				return restartSkipped
			}
		}
	}

	if !o.Assume {
		if !o.Interactive {
			fmt.Fprintln(out, "Antigravity is running and must be restarted to load the BYOM models. Run `agy-byom restart-antigravity` in a terminal (or add --yes).")
			return restartSkipped
		}
		fmt.Fprint(out, "Antigravity is running and has to restart to load your models. Quit it and reopen it now? Unsaved editor changes are normally restored, but save first to be safe. [Y/n] ")
		line, rerr := bufio.NewReader(in).ReadString('\n')
		answer := strings.ToLower(strings.TrimSpace(line))
		// An answer that never arrived (EOF, closed stdin) is not a yes: only
		// an explicit Enter or "y" restarts the App.
		if rerr != nil && answer == "" {
			fmt.Fprintln(out, "\nNo answer, so Antigravity was left running. Run `agy-byom restart-antigravity` in a terminal (or add --yes).")
			return restartDeclined
		}
		switch answer {
		case "", "y", "yes":
		default:
			fmt.Fprintln(out, "Not restarted. Quit Antigravity completely and reopen it when you are ready.")
			return restartDeclined
		}
	}

	fmt.Fprintln(out, "==> Quitting Antigravity (a normal close, nothing is force-killed)...")
	for _, inst := range insts {
		if err := h.Quit(inst); err != nil {
			fmt.Fprintf(out, "✗ could not ask pid %d to quit: %v\n", inst.PID, err)
			return restartQuitFailed
		}
	}
	if !waitGone(h, o.QuitTimeout) {
		fmt.Fprintln(out, "✗ Antigravity did not close in time (it may be showing a save prompt). Close it yourself, then run `agy-byom restart-antigravity` again.")
		return restartQuitFailed
	}
	// Language servers left behind keep the old environment; clear them out
	// so the reopened App starts a fresh one.
	if h.Strays != nil {
		for _, pid := range h.Strays() {
			if err := h.KillStray(pid); err != nil {
				fmt.Fprintf(out, "! could not stop leftover language_server pid %d: %v\n", pid, err)
			}
		}
		for i := 0; i < 20 && len(h.Strays()) > 0; i++ {
			h.Sleep(250 * time.Millisecond)
		}
		if n := len(h.Strays()); n > 0 {
			fmt.Fprintf(out, "✗ %d leftover language_server process(es) still run with the old environment. Quit them, then run this command again.\n", n)
			return restartQuitFailed
		}
	}

	if h.Remaining != nil {
		deadline := h.Now().Add(o.QuitTimeout)
		for h.Remaining() > 0 && h.Now().Before(deadline) {
			h.Sleep(250 * time.Millisecond)
		}
		if n := h.Remaining(); n > 0 {
			fmt.Fprintf(out, "! %d Antigravity helper process(es) are still closing; reopening anyway.\n", n)
		}
	}
	h.Sleep(time.Second) // let the old copy release its single-instance lock

	env := agyChildEnv(o.Base, o.Bundle)
	since := h.Now()
	fmt.Fprintln(out, "==> Reopening Antigravity...")
	// Reopen the first instance found; one App is what people run, and a second
	// window of the same App belongs to it.
	for attempt := 1; ; attempt++ {
		exited, err := h.Launch(insts[0], env)
		if err != nil {
			fmt.Fprintf(out, "✗ could not reopen Antigravity: %v\n  Open it yourself from the launcher.\n", err)
			return restartLaunchFailed
		}
		if exited == nil {
			break
		}
		h.Sleep(5 * time.Second)
		if !exited() {
			break
		}
		if attempt == 2 {
			fmt.Fprintln(out, "✗ Antigravity closed right after reopening, twice. Open it yourself from the launcher; your models are already synced.")
			if o.LaunchLog != "" {
				fmt.Fprintf(out, "  Its output is in %s\n", o.LaunchLog)
			}
			return restartLaunchFailed
		}
		fmt.Fprintln(out, "! Antigravity closed right after reopening; trying once more...")
		h.Sleep(3 * time.Second)
		since = h.Now()
	}
	fmt.Fprintln(out, "==> Waiting for it to ask the gateway for models...")
	f, ok := h.WaitCatalog(since, o.WaitTimeout)
	if !ok {
		fmt.Fprintln(out, "! Antigravity was reopened, but a model request has not reached the gateway yet. Give it a minute, then run `agy-byom verify`.")
		return restartUnchecked
	}
	fmt.Fprintf(out, "✓ Antigravity reopened and loaded the catalog from the gateway (%d BYOM entries added).\n", f.InjectedModels)
	return restartDone
}

func waitGone(h restartHost, timeout time.Duration) bool {
	deadline := h.Now().Add(timeout)
	for {
		insts, _ := h.Find()
		if len(insts) == 0 {
			return true
		}
		if !h.Now().Before(deadline) {
			return false
		}
		h.Sleep(500 * time.Millisecond)
	}
}

// waitForCatalogFetch polls the gateway's catalog log for an App/IDE request
// made after since.
func waitForCatalogFetch(base string) func(time.Time, time.Duration) (appFetch, bool) {
	return func(since time.Time, timeout time.Duration) (appFetch, bool) {
		deadline := time.Now().Add(timeout)
		for {
			if fetches, _, ok := fetchGatewayCatalogLog(base); ok {
				if f := newestFetch(fetches, since); f != nil && f.Status == http.StatusOK {
					return *f, true
				}
			}
			if time.Now().After(deadline) {
				return appFetch{}, false
			}
			time.Sleep(2 * time.Second)
		}
	}
}

func stdinIsTerminal() bool {
	st, err := os.Stdin.Stat()
	if err != nil || st.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	// /dev/null (NUL) is a character device too, but nobody can answer there.
	if null, err := os.Stat(os.DevNull); err == nil && os.SameFile(st, null) {
		return false
	}
	return true
}

func cmdRestartAntigravity(args []string) error {
	fs := flag.NewFlagSet("restart-antigravity", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to config.json vault")
	yes := fs.Bool("yes", false, "Restart without asking")
	fs.BoolVar(yes, "y", false, "Shorthand for --yes")
	_ = fs.Parse(args)

	store, err := config.NewStore(*cfgPath)
	if err != nil {
		return err
	}
	base := antigravity.EndpointBase(store.Get())
	client := &http.Client{Timeout: 3 * time.Second}
	resp, gerr := client.Get(base + "/healthz")
	if gerr == nil {
		resp.Body.Close()
	}
	if gerr != nil || resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the gateway is not running at %s; run `agy-byom fix` first", base)
	}

	logPath := ""
	if dir, err := config.DefaultConfigDir(); err == nil {
		logPath = filepath.Join(dir, "antigravity-relaunch.log")
	}
	h := platformRestartHost(base, logPath)
	h.WaitCatalog = waitForCatalogFetch(base)
	h.Sleep, h.Now = time.Sleep, time.Now
	res := runRestart(h, restartOptions{
		Assume:      *yes,
		Interactive: stdinIsTerminal(),
		Base:        base,
		Bundle:      existingCertBundle(store.Path()),
		LaunchLog:   logPath,
	}, os.Stdin, os.Stdout)
	if res.failed() {
		return errSilent
	}
	return nil
}

var errRestartUnsupported = errors.New("restarting Antigravity is not supported on this platform")
