// Package photoinbox tidies the PhotoInbox: the folder on the NAS that
// PhotoPrism imports photos from. The NAS is reached by running shell
// commands on it (over ssh); nothing is mounted.
package photoinbox

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Host is the machine the PhotoInbox is on: an ssh destination, or this
// machine when SSH is empty.
type Host struct {
	SSH  string // "user@host"; key login is assumed
	Port int    // 0 means ssh's default
}

// sshArgs are the ssh options used for every connection: never prompt.
func (h Host) sshArgs() []string {
	args := []string{"-o", "BatchMode=yes", "-o", "ConnectTimeout=10"}
	if h.Port != 0 {
		args = append(args, "-p", strconv.Itoa(h.Port))
	}
	return args
}

// Run runs a shell script on the host, feeding it stdin, and returns its
// standard output.
func (h Host) Run(ctx context.Context, script string, stdin []byte) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "sh", "-c", script)
	if h.SSH != "" {
		cmd = exec.CommandContext(ctx, "ssh", append(h.sshArgs(), h.SSH, script)...)
	}
	var stderr bytes.Buffer
	cmd.Stdin = bytes.NewReader(stdin)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return out, fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// Inbox is a PhotoInbox at Path on Host.
type Inbox struct {
	Host Host
	Path string
}

// String names the inbox the way ssh and rsync would.
func (in Inbox) String() string {
	if in.Host.SSH == "" {
		return in.Path
	}
	return in.Host.SSH + ":" + in.Path
}

// Plan is what a cleanup would remove. Paths are relative to the PhotoInbox.
type Plan struct {
	// Top names each removable tree once, by its topmost folder.
	Top []string
	// Folders is every junk-only folder, deepest first.
	Folders []string
	// JunkFiles are the junk files inside those folders.
	JunkFiles []string
	// EaDirs are the Synology @eaDir folders inside those folders.
	EaDirs []string
	// Bytes is the total size of JunkFiles.
	Bytes int64
}

const (
	eaDir   = "@eaDir"
	recycle = "#recycle"
)

// isJunk reports whether a file name is a thumbnail cache or similar
// leftover that no one needs once the photos beside it have gone.
func isJunk(name string) bool {
	name = strings.ToLower(name)
	switch name {
	case "thumbs.db", "zbthumbnail.info":
		return true
	}
	switch path.Ext(name) {
	case ".ini", ".dxo", ".ptn":
		return true
	}
	return false
}

// Lists everything under the inbox as NUL-terminated "type\tsize\tpath"
// records. #recycle is skipped whole; an @eaDir is reported (type e) but not
// descended into.
const listScript = `find . -mindepth 1 \( -path './` + recycle + `' -prune \) -o ` +
	`\( -name '` + eaDir + `' -prune -printf 'e\t0\t%p\0' \) -o -printf '%y\t%s\t%p\0'`

// Plan lists the PhotoInbox and works out which folders are junk-only. It
// changes nothing.
func (in Inbox) Plan(ctx context.Context) (Plan, error) {
	out, err := in.Host.Run(ctx, in.cd()+listScript, nil)
	if err != nil {
		return Plan{}, fmt.Errorf("list %s: %w", in.Path, err)
	}

	type file struct {
		path string
		size int64
	}
	var folders, eaDirs []string
	var junk []file
	kept := map[string]bool{".": true} // the root is never removed
	keep := func(dir string) {
		for ; !kept[dir]; dir = path.Dir(dir) {
			kept[dir] = true
		}
	}
	for rec := range strings.SplitSeq(string(out), "\x00") {
		if rec == "" {
			continue
		}
		f := strings.SplitN(rec, "\t", 3)
		if len(f) != 3 {
			return Plan{}, fmt.Errorf("list %s: unexpected record %q", in.Path, rec)
		}
		typ, p := f[0], path.Clean(f[2])
		switch {
		case typ == "d":
			folders = append(folders, p)
		case typ == "e":
			eaDirs = append(eaDirs, p)
		case typ == "f" && isJunk(path.Base(p)):
			size, _ := strconv.ParseInt(f[1], 10, 64)
			junk = append(junk, file{p, size})
		default:
			keep(path.Dir(p))
		}
	}

	var plan Plan
	for _, d := range folders {
		if kept[d] {
			continue
		}
		plan.Folders = append(plan.Folders, d)
		if kept[path.Dir(d)] {
			plan.Top = append(plan.Top, d)
		}
	}
	for _, f := range junk {
		if !kept[path.Dir(f.path)] {
			plan.JunkFiles = append(plan.JunkFiles, f.path)
			plan.Bytes += f.size
		}
	}
	for _, e := range eaDirs {
		if !kept[path.Dir(e)] {
			plan.EaDirs = append(plan.EaDirs, e)
		}
	}
	sort.Strings(plan.Top)
	sort.SliceStable(plan.Folders, func(i, j int) bool {
		return strings.Count(plan.Folders[i], "/") > strings.Count(plan.Folders[j], "/")
	})
	return plan, nil
}

// Apply deletes the plan's junk and removes its folders. Folders go with
// rmdir, so one that gained a file since the plan was made is left alone and
// reported as an error.
func (in Inbox) Apply(ctx context.Context, plan Plan) error {
	for _, e := range plan.EaDirs {
		if path.Base(e) != eaDir {
			return fmt.Errorf("refusing to delete %q: not an %s folder", e, eaDir)
		}
	}
	steps := []struct {
		cmd   string
		paths []string
	}{
		{"rm -f --", plan.JunkFiles},
		{"rm -rf --", plan.EaDirs},
		{"rmdir --", plan.Folders},
	}
	for _, s := range steps {
		if len(s.paths) == 0 {
			continue
		}
		var stdin bytes.Buffer
		for _, p := range s.paths {
			if !filepath.IsLocal(p) {
				return fmt.Errorf("refusing to delete %q: outside the PhotoInbox", p)
			}
			stdin.WriteString("./" + p + "\x00")
		}
		if _, err := in.Host.Run(ctx, in.cd()+"xargs -0 "+s.cmd, stdin.Bytes()); err != nil {
			return fmt.Errorf("%s in %s: %w", strings.TrimSuffix(s.cmd, " --"), in.Path, err)
		}
	}
	return nil
}

// cd is the script prefix that enters the PhotoInbox, so every path that
// follows is relative to it.
func (in Inbox) cd() string {
	return "cd -- " + quote(in.Path) + " && "
}
