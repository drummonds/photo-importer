package photoinbox

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// StagingDir is the folder inside the PhotoInbox where photo-importer puts
// files to be imported. Each store stages under its own name within it.
const StagingDir = "photo-importer"

// quote makes s a single shell word.
func quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func stagingOf(store string) (string, error) {
	if store == "" || !filepath.IsLocal(store) || strings.ContainsAny(store, "/\\") {
		return "", fmt.Errorf("store name %q cannot name a staging folder", store)
	}
	return path.Join(StagingDir, store), nil
}

// Stage copies the files rels (paths below srcRoot on this machine) into the
// store's staging folder, keeping their relative paths. Files already staged
// and unchanged are not sent again.
func (in Inbox) Stage(ctx context.Context, srcRoot, store string, rels []string) error {
	sub, err := stagingOf(store)
	if err != nil {
		return err
	}
	if _, err := in.Host.Run(ctx, in.cd()+"mkdir -p -- "+quote(sub), nil); err != nil {
		return fmt.Errorf("create staging in %s: %w", in, err)
	}
	var list bytes.Buffer
	for _, r := range rels {
		if !filepath.IsLocal(r) {
			return fmt.Errorf("refusing to stage %q: outside the store", r)
		}
		list.WriteString(r + "\x00")
	}
	// -s keeps spaces in the remote path from being split by the remote shell.
	args := []string{"-t", "-s", "--from0", "--files-from=-"}
	dst := path.Join(in.Path, sub) + "/"
	if in.Host.SSH != "" {
		args = append(args, "-e", "ssh "+strings.Join(in.Host.sshArgs(), " "))
		dst = in.Host.SSH + ":" + dst
	}
	cmd := exec.CommandContext(ctx, "rsync", append(args, filepath.Clean(srcRoot)+"/", dst)...)
	var stderr bytes.Buffer
	cmd.Stdin = &list
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("rsync to %s: %w: %s", in, err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// Staged lists the files waiting in the store's staging folder, as sorted
// paths relative to it. A staging folder that does not exist holds none.
func (in Inbox) Staged(ctx context.Context, store string) ([]string, error) {
	sub, err := stagingOf(store)
	if err != nil {
		return nil, err
	}
	script := in.cd() + "{ test -d " + quote(sub) + " || exit 0; } && cd -- " + quote(sub) +
		` && find . -name '` + eaDir + `' -prune -o -type f -printf '%P\0'`
	out, err := in.Host.Run(ctx, script, nil)
	if err != nil {
		return nil, fmt.Errorf("list staging in %s: %w", in, err)
	}
	var rels []string
	for r := range strings.SplitSeq(string(out), "\x00") {
		if r != "" {
			rels = append(rels, r)
		}
	}
	sort.Strings(rels)
	return rels, nil
}

// Import runs the import command on the host, in the PhotoInbox, and returns
// what it printed. The command is expected to move staged files into the
// PhotoLibrary.
func (in Inbox) Import(ctx context.Context, command string) ([]byte, error) {
	out, err := in.Host.Run(ctx, in.cd()+command, nil)
	if err != nil {
		return out, fmt.Errorf("import command on %s: %w", in, err)
	}
	return out, nil
}
