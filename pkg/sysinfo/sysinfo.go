package sysinfo

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

// GitInfo holds lightweight repository context for a working directory.
type GitInfo struct {
	Branch string
	Dirty  bool
	Root   string
}

type cachedGit struct {
	info GitInfo
	at   time.Time
}

var (
	gitMu    sync.Mutex
	gitCache = map[string]cachedGit{}

	portMu        sync.Mutex
	portCache     []protocol.PortInfo
	portCacheTime time.Time
)

// InspectGit returns the Git branch and dirty flag for dir, cached for 4 seconds.
// It resolves normal repositories as well as linked Git worktrees (.git files).
func InspectGit(dir string) GitInfo {
	dir = strings.TrimSpace(dir)
	if dir == "" || runtime.GOOS == "ios" || runtime.GOOS == "android" || runtime.GOOS == "js" {
		return GitInfo{}
	}
	now := time.Now()
	gitMu.Lock()
	if c, ok := gitCache[dir]; ok && now.Sub(c.at) < 4*time.Second {
		gitMu.Unlock()
		return c.info
	}
	gitMu.Unlock()

	info := inspectGitUncached(dir)

	gitMu.Lock()
	if len(gitCache) > 256 {
		clear(gitCache)
	}
	gitCache[dir] = cachedGit{info: info, at: now}
	gitMu.Unlock()
	return info
}

func inspectGitUncached(dir string) GitInfo {
	root, gitDir := findGitDir(dir)
	if gitDir == "" {
		return GitInfo{}
	}
	branch := readGitBranch(gitDir)
	if branch == "" {
		return GitInfo{}
	}
	dirty := checkGitDirty(root)
	return GitInfo{Branch: branch, Dirty: dirty, Root: root}
}

func findGitDir(dir string) (root, gitDir string) {
	cur := filepath.Clean(dir)
	for {
		dotGit := filepath.Join(cur, ".git")
		fi, err := os.Stat(dotGit)
		if err == nil {
			if fi.IsDir() {
				return cur, dotGit
			}
			// Linked worktree: .git is a text file containing "gitdir: <path>".
			raw, rerr := os.ReadFile(dotGit)
			if rerr == nil {
				line := strings.TrimSpace(string(raw))
				if strings.HasPrefix(line, "gitdir:") {
					target := strings.TrimSpace(strings.TrimPrefix(line, "gitdir:"))
					if !filepath.IsAbs(target) {
						target = filepath.Join(cur, target)
					}
					return cur, filepath.Clean(target)
				}
			}
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", ""
		}
		cur = parent
	}
}

func readGitBranch(gitDir string) string {
	raw, err := os.ReadFile(filepath.Join(gitDir, "HEAD"))
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(string(raw))
	if strings.HasPrefix(line, "ref:") {
		ref := strings.TrimSpace(strings.TrimPrefix(line, "ref:"))
		ref = strings.TrimPrefix(ref, "refs/heads/")
		ref = strings.TrimPrefix(ref, "refs/tags/")
		return ref
	}
	if len(line) >= 7 {
		return line[:7]
	}
	return line
}

func checkGitDirty(root string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", root, "status", "--porcelain=v1", "--untracked-files=no")
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	return len(bytes.TrimSpace(out)) > 0
}

// ListeningPorts returns local TCP listening ports (cached for 5 seconds) suitable for
// displaying active dev servers (e.g. :3000, :5173, :8080) in the workspace sidebar.
func ListeningPorts() []protocol.PortInfo {
	if runtime.GOOS == "ios" || runtime.GOOS == "android" || runtime.GOOS == "js" || runtime.GOOS == "windows" {
		return nil
	}
	now := time.Now()
	portMu.Lock()
	if now.Sub(portCacheTime) < 5*time.Second {
		cp := append([]protocol.PortInfo(nil), portCache...)
		portMu.Unlock()
		return cp
	}
	portMu.Unlock()

	ports := collectListeningPorts()

	portMu.Lock()
	portCache = ports
	portCacheTime = now
	cp := append([]protocol.PortInfo(nil), ports...)
	portMu.Unlock()
	return cp
}

func collectListeningPorts() []protocol.PortInfo {
	switch runtime.GOOS {
	case "linux":
		if ports := parseProcNetTCP(); len(ports) > 0 {
			return ports
		}
		return parseLsofPorts()
	case "darwin":
		return parseLsofPorts()
	default:
		return nil
	}
}

// ProcessEntry holds minimal parent/name metadata for an OS process.
type processEntry struct {
	PID  int
	PPID int
	Name string
}

// ListeningPortsForTrees returns TCP listening ports owned strictly by the process
// trees rooted at rootToBlock (rootPID -> blockID). When fallbackParentPID > 0, strict
// descendants of fallbackParentPID (excluding fallbackParentPID itself, e.g. the Weft
// server process and its own RPC/WS listener) are also inspected so non-shell PTY
// commands that do not emit shell-integration OSC 7502 still have their listening ports
// discovered and attributed via WEFT_BLOCK.
func ListeningPortsForTrees(rootToBlock map[int]string, fallbackParentPID int) []protocol.PortInfo {
	if runtime.GOOS == "ios" || runtime.GOOS == "android" || runtime.GOOS == "js" || runtime.GOOS == "windows" {
		return nil
	}
	if len(rootToBlock) == 0 && fallbackParentPID <= 0 {
		return nil
	}

	_, children := snapshotProcessTable()
	pidToBlock := make(map[int]string, len(rootToBlock)*2)
	targetSet := make(map[int]struct{}, len(rootToBlock)*2)

	addTree := func(rootPID int, blockID string) {
		if rootPID <= 0 {
			return
		}
		queue := []int{rootPID}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			if _, seen := targetSet[cur]; seen {
				if pidToBlock[cur] == "" && blockID != "" {
					pidToBlock[cur] = blockID
				}
				continue
			}
			targetSet[cur] = struct{}{}
			if blockID != "" {
				pidToBlock[cur] = blockID
			}
			queue = append(queue, children[cur]...)
		}
	}

	// Deterministic root iteration order so block attribution is stable.
	rootPIDs := make([]int, 0, len(rootToBlock))
	for pid := range rootToBlock {
		if pid > 0 {
			rootPIDs = append(rootPIDs, pid)
		}
	}
	sort.Ints(rootPIDs)
	for _, pid := range rootPIDs {
		addTree(pid, rootToBlock[pid])
	}

	if fallbackParentPID > 0 {
		directChildren := children[fallbackParentPID]
		var unmatched []int
		for _, child := range directChildren {
			if _, seen := targetSet[child]; !seen && child != fallbackParentPID {
				unmatched = append(unmatched, child)
			}
		}
		if len(unmatched) > 0 {
			// Workaround until NSGo exposes base/terminal.Terminal.Pid():
			// https://github.com/nsgo-dev/nsgo/issues/3559
			envBlocks := blockIDsFromEnvForPIDs(unmatched)
			for _, child := range unmatched {
				addTree(child, envBlocks[child])
			}
		}
		// Never include fallbackParentPID itself (e.g. Weft server's own WS/TCP port).
		delete(targetSet, fallbackParentPID)
		delete(pidToBlock, fallbackParentPID)
	}

	if len(targetSet) == 0 {
		return nil
	}
	targetPIDs := make([]int, 0, len(targetSet))
	for pid := range targetSet {
		targetPIDs = append(targetPIDs, pid)
	}
	sort.Ints(targetPIDs)

	rawPorts := ListeningPortsForPIDs(targetPIDs)
	if len(rawPorts) == 0 {
		return nil
	}

	byPort := make(map[int]protocol.PortInfo, len(rawPorts))
	for _, pt := range rawPorts {
		pt.BlockID = pidToBlock[pt.PID]
		if existing, ok := byPort[pt.Port]; ok {
			if existing.BlockID == "" && pt.BlockID != "" {
				byPort[pt.Port] = pt
			}
			continue
		}
		byPort[pt.Port] = pt
	}
	out := make([]protocol.PortInfo, 0, len(byPort))
	for _, pt := range byPort {
		out = append(out, pt)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Port < out[j].Port })
	return out
}

// ListeningPortsForPIDs returns TCP listening ports owned exclusively by pids.
func ListeningPortsForPIDs(pids []int) []protocol.PortInfo {
	if len(pids) == 0 || runtime.GOOS == "ios" || runtime.GOOS == "android" || runtime.GOOS == "js" || runtime.GOOS == "windows" {
		return nil
	}
	pidSet := make(map[int]struct{}, len(pids))
	uniq := make([]int, 0, len(pids))
	for _, p := range pids {
		if p <= 0 {
			continue
		}
		if _, ok := pidSet[p]; !ok {
			pidSet[p] = struct{}{}
			uniq = append(uniq, p)
		}
	}
	if len(uniq) == 0 {
		return nil
	}
	sort.Ints(uniq)

	switch runtime.GOOS {
	case "linux":
		if ports, ok := parseProcNetTCPForPIDs(uniq); ok {
			return ports
		}
		return parseLsofPortsForPIDs(uniq, pidSet)
	case "darwin":
		return parseLsofPortsForPIDs(uniq, pidSet)
	default:
		return nil
	}
}

// BlockPIDsFromEnv maps WEFT_BLOCK=<blockID> -> PID for direct children of parentPID.
// Workaround until NSGo exposes base/terminal.Terminal.Pid() (https://github.com/nsgo-dev/nsgo/issues/3559).
func BlockPIDsFromEnv(parentPID int) map[string]int {
	if parentPID <= 0 || runtime.GOOS == "ios" || runtime.GOOS == "android" || runtime.GOOS == "js" || runtime.GOOS == "windows" {
		return nil
	}
	_, children := snapshotProcessTable()
	direct := children[parentPID]
	if len(direct) == 0 {
		return nil
	}
	pidToBlock := blockIDsFromEnvForPIDs(direct)
	out := make(map[string]int, len(pidToBlock))
	for pid, blkID := range pidToBlock {
		if blkID != "" {
			out[blkID] = pid
		}
	}
	return out
}

// ProcessesForRoot returns running process metadata for rootPID and its descendants.
func ProcessesForRoot(rootPID int) []protocol.ProcessInfo {
	if rootPID <= 0 || runtime.GOOS == "ios" || runtime.GOOS == "android" || runtime.GOOS == "js" || runtime.GOOS == "windows" {
		return nil
	}
	byPID, children := snapshotProcessTable()
	if _, ok := byPID[rootPID]; !ok {
		return nil
	}
	seen := map[int]struct{}{}
	queue := []int{rootPID}
	var out []protocol.ProcessInfo
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if _, ok := seen[cur]; ok {
			continue
		}
		seen[cur] = struct{}{}
		if ent, ok := byPID[cur]; ok {
			out = append(out, protocol.ProcessInfo{
				PID:   ent.PID,
				PPID:  ent.PPID,
				Name:  ent.Name,
				State: "running",
			})
		}
		queue = append(queue, children[cur]...)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PID < out[j].PID })
	return out
}

func snapshotProcessTable() (map[int]processEntry, map[int][]int) {
	if runtime.GOOS == "linux" {
		if byPID, children, ok := snapshotProcFS(); ok {
			return byPID, children
		}
	}
	return snapshotPS()
}

func snapshotProcFS() (map[int]processEntry, map[int][]int, bool) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, nil, false
	}
	byPID := make(map[int]processEntry, len(entries))
	children := make(map[int][]int, len(entries))
	for _, de := range entries {
		if !de.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(de.Name())
		if err != nil || pid <= 0 {
			continue
		}
		raw, err := os.ReadFile(filepath.Join("/proc", de.Name(), "stat"))
		if err != nil {
			continue
		}
		s := string(raw)
		lp := strings.IndexByte(s, '(')
		rp := strings.LastIndexByte(s, ')')
		if lp < 0 || rp <= lp || rp+2 >= len(s) {
			continue
		}
		name := s[lp+1 : rp]
		rest := strings.Fields(s[rp+2:])
		if len(rest) < 2 {
			continue
		}
		ppid, err := strconv.Atoi(rest[1])
		if err != nil {
			continue
		}
		byPID[pid] = processEntry{PID: pid, PPID: ppid, Name: name}
		children[ppid] = append(children[ppid], pid)
	}
	if len(byPID) == 0 {
		return nil, nil, false
	}
	return byPID, children, true
}

func snapshotPS() (map[int]processEntry, map[int][]int) {
	ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ps", "-eo", "pid=,ppid=,comm=").Output()
	if err != nil {
		return map[int]processEntry{}, map[int][]int{}
	}
	byPID := make(map[int]processEntry)
	children := make(map[int][]int)
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		// Parse first two integer fields (pid, ppid) and preserve remainder (which may contain spaces).
		pidStr, rest, ok := cutWhitespaceField(line)
		if !ok {
			continue
		}
		ppidStr, comm, ok := cutWhitespaceField(rest)
		if !ok {
			continue
		}
		pid, err1 := strconv.Atoi(pidStr)
		ppid, err2 := strconv.Atoi(ppidStr)
		if err1 != nil || err2 != nil || pid <= 0 {
			continue
		}
		name := filepath.Base(strings.TrimSpace(comm))
		byPID[pid] = processEntry{PID: pid, PPID: ppid, Name: name}
		children[ppid] = append(children[ppid], pid)
	}
	return byPID, children
}

func cutWhitespaceField(s string) (field, rest string, ok bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", "", false
	}
	idx := strings.IndexAny(s, " \t")
	if idx < 0 {
		return s, "", true
	}
	return s[:idx], strings.TrimSpace(s[idx+1:]), true
}

func blockIDsFromEnvForPIDs(pids []int) map[int]string {
	out := make(map[int]string, len(pids))
	if len(pids) == 0 {
		return out
	}
	if runtime.GOOS == "linux" {
		for _, pid := range pids {
			raw, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "environ"))
			if err != nil {
				continue
			}
			for _, entry := range bytes.Split(raw, []byte{0}) {
				if bytes.HasPrefix(entry, []byte("WEFT_BLOCK=")) {
					if v := strings.TrimSpace(string(entry[len("WEFT_BLOCK="):])); v != "" {
						out[pid] = v
					}
					break
				}
			}
		}
		return out
	}
	if runtime.GOOS == "darwin" {
		pidArgs := make([]string, 0, len(pids))
		for _, p := range pids {
			pidArgs = append(pidArgs, strconv.Itoa(p))
		}
		ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
		defer cancel()
		raw, err := exec.CommandContext(ctx, "ps", "eww", "-o", "pid=,command=", "-p", strings.Join(pidArgs, ",")).Output()
		if err != nil && len(raw) == 0 {
			return out
		}
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			pidStr, rest, ok := cutWhitespaceField(line)
			if !ok {
				continue
			}
			pid, err := strconv.Atoi(pidStr)
			if err != nil || pid <= 0 {
				continue
			}
			const marker = "WEFT_BLOCK="
			if idx := strings.Index(rest, marker); idx >= 0 {
				val := rest[idx+len(marker):]
				if sp := strings.IndexAny(val, " \t\r\n"); sp >= 0 {
					val = val[:sp]
				}
				if val != "" {
					out[pid] = val
				}
			}
		}
	}
	return out
}

func parseLsofPortsForPIDs(pids []int, pidSet map[int]struct{}) []protocol.PortInfo {
	const chunkSize = 100
	seen := map[int]bool{}
	var ports []protocol.PortInfo

	for start := 0; start < len(pids); start += chunkSize {
		end := start + chunkSize
		if end > len(pids) {
			end = len(pids)
		}
		pidArgs := make([]string, 0, end-start)
		for _, p := range pids[start:end] {
			pidArgs = append(pidArgs, strconv.Itoa(p))
		}
		ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
		// lsof exits 1 with empty stdout when none of the target PIDs hold a listening TCP socket.
		out, _ := exec.CommandContext(ctx, "lsof", "-nP", "-a", "-p", strings.Join(pidArgs, ","), "-iTCP", "-sTCP:LISTEN").Output()
		cancel()
		if len(out) == 0 {
			continue
		}
		for _, pt := range parseLsofOutput(string(out)) {
			if _, ok := pidSet[pt.PID]; !ok {
				continue
			}
			if seen[pt.Port] {
				continue
			}
			seen[pt.Port] = true
			ports = append(ports, pt)
		}
	}
	sort.Slice(ports, func(i, j int) bool { return ports[i].Port < ports[j].Port })
	return ports
}

func parseLsofPorts() []protocol.PortInfo {
	ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, "lsof", "-nP", "-iTCP", "-sTCP:LISTEN")
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	return parseLsofOutput(string(out))
}

func parseLsofOutput(raw string) []protocol.PortInfo {
	seen := map[int]bool{}
	var ports []protocol.PortInfo
	for i, line := range strings.Split(raw, "\n") {
		if i == 0 || strings.TrimSpace(line) == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 9 {
			continue
		}
		proc := fields[0]
		pid, _ := strconv.Atoi(fields[1])
		// Find the TCP address token before "(LISTEN)".
		addrToken := fields[len(fields)-1]
		if addrToken == "(LISTEN)" && len(fields) >= 10 {
			addrToken = fields[len(fields)-2]
		}
		colon := strings.LastIndex(addrToken, ":")
		if colon < 0 {
			continue
		}
		port, err := strconv.Atoi(addrToken[colon+1:])
		if err != nil || port <= 0 || seen[port] {
			continue
		}
		seen[port] = true
		ports = append(ports, protocol.PortInfo{
			Port:     port,
			Protocol: "tcp",
			Address:  addrToken[:colon],
			PID:      pid,
			Process:  proc,
		})
	}
	sort.Slice(ports, func(i, j int) bool { return ports[i].Port < ports[j].Port })
	return ports
}

type procListenSocket struct {
	Port    int
	Address string
}

func parseProcNetTCPForPIDs(pids []int) ([]protocol.PortInfo, bool) {
	byInode := make(map[string]procListenSocket)
	readAny := false
	for _, path := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		readAny = true
		isV6 := strings.HasSuffix(path, "6")
		for i, line := range strings.Split(string(raw), "\n") {
			if i == 0 {
				continue
			}
			fields := strings.Fields(line)
			if len(fields) < 10 || fields[3] != "0A" { // 0A == TCP_LISTEN
				continue
			}
			hexIP, hexPort, ok := strings.Cut(fields[1], ":")
			if !ok {
				continue
			}
			p64, err := strconv.ParseInt(hexPort, 16, 32)
			if err != nil || p64 <= 0 {
				continue
			}
			inode := fields[9]
			if inode == "" || inode == "0" {
				continue
			}
			byInode[inode] = procListenSocket{
				Port:    int(p64),
				Address: decodeProcHexIP(hexIP, isV6),
			}
		}
	}
	if !readAny {
		return nil, false
	}
	if len(byInode) == 0 {
		return nil, true
	}

	seenPort := map[int]bool{}
	var ports []protocol.PortInfo
	for _, pid := range pids {
		fdDir := filepath.Join("/proc", strconv.Itoa(pid), "fd")
		fds, err := os.ReadDir(fdDir)
		if err != nil {
			continue
		}
		var procName string
		for _, fd := range fds {
			target, err := os.Readlink(filepath.Join(fdDir, fd.Name()))
			if err != nil {
				continue
			}
			if !strings.HasPrefix(target, "socket:[") || !strings.HasSuffix(target, "]") {
				continue
			}
			inode := target[len("socket:[") : len(target)-1]
			sock, ok := byInode[inode]
			if !ok || seenPort[sock.Port] {
				continue
			}
			seenPort[sock.Port] = true
			if procName == "" {
				if rawComm, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "comm")); err == nil {
					procName = strings.TrimSpace(string(rawComm))
				}
			}
			ports = append(ports, protocol.PortInfo{
				Port:     sock.Port,
				Protocol: "tcp",
				Address:  sock.Address,
				PID:      pid,
				Process:  procName,
			})
		}
	}
	sort.Slice(ports, func(i, j int) bool { return ports[i].Port < ports[j].Port })
	return ports, true
}

func decodeProcHexIP(hexIP string, isV6 bool) string {
	if isV6 {
		if hexIP == "00000000000000000000000000000000" {
			return "*"
		}
		if hexIP == "00000000000000000000000001000000" {
			return "[::1]"
		}
		return "[::]"
	}
	if hexIP == "00000000" {
		return "*"
	}
	if len(hexIP) == 8 {
		v, err := strconv.ParseUint(hexIP, 16, 32)
		if err == nil {
			b0 := byte(v & 0xff)
			b1 := byte((v >> 8) & 0xff)
			b2 := byte((v >> 16) & 0xff)
			b3 := byte((v >> 24) & 0xff)
			return strconv.Itoa(int(b0)) + "." + strconv.Itoa(int(b1)) + "." + strconv.Itoa(int(b2)) + "." + strconv.Itoa(int(b3))
		}
	}
	return "127.0.0.1"
}

func parseProcNetTCP() []protocol.PortInfo {
	seen := map[int]bool{}
	var ports []protocol.PortInfo
	for _, path := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		for i, line := range strings.Split(string(raw), "\n") {
			if i == 0 {
				continue
			}
			fields := strings.Fields(line)
			if len(fields) < 4 || fields[3] != "0A" { // 0A == TCP_LISTEN
				continue
			}
			_, hexPort, ok := strings.Cut(fields[1], ":")
			if !ok {
				continue
			}
			p64, err := strconv.ParseInt(hexPort, 16, 32)
			if err != nil || p64 <= 0 || seen[int(p64)] {
				continue
			}
			seen[int(p64)] = true
			ports = append(ports, protocol.PortInfo{
				Port:     int(p64),
				Protocol: "tcp",
				Address:  "127.0.0.1",
			})
		}
	}
	sort.Slice(ports, func(i, j int) bool { return ports[i].Port < ports[j].Port })
	return ports
}
