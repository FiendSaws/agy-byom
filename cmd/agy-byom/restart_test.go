package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"
)

type fakeApp struct {
	now                 time.Time
	running             int // Find reports an instance for this many calls, then none (-1: forever)
	finds               int
	quitCalls           int
	quitErr             error
	strays              []int
	killed              []int
	launched            int
	launchEnv           []string
	launchErr           error
	catalogOK           bool
	catalogErr          bool
	earlyExits          int // this many launches die right away (single-instance hand-off)
	remaining           int // helper processes still closing; drops by one per poll
	launchedWithHelpers bool
}

func (f *fakeApp) host() restartHost {
	return restartHost{
		Find: func() ([]appInstance, error) {
			f.finds++
			if f.running < 0 || f.finds <= f.running {
				return []appInstance{{PID: 10, Exe: "/opt/Antigravity/antigravity", Args: []string{"--no-sandbox"}}}, nil
			}
			return nil, nil
		},
		Quit: func(appInstance) error { f.quitCalls++; return f.quitErr },
		Strays: func() []int {
			return f.strays
		},
		KillStray: func(pid int) error {
			f.killed = append(f.killed, pid)
			f.strays = nil
			return nil
		},
		Remaining: func() int {
			n := f.remaining
			if f.remaining > 0 {
				f.remaining--
			}
			return n
		},
		Launch: func(_ appInstance, env []string) (func() bool, error) {
			f.launched++
			f.launchEnv = env
			if f.remaining > 0 {
				f.launchedWithHelpers = true
			}
			if f.launchErr != nil {
				return nil, f.launchErr
			}
			died := f.launched <= f.earlyExits
			return func() bool { return died }, nil
		},
		WaitCatalog: func(time.Time, time.Duration) (appFetch, bool) {
			return appFetch{Status: 200, InjectedModels: 49}, f.catalogOK
		},
		Sleep: func(d time.Duration) { f.now = f.now.Add(d) },
		Now:   func() time.Time { return f.now },
	}
}

func opts(assume, interactive bool) restartOptions {
	return restartOptions{Assume: assume, Interactive: interactive, Base: "http://127.0.0.1:24180"}
}

func TestRestartNotRunning(t *testing.T) {
	f := &fakeApp{now: time.Unix(1000, 0), running: 0}
	var out bytes.Buffer
	if got := runRestart(f.host(), opts(true, true), strings.NewReader(""), &out); got != restartNotRunning {
		t.Fatalf("got %v", got)
	}
	if f.quitCalls != 0 || f.launched != 0 {
		t.Fatal("must not quit or launch when Antigravity is not running")
	}
}

func TestRestartNeedsConsent(t *testing.T) {
	f := &fakeApp{now: time.Unix(1000, 0), running: -1}
	var out bytes.Buffer
	if got := runRestart(f.host(), opts(false, false), strings.NewReader(""), &out); got != restartSkipped {
		t.Fatalf("non-interactive without --yes: got %v", got)
	}
	if f.quitCalls != 0 {
		t.Fatal("quit without consent")
	}
	for _, answer := range []string{"n\n", "no\n", "later\n"} {
		f2 := &fakeApp{now: time.Unix(1000, 0), running: -1}
		if got := runRestart(f2.host(), opts(false, true), strings.NewReader(answer), &bytes.Buffer{}); got != restartDeclined || f2.quitCalls != 0 {
			t.Fatalf("answer %q: got %v quit=%d", answer, got, f2.quitCalls)
		}
	}
}

func TestRestartHappyPath(t *testing.T) {
	for _, answer := range []string{"\n", "y\n", "YES\n"} {
		f := &fakeApp{now: time.Unix(1000, 0), running: 3, catalogOK: true}
		var out bytes.Buffer
		if got := runRestart(f.host(), opts(false, true), strings.NewReader(answer), &out); got != restartDone {
			t.Fatalf("answer %q: got %v\n%s", answer, got, out.String())
		}
		if f.quitCalls != 1 || f.launched != 1 {
			t.Fatalf("quit=%d launch=%d", f.quitCalls, f.launched)
		}
		if !strings.Contains(strings.Join(f.launchEnv, "\n"), "CLOUD_CODE_URL=http://127.0.0.1:24180") {
			t.Fatalf("relaunch env lacks the gateway URL: %v", f.launchEnv)
		}
		if !strings.Contains(out.String(), "49 BYOM entries") {
			t.Fatalf("missing confirmation:\n%s", out.String())
		}
	}
}

func TestRestartRefusesInsideAntigravityTerminal(t *testing.T) {
	f := &fakeApp{now: time.Unix(1000, 0), running: -1}
	h := f.host()
	h.Ancestors = func() []int { return []int{500, 10, 1} } // 10 is the App
	var out bytes.Buffer
	if got := runRestart(h, opts(true, true), strings.NewReader(""), &out); got != restartSkipped || f.quitCalls != 0 {
		t.Fatalf("got %v quit=%d", got, f.quitCalls)
	}
	if !strings.Contains(out.String(), "outside Antigravity") {
		t.Fatalf("unhelpful message:\n%s", out.String())
	}
	h.Ancestors = func() []int { return []int{500, 400} }
	f2 := &fakeApp{now: time.Unix(1000, 0), running: 1, catalogOK: true}
	h2 := f2.host()
	h2.Ancestors = h.Ancestors
	if got := runRestart(h2, opts(true, true), strings.NewReader(""), &bytes.Buffer{}); got != restartDone {
		t.Fatalf("unrelated parents must not block: %v", got)
	}
}

func TestRestartEOFAtPromptIsNotConsent(t *testing.T) {
	f := &fakeApp{now: time.Unix(1000, 0), running: -1}
	if got := runRestart(f.host(), opts(false, true), strings.NewReader(""), &bytes.Buffer{}); got != restartDeclined || f.quitCalls != 0 {
		t.Fatalf("EOF restarted the App: got %v quit=%d", got, f.quitCalls)
	}
}

func TestRestartAssumeSkipsPrompt(t *testing.T) {
	f := &fakeApp{now: time.Unix(1000, 0), running: 1, catalogOK: true}
	if got := runRestart(f.host(), opts(true, false), strings.NewReader(""), &bytes.Buffer{}); got != restartDone {
		t.Fatalf("got %v", got)
	}
}

func TestRestartQuitNeverFinishesAndNeverLaunches(t *testing.T) {
	f := &fakeApp{now: time.Unix(1000, 0), running: -1}
	var out bytes.Buffer
	if got := runRestart(f.host(), opts(true, true), strings.NewReader(""), &out); got != restartQuitFailed {
		t.Fatalf("got %v", got)
	}
	if f.launched != 0 {
		t.Fatal("launched a second copy while the first is still open")
	}
	if !strings.Contains(out.String(), "did not close in time") {
		t.Fatalf("unhelpful message:\n%s", out.String())
	}
}

func TestRestartQuitError(t *testing.T) {
	f := &fakeApp{now: time.Unix(1000, 0), running: -1, quitErr: errors.New("operation not permitted")}
	if got := runRestart(f.host(), opts(true, true), strings.NewReader(""), &bytes.Buffer{}); got != restartQuitFailed || f.launched != 0 {
		t.Fatalf("got %v launched=%d", got, f.launched)
	}
}

func TestRestartClearsLeftoverLanguageServers(t *testing.T) {
	f := &fakeApp{now: time.Unix(1000, 0), running: 1, strays: []int{77}, catalogOK: true}
	if got := runRestart(f.host(), opts(true, true), strings.NewReader(""), &bytes.Buffer{}); got != restartDone {
		t.Fatalf("got %v", got)
	}
	if len(f.killed) != 1 || f.killed[0] != 77 {
		t.Fatalf("stray not stopped: %v", f.killed)
	}
}

func TestRestartLaunchFailureAndUnconfirmed(t *testing.T) {
	f := &fakeApp{now: time.Unix(1000, 0), running: 1, launchErr: errors.New("no such file")}
	if got := runRestart(f.host(), opts(true, true), strings.NewReader(""), &bytes.Buffer{}); got != restartLaunchFailed {
		t.Fatalf("got %v", got)
	}
	g := &fakeApp{now: time.Unix(1000, 0), running: 1, catalogOK: false}
	got := runRestart(g.host(), opts(true, true), strings.NewReader(""), &bytes.Buffer{})
	if got != restartUnchecked || got.failed() {
		t.Fatalf("unconfirmed catalog must warn, not fail: %v", got)
	}
}

func TestRestartWaitsForHelpersBeforeReopening(t *testing.T) {
	f := &fakeApp{now: time.Unix(1000, 0), running: 1, remaining: 3, catalogOK: true}
	if got := runRestart(f.host(), opts(true, true), strings.NewReader(""), &bytes.Buffer{}); got != restartDone {
		t.Fatalf("got %v", got)
	}
	if f.launchedWithHelpers {
		t.Fatal("reopened while old helper processes were still closing")
	}
}

func TestRestartRetriesWhenTheReopenedAppExitsAtOnce(t *testing.T) {
	f := &fakeApp{now: time.Unix(1000, 0), running: 1, earlyExits: 1, catalogOK: true}
	var out bytes.Buffer
	if got := runRestart(f.host(), opts(true, true), strings.NewReader(""), &out); got != restartDone || f.launched != 2 {
		t.Fatalf("got %v launched=%d\n%s", got, f.launched, out.String())
	}
	if !strings.Contains(out.String(), "trying once more") {
		t.Fatalf("retry not reported:\n%s", out.String())
	}

	g := &fakeApp{now: time.Unix(1000, 0), running: 1, earlyExits: 2, catalogOK: true}
	o := opts(true, true)
	o.LaunchLog = "/tmp/x/antigravity-relaunch.log"
	out.Reset()
	got := runRestart(g.host(), o, strings.NewReader(""), &out)
	if got != restartLaunchFailed || g.launched != 2 {
		t.Fatalf("two early exits must fail fast: got %v launched=%d", got, g.launched)
	}
	for _, want := range []string{"closed right after reopening, twice", "Open it yourself", "/tmp/x/antigravity-relaunch.log"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in:\n%s", want, out.String())
		}
	}
}

func TestStatState(t *testing.T) {
	if got := statState("44651 (antigravity) Z 44576 1 2"); got != "Z" {
		t.Fatalf("got %q", got)
	}
	if got := statState("garbage"); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestRootInstancesKeepsOnlyTheApp(t *testing.T) {
	procs := []rawProc{
		{PID: 100, PPID: 1, Exe: "/opt/A/antigravity", Args: []string{"--no-sandbox"}},
		{PID: 101, PPID: 100, Exe: "/opt/A/antigravity", Args: []string{"--type=zygote"}},
		{PID: 102, PPID: 100, Exe: "/opt/A/antigravity", Args: []string{"--type=renderer"}},
		{PID: 103, PPID: 100, Exe: "/opt/A/antigravity", Args: []string{"--import=file:///sidecar/register.js"}},
	}
	got := rootInstances(procs)
	if len(got) != 1 || got[0].PID != 100 || got[0].Args[0] != "--no-sandbox" {
		t.Fatalf("got %+v", got)
	}
	// A stand-alone helper whose parent is gone is still not an App.
	if got := rootInstances([]rawProc{{PID: 5, PPID: 1, Exe: "/x/antigravity", Args: []string{"--type=gpu-process"}}}); len(got) != 0 {
		t.Fatalf("helper treated as App: %+v", got)
	}
}

func TestStatPPIDWithParenthesesInName(t *testing.T) {
	if got := statParentPID("123 (anti) grav (ity) S 456 7 8"); got != 456 {
		t.Fatalf("got %d", got)
	}
}

func TestParseDarwinPS(t *testing.T) {
	out := ` 501     1 /Applications/Antigravity.app/Contents/MacOS/Antigravity
 502   501 /Applications/Antigravity.app/Contents/Frameworks/Antigravity Helper.app/Contents/MacOS/Antigravity Helper --type=gpu-process
 600     1 /Applications/Safari.app/Contents/MacOS/Safari
 700     1 /usr/bin/something
`
	procs := parseDarwinPS(out, 501)
	roots := rootInstances(procs)
	if len(procs) != 2 || len(roots) != 1 || roots[0].PID != 501 {
		t.Fatalf("procs=%+v roots=%+v", procs, roots)
	}
	if darwinBundle(roots[0].Exe) != "/Applications/Antigravity.app" {
		t.Fatalf("bundle %q", darwinBundle(roots[0].Exe))
	}
}

func TestParseWindowsProcs(t *testing.T) {
	one := `{"ProcessId":10,"ParentProcessId":4,"ExecutablePath":"C:\\Users\\a\\AppData\\Local\\Programs\\Antigravity\\Antigravity.exe","CommandLine":"\"C:\\x\\Antigravity.exe\""}`
	got, err := parseWindowsProcs([]byte(one))
	if err != nil || len(got) != 1 || got[0].PID != 10 {
		t.Fatalf("object: %v %+v", err, got)
	}
	many := `[` + one + `,{"ProcessId":11,"ParentProcessId":10,"ExecutablePath":"C:\\x\\Antigravity.exe","CommandLine":"Antigravity.exe --type=renderer"}]`
	got, err = parseWindowsProcs([]byte(many))
	if err != nil || len(got) != 2 {
		t.Fatalf("array: %v %+v", err, got)
	}
	if roots := rootInstances(got); len(roots) != 1 || roots[0].PID != 10 {
		t.Fatalf("roots %+v", roots)
	}
	if got, err := parseWindowsProcs([]byte("  \n")); err != nil || got != nil {
		t.Fatalf("empty: %v %+v", err, got)
	}
}
