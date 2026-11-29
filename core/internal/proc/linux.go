package proc

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type trackedProc struct {
	pid   int
	ppid  int
	pgrp  int
	start uint64
}

func readStat(pid int) (ppid int, pgrp int, start uint64, err error) {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, 0, 0, err
	}
	s := string(b)
	i := strings.LastIndex(s, ")")
	if i < 0 || i+2 >= len(s) {
		return 0, 0, 0, fmt.Errorf("stat illisible pour %d", pid)
	}
	fields := strings.Fields(s[i+2:])
	// After comm: state, ppid, pgrp, …, starttime is the 20th of these (field 22).
	if len(fields) < 20 {
		return 0, 0, 0, fmt.Errorf("stat incomplet pour %d", pid)
	}
	ppid, err = strconv.Atoi(fields[1])
	if err != nil {
		return 0, 0, 0, err
	}
	pgrp, err = strconv.Atoi(fields[2])
	if err != nil {
		return 0, 0, 0, err
	}
	start, err = strconv.ParseUint(fields[19], 10, 64)
	return ppid, pgrp, start, err
}

func scanProcs() []trackedProc {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	out := make([]trackedProc, 0, len(entries))
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		ppid, pgrp, start, err := readStat(pid)
		if err != nil {
			continue
		}
		out = append(out, trackedProc{pid: pid, ppid: ppid, pgrp: pgrp, start: start})
	}
	return out
}

// snapshotTree returns root, its descendants, and every member of its group.
// Call it while root is still alive: children already reparented to init are invisible.
func snapshotTree(root int) []trackedProc {
	if root <= 1 {
		return nil
	}
	all := scanProcs()
	byPID := make(map[int]trackedProc, len(all))
	children := make(map[int][]int, len(all))
	var rootInfo trackedProc
	found := false
	for _, p := range all {
		byPID[p.pid] = p
		children[p.ppid] = append(children[p.ppid], p.pid)
		if p.pid == root {
			rootInfo = p
			found = true
		}
	}
	if !found {
		return nil
	}
	seen := map[int]struct{}{}
	var out []trackedProc
	var walk func(int)
	walk = func(pid int) {
		if _, ok := seen[pid]; ok || pid <= 1 {
			return
		}
		info, ok := byPID[pid]
		if !ok {
			return
		}
		seen[pid] = struct{}{}
		out = append(out, info)
		for _, c := range children[pid] {
			walk(c)
		}
	}
	walk(root)
	if rootInfo.pgrp > 1 {
		for _, p := range all {
			if p.pgrp != rootInfo.pgrp {
				continue
			}
			if _, ok := seen[p.pid]; ok || p.pid <= 1 {
				continue
			}
			seen[p.pid] = struct{}{}
			out = append(out, p)
		}
	}
	return out
}

func signalList(list []trackedProc, sig syscall.Signal) {
	groups := map[int]struct{}{}
	for _, t := range list {
		if t.pid > 1 {
			_ = syscall.Kill(t.pid, sig)
		}
		if t.pgrp > 1 {
			groups[t.pgrp] = struct{}{}
		}
	}
	for g := range groups {
		_ = syscall.Kill(-g, sig)
	}
}

func processMatches(pid int, start uint64) bool {
	if pid <= 1 {
		return false
	}
	_, _, got, err := readStat(pid)
	if err != nil {
		return false
	}
	if start == 0 {
		return true
	}
	return got == start
}

// reap stops whatever from the last snapshot is still the same process.
// It is the backstop for children that left the parent's process group.
func reap(list []trackedProc) {
	live := living(list)
	if len(live) == 0 {
		return
	}
	signalList(live, syscall.SIGTERM)
	deadline := time.Now().Add(200 * time.Millisecond)
	for time.Now().Before(deadline) {
		if len(living(live)) == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	left := living(live)
	signalList(left, syscall.SIGKILL)
	deadline = time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(deadline) && len(living(left)) > 0 {
		time.Sleep(20 * time.Millisecond)
	}
}

func living(list []trackedProc) []trackedProc {
	out := make([]trackedProc, 0, len(list))
	for _, t := range list {
		if processMatches(t.pid, t.start) {
			out = append(out, t)
		}
	}
	return out
}
