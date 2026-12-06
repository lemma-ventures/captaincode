package captaincode

// Liveness: what a quiet CLI worker is actually doing.
//
// A CLI worker (claude -p, codex exec, cursor-agent) is cut when its stream
// stays silent past its window (progress.quiet). Silence alone does not say
// whether the agent is thinking or wedged, and the process can tell: a model
// streaming tokens moves the agent's own CPU time and network bytes, a wedged
// one moves neither. On 2026-10-06 a cursor run finished and deployed its
// work in 7m45s, then went silent for 30 minutes and was cut with "partial
// output"; nothing showed what it was doing meanwhile, and two preview
// servers it had started kept running afterwards, reachable from the LAN.
//
// The sampler reads the worker process once a minute. CPU or network
// movement counts as activity (the run is not quiet). Network bytes of
// each descendant count too, up to 32 processes. A larger tree is not
// called frozen. A negative counter, a counter that goes backwards, or a
// total that does not fit in a signed 64-bit sum is not called frozen.
// A tree where some processes have a network counter and some do not is
// not called frozen. An incomplete network sample still counts the
// worker's own CPU as activity. A tree where no process has a counter
// stays on CPU. Otherwise a status line says how long the run has been
// quiet and that the process is idle.
// At the end, processes the worker started and left running are named,
// not killed: a deliberate watcher armed with `captain send` must survive.

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"math"
	"os/exec"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// livenessEvery is how often a worker process is sampled (a variable so a
// test can sample faster).
var livenessEvery = time.Minute

// Activity thresholds per sample: an idle Node or Python CLI spends a few
// milliseconds of CPU a minute on timers, and keep-alives move a few hundred
// bytes. A model streaming tokens moves far more of both.
const (
	livenessCPU = 300 * time.Millisecond
	livenessNet = 4096
)

// frozenCPU is the CPU a minute below which a process counts as frozen.
// A healthy claude -p that waits on a tool still spends about 0.4 s a minute
// on its own timers (measured 2026-11-24: 0.56 s in 90 s). On 20-22 Nov
// eight claude workers on one Mac stopped at a `find` into ~/Downloads,
// ~/Desktop and ~/Documents (folders macOS guards with a privacy prompt).
// Each spent 0.0 s a minute, it and its tool alike, until the 2h tool
// window ended it.
const frozenCPU = 50 * time.Millisecond

type procNode struct {
	PID, PPID int
	CPU       time.Duration
	Cmd       string
}

// psTable is every process on the machine: pid, parent, CPU time, command.
func psTable() map[int]procNode {
	out, err := exec.Command("ps", "-A", "-o", "pid=,ppid=,time=,command=").Output()
	if err != nil {
		return nil
	}
	table := map[int]procNode{}
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 4 {
			continue
		}
		pid, err1 := strconv.Atoi(f[0])
		ppid, err2 := strconv.Atoi(f[1])
		if err1 != nil || err2 != nil {
			continue
		}
		table[pid] = procNode{PID: pid, PPID: ppid, CPU: parseCPUTime(f[2]), Cmd: strings.Join(f[3:], " ")}
	}
	return table
}

// parseCPUTime reads ps's TIME: [dd-][hh:]mm:ss[.xx] (macOS prints
// minutes past 59, "854:09.40").
func parseCPUTime(s string) time.Duration {
	days := 0
	if i := strings.Index(s, "-"); i >= 0 {
		days, _ = strconv.Atoi(s[:i])
		s = s[i+1:]
	}
	parts := strings.Split(s, ":")
	var total float64
	for _, p := range parts {
		v, err := strconv.ParseFloat(p, 64)
		if err != nil {
			return 0
		}
		total = total*60 + v
	}
	return time.Duration((total + float64(days)*86400) * float64(time.Second))
}

// descendantsOf lists root's descendants in table, nearest first.
func descendantsOf(table map[int]procNode, root int) []procNode {
	children := map[int][]int{}
	for pid, n := range table {
		children[n.PPID] = append(children[n.PPID], pid)
	}
	var out []procNode
	queue := []int{root}
	for len(queue) > 0 {
		p := queue[0]
		queue = queue[1:]
		kids := children[p]
		sort.Ints(kids)
		for _, k := range kids {
			out = append(out, table[k])
			queue = append(queue, k)
		}
	}
	return out
}

// readNetBytes is the network counter sample uses. Tests replace it.
var readNetBytes = netBytes

// frozenTreeCap is how many processes one frozen sample will measure.
// A larger tree is not called frozen: the sample cannot see every child.
const frozenTreeCap = 32

// sampleNet sums network bytes for pids. complete is false when pids is
// longer than frozenTreeCap, when a counter is negative, when the sum
// would pass MaxInt64, or when some counters exist and some do not. No
// further counter is read in those cases. A tree with no counter at all
// is complete and has no network total: the host may have no per-process
// total, and CPU still decides.
func sampleNet(pids []int) (sum int64, ok bool, complete bool) {
	if len(pids) > frozenTreeCap {
		return 0, false, false
	}
	missing := false
	for _, pid := range pids {
		n, one := readNetBytes(pid)
		if !one {
			if ok {
				return 0, false, false
			}
			missing = true
			continue
		}
		if missing {
			return 0, false, false
		}
		if n < 0 || sum > math.MaxInt64-n {
			return 0, false, false
		}
		ok = true
		sum += n
	}
	return sum, ok, true
}

// netBytesTimeout bounds one nettop call.
const netBytesTimeout = 5 * time.Second

// nettopWatchdogSeconds is the outer bound: a shell next to nettop kills it
// after this long even when the brain that started it is gone.
const nettopWatchdogSeconds = 15

// nettopArgs is the nettop command line of one sample, without the pid.
var nettopArgs = []string{"-P", "-L", "1", "-n", "-x", "-J", "bytes_in,bytes_out", "-p"}

// nettopWatchdog returns the shell script that runs nettop "$@" and kills it
// after secs seconds. The watcher holds no output pipe, so a normal sample
// returns at once, and it takes its sleep with it when cancelled.
func nettopWatchdog(secs int) string {
	return `nettop "$@" & n=$!
( sleep ` + strconv.Itoa(secs) + ` & z=$!; trap 'kill $z; exit 0' TERM; wait $z; kill -9 $n ) >/dev/null 2>&1 </dev/null &
w=$!
wait $n; s=$?
kill $w 2>/dev/null
exit $s`
}

// netBytes is the bytes a process has received and sent, where the system
// can say (macOS nettop); ok is false elsewhere.
func netBytes(pid int) (int64, bool) {
	if runtime.GOOS != "darwin" {
		return 0, false
	}
	// nettop can hang at full CPU for days (seen 2026-11-30 and 2026-12-05).
	// The context deadline kills the whole process group. That deadline
	// lives in the brain, so a brain that dies mid-sample left nettop
	// spinning with launchd as its parent (2026-12-05: 29 hours at 138%
	// CPU). The shell watchdog runs outside the brain and kills it anyway;
	// ReapOrphanNettops clears any that still escape at the next start.
	ctx, cancel := context.WithTimeout(context.Background(), netBytesTimeout)
	defer cancel()
	args := append([]string{"-c", nettopWatchdog(nettopWatchdogSeconds), "sh"}, nettopArgs...)
	cmd := exec.CommandContext(ctx, "/bin/sh", append(args, strconv.Itoa(pid))...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
			return cmd.Process.Kill()
		}
		return nil
	}
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return 0, false
	}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Split(line, ",")
		if len(f) < 3 || !strings.HasSuffix(f[0], "."+strconv.Itoa(pid)) {
			continue
		}
		in, err1 := strconv.ParseInt(f[1], 10, 64)
		outB, err2 := strconv.ParseInt(f[2], 10, 64)
		if err1 == nil && err2 == nil {
			return in + outB, true
		}
	}
	return 0, false
}

// liveness samples one worker process.
type liveness struct {
	mu      sync.Mutex
	pid     int
	name    string
	cpu     time.Duration
	net     int64
	hasNet  bool
	sampled bool
	kids    []procNode // the worker's descendants at the last sample
	note    func(string)
	// tree is the worker's descendants at the last sample, by pid; frozen
	// counts the samples in a row in which neither the worker nor any of
	// them moved and none started or ended.
	tree   map[int]procNode
	frozen int
	// every is the sampling interval, fixed when the watch starts so the
	// watchdog goroutine never reads livenessEvery itself.
	every time.Duration
}

// interval is how often this worker is sampled.
func (l *liveness) interval() time.Duration {
	if l.every > 0 {
		return l.every
	}
	return time.Minute
}

// frozenSamples is the number of samples in a row in which the worker and
// its tools did nothing at all.
func (l *liveness) frozenSamples() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.frozen
}

// treeStill reports whether no descendant started, ended or spent
// frozenCPU between two samples.
func treeStill(before, now map[int]procNode) bool {
	if len(before) != len(now) {
		return false
	}
	for pid, n := range now {
		b, ok := before[pid]
		if !ok || b.Cmd != n.Cmd || n.CPU < b.CPU || n.CPU-b.CPU >= frozenCPU {
			return false
		}
	}
	return true
}

// sample reads the process; active reports CPU or network movement since the
// previous sample, and detail says what moved.
func (l *liveness) sample() (active bool, detail string, ok bool) {
	table := psTable()
	self, found := table[l.pid]
	if !found {
		return false, "", false
	}
	kids := descendantsOf(table, l.pid)
	tree := make(map[int]procNode, len(kids))
	pids := make([]int, 1, 1+len(kids))
	pids[0] = l.pid
	for _, k := range kids {
		tree[k.PID] = k
		pids = append(pids, k.PID)
	}
	net, hasNet, complete := sampleNet(pids)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.kids = kids
	if !complete {
		// Keep the last good network baseline. A wrapped sum stored as
		// zero would make the next quiet sample look still. The worker's
		// own CPU still counts: an unreadable child counter must not hide
		// a busy worker from the idle clock.
		l.frozen = 0
		var dCPU time.Duration
		active := false
		if l.sampled {
			dCPU = self.CPU - l.cpu
			if dCPU < 0 {
				dCPU = 0
			}
			active = dCPU >= livenessCPU
		}
		l.cpu, l.sampled, l.tree = self.CPU, true, tree
		detail := fmt.Sprintf("%.1fs CPU", dCPU.Seconds())
		return active, detail + " in the last minute", true
	}
	if !l.sampled {
		l.cpu, l.net, l.hasNet, l.sampled, l.tree = self.CPU, net, hasNet, true, tree
		return false, "", true
	}
	dCPU := self.CPU - l.cpu
	dNet := net - l.net
	if dCPU < 0 || (hasNet && l.hasNet && dNet < 0) {
		l.cpu, l.net, l.hasNet, l.tree = self.CPU, net, hasNet, tree
		l.frozen = 0
		return false, "", true
	}
	l.cpu, l.net = self.CPU, net
	netMoved := hasNet && l.hasNet && dNet >= livenessNet
	moved := dCPU >= livenessCPU || netMoved
	if dCPU < frozenCPU && !netMoved && treeStill(l.tree, tree) {
		l.frozen++
	} else {
		l.frozen = 0
	}
	l.tree = tree
	l.hasNet = hasNet
	detail = fmt.Sprintf("%.1fs CPU", dCPU.Seconds())
	if hasNet {
		detail += fmt.Sprintf(", %s on the network", humanBytes(dNet))
	}
	return moved, detail + " in the last minute", true
}

// snapshot records the worker's descendants now: what it may leave behind.
func (l *liveness) snapshot() {
	table := psTable()
	if _, ok := table[l.pid]; !ok {
		return
	}
	kids := descendantsOf(table, l.pid)
	l.mu.Lock()
	l.kids = kids
	l.mu.Unlock()
}

// leftovers are the processes the worker started that are still running
// after it exited, identified by pid and command so a reused pid is not
// mistaken for one of them.
func (l *liveness) leftovers() []procNode {
	l.mu.Lock()
	kids := append([]procNode(nil), l.kids...)
	l.mu.Unlock()
	if len(kids) == 0 {
		return nil
	}
	table := psTable()
	var out []procNode
	for _, k := range kids {
		if n, ok := table[k.PID]; ok && n.Cmd == k.Cmd && syscall.Kill(k.PID, 0) == nil {
			out = append(out, n)
		}
	}
	return out
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

// leftoverLine names what a finished worker left running, or "".
func leftoverLine(name string, procs []procNode) string {
	var shown []string
	seen := map[string]bool{}
	for _, p := range procs {
		cmd := p.Cmd
		// A shell wrapper carries its real command after " -- "; the
		// wrapper and the command it runs are one entry.
		if i := strings.LastIndex(cmd, " -- "); i >= 0 {
			cmd = cmd[i+4:]
		}
		if len(cmd) > 60 {
			cmd = cmd[:60] + "…"
		}
		if seen[cmd] {
			continue
		}
		seen[cmd] = true
		shown = append(shown, fmt.Sprintf("pid %d %s", p.PID, cmd))
	}
	if len(shown) == 0 {
		return ""
	}
	return fmt.Sprintf("%s left %d process(es) running after it ended: %s - stop them with `kill <pid>` if they were not meant to outlive the turn", name, len(shown), strings.Join(shown, "; "))
}

// orphanNettopPIDs picks, from `ps -axo pid=,ppid=,uid=,command=` output,
// the liveness nettop samples of user uid whose parent is launchd (pid 1).
// Only the sampler's own argv matches: nettopArgs and a numeric pid, or the
// form nettop rewrites it into while parsing ("bytes_in bytes_out -p", the
// pid gone; seen 2026-12-05). Any other nettop is left alone.
func orphanNettopPIDs(psOut string, uid int) []int {
	head := append([]string{"nettop"}, nettopArgs[:len(nettopArgs)-2]...) // up to -J
	isPID := func(s string) bool { n, err := strconv.Atoi(s); return err == nil && n > 0 }
	sampler := func(rest []string) bool {
		switch {
		case len(rest) == 3 && rest[0] == "bytes_in,bytes_out" && rest[1] == "-p" && isPID(rest[2]):
			return true
		case len(rest) == 3 && rest[0] == "bytes_in" && rest[1] == "bytes_out" && rest[2] == "-p":
			return true
		case len(rest) == 4 && rest[0] == "bytes_in" && rest[1] == "bytes_out" && rest[2] == "-p" && isPID(rest[3]):
			return true
		}
		return false
	}
	var pids []int
	for _, line := range strings.Split(psOut, "\n") {
		f := strings.Fields(line)
		if len(f) < 3+len(head) {
			continue
		}
		pid, err1 := strconv.Atoi(f[0])
		ppid, err2 := strconv.Atoi(f[1])
		u, err3 := strconv.Atoi(f[2])
		if err1 != nil || err2 != nil || err3 != nil || ppid != 1 || u != uid || pid <= 1 {
			continue
		}
		argv := f[3:]
		if strings.Join(argv[:len(head)], " ") == strings.Join(head, " ") && sampler(argv[len(head):]) {
			pids = append(pids, pid)
		}
	}
	return pids
}

// ReapOrphanNettops kills liveness nettop samples a dead brain left behind
// and returns their pids. Only this user's processes with launchd as the
// parent and the sampler's exact command line are touched.
func ReapOrphanNettops() []int {
	if runtime.GOOS != "darwin" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ps", "-axo", "pid=,ppid=,uid=,command=").Output()
	if err != nil {
		return nil
	}
	var killed []int
	for _, pid := range orphanNettopPIDs(string(out), syscall.Getuid()) {
		if syscall.Kill(pid, syscall.SIGKILL) == nil {
			killed = append(killed, pid)
		}
	}
	return killed
}
