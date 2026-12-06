// photo-importer pulls photos from a gvfs-mounted MTP Android device to a
// local directory using rsync, with optional post-sync hooks.
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"git.bytestone.uk/hum3/photo-importer/internal/archive"
	"git.bytestone.uk/hum3/photo-importer/internal/capture"
	"git.bytestone.uk/hum3/photo-importer/internal/config"
	"git.bytestone.uk/hum3/photo-importer/internal/dedupe"
	"git.bytestone.uk/hum3/photo-importer/internal/deletions"
	"git.bytestone.uk/hum3/photo-importer/internal/editor"
	"git.bytestone.uk/hum3/photo-importer/internal/importer"
	"git.bytestone.uk/hum3/photo-importer/internal/manifest"
	"git.bytestone.uk/hum3/photo-importer/internal/photoinbox"
	"git.bytestone.uk/hum3/photo-importer/internal/self"
	"git.bytestone.uk/hum3/photo-importer/internal/serve"
	"git.bytestone.uk/hum3/photo-importer/internal/timings"
)

const version = "0.1.0"

func main() {
	if len(os.Args) < 2 {
		os.Exit(runSync(nil))
	}
	cmd, args := os.Args[1], os.Args[2:]
	switch cmd {
	case "sync":
		os.Exit(runSync(args))
	case "doctor":
		os.Exit(runDoctor())
	case "config":
		os.Exit(runConfig(args))
	case "manifest":
		os.Exit(runManifest(args))
	case "dedupe":
		os.Exit(runDedupe(args))
	case "edit":
		os.Exit(runEdit(args))
	case "deletions":
		os.Exit(runDeletions(args))
	case "timings":
		os.Exit(runTimings(args))
	case "serve":
		os.Exit(runServe(args))
	case "photoinbox":
		os.Exit(runPhotoInbox(args))
	case "self":
		if err := self.Run(args, version); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "version", "-V", "--version":
		fmt.Println("photo-importer", version)
	case "help", "-h", "--help":
		usage(os.Stdout)
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", cmd)
		usage(os.Stderr)
		os.Exit(2)
	}
}

func usage(w *os.File) {
	_, _ = fmt.Fprintf(w, `photo-importer %s

Usage:
  photo-importer [sync] [--dry-run] [-v] [--no-manifest] [--yes]
  photo-importer doctor
  photo-importer config init|path
  photo-importer manifest path|clear
  photo-importer edit [--addr=127.0.0.1:1340] [--open]
  photo-importer deletions [list|path|clear]
  photo-importer dedupe [--apply] [--rm-empty] [--root=DIR] [--yes]
  photo-importer timings [show|path|clear]
  photo-importer serve [--addr=127.0.0.1:1341] [--open]
  photo-importer photoinbox cleanup [--apply] [--yes]
  photo-importer self update
  photo-importer version
`, version)
}

func runSync(args []string) int {
	fs := flag.NewFlagSet("sync", flag.ExitOnError)
	dryRun := fs.Bool("dry-run", false, "show what would be transferred without copying")
	verbose := fs.Bool("v", false, "verbose rsync output")
	noManifest := fs.Bool("no-manifest", false, "ignore the transferred-files manifest for this run")
	yes := fs.Bool("yes", false, "delete queued files from the phone without prompting")
	_ = fs.Parse(args)

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		return 1
	}
	confirm := func(n int, preview []string) bool {
		for _, p := range preview {
			fmt.Println("  ", p)
		}
		if n > len(preview) {
			fmt.Printf("   ... and %d more\n", n-len(preview))
		}
		if *yes {
			return true
		}
		return promptYes(fmt.Sprintf("Delete %d file(s) from the phone? [y/N] ", n))
	}
	opts := importer.Options{DryRun: *dryRun, Verbose: *verbose, NoManifest: *noManifest, ConfirmPhoneDeletions: confirm}
	if err := importer.Sync(cfg, opts); err != nil {
		fmt.Fprintln(os.Stderr, "sync:", err)
		return 1
	}
	return 0
}

func runDoctor() int {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		return 1
	}
	checks := importer.Doctor(cfg)
	failed := 0
	for _, c := range checks {
		mark := "OK "
		if !c.OK {
			mark = "FAIL"
			failed++
		}
		fmt.Printf("[%s] %-12s %s\n", mark, c.Name, c.Detail)
	}
	if failed > 0 {
		fmt.Fprintf(os.Stderr, "\n%d check(s) failed\n", failed)
		return 1
	}
	return 0
}

func runConfig(args []string) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Println("usage: photo-importer config init")
		return 2
	}
	switch args[0] {
	case "init":
		p, err := config.WriteDefault()
		if err != nil {
			fmt.Fprintln(os.Stderr, "config init:", err)
			return 1
		}
		fmt.Println("wrote", p)
		return 0
	case "path":
		p, err := config.Path()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Println(p)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown config subcommand: %s\n", args[0])
		return 2
	}
}

func runDedupe(args []string) int {
	fs := flag.NewFlagSet("dedupe", flag.ExitOnError)
	apply := fs.Bool("apply", false, "actually delete duplicate files (default: dry-run)")
	rmEmpty := fs.Bool("rm-empty", true, "remove emptied directories after delete")
	rootFlag := fs.String("root", "", "directory to scan (default: destination from config)")
	yes := fs.Bool("yes", false, "skip confirmation prompt when --apply")
	sample := fs.Int("sample", 10, "number of duplicate sets to print as a preview")
	_ = fs.Parse(args)

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		return 1
	}
	root := *rootFlag
	if root == "" {
		root = cfg.Destination
	}
	if root == "" {
		fmt.Fprintln(os.Stderr, "no root: pass --root or set destination in config")
		return 1
	}
	if fi, err := os.Stat(root); err != nil || !fi.IsDir() {
		fmt.Fprintf(os.Stderr, "root not a readable directory: %s\n", root)
		return 1
	}

	plan, err := dedupe.Build(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "dedupe:", err)
		return 1
	}
	dedupe.PrintPlan(plan, *sample)

	if !*apply {
		if len(plan.Sets) > 0 {
			fmt.Println("(dry-run — pass --apply to delete)")
		}
		return 0
	}
	if len(plan.Sets) == 0 {
		return 0
	}
	if !*yes && !promptYes(fmt.Sprintf("\nDelete %d file(s), freeing %s? [y/N] ", plan.TotalDups, dedupe.HumanSize(plan.BytesFreed))) {
		fmt.Println("aborted")
		return 1
	}
	res := dedupe.Apply(plan, *rmEmpty)
	fmt.Printf("deleted %d file(s), freed %s, removed %d empty dir(s), errors: %d\n",
		res.Deleted, dedupe.HumanSize(res.Freed), res.DirsRemoved, res.Errors)
	if res.Errors > 0 {
		return 1
	}
	return 0
}

func runTimings(args []string) int {
	sub := "show"
	if len(args) > 0 {
		sub = args[0]
	}
	switch sub {
	case "show", "":
		runs, err := timings.Load()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		if len(runs) == 0 {
			fmt.Println("no recorded runs")
			return 0
		}
		fmt.Printf("%-20s  %-8s  %-3s  %7s  %7s  %s\n",
			"start", "duration", "ok", "seen", "xferred", "phases (ms)")
		for _, r := range runs {
			ok := "✓"
			if !r.Success {
				ok = "✗"
			}
			fmt.Printf("%-20s  %-8s  %-3s  %7d  %7d  %s\n",
				r.Start.Local().Format("2006-01-02 15:04:05"),
				time.Duration(r.DurationMs*int64(time.Millisecond)).Round(time.Second),
				ok, r.FilesSeen, r.FilesTransferred, formatPhases(r.Phases))
		}
		return 0
	case "path":
		p, err := timings.Path()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Println(p)
		return 0
	case "clear":
		p, err := timings.Path()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Println("cleared", p)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown timings subcommand: %s\n", sub)
		return 2
	}
}

func formatPhases(p map[string]int64) string {
	parts := []string{}
	for _, k := range timings.PhaseOrder {
		if v, ok := p[k]; ok {
			parts = append(parts, fmt.Sprintf("%s=%d", k, v))
		}
	}
	return strings.Join(parts, " ")
}

func runManifest(args []string) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Println("usage: photo-importer manifest path|clear")
		return 2
	}
	switch args[0] {
	case "path":
		p, err := manifest.Path()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Println(p)
		return 0
	case "clear":
		p, err := manifest.Path()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Println("cleared", p)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown manifest subcommand: %s\n", args[0])
		return 2
	}
}

// promptYes prints prompt and reads one line from stdin; only "y"/"yes" is true.
func promptYes(prompt string) bool {
	fmt.Print(prompt)
	ans, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	ans = strings.TrimSpace(strings.ToLower(ans))
	return ans == "y" || ans == "yes"
}

func runEdit(args []string) int {
	fs := flag.NewFlagSet("edit", flag.ExitOnError)
	addr := fs.String("addr", "127.0.0.1:1340", "listen address")
	open := fs.Bool("open", false, "open the editor in the default browser (xdg-open)")
	_ = fs.Parse(args)

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		return 1
	}
	if cfg.Destination == "" {
		fmt.Fprintln(os.Stderr, "destination is empty — run `photo-importer config init` and edit the file")
		return 1
	}
	q, err := deletions.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "deletion queue:", err)
		return 1
	}
	cacheRoot, err := os.UserCacheDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	ed, err := editor.New(cfg.Destination, q, filepath.Join(cacheRoot, "photo-importer", "thumbs"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "edit:", err)
		return 1
	}
	url := "http://" + *addr + "/"
	fmt.Printf("editing %s\nopen %s (Ctrl-C to stop)\n", cfg.Destination, url)
	if *open {
		if err := exec.Command("xdg-open", url).Start(); err != nil {
			fmt.Fprintln(os.Stderr, "warn: xdg-open:", err)
		}
	}
	if err := http.ListenAndServe(*addr, ed.Handler()); err != nil { //nolint:gosec // local tool, no timeouts needed
		fmt.Fprintln(os.Stderr, "edit:", err)
		return 1
	}
	return 0
}

func runDeletions(args []string) int {
	sub := "list"
	if len(args) > 0 {
		sub = args[0]
	}
	switch sub {
	case "list":
		q, err := deletions.Load()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		if q.Len() == 0 {
			fmt.Println("deletion queue is empty")
			return 0
		}
		for _, p := range q.Paths() {
			fmt.Println(p)
		}
		fmt.Fprintf(os.Stderr, "%d file(s) queued for deletion from the phone on the next sync\n", q.Len())
		return 0
	case "path":
		p, err := deletions.Path()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Println(p)
		return 0
	case "clear":
		p, err := deletions.Path()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Println("cleared", p)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown deletions subcommand: %s\n", sub)
		return 2
	}
}

// runPhotoInbox tidies the PhotoInbox on the NAS.
func runPhotoInbox(args []string) int {
	if len(args) == 0 || args[0] != "cleanup" {
		fmt.Fprintln(os.Stderr, "usage: photo-importer photoinbox cleanup [--apply] [--yes]")
		return 2
	}
	fs := flag.NewFlagSet("photoinbox cleanup", flag.ExitOnError)
	apply := fs.Bool("apply", false, "delete the junk and remove the folders (default: dry run)")
	yes := fs.Bool("yes", false, "with --apply, do not ask first")
	_ = fs.Parse(args[1:])

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		return 1
	}
	if cfg.NAS.SSH == "" || cfg.NAS.PhotoInbox == "" {
		p, _ := config.Path()
		fmt.Fprintf(os.Stderr, "photoinbox: set nas.ssh and nas.photo_inbox in %s\n", p)
		return 1
	}
	inbox := nasInbox(cfg)
	where := inbox.String()

	ctx := context.Background()
	plan, err := inbox.Plan(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "photoinbox:", err)
		return 1
	}
	if len(plan.Folders) == 0 {
		fmt.Printf("%s: no junk-only folders\n", where)
		return 0
	}
	for _, d := range plan.Top {
		fmt.Println("  ", d)
	}
	fmt.Printf("%s: %d junk-only folder(s) in the %d tree(s) above, holding %d junk file(s), %s\n",
		where, len(plan.Folders), len(plan.Top), len(plan.JunkFiles), dedupe.HumanSize(plan.Bytes))
	if !*apply {
		fmt.Println("Dry run: nothing removed. Re-run with --apply to remove them.")
		return 0
	}
	if !*yes && !promptYes(fmt.Sprintf("Remove these %d folder(s) and their junk from the NAS? [y/N] ", len(plan.Folders))) {
		fmt.Println("Nothing removed.")
		return 0
	}
	if err := inbox.Apply(ctx, plan); err != nil {
		fmt.Fprintln(os.Stderr, "photoinbox:", err)
		return 1
	}
	fmt.Printf("Removed %d folder(s).\n", len(plan.Folders))
	return 0
}

func nasInbox(cfg config.Config) photoinbox.Inbox {
	return photoinbox.Inbox{Host: photoinbox.Host{SSH: cfg.NAS.SSH, Port: cfg.NAS.SSHPort}, Path: cfg.NAS.PhotoInbox}
}

// runServe serves the archive page: stores, what is not yet archived, and
// archiving into the PhotoLibrary.
func runServe(args []string) int {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("addr", "127.0.0.1:1341", "listen address")
	open := fs.Bool("open", false, "open the page in the default browser (xdg-open)")
	_ = fs.Parse(args)

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		return 1
	}
	mp, err := manifest.Path()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	rec, err := archive.LoadRecord(filepath.Join(filepath.Dir(mp), "archived.txt"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "archive record:", err)
		return 1
	}
	decisions, err := capture.LoadDecisions(filepath.Join(filepath.Dir(mp), "capture-decisions.json"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "capture decisions:", err)
		return 1
	}
	sc := serve.Config{Record: rec, Decisions: decisions, Library: "not configured (nas.photo_library)"}
	if cacheRoot, err := os.UserCacheDir(); err == nil {
		sc.CacheDir = filepath.Join(cacheRoot, "photo-importer", "thumbs")
	}
	for _, s := range cfg.PhotoStores() {
		sc.Stores = append(sc.Stores, archive.Store{Name: s.Name, Path: s.Path, Exclude: s.Exclude})
	}
	inbox := nasInbox(cfg)
	if cfg.NAS.PhotoLibrary != "" {
		sc.Library = photoinbox.Inbox{Host: inbox.Host, Path: cfg.NAS.PhotoLibrary}.String()
	}
	if cfg.NAS.SSH != "" && cfg.NAS.PhotoInbox != "" {
		sc.Inbox = &inbox
	}
	if cfg.NAS.SSH != "" {
		measure := func(path string) func(context.Context) (int64, error) {
			if path == "" {
				return nil
			}
			return func(ctx context.Context) (int64, error) { return inbox.Host.Size(ctx, path) }
		}
		sc.LibrarySize, sc.InboxSize = measure(cfg.NAS.PhotoLibrary), measure(cfg.NAS.PhotoInbox)
	}
	if cfg.NAS.SSH != "" && cfg.NAS.PhotoInbox != "" && cfg.NAS.ImportCommand != "" {
		sc.Archiver = &archive.Archiver{Inbox: inbox, ImportCommand: cfg.NAS.ImportCommand, IndexCommand: cfg.NAS.IndexCommand, Record: rec}
		// Cameras with a shift or spread decision are sent as corrected copies.
		sc.Archiver.Corrector = func(store archive.Store, rels []string, dir string) (map[string]bool, error) {
			media, err := archive.Media(store)
			if err != nil {
				return nil, err
			}
			all := make([]string, len(media))
			for i, f := range media {
				all[i] = f.Rel
			}
			return decisions.Correct(store.Name, store.Path, all, rels, dir)
		}
	}
	srv, err := serve.New(sc)
	if err != nil {
		fmt.Fprintln(os.Stderr, "serve:", err)
		return 1
	}
	url := "http://" + *addr + "/"
	fmt.Printf("open %s (Ctrl-C to stop)\n", url)
	if *open {
		if err := exec.Command("xdg-open", url).Start(); err != nil {
			fmt.Fprintln(os.Stderr, "warn: xdg-open:", err)
		}
	}
	if err := http.ListenAndServe(*addr, srv.Handler()); err != nil { //nolint:gosec // local tool, no timeouts needed
		fmt.Fprintln(os.Stderr, "serve:", err)
		return 1
	}
	return 0
}
