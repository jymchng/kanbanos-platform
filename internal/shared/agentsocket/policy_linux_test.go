package agentsocket

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// newDirs returns an allowed directory and its parent. The path is kept short:
// socket addresses hold 107 bytes.
func newDirs(t *testing.T) (allowed, parent string) {
	t.Helper()
	parent, err := os.MkdirTemp("", "as")
	if err != nil {
		t.Fatal(err)
	}
	if parent, err = filepath.EvalSymlinks(parent); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(parent) })
	allowed = filepath.Join(parent, "agents")
	if err := os.Mkdir(allowed, 0o700); err != nil {
		t.Fatal(err)
	}
	return allowed, parent
}

// listen accepts connections and counts them.
func listen(t *testing.T, path string) (accepted chan struct{}) {
	t.Helper()
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	accepted = make(chan struct{}, 16)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
			accepted <- struct{}{}
		}
	}()
	return accepted
}

func mustPolicy(t *testing.T, dirs ...string) *Policy {
	t.Helper()
	p, err := New(dirs, nil)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func dial(p *Policy, path string) error {
	c, err := p.Dial(context.Background(), path)
	if err == nil {
		_ = c.Close()
	}
	return err
}

func TestAllowedSocketIsReachable(t *testing.T) {
	allowed, parent := newDirs(t)
	must(t, os.Mkdir(filepath.Join(allowed, "sub"), 0o700))
	direct := filepath.Join(allowed, "sub", "a.sock")
	accepted := listen(t, direct)
	must(t, os.Symlink("sub/a.sock", filepath.Join(allowed, "link.sock")))
	alias := filepath.Join(parent, "alias")
	must(t, os.Symlink(allowed, alias))

	for name, tc := range map[string]struct {
		policy *Policy
		path   string
	}{
		"direct":                  {mustPolicy(t, allowed), direct},
		"symlink inside":          {mustPolicy(t, allowed), filepath.Join(allowed, "link.sock")},
		"directory is a symlink":  {mustPolicy(t, alias), filepath.Join(alias, "sub", "a.sock")},
		"real path of a symlink":  {mustPolicy(t, alias), direct},
		"second directory listed": {mustPolicy(t, filepath.Join(parent, "none"), allowed), direct},
	} {
		if err := tc.policy.Check(tc.path); err != nil {
			t.Errorf("%s: Check: %v", name, err)
		}
		if err := dial(tc.policy, tc.path); err != nil {
			t.Errorf("%s: Dial: %v", name, err)
			continue
		}
		select {
		case <-accepted:
		case <-time.After(2 * time.Second):
			t.Errorf("%s: no connection arrived", name)
		}
	}
}

func TestRefusedPaths(t *testing.T) {
	allowed, parent := newDirs(t)
	p := mustPolicy(t, allowed)
	inside := filepath.Join(allowed, "ok.sock")
	listen(t, inside)

	sibling := filepath.Join(parent, "agents-evil")
	must(t, os.Mkdir(sibling, 0o700))
	outside := filepath.Join(sibling, "x.sock")
	outsideAccepted := listen(t, outside)

	must(t, os.Symlink(outside, filepath.Join(allowed, "abs.sock")))
	must(t, os.Symlink("../agents-evil/x.sock", filepath.Join(allowed, "rel.sock")))
	must(t, os.Symlink("../agents-evil/missing", filepath.Join(allowed, "dangling.sock")))
	must(t, os.Symlink(sibling, filepath.Join(allowed, "dir")))
	must(t, os.Symlink("loop", filepath.Join(allowed, "loop")))
	must(t, os.WriteFile(filepath.Join(allowed, "file"), nil, 0o600))
	must(t, os.Link(outside, filepath.Join(allowed, "hard.sock")))

	const outsideReason = "outside the allowed"
	for name, tc := range map[string]struct{ path, reason string }{
		"empty":                       {"", "must be absolute"},
		"relative":                    {"ok.sock", "must be absolute"},
		"too long":                    {allowed + "/" + strings.Repeat("x", MaxPath), "longer than 107"},
		"NUL":                         {allowed + "/a\x00b", "NUL"},
		"dot dot":                     {allowed + "/../agents-evil/x.sock", "'..'"},
		"dot dot staying inside":      {allowed + "/x/../ok.sock", "'..'"},
		"outside":                     {outside, outsideReason},
		"outside and missing":         {filepath.Join(sibling, "missing"), outsideReason},
		"docker":                      {"/run/docker.sock", outsideReason},
		"sibling prefix":              {allowed + "-evil/x.sock", outsideReason},
		"the directory itself":        {allowed, outsideReason},
		"absolute symlink":            {allowed + "/abs.sock", outsideReason},
		"relative symlink":            {allowed + "/rel.sock", outsideReason},
		"symlink to a missing target": {allowed + "/dangling.sock", outsideReason},
		"symlinked directory":         {allowed + "/dir/x.sock", outsideReason},
		"symlink loop":                {allowed + "/loop", "symbolic links"},
		"missing":                     {allowed + "/missing.sock", "no socket"},
		"regular file":                {allowed + "/file", "not a socket"},
		"directory":                   {allowed + "/.", outsideReason},
		"hard link":                   {allowed + "/hard.sock", "more than one name"},
	} {
		for how, err := range map[string]error{"Check": p.Check(tc.path), "Dial": dial(p, tc.path)} {
			if err == nil || !strings.Contains(err.Error(), tc.reason) {
				t.Errorf("%s: %s = %v, want %q", name, how, err, tc.reason)
			}
		}
	}
	select {
	case <-outsideAccepted:
		t.Error("a refused path was connected to")
	case <-time.After(50 * time.Millisecond):
	}
}

func TestSwappedAfterRegistration(t *testing.T) {
	allowed, parent := newDirs(t)
	p := mustPolicy(t, allowed)
	outside := filepath.Join(parent, "out")
	must(t, os.Mkdir(outside, 0o700))
	accepted := listen(t, filepath.Join(outside, "a.sock"))

	sub := filepath.Join(allowed, "sub")
	must(t, os.Mkdir(sub, 0o700))
	listen(t, filepath.Join(sub, "a.sock"))
	listen(t, filepath.Join(allowed, "b.sock"))
	for _, path := range []string{sub + "/a.sock", allowed + "/b.sock"} {
		must(t, p.Check(path))
	}

	must(t, os.Rename(sub, filepath.Join(allowed, "old")))
	must(t, os.Symlink(outside, sub))
	must(t, os.Remove(filepath.Join(allowed, "b.sock")))
	must(t, os.Symlink(filepath.Join(outside, "a.sock"), filepath.Join(allowed, "b.sock")))
	for _, path := range []string{sub + "/a.sock", allowed + "/b.sock"} {
		if err := dial(p, path); err == nil || !strings.Contains(err.Error(), "outside") {
			t.Errorf("Dial(%s) = %v", path, err)
		}
	}
	select {
	case <-accepted:
		t.Error("the swapped-in socket was connected to")
	case <-time.After(50 * time.Millisecond):
	}
}

// The descriptor that was checked is the one connected to, so a swap between
// the two steps cannot redirect the connection.
func TestSwapBetweenCheckAndConnect(t *testing.T) {
	allowed, _ := newDirs(t)
	p := mustPolicy(t, allowed)
	path := filepath.Join(allowed, "a.sock")
	original := listen(t, path)
	f, err := p.open(path)
	must(t, err)
	defer func() { _ = f.Close() }()
	must(t, os.Rename(path, path+".old"))
	replacement := listen(t, path)

	c, err := net.Dial("unix", fmt.Sprintf("/proc/self/fd/%d", f.Fd()))
	must(t, err)
	_ = c.Close()
	select {
	case <-original:
	case <-replacement:
		t.Error("connected to the replacement")
	case <-time.After(2 * time.Second):
		t.Error("no connection arrived")
	}
}

func TestOwnerAndPeer(t *testing.T) {
	allowed, _ := newDirs(t)
	path := filepath.Join(allowed, "a.sock")
	listen(t, path)
	me := uint32(os.Getuid())

	p := mustPolicy(t, allowed)
	p.uids = map[uint32]bool{me + 1: true}
	for how, err := range map[string]error{"Check": p.Check(path), "Dial": dial(p, path)} {
		if err == nil || !strings.Contains(err.Error(), "not owned") {
			t.Errorf("foreign owner: %s = %v", how, err)
		}
	}

	p = mustPolicy(t, allowed)
	p.peerUID = func(c *netConn) (uint32, error) {
		uid, err := peerUID(c)
		if err != nil || uid != me {
			t.Errorf("SO_PEERCRED = %d, %v, want %d", uid, err, me)
		}
		return me + 1, nil
	}
	if err := dial(p, path); err == nil || !strings.Contains(err.Error(), "allowed user") {
		t.Errorf("foreign peer: %v", err)
	}
}

func TestNobodyListening(t *testing.T) {
	allowed, _ := newDirs(t)
	path := filepath.Join(allowed, "a.sock")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	must(t, err)
	ln.SetUnlinkOnClose(false)
	must(t, ln.Close())
	if err := dial(mustPolicy(t, allowed), path); err == nil || !strings.Contains(err.Error(), "nothing is listening") {
		t.Errorf("Dial = %v", err)
	}
}

func TestFromEnv(t *testing.T) {
	env := func(dirs, uids string) func(string) string {
		return func(key string) string { return map[string]string{EnvDirs: dirs, EnvUIDs: uids}[key] }
	}
	if p, err := FromEnv(env("", "")); p != nil || err != nil {
		t.Errorf("unset: %v, %v", p, err)
	}
	p, err := FromEnv(env(" /run/a/ , /run/b", "1001, 1002"))
	must(t, err)
	if len(p.dirs) != 2 || p.dirs[0] != "/run/a" || !p.uids[1001] || !p.uids[1002] || !p.uids[uint32(os.Getuid())] {
		t.Errorf("policy = %+v", p)
	}
	for _, bad := range [][2]string{{"run/a", ""}, {"/", ""}, {"/run/..", ""}, {"/run/a", "bob"}, {"/run/a", "-1"}} {
		if _, err := FromEnv(env(bad[0], bad[1])); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}
